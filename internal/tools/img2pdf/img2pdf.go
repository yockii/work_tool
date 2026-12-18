// Package img2pdf 提供图片转 PDF 工具：拖入或选择图片，调整顺序后
// 按顺序合并导出为一个 PDF，每张图片独占一页（页面尺寸随图片）。
// 支持拍照矫正（纸张检测 + 透视拉正）与扫描增强（背景压白）。
package img2pdf

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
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
	iconPlus  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M12 5v14"/><path d="M5 12h14"/></svg>`))
	iconMinus = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M5 12h14"/></svg>`))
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
	small    *image.RGBA     // ≤800px 的降采样原图（预览与检测用）
	fw, fh   int             // 原图分辨率
	quad     [4]image.Point  // 自动检测的纸张四角（原图坐标）
	rectOK   bool            // 自动检测成功
	userQuad *[4]image.Point // 用户手动锚定的四角；设置后优先于自动检测
}

// effectiveQuad 返回参与矫正的四角：用户锚定优先，其次自动检测。
func (it *item) effectiveQuad() ([4]image.Point, bool) {
	if it.userQuad != nil {
		return *it.userQuad, true
	}
	if it.rectOK {
		return it.quad, true
	}
	return [4]image.Point{}, false
}

// page 是图片转 PDF 工具的界面状态。
type page struct {
	win       *mygo.Window
	nextID    int
	items     []*item
	pending   []func() // 构建期间攒下的状态变更，下一帧构建前统一执行
	exporting bool
	status    string

	previews  map[int]*imageEditor // 已打开的大图预览/四角编辑窗口（按条目 id 去重）
	rectifyOn bool                 // 拍照矫正（透视拉正 + 裁背景）
	enhanceOn bool                 // 扫描增强（背景压白）
}

