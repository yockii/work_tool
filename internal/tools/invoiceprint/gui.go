// gui.go 是发票打印的界面：左侧发票列表，中间 A4 拼版实时预览，右侧版式与打印机。
// 拼版、打印一律走 core.go / print_*.go（与 MCP、CLI 同一管线）。
package invoiceprint

import (
	"context"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"golang.org/x/image/draw"

	"github.com/yockii/work_tool/internal/chrome"
	"github.com/yockii/work_tool/internal/clipimg"
	"github.com/yockii/work_tool/internal/printing"
	"github.com/yockii/work_tool/internal/settings"
	"github.com/yockii/work_tool/internal/tools/img2pdf"
)

// item 是列表里的一份发票。
type item struct {
	id      int
	path    string
	name    string
	pdf     bool
	pages   int        // PDF 页数（图片为 1）
	thumb   *ui.Bitmap // 首页缩略图；nil=未完成或无法预览
	bad     string     // 无法读取的原因
	rectify bool       // 图片：拍照矫正
	enhance bool       // 图片：扫描增强
	rot     int        // 图片：顺时针旋转 90°×rot
}

// perPageOptions 是「每张纸」分段控件对应的张数。
var perPageOptions = []int{1, 2, 4}

// page 是发票打印的界面状态。
type page struct {
	win     *mygo.Window
	nextID  int
	items   []*item
	pending []func()

	perPage int // perPageOptions 的下标
	orient  int // 0 自动 1 纵向 2 横向
	border  bool
	margin  float64

	printers    []printing.Printer
	printerSel  string // 下拉框里选中的显示名
	printerErr  string
	copies      float64
	devSettings []byte // 打印机首选项（Windows DEVMODE）

	// 预览：输入或版式变化时后台重新拼版并渲染
	mu         sync.Mutex
	ready      *preview // 后台完成、尚未应用的预览
	previewSig string   // 已发起预览的签名
	cur        *preview // 当前显示的预览
	sheet      int      // 正在看第几张纸
	composing  bool
	tmpDir     string

	busy   bool // 正在打印/导出
	done   bool // 列表里的发票已打印或导出，提示可以开始下一批
	status string
}

// preview 是一次拼版的结果：PDF 文件与每张纸的预览图。
type preview struct {
	sig    string
	pdf    string
	result Result
	sheets []*ui.Bitmap
	err    string
}

func newPage() *page {
	cfg := settings.Load()
	p := &page{perPage: 1, border: true, margin: 5, copies: 1}
	if i := slices.Index(perPageOptions, cfg.InvoicePerPage); i >= 0 {
		p.perPage = i
	}
	if cfg.InvoiceOrient >= 0 && cfg.InvoiceOrient <= 2 {
		p.orient = cfg.InvoiceOrient
	}
	p.border = !cfg.InvoiceNoBorder
	p.printerSel = cfg.InvoicePrinter
	return p
}

// SetWindow 在工具窗口创建后注入窗口引用，并在后台读取打印机列表。
func (p *page) SetWindow(w *mygo.Window) {
	p.win = w
	go p.loadPrinters()
}

// OpenFiles 实现 registry.FileReceiver：悬浮球等入口注入发票文件。
func (p *page) OpenFiles(paths []string) { p.addFiles(paths) }

// later 把状态变更排到下一帧构建前执行（后台任务也经由它回到界面线程）。
func (p *page) later(fn func()) {
	p.mu.Lock()
	p.pending = append(p.pending, fn)
	p.mu.Unlock()
}

func (p *page) invalidate() {
	if p.win != nil {
		p.win.Invalidate()
	}
}

// layout 返回当前版式。
func (p *page) layout() Layout {
	return Layout{PerPage: perPageOptions[p.perPage], Orient: Orientation(p.orient),
		MarginMM: p.margin, Border: p.border}
}

func (p *page) inputs() []Input {
	in := make([]Input, len(p.items))
	for i, it := range p.items {
		in[i] = Input{Path: it.path, Rectify: it.rectify, Enhance: it.enhance, Rotation: it.rot}
	}
	return in
}

