// gui.go 是图片转 PDF 的全部界面代码：列表页、大图查看/四角锚定窗口。
// 纯逻辑在 core.go（GUI 与 MCP/CLI 共用）；转换一律走 Convert。
package img2pdf

import (
	"context"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/appearance"
	"github.com/yockii/work_tool/internal/chrome"
	"github.com/yockii/work_tool/internal/clipimg"
	"github.com/yockii/work_tool/internal/docscan"
	"github.com/yockii/work_tool/internal/uiutil"
)

// item 是列表里的一张图片。
type item struct {
	id    int
	path  string
	name  string
	thumb *ui.Bitmap // 异步生成的预览图；nil 表示尚未完成或解码失败
	bad   bool       // 原图无法解码（不影响导出，导出走 pdfcpu）

	// 拍照矫正（按图设置：只作用于用户显式开启的图片，扫描件默认直出）
	rectify  bool            // 本图启用矫正（透视拉正 + 裁背景）
	enhance  bool            // 本图启用扫描增强（背景压白）
	rot      int             // 顺时针旋转 90°×rot（0-3）
	crop     *[4]float64     // 框选裁剪（最终图归一化矩形）；nil=不裁
	small    *image.RGBA     // ≤800px 的降采样原图（预览与检测用；已按 rot 旋转）
	fw, fh   int             // 原图分辨率（旋转后）
	quad     [4]image.Point  // 自动检测的纸张四角（旋转后坐标）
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

// hasQuad 该条目是否有可用的四角（用户锚定或自动检测）。
func (it *item) hasQuad() bool {
	_, ok := it.effectiveQuad()
	return ok
}

// page 是图片转 PDF 工具的界面状态。
type page struct {
	win       *mygo.Window
	nextID    int
	items     []*item
	pending   []func() // 构建期间攒下的状态变更，下一帧构建前统一执行
	exporting bool
	exported  bool // 列表里的图片已导出，提示可以开始下一批
	status    string
	// enhanceAll 是「全部压白」：勾选时列表里与之后加入的图片都开启扫描增强
	enhanceAll bool

	previews map[int]*imageEditor // 已打开的大图预览/四角编辑窗口（按条目 id 去重）
}

func newPage() *page {
	return &page{previews: map[int]*imageEditor{}}
}

// SetWindow 在工具窗口创建后注入窗口引用。
func (p *page) SetWindow(w *mygo.Window) { p.win = w }

// OpenFiles 实现 registry.FileReceiver：外部（浮球拖放等）注入文件。
// 须在 SetWindow 之后调用（后台准备任务要刷新窗口）。
func (p *page) OpenFiles(paths []string) { p.addFiles(paths) }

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
	// Ctrl+V 粘贴图片（焦点在输入框时留给输入框粘贴文字）
	if !c.FocusTakesText() && c.Shortcut(ui.Cmd, ui.KeyV) {
		p.later(p.paste)
	}
	ui.Column(c).Fill().Padding(20).Gap(14).Children(func() {
		// 操作行
		ui.Row(c).Gap(10).Children(func() {
			if ui.PrimaryButton(c.Key("add"), "添加图片").Clicked() {
				p.later(p.pick) // 对话框会阻塞主线程，排到帧外打开
			}
			if ui.Button(c.Key("paste"), "粘贴").Disabled(p.exporting).Clicked() {
				p.later(p.paste)
			}
			if ui.Button(c.Key("clear"), "清空").Disabled(len(p.items) == 0 || p.exporting).Clicked() {
				p.later(p.clear)
			}
			ui.Textf(c, "共 %d 张", len(p.items)).TextColor(t.TextMuted)
			if ui.Checkbox(c.Key("enhall"), &p.enhanceAll, "全部压白").
				Tooltip("扫描件背景压白，并去掉背面透过来的字；单张也可在编辑窗口里开关").
				Changed() {
				p.later(p.applyEnhanceAll)
			}
			ui.Text(c, "拍照矫正在单张图片的编辑窗口里按需开启").FontSize(12).TextColor(t.TextMuted)
		})
		p.dropZone(c)
		if len(p.items) > 0 {
			p.list(c)
		}
		// 底部栏：状态信息在左，导出按钮靠右
		ui.Row(c).Gap(12).Children(func() {
			ui.Text(c, p.status).FontSize(12).TextColor(t.TextMuted).Wrap().Grow(1)
			if p.exported && !p.exporting && len(p.items) > 0 {
				if ui.Button(c.Key("next"), "清空，处理下一批").Clicked() {
					p.later(p.clear)
				}
			}
			if ui.PrimaryButton(c.Key("export"), p.exportLabel()).
				Disabled(len(p.items) == 0 || p.exporting).Clicked() {
				p.later(p.export)
			}
		})
	})
}