func newPage() *page {
	return &page{rectifyOn: true, enhanceOn: true, previews: map[int]*imageEditor{}}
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
							p.later(func() { p.openEditor(it) })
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
	case p.rectifyOn && it.hasQuad():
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

// hasQuad 该条目是否有可用的四角（用户锚定或自动检测）。
func (it *item) hasQuad() bool {
	_, ok := it.effectiveQuad()
	return ok
}

// smallQuad 把原图坐标的四角换算到降采样图坐标。
func (p *page) smallQuad(it *item) [4]image.Point {
	quad, _ := it.effectiveQuad()
	sq := quad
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
	it := p.items[i]
	if pw, ok := p.previews[it.id]; ok { // 关掉该图的大图窗口
		pw.win.Close()
		delete(p.previews, it.id)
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
	// 保存对话框不会自动补扩展名：统一补上 .pdf
	if strings.ToLower(filepath.Ext(out)) != ".pdf" {
		out += ".pdf"
	}

	// 目标已存在：让用户选择「追加页面」还是「覆盖保存」。
	// pdfcpu ImportImagesFile 对已存在的输出文件本身就是追加语义。
	appendMode := false
	if _, err := os.Stat(out); err == nil {
		res, derr := mygo.Dialog.Message(mygo.MessageOptions{
			Title:   "目标文件已存在",
			Message: filepath.Base(out) + " 已存在。",
			Detail:  "「追加页面」把本次图片接到该 PDF 末尾；「覆盖保存」替换整个文件。",
			Buttons: []string{"追加页面", "覆盖保存", "取消"},
		})
		if derr != nil {
			p.status = derr.Error()
			p.win.Invalidate()
			return
		}
		switch res.Button {
		case 0:
			appendMode = true
		case 1:
			if err := os.Remove(out); err != nil {
				p.status = "无法覆盖 " + out + "（文件可能正被打开）：" + err.Error()
				p.win.Invalidate()
				return
			}
		default:
			return
		}
	}

	paths := make([]string, len(p.items))
	for i, it := range p.items {
		paths[i] = it.path
	}
	p.exporting = true
	if appendMode {
		p.status = "正在追加…"
	} else {
		p.status = "正在导出…"
	}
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
					if _, ok := it.effectiveQuad(); !ok {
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
		switch {
		case err != nil && appendMode:
			p.status = "追加失败：" + err.Error()
		case err != nil:
			p.status = "导出失败：" + err.Error()
		case appendMode:
			p.status = "已追加到 " + out
		default:
			p.status = "已导出：" + out
		}
		p.win.Invalidate()
	}()
}

// exportImage 把原图按有效四角透视矫正（可选增强）写入临时 PNG。
func (p *page) exportImage(it *item, dir string) (string, error) {
	src, err := decodeImageFile(it.path)
	if err != nil {
		return "", err
	}
	quad, _ := it.effectiveQuad()
	outW, outH := docscan.OutputSize(quad)
	img := docscan.Rectify(src, quad, outW, outH)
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

// imageEditor 是单张图片的大图查看 + 四角锚定窗口。
// 两种模式：结果视图（与导出一致的矫正增强大图）、调整视图（原图 +
// 四个可拖拽的角点手柄，用户手动锚定纸张四角）。
type imageEditor struct {
	win     *mygo.Window
	page    *page
	itemID  int
	title   string
	path    string
	mode    int     // 0=结果视图 1=调整四角
	version int     // 矫正参数版本号，防止旧异步结果覆盖新结果
	zoom    float32 // 调整视图缩放（1=适配舞台）
	panX    float32 // 调整视图平移（舞台坐标）
	panY    float32

	result     *ui.Bitmap  // 结果视图的大图
	generating bool        // 结果大图生成中
	srcRGBA    *image.RGBA // 调整视图的原图展示源（≤1600px）
	srcReady   bool
	corners    [4]image.Point // 调整视图中的锚定四角（原图坐标）

	editBmp *ui.Bitmap // 调整视图合成位图（原图+标注）
	editBuf *image.RGBA
	lastSig editSig

	dragHandle int     // 正在拖拽的手柄下标；-1 无
	panning    bool    // 正在拖图平移
	lastX      float32 // 平移参考点（舞台坐标）
	lastY      float32
}

// editSig 调整视图合成位图的参数签名：任一变化才重新合成。
type editSig struct {
	quad    [4]image.Point
	zoom    float32
	panX    float32
	panY    float32
	version int
	accent  ui.Color
}

// 调整视图的固定舞台尺寸（坐标换算以此为准，窗口缩放不影响）。
const (
	stageW, stageH = 780.0, 820.0
	handleSize     = 20.0
)

// itemByID 按 id 查找条目；已删除时返回 nil。
func (p *page) itemByID(id int) *item {
	for _, it := range p.items {
		if it.id == id {
			return it
		}
	}
	return nil
}

// view 构建预览/编辑窗口。
func (pw *imageEditor) view(c *ui.Context) {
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
		// 工具栏
		ui.Row(c).Height(48).Padding(0, 12).Gap(10).Children(func() {
			if pw.mode == 0 {
				if ui.Button(c.Key("adjust"), "调整四角").Clicked() {
					pw.enterAdjust()
				}
			} else {
				if ui.PrimaryButton(c.Key("apply"), "应用矫正").Clicked() {
					pw.applyCorners()
				}
				if ui.Button(c.Key("reset"), "重置为自动检测").Clicked() {
					pw.resetAuto()
				}
				if ui.Button(c.Key("cancel"), "返回结果").Clicked() {
					pw.mode = 0
				}
				zin := ui.Button(c.Key("zin"), "").Width(32)
				zin.Children(func() { ui.Icon(c, iconPlus) })
				if zin.Clicked() {
					pw.zoomAt(stageW/2, stageH/2, 1.3)
				}
				zout := ui.Button(c.Key("zout"), "").Width(32)
				zout.Children(func() { ui.Icon(c, iconMinus) })
				if zout.Clicked() {
					pw.zoomAt(stageW/2, stageH/2, 1/1.3)
				}
				if ui.Button(c.Key("fit"), "适配").Clicked() {
					pw.zoom, pw.panX, pw.panY = 1, 0, 0
				}
				ui.Text(c, "拖动圆点锚定纸张四角；滚轮缩放，拖图平移").
					FontSize(12).TextColor(t.TextMuted)
			}
		})
		ui.Row(c).Height(1).Background(t.Border)
		// 舞台：固定尺寸，坐标换算以此为准
		stage := ui.Box(c.Key("stage")).Width(stageW).Height(stageH).
			Margin(0, ui.Auto).Background(t.Surface)
		stage.HandleInput(pw.stageInput)
		stage.Children(func() {
			switch {
			case pw.mode == 1:
				pw.editStage(c)
			case pw.generating || pw.result == nil:
				ui.Column(c).Fill().Center().Children(func() {
					ui.Text(c, "正在生成大图…").TextColor(t.TextMuted)
				})
			default:
				ui.Image(c, pw.result).Fit(ui.Contain).Fill()
			}
		})
	})
}

// baseContain zoom=1 时的 contain 缩放比与居中偏移。
func (pw *imageEditor) baseContain(it *item) (s, offX, offY float64) {
	s = math.Min(stageW/float64(it.fw), stageH/float64(it.fh))
	offX = (stageW - float64(it.fw)*s) / 2
	offY = (stageH - float64(it.fh)*s) / 2
	return
}

// disp 调整视图中原图坐标对应的舞台坐标（元素本地）。
func (pw *imageEditor) disp(it *item, p image.Point) (float64, float64) {
	s, offX, offY := pw.baseContain(it)
	return float64(pw.panX) + float64(pw.zoom)*(offX+float64(p.X)*s),
		float64(pw.panY) + float64(pw.zoom)*(offY+float64(p.Y)*s)
}

// imgAt 舞台坐标逆映射到原图坐标。
func (pw *imageEditor) imgAt(it *item, dx, dy float64) image.Point {
	s, offX, offY := pw.baseContain(it)
	return image.Point{
		X: int(((dx-float64(pw.panX))/float64(pw.zoom)-offX)/s + 0.5),
		Y: int(((dy-float64(pw.panY))/float64(pw.zoom)-offY)/s + 0.5),
	}
}

// stageInput 调整视图的指针与滚轮输入（事件的 X/Y 相对舞台盒子）：
// 命中手柄拖角、拖图平移、滚轮缩放。
func (pw *imageEditor) stageInput(ev ui.InputEvent) bool {
	if pw.mode != 1 {
		return false
	}
	it := pw.page.itemByID(pw.itemID)
	if it == nil {
		return false
	}
	switch ev.Kind {
	case ui.InputPointerDown:
		pw.dragHandle = -1
		for i := 0; i < 4; i++ {
			hx, hy := pw.disp(it, pw.corners[i])
			if math.Hypot(float64(ev.X)-hx, float64(ev.Y)-hy) <= 14 {
				pw.dragHandle = i
				break
			}
		}
		if pw.dragHandle >= 0 { // 记录抓取偏移，拖动时手柄跟手不跳
			hx, hy := pw.disp(it, pw.corners[pw.dragHandle])
			pw.lastX, pw.lastY = float32(hx)-ev.X, float32(hy)-ev.Y
			return true
		}
		pw.panning, pw.lastX, pw.lastY = true, ev.X, ev.Y
		return true
	case ui.InputPointerMove:
		if pw.dragHandle >= 0 {
			c := pw.imgAt(it, float64(ev.X)+float64(pw.lastX), float64(ev.Y)+float64(pw.lastY))
			c.X = min(max(c.X, 0), it.fw)
			c.Y = min(max(c.Y, 0), it.fh)
			pw.corners[pw.dragHandle] = c
			return true
		}
		if pw.panning {
			pw.panX += ev.X - pw.lastX
			pw.panY += ev.Y - pw.lastY
			pw.lastX, pw.lastY = ev.X, ev.Y
			pw.clampPan(it)
			return true
		}
	case ui.InputPointerUp:
		if pw.dragHandle >= 0 || pw.panning {
			pw.dragHandle, pw.panning = -1, false
			return true
		}
	case ui.InputScroll:
		pw.zoomAt(float64(ev.X), float64(ev.Y), math.Exp(float64(ev.DY)*0.004))
		return true
	}
	return false
}

// zoomAt 以舞台坐标 (px, py) 为锚缩放。
func (pw *imageEditor) zoomAt(px, py float64, factor float64) {
	it := pw.page.itemByID(pw.itemID)
	if it == nil {
		return
	}
	s, offX, offY := pw.baseContain(it)
	ix := ((px-float64(pw.panX))/float64(pw.zoom) - offX) / s
	iy := ((py-float64(pw.panY))/float64(pw.zoom) - offY) / s
	z := math.Min(5, math.Max(1, float64(pw.zoom)*factor))
	if z == float64(pw.zoom) {
		return
	}
	pw.zoom = float32(z)
	pw.panX = float32(px - z*(offX+float64(ix)*s))
	pw.panY = float32(py - z*(offY+float64(iy)*s))
}

// editStage 调整视图的内容：合成位图（缩放平移后的原图 + 轮廓线 + 手柄圆环）。
// 全部位图绘制——GPU 与软件渲染表现一致，不再依赖矢量绘制通道。
func (pw *imageEditor) editStage(c *ui.Context) {
	t := c.Theme()
	it := pw.page.itemByID(pw.itemID)
	if it == nil || it.small == nil {
		ui.Text(c, "图片已不在列表中").TextColor(t.TextMuted)
		return
	}
	if pw.needCompose(it, t.Accent) {
		pw.composeEdit(it, t.Accent)
	}
	ui.Image(c, pw.editBmp).Fit(ui.Contain).Fill()
}

// composeEdit 合成调整视图：按 zoom/pan 把原图画进舞台，再叠加
// 四边形轮廓与四个空心圆手柄。
func (pw *imageEditor) composeEdit(it *item, accent ui.Color) {
	ac := color.RGBA{R: accent.R, G: accent.G, B: accent.B, A: 255}
	if pw.editBuf == nil || pw.editBuf.Bounds().Dx() != int(stageW) || pw.editBuf.Bounds().Dy() != int(stageH) {
		pw.editBuf = image.NewRGBA(image.Rect(0, 0, int(stageW), int(stageH)))
	}
	buf := pw.editBuf
	for i := range buf.Pix { // 清成全透明
		buf.Pix[i] = 0
	}

	s, offX, offY := pw.baseContain(it)
	z := float64(pw.zoom)
	dx := int(float64(pw.panX) + z*offX)
	dy := int(float64(pw.panY) + z*offY)
	dw := int(float64(it.fw)*s*z) + 1
	dh := int(float64(it.fh)*s*z) + 1
	draw.ApproxBiLinear.Scale(buf, image.Rect(dx, dy, dx+dw, dy+dh),
		pw.srcRGBA, pw.srcRGBA.Bounds(), draw.Over, nil)

	var dp [4]image.Point
	for i := range dp {
		dp[i] = image.Point{
			X: int(float64(pw.panX) + z*(offX+float64(pw.corners[i].X)*s)),
			Y: int(float64(pw.panY) + z*(offY+float64(pw.corners[i].Y)*s)),
		}
	}
	for e := 0; e < 4; e++ { // 轮廓线
		stampLine(buf, dp[e], dp[(e+1)%4], 2, ac)
	}
	for i := range dp { // 空心圆手柄：外径 16、孔径 ~11
		stampRing(buf, float64(dp[i].X), float64(dp[i].Y), 8, 2.5, ac)
	}

	pw.editBmp = ui.NewBitmap(buf)
	pw.lastSig = editSig{
		quad: pw.corners, zoom: pw.zoom, panX: pw.panX, panY: pw.panY,
		version: pw.version, accent: accent,
	}
}

// needCompose 判断调整视图是否需要重新合成。
func (pw *imageEditor) needCompose(it *item, accent ui.Color) bool {
	if pw.editBmp == nil || !pw.srcReady {
		return true
	}
	sig := editSig{
		quad: pw.corners, zoom: pw.zoom, panX: pw.panX, panY: pw.panY,
		version: pw.version, accent: accent,
	}
	return sig != pw.lastSig
}

// stampDisc 在位图上画实心圆。
func stampDisc(buf *image.RGBA, cx, cy, r float64, c color.RGBA) {
	x0, x1 := int(cx-r), int(cx+r)
	y0, y1 := int(cy-r), int(cy+r)
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			if x < 0 || y < 0 || x >= buf.Bounds().Dx() || y >= buf.Bounds().Dy() {
				continue
			}
			ddx, ddy := float64(x)-cx, float64(y)-cy
			if ddx*ddx+ddy*ddy <= r*r {
				i := y*buf.Stride + x*4
				buf.Pix[i], buf.Pix[i+1], buf.Pix[i+2] = c.R, c.G, c.B
				buf.Pix[i+3] = 255
			}
		}
	}
}