// View 构建工具界面。
func (p *page) View(c *ui.Context) {
	p.mu.Lock()
	ops := p.pending
	p.pending = nil
	p.mu.Unlock()
	for _, fn := range ops {
		fn()
	}
	p.applyPreview()
	p.refreshPreview()
	t := c.Theme()
	if !c.FocusTakesText() && c.Shortcut(ui.Cmd, ui.KeyV) {
		p.later(p.paste)
	}
	root := ui.Column(c.Key("root")).Fill().Padding(20).Gap(14)
	if paths := root.DroppedFiles(); len(paths) > 0 {
		p.later(func() { p.addFiles(paths) })
	}
	over := root.FileDragOver()
	root.Children(func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			if ui.PrimaryButton(c.Key("add"), "添加发票").Disabled(p.busy).Clicked() {
				p.later(p.pick)
			}
			if ui.Button(c.Key("paste"), "粘贴").Disabled(p.busy).Clicked() {
				p.later(p.paste)
			}
			if ui.Button(c.Key("clear"), "清空").Disabled(len(p.items) == 0 || p.busy).Clicked() {
				p.later(p.clear)
			}
			ui.Text(c, p.countLabel()).FontSize(12).TextColor(t.TextMuted)
		})
		ui.Row(c).Grow(1).Gap(14).AlignItems(ui.Stretch).Children(func() {
			p.listColumn(c, t, over)
			p.previewColumn(c, t)
			p.settingsColumn(c, t)
		})
		if p.status != "" {
			ui.Row(c.Key("bottom")).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Text(c, p.status).FontSize(12).TextColor(t.TextMuted).Wrap().Grow(1).Basis(0)
				if p.done && !p.busy && len(p.items) > 0 {
					if ui.Button(c.Key("next"), "清空，处理下一批").Clicked() {
						p.later(p.clear)
					}
				}
			})
		}
	})
}

func (p *page) clear() { p.items, p.sheet, p.status, p.done = nil, 0, "", false }

func (p *page) countLabel() string {
	if len(p.items) == 0 {
		return "支持 PDF 电子发票与发票照片/扫描件，可混合"
	}
	pages := 0
	for _, it := range p.items {
		pages += max(it.pages, 1)
	}
	return fmt.Sprintf("共 %d 份 · %d 页", len(p.items), pages)
}

// listColumn 是左侧发票列表（空时是拖放提示）。按住拖动调整顺序。
func (p *page) listColumn(c *ui.Context, t *ui.Theme, over bool) {
	col := ui.Column(c.Key("list")).Width(300).Shrink(0).Gap(8)
	if len(p.items) == 0 {
		col.Children(func() {
			// 在 col 的子级里创建，才会成为它的子元素（否则成了与列表并排的兄弟元素）
			zone := ui.Column(c.Key("zone")).Grow(1).Padding(20).Gap(8).Radius(10).
				Border(2, t.Border).Center()
			if over {
				zone.Border(2, t.Accent).Background(t.Surface)
			}
			zone.Children(func() {
				ui.Text(c, "把发票拖到这里").FontSize(14).Bold()
				ui.Text(c, "或按 "+chrome.PasteHint()+" 粘贴").FontSize(12).TextColor(t.TextMuted)
				ui.Text(c, "PDF 电子发票 · 发票照片 · 扫描件").FontSize(12).TextColor(t.TextMuted)
			})
		})
		return
	}
	if over {
		col.Border(2, t.Accent).Radius(10)
	}
	col.Children(func() {
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				for i, it := range p.items {
					p.itemRow(c, t, i, it)
				}
			})
		})
	})
}

