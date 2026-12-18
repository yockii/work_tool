// Package img2pdf 提供图片转 PDF 工具：拖入或选择图片，调整顺序后
// 按顺序合并导出为一个 PDF，每张图片独占一页（页面尺寸随图片）。
// 支持拍照矫正（纸张检测 + 透视拉正）与扫描增强（背景压白）。
package img2pdf

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/image/draw"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/pdfcpu/pdfcpu/pkg/api"

	"github.com/yockii/work_tool/internal/docscan"
	"github.com/yockii/work_tool/internal/registry"

	// 图片解码注册（预览与矫正用；导出兜底走 pdfcpu 自己的解码）
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
	_ "image/gif"
	_ "image/jpeg"
)

// pdfcpu 支持导入的图片扩展名（小写、含点）。
var supportedExts = []string{".jpg", ".jpeg", ".jpe", ".png", ".webp", ".tif", ".tiff", ".avif"}

// 图标用 SVG 随文本颜色渲染；↑↓ 这类字形内置字体可能缺失，不直接用文本。
var (
	iconImage = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><rect x="3.5" y="3.5" width="17" height="17" rx="3" fill="none" stroke="currentColor" stroke-width="1.6"/><circle cx="9" cy="9.5" r="1.7" fill="currentColor"/><path d="M6 17.5l4-4.5 3 3.5 2.5-3 3 4" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/></svg>`))
	iconClose = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M18 6 6 18"/><path d="m6 6 12 12"/></svg>`))
)

func init() {
	registry.Register(registry.Tool{
		Meta: registry.Meta{
			ID:   "img2pdf",
			Name: "图片转 PDF",
			Desc: "拖入图片，调整顺序，合并导出为一个 PDF 文件",
			Icon: iconImage,
		},
		NewPage: func() registry.Page { return newPage() },
	})
}

// item 是列表里的一张图片。
type item struct {
	id    int
	path  string
	name  string
	thumb *ui.Bitmap // 异步生成的预览图；nil 表示尚未完成或解码失败
	bad   bool       // 原图无法解码（不影响导出，导出走 pdfcpu）

	// 拍照矫正
	small  *image.RGBA    // ≤800px 的降采样原图（预览与检测用）
	fw, fh int            // 原图分辨率
	quad   [4]image.Point // 纸张四角（原图坐标）
	rectOK bool           // 检测成功
}

// page 是图片转 PDF 工具的界面状态。
type page struct {
	win       *mygo.Window
	nextID    int
	items     []*item
	pending   []func() // 构建期间攒下的状态变更，下一帧构建前统一执行
	exporting bool
	status    string

	previews  map[int]*previewWindow // 已打开的大图预览窗口（按条目 id 去重）
	rectifyOn bool                   // 拍照矫正（透视拉正 + 裁背景）
	enhanceOn bool                   // 扫描增强（背景压白）
}

func newPage() *page {
	return &page{rectifyOn: true, enhanceOn: true, previews: map[int]*previewWindow{}}
}

// SetWindow 在工具窗口创建后注入窗口引用。
func (p *page) SetWindow(w *mygo.Window) { p.win = w }

// later 把状态变更排到下一帧构建前执行。
//
// 构建中途修改 items 的底层数组会让本帧还在迭代的 range 读到脏数据
// （同一个元素出现两次、尾部槽位被 Delete 清零成 nil），引发 key 冲突
// 甚至空指针崩溃，所以增删移动一律入队。
func (p *page) later(fn func()) {
	p.pending = append(p.pending, fn)
}

// View 构建工具界面。
func (p *page) View(c *ui.Context) {
	// 执行上一帧攒下的变更：此时不在构建循环中，修改 items 是安全的
	if len(p.pending) > 0 {
		ops := p.pending
		p.pending = nil
		for _, fn := range ops {
			fn()
		}
	}
	t := c.Theme()
	ui.Column(c).Fill().Padding(20).Gap(14).Children(func() {
		// 操作行：勾选框的变更在构建中就能感知，排到下一帧重新处理
		prevRectify, prevEnhance := p.rectifyOn, p.enhanceOn
		ui.Row(c).Gap(10).Children(func() {
			if ui.PrimaryButton(c.Key("add"), "添加图片").Clicked() {
				p.later(p.pick) // 对话框会阻塞主线程，排到帧外打开
			}
			if ui.Button(c.Key("clear"), "清空").Disabled(len(p.items) == 0 || p.exporting).Clicked() {
				p.later(func() {
					p.items = nil
					p.status = ""
				})
			}
			ui.Textf(c, "共 %d 张", len(p.items)).TextColor(t.TextMuted)
			ui.Checkbox(c.Key("rectify"), &p.rectifyOn, "拍照矫正")
			ui.Checkbox(c.Key("enhance"), &p.enhanceOn, "扫描增强")
		})
		if p.rectifyOn != prevRectify || p.enhanceOn != prevEnhance {
			p.later(func() { p.reprocessAll() })
		}
		p.dropZone(c)
		if len(p.items) > 0 {
			p.list(c)
		}
		// 底部栏：状态信息在左，导出按钮靠右
		ui.Row(c).Gap(12).Children(func() {
			ui.Text(c, p.status).FontSize(12).TextColor(t.TextMuted).Wrap().Grow(1)
			if ui.PrimaryButton(c.Key("export"), p.exportLabel()).
				Disabled(len(p.items) == 0 || p.exporting).Clicked() {
				p.later(p.export)
			}
		})
	})
}