// stampLine 画粗线段（沿线段逐点盖圆）。
func stampLine(buf *image.RGBA, a, b image.Point, r float64, c color.RGBA) {
	steps := 2 + int(math.Hypot(float64(b.X-a.X), float64(b.Y-a.Y)))
	for s := 0; s <= steps; s++ {
		t := float64(s) / float64(steps)
		x := float64(a.X) + (float64(b.X)-float64(a.X))*t
		y := float64(a.Y) + (float64(b.Y)-float64(a.Y))*t
		stampDisc(buf, x, y, r, c)
	}
}

// stampRing 画空心圆环：沿圆周逐点盖小圆（环厚 = 2×stamp 半径）。
func stampRing(buf *image.RGBA, cx, cy, r, sr float64, c color.RGBA) {
	const seg = 32
	for i := 0; i < seg; i++ {
		a := float64(i) / seg * 2 * math.Pi
		stampDisc(buf, cx+r*math.Cos(a), cy+r*math.Sin(a), sr, c)
	}
}

// clampPan 平移限位：保证图像与舞台始终有可见交集。
func (pw *imageEditor) clampPan(it *item) {
	s, _, _ := pw.baseContain(it)
	imgW := float64(it.fw) * s * float64(pw.zoom)
	imgH := float64(it.fh) * s * float64(pw.zoom)
	pw.panX = float32(math.Min(stageW-60, math.Max(60-imgW, float64(pw.panX))))
	pw.panY = float32(math.Min(stageH-60, math.Max(60-imgH, float64(pw.panY))))
}