func (p *page) itemRow(c *ui.Context, t *ui.Theme, idx int, it *item) {
	row := ui.Row(c.Key(it.id)).FillWidth().Padding(8).Gap(10).AlignItems(ui.Center).
		Radius(8).Border(1, t.Border).Background(t.Surface)
	if src, over := ui.DragOver[int](row); over && src != idx {
		row.Border(2, t.Accent)
	}
	row.Drag(idx)
	if src, ok := ui.Drop[int](row); ok && src != idx {
		p.later(func() { p.move(src, idx) })
	}
	row.Children(func() {
		thumb := ui.Column(c.Key("thumb")).Width(52).Height(52).Shrink(0).Radius(6).
			Background(t.Background).Center()
		thumb.Children(func() {
			if it.thumb != nil {
				ui.Image(c, it.thumb).Width(52).Height(52).Fit(ui.Contain)
			} else {
				ui.Text(c, map[bool]string{true: "PDF", false: "…"}[it.pdf]).FontSize(11).TextColor(t.TextMuted)
			}
		})
		ui.Column(c).Grow(1).Gap(4).Children(func() {
			ui.Text(c, it.name).FontSize(12).SingleLine().TruncateMiddle()
			switch {
			case it.bad != "":
				ui.Text(c, it.bad).FontSize(11).TextColor(t.Danger).Wrap()
			case it.pdf:
				ui.Textf(c, "PDF · %d 页", max(it.pages, 1)).FontSize(11).TextColor(t.TextMuted)
			default:
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					if ui.Checkbox(c.Key("rect"), &it.rectify, "矫正").Changed() {
						p.later(func() { go p.makeThumb(it) })
					}
					if ui.Checkbox(c.Key("enh"), &it.enhance, "压白").Changed() {
						p.later(func() { go p.makeThumb(it) })
					}
					rot := ui.Column(c.Key("rot")).Width(24).Height(24).Radius(6).Center().
						Tooltip("顺时针旋转 90°")
					if rot.Hovered() {
						rot.Background(t.SurfaceHover)
					}
					rot.Children(func() { ui.Icon(c, iconRotate) })
					if rot.Clicked() {
						p.later(func() { it.rot = (it.rot + 1) % 4; go p.makeThumb(it) })
					}
				})
			}
		})
		del := ui.Column(c.Key("del")).Width(24).Height(24).Shrink(0).Radius(6).Center().Tooltip("移除")
		if del.Hovered() {
			del.Background(t.SurfaceHover)
		}
		del.Children(func() { ui.Icon(c, iconClose) })
		if del.Clicked() && !p.busy {
			p.later(func() { p.remove(idx) })
		}
	})
}

// previewColumn 是中间的拼版预览：一次显示一张 A4，可翻页。
func (p *page) previewColumn(c *ui.Context, t *ui.Theme) {
	ui.Column(c.Key("preview")).Grow(1).Gap(8).AlignItems(ui.Center).Children(func() {
		box := ui.Column(c.Key("sheetbox")).Grow(1).FillWidth().Radius(10).
			Background(t.Surface).Border(1, t.Border).Padding(12).Center()
		box.Children(func() {
			pv := p.cur
			switch {
			case len(p.items) == 0:
				ui.Text(c, "加入发票后这里预览拼版效果").FontSize(12).TextColor(t.TextMuted)
			case pv != nil && pv.err != "":
				ui.Text(c, pv.err).FontSize(12).TextColor(t.Danger).Wrap()
			case pv != nil && len(pv.sheets) > 0:
				s := min(p.sheet, len(pv.sheets)-1)
				ui.Image(c, pv.sheets[s]).Grow(1).FillWidth().Fit(ui.Contain)
			case pv != nil:
				ui.Text(c, "此系统无法预览，可直接打印或导出 PDF").FontSize(12).TextColor(t.TextMuted).Wrap()
			default:
				ui.Text(c, "正在拼版…").FontSize(12).TextColor(t.TextMuted)
			}
		})
		if pv := p.cur; pv != nil && pv.err == "" && pv.result.Sheets > 0 {
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				n := pv.result.Sheets
				s := min(p.sheet, n-1)
				if ui.Button(c.Key("prev"), "‹").Disabled(s == 0).Clicked() {
					p.later(func() { p.sheet = max(s-1, 0) })
				}
				paper := "纵向"
				if pv.result.Landscape {
					paper = "横向"
				}
				ui.Textf(c, "第 %d / %d 张 · %d 页发票 · A4 %s", s+1, n, pv.result.Pages, paper).
					FontSize(12).TextColor(t.TextMuted)
				if ui.Button(c.Key("next"), "›").Disabled(s >= n-1).Clicked() {
					p.later(func() { p.sheet = min(s+1, n-1) })
				}
			})
		}
	})
}