func (p *page) clear() { p.items, p.status, p.exported = nil, "", false }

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
		ui.Text(c, "把图片拖到这里，或按 "+chrome.PasteHint()+" 粘贴").FontSize(14).Bold()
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
					// 手动锚定徽标（左上角第二行）：有则导出套用手动四角，点击恢复自动检测
					if it.userQuad != nil {
						man := ui.Column(c.Key("man")).Height(20).Radius(6).
							Background(t.Warning).Padding(0, 6).Center().
							Attach(ui.AnchorTopLeft, ui.AnchorTopLeft).Left(10).Top(34)
						man.Children(func() {
							ui.Text(c, "手动·点击还原").FontSize(10).
								TextColor(ui.Hex("#FFFFFF"))
						})
						if man.Clicked() {
							p.later(func() {
								it.userQuad = nil
								p.status = "已恢复自动检测：" + it.name
								go func() {
									p.rebuildThumb(it)
									p.win.Invalidate()
								}()
							})
						}
					}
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

// pasteSource 取剪贴板里的图片路径（测试替换为假数据源）。
var pasteSource = clipimg.Paste

// paste 把剪贴板里的图片加入列表：复制的图片文件、网页「复制图片」、截图。
func (p *page) paste() {
	if p.exporting {
		return
	}
	paths, err := pasteSource()
	if err != nil {
		p.status = err.Error()
		return
	}
	n := len(p.items)
	p.addFiles(paths)
	if len(p.items) == n {
		p.status = "剪贴板里没有新的图片（已在列表中，或不是支持的图片格式）"
	}
}

// addFiles 加入新图片（按扩展名过滤、去重），并后台处理（解码 + 检测 + 预览）。
func (p *page) addFiles(paths []string) {
	fresh := p.filterNew(paths)
	if len(fresh) == 0 {
		return
	}
	for _, it := range fresh {
		it.enhance = p.enhanceAll
	}
	p.items = append(p.items, fresh...)
	p.status, p.exported = "", false
	for _, it := range fresh {
		go func() {
			p.prepare(it)
			if p.win != nil {
				p.win.Invalidate()
			}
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

	// 不做自动检测：矫正只在用户于编辑器里显式点击「自动检测四角」后
	// 才发生（扫描件等"非常正"的图默认直出，2026-12-21 用户决策）
	p.rebuildThumb(it)
}

// rebuildThumb 按本图开关重建条目预览图（矫正 + 增强）。
func (p *page) rebuildThumb(it *item) {
	if it.small == nil {
		return
	}
	var img *image.RGBA
	switch {
	case it.rectify && it.hasQuad():
		img = docscan.Rectify(it.small, p.smallQuad(it), 0, 0)
		if it.enhance {
			img = docscan.Enhance(img)
		}
	case it.enhance:
		img = docscan.Enhance(it.small)
	default:
		img = it.small
	}
	it.thumb = ui.NewBitmap(downscale(img, 320))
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

// applyEnhanceAll 把「全部压白」同步到每张图片并重建预览。
func (p *page) applyEnhanceAll() {
	for _, it := range p.items {
		if it.enhance == p.enhanceAll {
			continue
		}
		it.enhance = p.enhanceAll
		go func() {
			p.rebuildThumb(it)
			if p.win != nil {
				p.win.Invalidate()
			}
		}()
	}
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

// export 弹出保存对话框；目标已存在时让用户选择追加或覆盖，
// 然后走 core.Convert 管线（与 MCP/CLI 完全一致）。
func (p *page) export() {
	out, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Title:       "导出 PDF",
		DefaultPath: "图片.pdf",
		Filters:     []mygo.FileFilter{{Name: "PDF 文件", Extensions: []string{"pdf"}}},
	})
	if err != nil {
		p.status = err.Error()
		p.win.Invalidate()
		return
	}
	if out == "" { // 用户取消了保存对话框
		return
	}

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
		case 1: // 覆盖：core 会移除旧文件
		default:
			p.win.Invalidate()
			return
		}
	}

	paths := make([]string, len(p.items))
	for i, it := range p.items {
		paths[i] = it.path
	}
	// 按图选项：只对用户显式开启矫正/增强的图片做处理，其余原图直出
	images := map[int]ImageOptions{}
	for i, it := range p.items {
		if !it.rectify && !it.enhance {
			continue
		}
		o := ImageOptions{Rectify: it.rectify, Enhance: it.enhance}
		if it.userQuad != nil {
			o.Corners = it.userQuad
		}
		images[i] = o
	}
	p.exporting = true
	if appendMode {
		p.status = "正在追加…"
	} else {
		p.status = "正在导出…"
	}
	p.win.Invalidate()
	go func() {
		var failHint string
		reports, finalOut, err := Convert(context.Background(), paths, out, ConvertOptions{
			Images: images,
			Append: appendMode,
			Progress: func(done, total int) {
				p.win.Update(func() {
					if done >= total {
						p.status = "正在合成 PDF…"
					} else {
						p.status = fmt.Sprintf("正在处理第 %d/%d 张…", done+1, total)
					}
				})
			},
		})
		p.exporting, p.exported = false, err == nil
		for i, rep := range reports {
			if rep.Err != "" && failHint == "" {
				failHint = fmt.Sprintf("；第 %d 张矫正失败已用原图", i+1)
			}
		}
		switch {
		case err != nil && appendMode:
			p.status = "追加失败：" + err.Error() + failHint
		case err != nil:
			p.status = "导出失败：" + err.Error() + failHint
		case appendMode:
			p.status = "已追加到 " + finalOut + failHint
		default:
			p.status = "已导出：" + finalOut + failHint
		}
		p.win.Invalidate()
	}()
}