// enterAdjust 进入调整模式：准备原图展示位图与初始四角。
func (pw *imageEditor) enterAdjust() {
	if pw.zoom < 1 {
		pw.zoom = 1
	}
	it := pw.page.itemByID(pw.itemID)
	if it == nil || it.small == nil {
		return
	}
	pw.mode = 1
	// 初始四角：用户已锚定的沿用；否则自动检测的；再否则默认内缩矩形
	if it.userQuad != nil {
		pw.corners = *it.userQuad
	} else if it.rectOK {
		pw.corners = it.quad
	} else {
		mx, my := it.fw/10, it.fh/10
		pw.corners = [4]image.Point{
			{X: mx, Y: my}, {X: it.fw - mx, Y: my},
			{X: it.fw - mx, Y: it.fh - my}, {X: mx, Y: it.fh - my},
		}
	}
	if !pw.srcReady {
		if src, err := decodeImageFile(it.path); err == nil {
			pw.srcRGBA = downscale(src, 1600)
		} else {
			pw.srcRGBA = downscale(it.small, 1600)
		}
		pw.srcReady = true
	}
}

// applyCorners 应用用户锚定的四角：重新矫正、更新预览与导出数据。
func (pw *imageEditor) applyCorners() {
	p, it := pw.page, pw.page.itemByID(pw.itemID)
	if it == nil {
		return
	}
	quad := pw.corners
	it.userQuad = &quad
	it.rectOK = true
	pw.mode = 0
	pw.generateResult()
	go func() {
		p.rebuildThumb(it)
		p.win.Invalidate()
	}()
}