// settingsColumn 是右侧的版式与打印机设置、打印/导出按钮。
func (p *page) settingsColumn(c *ui.Context, t *ui.Theme) {
	ui.Column(c.Key("settings")).Width(250).Shrink(0).Gap(12).Children(func() {
		card(c, t, func() {
			ui.Text(c, "版式").FontSize(13).Bold()
			optRow(c, t, "每张纸", func() {
				ui.Segmented(c.Key("perpage"), &p.perPage, "1 张", "2 张", "4 张")
			})
			optRow(c, t, "纸张", func() {
				ui.Segmented(c.Key("orient"), &p.orient, "自动", "纵向", "横向")
			})
			optRow(c, t, "留白", func() {
				ui.Slider(c.Key("margin"), &p.margin, 0, 15).Width(110)
				ui.Textf(c, "%.0f mm", p.margin).FontSize(12).TextColor(t.TextMuted)
			})
			optRow(c, t, "", func() {
				ui.Checkbox(c.Key("border"), &p.border, "画裁切框线")
			})
		})
		card(c, t, func() {
			ui.Text(c, "打印机").FontSize(13).Bold()
			names := p.printerOptions()
			if len(names) > 0 {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Select(c.Key("printer"), &p.printerSel, names).Grow(1)
					if ui.Button(c.Key("reload"), "刷新").Clicked() {
						p.later(func() { go p.loadPrinters() })
					}
				})
			}
			if msg := p.printerNote(); msg != "" {
				ui.Text(c, msg).FontSize(12).TextColor(t.Warning).Wrap()
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "份数").FontSize(13).TextColor(t.TextMuted)
				ui.NumberInput(c.Key("copies"), &p.copies, 1, 99, 1).Width(90)
				if runtime.GOOS == "windows" && len(names) > 0 {
					if ui.Button(c.Key("prefs"), "首选项").
						Tooltip("打开打印机驱动的设置：双面、纸盒、彩色/黑白等").Clicked() {
						p.later(p.openPrefs)
					}
				}
			})
		})
		ui.Box(c).Grow(1)
		ready := len(p.items) > 0 && !p.busy
		if ui.PrimaryButton(c.Key("print"), p.printLabel()).FillWidth().
			Disabled(!ready || len(p.printers) == 0).Clicked() {
			p.later(p.print)
		}
		if ui.Button(c.Key("export"), "导出 PDF").FillWidth().Disabled(!ready).Clicked() {
			p.later(p.export)
		}
	})
}

func (p *page) printLabel() string {
	if p.busy {
		return "处理中…"
	}
	if p.cur != nil && p.cur.result.Sheets > 0 {
		n := p.cur.result.Sheets * max(int(p.copies), 1)
		return fmt.Sprintf("打印（%d 张纸）", n)
	}
	return "打印"
}

// printerOptions 是下拉框的选项：打印机名，默认打印机带标注。
func (p *page) printerOptions() []string {
	out := make([]string, len(p.printers))
	for i, pr := range p.printers {
		out[i] = printerLabel(pr)
	}
	return out
}

func printerLabel(pr printing.Printer) string {
	if pr.Default {
		return pr.Name + "（默认）"
	}
	return pr.Name
}

// selected 返回下拉框当前选中的打印机。
func (p *page) selected() (printing.Printer, bool) {
	for _, pr := range p.printers {
		if printerLabel(pr) == p.printerSel || pr.Name == p.printerSel {
			return pr, true
		}
	}
	return printing.Printer{}, false
}

func (p *page) printerNote() string {
	switch {
	case p.printerErr != "":
		return p.printerErr
	case p.printers == nil:
		return "正在读取打印机…"
	case len(p.printers) == 0:
		return "没有找到打印机，请先在系统设置里添加；仍可导出 PDF"
	}
	if pr, ok := p.selected(); ok && pr.Problem != "" {
		return "打印机" + pr.Problem + "，请检查后再打印"
	}
	return ""
}

// loadPrinters 在后台读取打印机列表（网络打印机多时较慢），并选中上次用的或默认的。
func (p *page) loadPrinters() {
	ps, err := printing.Printers()
	p.later(func() {
		p.printers = ps
		if ps == nil {
			p.printers = []printing.Printer{}
		}
		p.printerErr = ""
		if err != nil {
			p.printerErr = err.Error()
		}
		if _, ok := p.selected(); !ok && len(ps) > 0 {
			p.printerSel = printerLabel(ps[0]) // 默认打印机排在最前
		} else if pr, ok := p.selected(); ok {
			p.printerSel = printerLabel(pr)
		}
	})
	p.invalidate()
}

// openPrefs 打开打印机驱动的首选项窗口。
func (p *page) openPrefs() {
	pr, ok := p.selected()
	if !ok {
		return
	}
	var hwnd uintptr
	if p.win != nil {
		hwnd = p.win.NativeHandle()
	}
	dm, err := printing.PrinterSettingsDialog(hwnd, pr.Name, p.devSettings)
	switch {
	case err != nil:
		p.status = err.Error()
	case dm != nil:
		p.devSettings = dm
		p.status = "已应用打印机首选项（本次有效）"
	}
}

// pick 打开文件选择对话框。
func (p *page) pick() {
	exts := append([]string{".pdf"}, img2pdf.SupportedImageExts()...)
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:    "选择发票",
		Filters:  []mygo.FileFilter{{Name: "发票（PDF/图片）", Extensions: exts}},
		Multiple: true,
	})
	if err != nil {
		p.status = err.Error()
		return
	}
	p.addFiles(paths)
}