func (p *page) exportLabel() string {
	if p.exporting {
		return "导出中…"
	}
	return "导出 PDF"
}

// imageEditor 是单张图片的大图查看 + 四角锚定窗口。
// 三种模式：结果视图（与导出一致的管线大图，可缩放平移）、
// 调整视图（原图 + 四个可拖拽的角点手柄）、框选视图（拖矩形选区裁剪）。
type imageEditor struct {
	win     *mygo.Window
	page    *page
	itemID  int
	title   string
	path    string
	mode    int     // 0=结果视图 1=调整四角 2=框选裁剪
	version int     // 矫正参数版本号，防止旧异步结果覆盖新结果
	zoom    float32 // 调整视图缩放（1=适配舞台）
	panX    float32 // 调整视图平移（舞台坐标）
	panY    float32

	resultImg  *image.RGBA // 结果大图像素（缩放合成用）
	generating bool        // 结果大图生成中
	vzoom      float32     // 结果视图缩放（1=适配）
	vpanX      float32     // 结果视图平移（舞台坐标）
	vpanY      float32
	viewBmp    *ui.Bitmap // 结果视图合成位图
	viewBuf    *image.RGBA
	viewMip    mipmap // 结果大图的逐级减半缓存（合成时抗混叠且快）
	lastVSig   viewSig
	vpanning   bool
	vLastX     float32
	vLastY     float32

	// 框选（mode 2）
	cropDrag             bool
	cropFromX, cropFromY float64
	cropToX, cropToY     float64

	srcRGBA  *image.RGBA // 调整视图的原图展示源（≤1600px，已按 rot 旋转）
	srcReady bool
	corners  [4]image.Point // 调整视图中的锚定四角（旋转后坐标）

	editBmp *ui.Bitmap // 调整视图合成位图（原图+标注）
	editBuf *image.RGBA
	editMip mipmap // 调整视图展示源的逐级减半缓存
	lastSig editSig

	dragHandle int  // 正在拖拽的手柄下标；-1 无
	panning    bool // 正在拖图平移
	lastX      float32
	lastY      float32

	detecting bool   // 自动检测进行中
	note      string // 工具栏提示（检测失败等）
}

// detectLabel 自动检测按钮的文字。
func (pw *imageEditor) detectLabel() string {
	if pw.detecting {
		return "检测中…"
	}
	return "自动检测四角"
}