// resetAuto 放弃用户锚定，回到自动检测的四角（无检测则用默认矩形）。
func (pw *imageEditor) resetAuto() {
	it := pw.page.itemByID(pw.itemID)
	if it == nil {
		return
	}
	it.userQuad = nil
	pw.corners = it.quad
	if !it.rectOK {
		mx, my := it.fw/10, it.fh/10
		pw.corners = [4]image.Point{
			{X: mx, Y: my}, {X: it.fw - mx, Y: my},
			{X: it.fw - mx, Y: it.fh - my}, {X: mx, Y: it.fh - my},
		}
	}
	pw.generateResult()
	p := pw.page
	go func() {
		p.rebuildThumb(it)
		p.win.Invalidate()
	}()
}

// generateResult 按当前开关与四角后台生成结果大图（与导出同一管线）。
func (pw *imageEditor) generateResult() {
	p, it := pw.page, pw.page.itemByID(pw.itemID)
	if it == nil {
		return
	}
	quad, ok := it.effectiveQuad()
	rectOn, enhOn := p.rectifyOn, p.enhanceOn
	path := it.path
	pw.version++
	v := pw.version
	pw.generating = true
	pw.result = nil
	go func() {
		var bmp *ui.Bitmap
		if img, err := decodeImageFile(path); err == nil {
			if rectOn && ok {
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
		if v != pw.version { // 期间参数又变了，丢弃过期结果
			return
		}
		pw.result = bmp
		pw.generating = false
		pw.win.Invalidate()
	}()
}

// openEditor 打开某张图片的查看/四角编辑窗口；已打开则聚焦。
func (p *page) openEditor(it *item) {
	if pw, ok := p.previews[it.id]; ok {
		pw.win.Focus()
		return
	}
	pw := &imageEditor{page: p, itemID: it.id, title: it.name, path: it.path, zoom: 1}
	pw.win = mygo.NewWindow(mygo.WindowOptions{
		Title:     it.name,
		Width:     824,
		Height:    952,
		MinWidth:  560,
		MinHeight: 620,
		StateKey:  fmt.Sprintf("preview-%d", it.id),
		Frameless: true,
		Content:   ui.View(pw.view),
	})
	p.previews[it.id] = pw
	pw.win.OnClosed(func() { delete(p.previews, it.id) })
	pw.generateResult()
}

func (p *page) exportLabel() string {
	if p.exporting {
		return "导出中…"
	}
	return "导出 PDF"
}