// pasteSource 取剪贴板里的文件（测试替换为假数据源）。
var pasteSource = clipimg.Paste

func (p *page) paste() {
	if p.busy {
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
		p.status = "剪贴板里没有新的发票（已在列表中，或不是 PDF/图片）"
	}
}

// addFiles 加入新发票（按类型过滤、去重），并在后台生成缩略图。
func (p *page) addFiles(paths []string) {
	var fresh []*item
	skipped := 0
	for _, path := range paths {
		if !Supported(path) {
			skipped++
			continue
		}
		if slices.ContainsFunc(p.items, func(it *item) bool { return it.path == path }) ||
			slices.ContainsFunc(fresh, func(it *item) bool { return it.path == path }) {
			continue
		}
		p.nextID++
		fresh = append(fresh, &item{id: p.nextID, path: path, name: filepath.Base(path), pdf: IsPDF(path), pages: 1})
	}
	p.items = append(p.items, fresh...)
	p.status = ""
	if len(fresh) > 0 {
		p.done = false
	}
	if skipped > 0 {
		p.status = fmt.Sprintf("已跳过 %d 个不支持的文件（只支持 PDF 与图片）", skipped)
	}
	for _, it := range fresh {
		go p.makeThumb(it)
	}
}

// makeThumb 在后台生成条目缩略图（图片按当前矫正/压白/旋转处理）。
func (p *page) makeThumb(it *item) {
	defer p.invalidate()
	if it.pdf {
		if n, err := api.PageCountFile(context.Background(), it.path); err == nil {
			it.pages = n
		} else {
			it.bad = "无法读取这个 PDF"
			return
		}
		if imgs, err := printing.RenderPDF(it.path, 24, 1); err == nil && len(imgs) > 0 {
			it.thumb = ui.NewBitmap(shrink(imgs[0], 160))
		}
		return
	}
	src, err := img2pdf.DecodeImageFile(it.path)
	if err != nil {
		it.bad = "无法读取这张图片"
		return
	}
	src = shrink(src, 1000) // 先缩小再处理，缩略图足够
	img, _ := img2pdf.ProcessImage(src, img2pdf.ImageOptions{Rectify: it.rectify, Enhance: it.enhance, Rotation: it.rot})
	it.thumb = ui.NewBitmap(shrink(img, 160))
}

// shrink 等比缩到最长边 ≤side（不放大）。
func shrink(src image.Image, side int) *image.RGBA {
	b := src.Bounds()
	s := min(1, float64(side)/float64(max(b.Dx(), b.Dy())))
	w, h := max(int(float64(b.Dx())*s), 1), max(int(float64(b.Dy())*s), 1)
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.BiLinear.Scale(out, out.Bounds(), src, b, draw.Src, nil)
	return out
}

func (p *page) move(from, to int) {
	if from < 0 || from >= len(p.items) || to < 0 || to >= len(p.items) || from == to {
		return
	}
	it := p.items[from]
	p.items = slices.Delete(p.items, from, from+1)
	p.items = slices.Insert(p.items, to, it)
}

func (p *page) remove(i int) {
	if i >= 0 && i < len(p.items) {
		p.items = slices.Delete(p.items, i, i+1)
	}
}

// signature 概括影响拼版结果的全部输入；变化时重新预览。
func (p *page) signature() string {
	var b strings.Builder
	l := p.layout()
	fmt.Fprintf(&b, "%d|%d|%.1f|%v", l.PerPage, l.Orient, l.MarginMM, l.Border)
	for _, it := range p.items {
		fmt.Fprintf(&b, "|%s,%v,%v,%d", it.path, it.rectify, it.enhance, it.rot)
	}
	return b.String()
}

// refreshPreview 在输入或版式变化时于后台重新拼版、渲染预览（同时只跑一个）。
func (p *page) refreshPreview() {
	if len(p.items) == 0 {
		p.cur, p.previewSig = nil, ""
		return
	}
	sig := p.signature()
	if sig == p.previewSig || p.composing {
		return
	}
	p.previewSig = sig
	p.composing = true
	inputs, layout := p.inputs(), p.layout()
	go func() {
		pv := p.compose(sig, inputs, layout)
		p.mu.Lock()
		p.ready = pv
		p.mu.Unlock()
		p.invalidate()
	}()
}