// detectQuad 异步自动检测纸张四角：成功则启用矫正并刷新预览与缩略图
// （重新检测会覆盖手动锚定——检测结果是新的基准）。
func (pw *imageEditor) detectQuad() {
	p, it := pw.page, pw.page.itemByID(pw.itemID)
	if it == nil || pw.detecting {
		return
	}
	pw.detecting = true
	pw.note = ""
	pw.win.Invalidate()
	path, rot := it.path, it.rot
	go func() {
		var q [4]image.Point
		ok := false
		if src, err := decodeImageFile(path); err == nil {
			if rot != 0 {
				src = rotImage(src, rot) // 检测在旋转后的坐标空间进行，与四角/矫正一致
			}
			q, ok = detectQuadFull(src)
		}
		pw.win.Update(func() {
			pw.detecting = false
			cur := p.itemByID(pw.itemID)
			if cur == nil {
				return
			}
			if !ok {
				pw.note = "未检测到纸张边缘，可手动调整四角"
			} else {
				cur.quad = q
				cur.rectOK = true
				cur.rectify = true
				cur.userQuad = nil
				pw.note = ""
				pw.generateResult()
				go func() {
					p.rebuildThumb(cur)
					p.win.Invalidate()
				}()
			}
			pw.win.Invalidate()
		})
	}()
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

// editorBarHeight 是编辑窗口自绘标题栏的高度。
const editorBarHeight = 40

// openEditor 打开某张图片的查看/四角编辑窗口；已打开则聚焦。
func (p *page) openEditor(it *item) {
	if pw, ok := p.previews[it.id]; ok {
		pw.win.Focus()
		return
	}
	pw := &imageEditor{page: p, itemID: it.id, title: it.name, path: it.path, zoom: 1, vzoom: 1}
	pw.win = mygo.NewWindow(chrome.Frame(mygo.WindowOptions{
		Title:     it.name,
		Width:     824,
		Height:    952,
		MinWidth:  560,
		MinHeight: 620,
		StateKey:  fmt.Sprintf("preview-%d", it.id),
		Vibrancy:  appearance.WindowVibrancy(),
		Content:   ui.View(pw.view),
	}, editorBarHeight))
	appearance.Track(pw.win)
	p.previews[it.id] = pw
	pw.win.OnClosed(func() { delete(p.previews, it.id) })
	pw.generateResult()
}

// view 构建预览/编辑窗口。
func (pw *imageEditor) view(c *ui.Context) {
	t := appearance.Apply(c)
	it := pw.page.itemByID(pw.itemID)
	ui.Column(c).Fill().Children(func() {
		ui.Row(c).Height(editorBarHeight).Padding(0, 6, 0, chrome.PadLeft(c, 12)).Gap(6).Children(func() {
			ui.Text(c, pw.title).FontSize(13).Bold().DragWindow()
			ui.Text(c, "").Grow(1).DragWindow()
			if chrome.Mac() {
				return // 用系统的红黄绿按钮
			}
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
		// 工具栏：矫正/增强按本图设置；自动检测只在用户点击后触发
		if it != nil {
			prevRect, prevEnh := it.rectify, it.enhance
			ui.Row(c).Height(48).Padding(0, 12).Gap(8).Children(func() {
				if pw.mode == 0 {
					ui.Checkbox(c.Key("rectify"), &it.rectify, "拍照矫正")
					ui.Checkbox(c.Key("enhance"), &it.enhance, "扫描增强")
					if ui.Button(c.Key("detect"), pw.detectLabel()).Disabled(pw.detecting).Clicked() {
						pw.detectQuad()
					}
					if ui.Button(c.Key("adjust"), "调整四角").Clicked() {
						pw.enterAdjust()
					}
					if ui.Button(c.Key("rotl"), "左旋").Clicked() {
						pw.rotate(-1)
					}
					if ui.Button(c.Key("rotr"), "右旋").Clicked() {
						pw.rotate(1)
					}
					if ui.Button(c.Key("cropmode"), "框选裁剪").Clicked() {
						pw.mode = 2
						pw.viewFit()
					}
					if ui.Button(c.Key("fit"), "适配").Clicked() {
						pw.viewFit()
					}
				} else if pw.mode == 2 {
					if ui.PrimaryButton(c.Key("applycrop"), "应用裁剪").Clicked() {
						pw.applyCrop()
					}
					if ui.Button(c.Key("clearcrop"), "清除裁剪").Clicked() {
						pw.clearCrop()
						pw.mode = 0
					}
					if ui.Button(c.Key("cancelcrop"), "返回").Clicked() {
						pw.mode = 0
					}
					ui.Text(c, "在图上拖出矩形，松手后点「应用裁剪」——导出只保留框选区域").
						FontSize(12).TextColor(t.TextMuted)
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
			// 状态行：手动锚定与检测提示（不挤占工具栏）
			if pw.mode == 0 && (it.userQuad != nil || pw.note != "") {
				ui.Row(c).Height(24).Padding(0, 12).Gap(10).Children(func() {
					if it.userQuad != nil {
						ui.Text(c, "已手动锚定四角").FontSize(12).
							TextColor(t.Warning).Wrap()
					}
					if pw.note != "" {
						ui.Text(c, pw.note).FontSize(12).TextColor(t.TextMuted).Wrap()
					}
				})
			}
			// 开关在构建中被勾选改变：帧外重算本图预览、缩略图与导出数据
			if it.rectify != prevRect || it.enhance != prevEnh {
				pw.generateResult()
				go func() {
					pw.page.rebuildThumb(it)
					pw.win.Invalidate()
				}()
			}
		}
		ui.Row(c).Height(1).Background(t.Border)
		// 结果视图/框选视图按需合成（调整视图用 editStage）
		if pw.mode != 1 && pw.needView() {
			pw.composeView()
		}
		// 舞台：固定尺寸，坐标换算以此为准
		stage := ui.Box(c.Key("stage")).Width(stageW).Height(stageH).
			Margin(0, ui.Auto).Background(t.Surface)
		stage.HandleInput(pw.stageInput)
		stage.Children(func() {
			switch {
			case pw.mode == 1:
				pw.editStage(c)
			case pw.generating || pw.resultImg == nil:
				ui.Column(c).Fill().Center().Children(func() {
					ui.Text(c, "正在生成大图…").TextColor(t.TextMuted)
				})
			case pw.viewBmp != nil:
				ui.Image(c, pw.viewBmp).Fill()
			}
		})
	})
}

// stageInput 舞台输入分发：调整视图（手柄/平移/滚轮）、结果视图（平移/滚轮）、
// 框选视图（拖矩形/滚轮）。事件的 X/Y 相对舞台盒子。
func (pw *imageEditor) stageInput(ev ui.InputEvent) bool {
	switch pw.mode {
	case 1:
		return pw.adjustInput(ev)
	case 2:
		return pw.cropInput(ev)
	default:
		return pw.viewInput(ev)
	}
}

// viewInput 结果视图输入：滚轮缩放、按住拖动平移。
func (pw *imageEditor) viewInput(ev ui.InputEvent) bool {
	switch ev.Kind {
	case ui.InputScroll:
		pw.viewZoomAt(float64(ev.X), float64(ev.Y), uiutil.WheelZoom(ev.DY)) // 与截图面板同一手感：向前滚放大
		return true
	case ui.InputPointerDown:
		if ev.Button == 0 {
			pw.vpanning = true
			pw.vLastX, pw.vLastY = ev.X, ev.Y
			return true
		}
	case ui.InputPointerMove:
		if pw.vpanning {
			pw.vpanX += ev.X - pw.vLastX
			pw.vpanY += ev.Y - pw.vLastY
			pw.vLastX, pw.vLastY = ev.X, ev.Y
			return true
		}
	case ui.InputPointerUp:
		if pw.vpanning {
			pw.vpanning = false
			return true
		}
	}
	return false
}

// cropInput 框选视图输入：拖出选区矩形、滚轮缩放。
func (pw *imageEditor) cropInput(ev ui.InputEvent) bool {
	switch ev.Kind {
	case ui.InputScroll:
		pw.viewZoomAt(float64(ev.X), float64(ev.Y), uiutil.WheelZoom(ev.DY))
		return true
	case ui.InputPointerDown:
		if ev.Button == 0 {
			pw.cropDrag = true
			pw.cropFromX, pw.cropFromY = float64(ev.X), float64(ev.Y)
			pw.cropToX, pw.cropToY = pw.cropFromX, pw.cropFromY
			return true
		}
	case ui.InputPointerMove:
		if pw.cropDrag {
			pw.cropToX, pw.cropToY = float64(ev.X), float64(ev.Y)
			return true
		}
	case ui.InputPointerUp:
		if pw.cropDrag && ev.Button == 0 {
			pw.cropDrag = false
			pw.cropToX, pw.cropToY = float64(ev.X), float64(ev.Y)
			return true
		}
	}
	return false
}

// adjustInput 调整视图输入（原 stageInput 的 mode 1 分支）。
func (pw *imageEditor) adjustInput(ev ui.InputEvent) bool {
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
		pw.zoomAt(float64(ev.X), float64(ev.Y), uiutil.WheelZoom(ev.DY))
		return true
	}
	return false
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

// zoomAt 以舞台坐标 (px, py) 为锚缩放。
func (pw *imageEditor) zoomAt(px, py float64, factor float64) {
	it := pw.page.itemByID(pw.itemID)
	if it == nil {
		return
	}
	s, offX, offY := pw.baseContain(it)
	ix := ((px-float64(pw.panX))/float64(pw.zoom) - offX) / s
	iy := ((py-float64(pw.panY))/float64(pw.zoom) - offY) / s
	z := math.Min(8, math.Max(1, float64(pw.zoom)*factor))
	if z == float64(pw.zoom) {
		return
	}
	pw.zoom = float32(z)
	pw.panX = float32(px - z*(offX+float64(ix)*s))
	pw.panY = float32(py - z*(offY+float64(iy)*s))
}

// editStage 调整视图的内容：合成位图（缩放平移后的原图 + 轮廓线 + 手柄圆环）。
// 全部位图绘制——GPU 与软件渲染行为一致；手柄命中与拖拽在 stageInput 中处理。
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
		pw.loadSrc() // 展示源取自原文件（≤1600px，按 rot 旋转），放大后有足够清晰度
	}
}

// applyCorners 应用用户锚定的四角：重新矫正、更新预览与导出数据。
// 不改 rectOK——它记录的是自动检测是否成功，重置回自动检测时要用。
func (pw *imageEditor) applyCorners() {
	p, it := pw.page, pw.page.itemByID(pw.itemID)
	if it == nil {
		return
	}
	quad := pw.corners
	it.userQuad = &quad
	pw.mode = 0
	pw.generateResult()
	go func() {
		p.rebuildThumb(it)
		p.win.Invalidate()
	}()
}

// resetAuto 放弃用户锚定，回到自动检测的四角（无检测则用默认矩形）。
func (pw *imageEditor) resetAuto() {
	p := pw.page
	it := p.itemByID(pw.itemID)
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
	go func() {
		p.rebuildThumb(it)
		p.win.Invalidate()
	}()
}

// generateResult 按本图开关与有效四角后台生成结果大图（与导出同一管线：
// 旋转 → 矫正 → 增强 → 框选裁剪）。
func (pw *imageEditor) generateResult() {
	it := pw.page.itemByID(pw.itemID)
	if it == nil {
		return
	}
	quad, ok := it.effectiveQuad()
	rectOn, enhOn := it.rectify, it.enhance
	rot, crop := it.rot, it.crop
	path := it.path
	pw.version++
	v := pw.version
	pw.generating = true
	pw.resultImg = nil
	go func() {
		var rimg *image.RGBA
		if img, err := decodeImageFile(path); err == nil {
			if rot != 0 {
				img = rotImage(img, rot)
			}
			if rectOn && ok {
				w, h := docscan.OutputSize(quad)
				if m := max(w, h); m > 2400 {
					s := 2400 / float64(m)
					w, h = int(float64(w)*s), int(float64(h)*s)
				}
				img = docscan.Rectify(img, quad, w, h)
			}
			if enhOn {
				img = docscan.Enhance(img)
			}
			if crop != nil {
				img = cropFrac(img, *crop)
			}
			rimg = downscale(img, 1600)
		}
		if v != pw.version { // 期间参数又变了，丢弃过期结果
			return
		}
		pw.resultImg = rimg
		pw.generating = false
		pw.win.Invalidate()
	}()
}