// dropZone 是接收文件拖入的区域。
func (p *page) dropZone(c *ui.Context) {
	t := c.Theme()
	minH := float32(150)
	if len(p.items) > 0 {
		minH = 70
	}
	zone := ui.Column(c.Key("dropzone")).MinHeight(minH).Padding(20).Gap(6).
		Radius(10).Border(2, t.Border).Center()
	if zone.FileDragOver() {
		zone.Border(2, t.Accent).Background(t.Surface)
	}
	if len(p.items) == 0 {
		zone.Grow(1) // 还没图时占满剩余高度，把导出栏压到底部
	}
	zone.Children(func() {
		ui.Text(c, "把图片拖到这里").FontSize(14).Bold()
		ui.Text(c, "支持拍照件自动矫正；jpg / png / webp / tiff / avif，可多张").
			FontSize(12).TextColor(t.TextMuted)
	})
	if paths := zone.DroppedFiles(); len(paths) > 0 {
		p.later(func() { p.addFiles(paths) })
	}
}

// list 是可拖拽排序的图片卡片网格：一排 6 张，缩略图 + 文件名，
// 左上角序号，右上角删除；按住卡片拖动调整顺序。
func (p *page) list(c *ui.Context) {
	t := c.Theme()
	ui.Scroll(c).Grow(1).Children(func() {
		ui.Grid(c).FillWidth().Columns(6).Gap(10).Children(func() {
			for i, it := range p.items {
				idx := i
				card := ui.Column(c.Key(it.id)).Padding(6).Gap(6).
					Radius(8).Border(1, t.Border).Background(t.Surface)
				// 拖拽排序：其他卡片拖到这张卡上时移动顺序
				if src, over := ui.DragOver[int](card); over && src != idx {
					card.Border(2, t.Accent)
				}
				card.Drag(idx)
				if src, ok := ui.Drop[int](card); ok && src != idx {
					p.later(func() { p.move(src, idx) })
				}
				card.Children(func() {
					// 缩略图：正方形、裁剪填满卡片宽度；点击弹出大图预览窗口
					if it.thumb != nil {
						thumb := ui.Image(c, it.thumb).AspectRatio(1).Fit(ui.Cover).Radius(6)
						if thumb.Clicked() {
							p.later(func() { p.openPreview(it) })
						}
					} else {
						ui.Column(c.Key("ph")).AspectRatio(1).Radius(6).
							Background(t.Surface).Center().Children(func() {
							ui.Text(c, "…").TextColor(t.TextMuted)
						})
					}
					ui.Text(c, it.name).FontSize(11).Wrap()
					// 序号（左上角）
					ui.Badge(c, fmt.Sprint(idx+1)).
						Attach(ui.AnchorTopLeft, ui.AnchorTopLeft).Left(10).Top(10)
					// 删除（右上角，扁平小按钮）
					del := ui.Column(c.Key("del")).Width(24).Height(24).Radius(6).Center()
					if del.Hovered() {
						del.Background(c.Theme().Surface)
					}
					del.Children(func() { ui.Icon(c, iconClose) })
					if del.Clicked() {
						p.later(func() { p.remove(idx) })
					}
					del.Attach(ui.AnchorTopRight, ui.AnchorTopRight).Right(10).Top(10)
				})
			}
		})
	})
}

// pick 打开多选文件对话框。
func (p *page) pick() {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:    "选择图片",
		Filters:  []mygo.FileFilter{{Name: "图片文件", Extensions: supportedExts}},
		Multiple: true,
	})
	if err != nil {
		p.status = err.Error()
		return
	}
	p.addFiles(paths)
}

// addFiles 加入新图片（按扩展名过滤、去重），并后台处理（解码 + 检测 + 预览）。
func (p *page) addFiles(paths []string) {
	fresh := p.filterNew(paths)
	if len(fresh) == 0 {
		return
	}
	p.items = append(p.items, fresh...)
	p.status = ""
	for _, it := range fresh {
		go func() {
			p.prepare(it)
			p.win.Invalidate()
		}()
	}
}