// applyPreview 在构建前把后台完成的预览换上来。
func (p *page) applyPreview() {
	p.mu.Lock()
	pv := p.ready
	p.ready = nil
	p.mu.Unlock()
	if pv == nil {
		return
	}
	p.composing = false
	if p.cur != nil && p.cur.pdf != "" && p.cur.pdf != pv.pdf {
		os.Remove(p.cur.pdf)
	}
	p.cur = pv
	if p.sheet >= pv.result.Sheets {
		p.sheet = 0
	}
	if pv.sig != p.signature() {
		p.previewSig = "" // 期间又有改动：下一帧再拼一次
	}
}

var previewSeq int

// compose 拼版到临时 PDF 并渲染每张纸的预览图。
func (p *page) compose(sig string, inputs []Input, layout Layout) *preview {
	pv := &preview{sig: sig}
	if p.tmpDir == "" {
		dir, err := os.MkdirTemp("", "work-tool-invoice-preview-")
		if err != nil {
			pv.err = err.Error()
			return pv
		}
		p.tmpDir = dir
	}
	previewSeq++
	pv.pdf = filepath.Join(p.tmpDir, fmt.Sprintf("拼版-%d.pdf", previewSeq))
	res, err := Compose(context.Background(), inputs, layout, pv.pdf)
	if err != nil {
		pv.err = err.Error()
		return pv
	}
	pv.result = res
	if imgs, err := printing.RenderPDF(pv.pdf, 50, 0); err == nil {
		for _, img := range imgs {
			pv.sheets = append(pv.sheets, ui.NewBitmap(img))
		}
	}
	return pv
}

// print 把当前拼版交给选中的打印机（后台进行）。
func (p *page) print() {
	pr, ok := p.selected()
	if !ok || p.busy {
		return
	}
	p.busy = true
	p.status = "正在发送到打印机…"
	inputs, layout := p.inputs(), p.layout()
	job := printing.Job{Printer: pr.Name, Copies: max(int(p.copies), 1), Title: p.jobTitle(), Settings: p.devSettings}
	p.rememberChoices(pr.Name)
	go func() {
		res, err := ComposeAndPrint(context.Background(), inputs, layout, job)
		msg := fmt.Sprintf("已发送到「%s」：%d 张纸 × %d 份", pr.Name, res.Sheets, job.Copies)
		if err != nil {
			msg = "打印失败：" + err.Error()
		}
		p.later(func() { p.busy, p.done, p.status = false, err == nil, msg })
		p.invalidate()
	}()
}

func (p *page) jobTitle() string {
	if len(p.items) == 1 {
		return strings.TrimSuffix(p.items[0].name, filepath.Ext(p.items[0].name))
	}
	return fmt.Sprintf("发票 %d 份", len(p.items))
}

// rememberChoices 记住打印机与版式，下次打开沿用。
func (p *page) rememberChoices(printer string) {
	_ = settings.Update(func(cfg *settings.Config) {
		cfg.InvoicePrinter = printer
		cfg.InvoicePerPage = perPageOptions[p.perPage]
		cfg.InvoiceOrient = p.orient
		cfg.InvoiceNoBorder = !p.border
	})
}

// export 把拼版导出为 PDF 文件。
func (p *page) export() {
	out, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Title:       "导出拼版 PDF",
		DefaultPath: p.jobTitle() + "-拼版.pdf",
		Filters:     []mygo.FileFilter{{Name: "PDF 文件", Extensions: []string{"pdf"}}},
	})
	if err != nil {
		p.status = err.Error()
		return
	}
	if out == "" {
		return
	}
	if !strings.EqualFold(filepath.Ext(out), ".pdf") {
		out += ".pdf"
	}
	p.busy = true
	p.status = "正在导出…"
	inputs, layout := p.inputs(), p.layout()
	go func() {
		res, err := Compose(context.Background(), inputs, layout, out)
		msg := fmt.Sprintf("已导出 %s（%d 张 A4）", filepath.Base(out), res.Sheets)
		if err != nil {
			msg = "导出失败：" + err.Error()
		}
		p.later(func() { p.busy, p.done, p.status = false, err == nil, msg })
		p.invalidate()
	}()
}

// card 是带边框的分组卡片。
func card(c *ui.Context, t *ui.Theme, body func()) ui.Element {
	return ui.Column(c).Padding(14).Gap(10).Radius(10).Border(1, t.Border).Background(t.Surface).Children(body)
}

// optRow 是卡片中的一行：左侧名称 + 右侧控件。
func optRow(c *ui.Context, t *ui.Theme, label string, control func()) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(12).TextColor(t.TextMuted).Width(40).Shrink(0)
		control()
	})
}