// filterNew 按扩展名过滤出未在列表中的新图片条目，并分配 id。
func (p *page) filterNew(paths []string) []*item {
	var fresh []*item
	for _, path := range paths {
		if !slices.Contains(supportedExts, strings.ToLower(filepath.Ext(path))) {
			continue
		}
		if slices.ContainsFunc(p.items, func(it *item) bool { return it.path == path }) ||
			slices.ContainsFunc(fresh, func(it *item) bool { return it.path == path }) {
			continue
		}
		p.nextID++
		fresh = append(fresh, &item{id: p.nextID, path: path, name: filepath.Base(path)})
	}
	return fresh
}

// decodeImageFile 读取并解码图片文件。
func decodeImageFile(path string) (image.Image, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	return img, err
}

// prepare 在后台读取原图：解码、降采样、检测纸张四角、按当前开关生成预览。
func (p *page) prepare(it *item) {
	src, err := decodeImageFile(it.path)
	if err != nil {
		it.bad = true // 预览失败；导出仍可交给 pdfcpu 解码
		return
	}
	b := src.Bounds()
	it.fw, it.fh = b.Dx(), b.Dy()
	it.small = downscale(src, 800)

	if q, ok := docscan.Detect(it.small); ok {
		sx := float64(it.fw) / float64(it.small.Bounds().Dx())
		sy := float64(it.fh) / float64(it.small.Bounds().Dy())
		for i := range q {
			q[i].X = int(float64(q[i].X) * sx)
			q[i].Y = int(float64(q[i].Y) * sy)
		}
		it.quad = q
		it.rectOK = true
	}
	p.rebuildThumb(it)
}

// rebuildThumb 按当前开关重建条目预览图（矫正 + 增强）。
func (p *page) rebuildThumb(it *item) {
	if it.small == nil {
		return
	}
	var img *image.RGBA
	switch {
	case p.rectifyOn && it.rectOK:
		img = docscan.Rectify(it.small, p.smallQuad(it), 0, 0)
		if p.enhanceOn {
			img = docscan.Enhance(img)
		}
	case p.enhanceOn:
		img = docscan.Enhance(it.small)
	default:
		img = it.small
	}
	it.thumb = ui.NewBitmap(downscale(img, 320))
}

// smallQuad 把原图坐标的四角换算到降采样图坐标。
func (p *page) smallQuad(it *item) [4]image.Point {
	sq := it.quad
	sx := float64(it.small.Bounds().Dx()) / float64(it.fw)
	sy := float64(it.small.Bounds().Dy()) / float64(it.fh)
	for i := range sq {
		sq[i].X = int(float64(sq[i].X) * sx)
		sq[i].Y = int(float64(sq[i].Y) * sy)
	}
	return sq
}

// reprocessAll 开关变化后按新开关重建全部条目预览。
func (p *page) reprocessAll() {
	for _, it := range p.items {
		if it.small == nil {
			continue // 尚未 prepare 完的条目由 prepare 按新开关出图
		}
		it := it
		go func() {
			p.rebuildThumb(it)
			p.win.Invalidate()
		}()
	}
}

// downscale 等比缩到最长边 ≤maxSide（不放大）。
func downscale(src image.Image, maxSide int) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	scale := 1.0
	if m := max(w, h); m > maxSide {
		scale = float64(maxSide) / float64(m)
	}
	dw, dh := int(float64(w)*scale), int(float64(h)*scale)
	if dw < 1 {
		dw = 1
	}
	if dh < 1 {
		dh = 1
	}
	out := image.NewRGBA(image.Rect(0, 0, dw, dh))
	draw.ApproxBiLinear.Scale(out, out.Bounds(), src, b, draw.Over, nil)
	return out
}

// move 把第 from 项移动到第 to 项的位置。
func (p *page) move(from, to int) {
	if from < 0 || from >= len(p.items) || to < 0 || to >= len(p.items) || from == to {
		return
	}
	it := p.items[from]
	p.items = slices.Delete(p.items, from, from+1)
	p.items = slices.Insert(p.items, to, it)
}

// remove 删除第 i 项。
func (p *page) remove(i int) {
	if i < 0 || i >= len(p.items) {
		return
	}
	p.items = slices.Delete(p.items, i, i+1)
}

// export 弹出保存对话框并后台导出 PDF。
func (p *page) export() {
	out, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Title:       "导出 PDF",
		DefaultPath: "图片.pdf",
		Filters:     []mygo.FileFilter{{Name: "PDF 文件", Extensions: []string{"pdf"}}},
	})
	if err != nil {
		p.status = err.Error()
		return
	}
	if out == "" { // 用户取消了保存对话框
		return
	}
	paths := make([]string, len(p.items))
	for i, it := range p.items {
		paths[i] = it.path
	}
	p.exporting = true
	p.status = "正在导出…"
	go func() {
		// 矫正开启时逐张生成矫正图（临时目录），失败的单张回退原图
		if p.rectifyOn {
			tmp, err := os.MkdirTemp("", "work-tool-export-")
			if err == nil {
				defer os.RemoveAll(tmp)
				for i, it := range p.items {
					p.win.Update(func() {
						p.status = fmt.Sprintf("正在处理第 %d/%d 张…", i+1, len(paths))
					})
					if !it.rectOK {
						continue
					}
					if f, err := p.exportImage(it, tmp); err == nil {
						paths[i] = f
					} else {
						p.win.Update(func() {
							p.status = fmt.Sprintf("第 %d 张矫正失败，使用原图", i+1)
						})
					}
				}
			}
		}
		err := api.ImportImagesFile(context.Background(), paths, out, api.DefaultImportConfig(), nil)
		p.exporting = false
		if err != nil {
			p.status = "导出失败：" + err.Error()
		} else {
			p.status = "已导出：" + out
		}
		p.win.Invalidate()
	}()
}

// exportImage 把原图按四角透视矫正（可选增强）写入临时 PNG。
func (p *page) exportImage(it *item, dir string) (string, error) {
	src, err := decodeImageFile(it.path)
	if err != nil {
		return "", err
	}
	outW, outH := docscan.OutputSize(it.quad)
	img := docscan.Rectify(src, it.quad, outW, outH)
	if p.enhanceOn {
		img = docscan.Enhance(img)
	}
	f := filepath.Join(dir, fmt.Sprintf("%04d-%s.png",
		it.id, strings.TrimSuffix(it.name, filepath.Ext(it.name))))
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		return "", err
	}
	return f, os.WriteFile(f, b.Bytes(), 0o644)
}

// previewWindow 是单张图片的大图预览窗口（与导出同一管线：矫正 + 增强后的大图）。
type previewWindow struct {
	win     *mygo.Window
	title   string
	bmp     *ui.Bitmap
	loading bool
}

// view 构建预览窗口：自绘标题栏（文件名 + 关闭）+ contain 缩放的大图。
func (pw *previewWindow) view(c *ui.Context) {
	t := c.Theme()
	ui.Column(c).Fill().Children(func() {
		ui.Row(c).Height(40).Padding(0, 6, 0, 12).Gap(6).Children(func() {
			ui.Text(c, pw.title).FontSize(13).Bold().DragWindow()
			ui.Text(c, "").Grow(1).DragWindow()
			btnClose := ui.Column(c.Key("close")).Width(36).Height(28).Radius(6).Center()
			if btnClose.Hovered() {
				btnClose.Background(t.Surface)
			}
			btnClose.Children(func() { ui.Icon(c, iconClose) })
			if btnClose.Clicked() {
				pw.win.Close()
			}
		})
		ui.Row(c).Height(1).Background(t.Border)
		ui.Box(c).Grow(1).Fill().Padding(12).Children(func() {
			if pw.loading || pw.bmp == nil {
				ui.Text(c, "正在生成大图…").TextColor(t.TextMuted)
			} else {
				ui.Image(c, pw.bmp).Fit(ui.Contain).Fill()
			}
		})
	})
}

// openPreview 打开某张图片的大图预览窗口；已打开则聚焦。
func (p *page) openPreview(it *item) {
	if pw, ok := p.previews[it.id]; ok {
		pw.win.Focus()
		return
	}
	pw := &previewWindow{title: it.name, loading: true}
	pw.win = mygo.NewWindow(mygo.WindowOptions{
		Title:     it.name,
		Width:     960,
		Height:    720,
		MinWidth:  520,
		MinHeight: 380,
		StateKey:  fmt.Sprintf("preview-%d", it.id),
		Frameless: true,
		Content:   ui.View(pw.view),
	})
	p.previews[it.id] = pw
	pw.win.OnClosed(func() { delete(p.previews, it.id) })

	// 后台生成大图：与导出同一管线（矫正 + 增强），上限 2400 防超大
	rectOn, enhOn := p.rectifyOn, p.enhanceOn
	quad, rectOK := it.quad, it.rectOK
	path := it.path
	go func() {
		var bmp *ui.Bitmap
		if img, err := decodeImageFile(path); err == nil {
			if rectOn && rectOK {
				w, h := docscan.OutputSize(quad)
				if m := max(w, h); m > 2400 {
					s := 2400 / float64(m)
					w, h = int(float64(w)*s), int(float64(h)*s)
				}
				img = docscan.Rectify(img, quad, w, h)
				if enhOn {
					img = docscan.Enhance(img)
				}
			}
			bmp = ui.NewBitmap(downscale(img, 1600))
		}
		pw.bmp = bmp
		pw.loading = false
		pw.win.Invalidate()
	}()
}

func (p *page) exportLabel() string {
	if p.exporting {
		return "导出中…"
	}
	return "导出 PDF"
}
