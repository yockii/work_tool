// gui.go 是批量打印的界面：左侧文件列表（拖入/添加文件或文件夹，拖动排序），
// 右侧是选中文件的页码、方向、缩放与打印方案，底部选打印机并开始打印。
// 准备与打印一律走 core.go（与 CLI、MCP 同一管线）。
package batchprint

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"golang.org/x/image/draw"

	"github.com/yockii/work_tool/internal/officeconv"
	"github.com/yockii/work_tool/internal/printing"
	"github.com/yockii/work_tool/internal/settings"
)

// itemState 是文件的处理状态。
type itemState int

const (
	stPreparing itemState = iota // 读取页数 / 办公文档转换中
	stReady                      // 可以打印
	stBad                        // 无法准备（不能打印）
	stQueued                     // 已排队等待打印
	stPrinting                   // 正在发送到打印机
	stDone                       // 已发送
	stFailed                     // 打印失败
)

// schemeEdit 是界面上可编辑的一条打印方案（控件需要 float64/int/string 的绑定）。
type schemeEdit struct {
	id      int
	copies  float64
	paper   string
	color   int    // 0 彩色 1 黑白
	duplex  int    // 0 单面 1 双面
	flip    string // flipNames 之一（双面时的翻页方式）
	printer string // followPrinter 或打印机名

	sheets     []sheetCheck // Excel 的工作表（多于一张时可勾选）
	sheetsOpen bool         // 展开勾选列表
}

// sheetCheck 是方案里一张工作表的勾选状态。
type sheetCheck struct {
	Worksheet
	on bool
}

// setSheets 填入文件的工作表，默认全选。
func (e *schemeEdit) setSheets(ws []Worksheet) {
	e.sheets = nil
	if len(ws) < 2 {
		return
	}
	for _, w := range ws {
		e.sheets = append(e.sheets, sheetCheck{w, w.Count > 0})
	}
}

// pickedSheets 返回勾选的表名，以及有内容的表的总数。
func (e *schemeEdit) pickedSheets() (names []string, total int) {
	for _, s := range e.sheets {
		if s.Count == 0 {
			continue
		}
		total++
		if s.on {
			names = append(names, s.Name)
		}
	}
	return names, total
}

// 双面时的翻页方式：长边翻页是常规的书本式；短边翻页是上下翻的便签本式。
var flipNames = []string{"长边翻页", "短边翻页"}

const followPrinter = "跟随下方打印机"

func newSchemeEdit(id int, s Scheme) *schemeEdit {
	e := &schemeEdit{id: id, copies: float64(max(s.Copies, 1)), paper: s.paper().Name, flip: flipNames[0], printer: followPrinter}
	if s.Mono {
		e.color = 1
	}
	if s.Sides != SidesOne {
		e.duplex = 1
	}
	if s.Sides == SidesShort {
		e.flip = flipNames[1]
	}
	if s.Printer != "" {
		e.printer = s.Printer
	}
	return e
}

func (e *schemeEdit) scheme() Scheme {
	s := Scheme{Copies: max(int(e.copies), 1), Paper: e.paper, Mono: e.color == 1}
	if e.duplex == 1 {
		s.Sides = SidesLong
		if e.flip == flipNames[1] {
			s.Sides = SidesShort
		}
	}
	if e.printer != followPrinter {
		s.Printer = e.printer
	}
	if names, total := e.pickedSheets(); len(names) < total {
		s.Worksheets = names // 一张都没勾时由 schemeErr 拦下
	}
	return s
}

// item 是列表里的一个文件。
type item struct {
	id      int
	path    string
	name    string
	kind    string // PDF / 图片 / Word / Excel / PPT
	pages   string // 页码范围输入
	orient  int    // 0 自动 1 纵向 2 横向
	scale   string // scaleNames 之一
	schemes []*schemeEdit

	state itemState
	msg   string   // 失败原因、进度等
	prep  Prepared // 准备好的 PDF、页数与工作表
	thumb *ui.Bitmap
}

var scaleNames = []string{"适合纸张", "缩小过大页面", "实际大小"}
var scaleValues = []printing.Scale{printing.ScaleFit, printing.ScaleShrink, printing.ScaleActual}

func (it *item) doc() Doc {
	d := Doc{Path: it.path, Pages: it.pages, Orient: printing.Orientation(it.orient), Scale: printing.ScaleFit}
	if i := slices.Index(scaleNames, it.scale); i >= 0 {
		d.Scale = scaleValues[i]
	}
	for _, e := range it.schemes {
		d.Schemes = append(d.Schemes, e.scheme())
	}
	return d
}

// pageErr 是页码范围的错误说明（文件还没准备好时不检查）。
func (it *item) pageErr() string {
	if it.prep.Count == 0 {
		return ""
	}
	if _, err := printing.ParsePages(it.pages, it.prep.Count); err != nil {
		return err.Error()
	}
	return ""
}

// schemeErr 是一条方案的工作表选择的错误说明（页码范围本身有误时由 pageErr 说明）。
func (it *item) schemeErr(e *schemeEdit) string {
	if len(e.sheets) == 0 || it.pageErr() != "" {
		return ""
	}
	if names, _ := e.pickedSheets(); len(names) == 0 {
		return "请至少勾选一张工作表"
	}
	if _, err := schemePages(it.doc(), e.scheme(), it.prep); err != nil {
		return err.Error()
	}
	return ""
}

func (it *item) hasSchemeErr() bool {
	return slices.ContainsFunc(it.schemes, func(e *schemeEdit) bool { return it.schemeErr(e) != "" })
}

func (it *item) printable() bool {
	return it.state != stPreparing && it.state != stBad && it.pageErr() == "" && !it.hasSchemeErr()
}

// addScheme 追加一条方案；工作表默认全选（各文件、各方案的表不同，不沿用）。
func (it *item) addScheme(id int, s Scheme) {
	e := newSchemeEdit(id, s)
	e.setSheets(it.prep.Worksheets)
	it.schemes = append(it.schemes, e)
}

// page 是批量打印的界面状态。
type page struct {
	win     *mygo.Window
	nextID  int
	items   []*item
	sel     int // 选中的文件下标；-1 无
	mu      sync.Mutex
	pending []func()

	defaults []Scheme // 新文件的默认方案
	orient   int
	scale    string

	printers   []printing.Printer
	printerSel string
	printerErr string
	papers     map[string][]printing.Paper // 打印机 → 支持的纸张（nil=未知）
	engines    []string                    // 本机可用的办公软件
	enginesOK  bool

	busy   bool
	cancel context.CancelFunc
	status string
}

func newPage() *page {
	cfg := settings.Load()
	p := &page{sel: -1, scale: scaleNames[0], defaults: []Scheme{DefaultScheme()}, papers: map[string][]printing.Paper{}}
	p.printerSel = cfg.BatchPrinter
	if cfg.BatchOrient >= 0 && cfg.BatchOrient <= 2 {
		p.orient = cfg.BatchOrient
	}
	if cfg.BatchScale >= 0 && cfg.BatchScale < len(scaleNames) {
		p.scale = scaleNames[cfg.BatchScale]
	}
	var saved []Scheme
	if len(cfg.BatchSchemes) > 0 && json.Unmarshal(cfg.BatchSchemes, &saved) == nil && len(saved) > 0 {
		p.defaults = saved
	}
	return p
}

// SetWindow 在工具窗口创建后注入窗口引用，并在后台读取打印机与办公软件。
func (p *page) SetWindow(w *mygo.Window) {
	p.win = w
	go p.loadPrinters()
	go func() {
		es := officeconv.Engines()
		p.later(func() { p.engines, p.enginesOK = es, true })
		p.invalidate()
	}()
}

// OpenFiles 实现 registry.FileReceiver：悬浮球等入口注入文件。
func (p *page) OpenFiles(paths []string) { p.later(func() { p.addFiles(paths) }); p.invalidate() }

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

func (p *page) selected() *item {
	if p.sel >= 0 && p.sel < len(p.items) {
		return p.items[p.sel]
	}
	return nil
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
	t := c.Theme()
	root := ui.Column(c.Key("root")).Fill().Padding(16, 20, 16, 20).Gap(12)
	if paths := root.DroppedFiles(); len(paths) > 0 && !p.busy {
		p.later(func() { p.addFiles(paths) })
	}
	over := root.FileDragOver()
	root.Children(func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			if ui.PrimaryButton(c.Key("add"), "添加文件").Disabled(p.busy).Clicked() {
				p.later(p.pick)
			}
			if ui.Button(c.Key("addDir"), "添加文件夹").Disabled(p.busy).Clicked() {
				p.later(p.pickDir)
			}
			if ui.Button(c.Key("clear"), "清空").Disabled(len(p.items) == 0 || p.busy).Clicked() {
				p.later(p.clear)
			}
			ui.Text(c, p.countLabel()).FontSize(12).TextColor(t.TextMuted).Grow(1).SingleLine()
		})
		ui.Row(c).Grow(1).Gap(14).AlignItems(ui.Stretch).Children(func() {
			p.listColumn(c, t, over)
			p.settingsColumn(c, t)
		})
		p.bottomBar(c, t)
	})
}

func (p *page) countLabel() string {
	if len(p.items) == 0 {
		return "PDF、图片、Word、Excel、PPT 都可以，每个文件可设多种打印方案"
	}
	copies, sheets := 0, 0
	for _, it := range p.items {
		if it.hasSchemeErr() {
			continue
		}
		d := it.doc()
		copies += Copies(d)
		sheets += Sheets(d, it.prep)
	}
	return fmt.Sprintf("%d 个文件 · 共 %d 份 · 约 %d 张纸", len(p.items), copies, sheets)
}

// listColumn 是左侧文件列表（空时是拖放提示）。点选文件编辑，按住拖动调整顺序。
func (p *page) listColumn(c *ui.Context, t *ui.Theme, over bool) {
	col := ui.Column(c.Key("list")).Grow(1).Gap(8)
	if len(p.items) == 0 {
		col.Children(func() {
			// 在 col 的子级里创建，才会成为它的子元素
			zone := ui.Column(c.Key("zone")).Grow(1).Padding(20).Gap(8).Radius(10).Border(2, t.Border).Center()
			if over {
				zone.Border(2, t.Accent).Background(t.Surface)
			}
			zone.Children(func() {
				ui.Text(c, "把要打印的文件或文件夹拖到这里").FontSize(14).Bold()
				ui.Text(c, "PDF · 图片 · Word · Excel · PPT").FontSize(12).TextColor(t.TextMuted)
				if note := p.engineNote(); note != "" {
					ui.Text(c, note).FontSize(12).TextColor(t.TextMuted).Wrap().TextAlign(ui.Center)
				}
			})
		})
		return
	}
	if over {
		col.Border(2, t.Accent).Radius(10)
	}
	col.Children(func() {
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				for i, it := range p.items {
					p.itemRow(c, t, i, it)
				}
			})
		})
	})
}

// engineNote 说明 Word/Excel/PPT 由哪个办公软件转换。
func (p *page) engineNote() string {
	if !p.enginesOK {
		return ""
	}
	if len(p.engines) == 0 {
		return "本机没有 Office、WPS 或 LibreOffice，Word/Excel/PPT 需先另存为 PDF"
	}
	return "Word/Excel/PPT 由 " + p.engines[0] + " 在后台转换，不会打开窗口"
}

func (p *page) itemRow(c *ui.Context, t *ui.Theme, idx int, it *item) {
	row := ui.Row(c.Key(it.id)).FillWidth().Padding(6, 8, 6, 8).Gap(10).AlignItems(ui.Center).
		Radius(8).Border(1, t.Border).Background(t.Surface)
	if idx == p.sel {
		row.Border(2, t.Accent)
	}
	if src, over := ui.DragOver[int](row); over && src != idx {
		row.Border(2, t.Accent)
	}
	if !p.busy {
		row.Drag(idx)
		if src, ok := ui.Drop[int](row); ok && src != idx {
			p.later(func() { p.move(src, idx) })
		}
	}
	if row.Clicked() {
		p.later(func() { p.sel = idx })
	}
	row.Children(func() {
		thumb := ui.Column(c.Key("thumb")).Width(36).Height(44).Shrink(0).Radius(4).Background(t.Background).Center()
		thumb.Children(func() {
			if it.thumb != nil {
				ui.Image(c, it.thumb).Width(36).Height(44).Fit(ui.Contain)
			} else {
				ui.Text(c, it.kind).FontSize(10).TextColor(t.TextMuted)
			}
		})
		ui.Column(c).Grow(1).Gap(3).Children(func() {
			ui.Text(c, it.name).FontSize(12).SingleLine().TruncateMiddle()
			ui.Text(c, p.rowDetail(it)).FontSize(11).TextColor(t.TextMuted).SingleLine()
		})
		st, color := p.stateLabel(it, t)
		ui.Text(c, st).FontSize(11).TextColor(color).Shrink(0).SingleLine()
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

// rowDetail 是文件行的第二行：类别、页数、页码范围与方案简述。
func (p *page) rowDetail(it *item) string {
	parts := []string{it.kind}
	if it.prep.Count > 0 {
		parts[0] += fmt.Sprintf(" %d 页", it.prep.Count)
	}
	if strings.TrimSpace(it.pages) != "" {
		parts = append(parts, "第 "+strings.TrimSpace(it.pages)+" 页")
	}
	for _, e := range it.schemes {
		parts = append(parts, e.scheme().String())
	}
	return strings.Join(parts, " · ")
}

func (p *page) stateLabel(it *item, t *ui.Theme) (string, ui.Color) {
	if e := it.pageErr(); e != "" && it.state != stPrinting {
		return "页码有误", t.Danger
	}
	if it.hasSchemeErr() && it.state != stPrinting {
		return "工作表有误", t.Danger
	}
	switch it.state {
	case stPreparing:
		if it.kind == kindPDF || it.kind == kindImage {
			return "读取中…", t.TextMuted
		}
		return "转换中…", t.TextMuted
	case stBad:
		return "无法打印", t.Danger
	case stQueued:
		return "等待打印", t.TextMuted
	case stPrinting:
		return "打印中…" + it.msg, t.Accent
	case stDone:
		return "已发送 ✓", t.Success
	case stFailed:
		return "打印失败", t.Danger
	}
	return "", t.TextMuted
}

// settingsColumn 是右侧：选中文件的设置与打印方案。
func (p *page) settingsColumn(c *ui.Context, t *ui.Theme) {
	ui.Column(c.Key("settings")).Width(372).Shrink(0).Children(func() {
		it := p.selected()
		if it == nil {
			box := ui.Column(c.Key("empty")).Grow(1).Radius(10).Border(1, t.Border).Background(t.Surface).Padding(20).Center()
			box.Children(func() {
				msg := "点选左侧文件，设置页码与打印方案"
				if len(p.items) == 0 {
					msg = "加入文件后，可为每个文件设置页码范围与多种打印方案\n例如：3 份 A3 彩色 + 2 份 A4 彩色 + 3 份 A4 黑白"
				}
				ui.Text(c, msg).FontSize(12).TextColor(t.TextMuted).Wrap().TextAlign(ui.Center)
			})
			return
		}
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).FillWidth().Gap(12).Children(func() {
				p.fileCard(c, t, it)
				p.schemesCard(c, t, it)
			})
		})
	})
}

func (p *page) fileCard(c *ui.Context, t *ui.Theme, it *item) {
	card(c, t, func() {
		ui.Text(c, it.name).FontSize(13).Bold().SingleLine().TruncateMiddle()
		if it.state == stBad || it.state == stFailed {
			ui.Text(c, it.msg).FontSize(12).TextColor(t.Danger).Wrap()
		}
		optRow(c, t, "页码", func() {
			ui.TextInput(c.Key(fmt.Sprintf("pages-%d", it.id)), &it.pages).Placeholder("全部，如 1-3,5").Grow(1).Disabled(p.busy)
		})
		if e := it.pageErr(); e != "" {
			ui.Text(c, e).FontSize(11).TextColor(t.Danger).Wrap()
		}
		optRow(c, t, "方向", func() {
			ui.Segmented(c.Key(fmt.Sprintf("orient-%d", it.id)), &it.orient, "自动", "纵向", "横向")
		})
		optRow(c, t, "缩放", func() {
			ui.Select(c.Key(fmt.Sprintf("scale-%d", it.id)), &it.scale, scaleNames).Grow(1)
		})
	})
}

func (p *page) schemesCard(c *ui.Context, t *ui.Theme, it *item) {
	card(c, t, func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "打印方案").FontSize(13).Bold()
			ui.Textf(c, "共 %d 份", Copies(it.doc())).FontSize(12).TextColor(t.TextMuted).Grow(1)
			// 按钮放在标题行：方案多了需要滚动时也看得到
			if len(p.items) > 1 {
				if ui.Button(c.Key("applyAll"), "应用到全部").
					Tooltip("把方向、缩放与打印方案复制到列表里的其它文件（页码范围不变，工作表为全选）").Clicked() {
					p.later(func() { p.applyToAll(it) })
				}
			}
			if ui.Button(c.Key("addScheme"), "＋ 添加").Tooltip("再加一条打印方案，如另打几份黑白").Clicked() {
				p.later(func() {
					last := DefaultScheme()
					if n := len(it.schemes); n > 0 {
						last = it.schemes[n-1].scheme()
					}
					p.nextID++
					it.addScheme(p.nextID, last)
				})
			}
		})
		paperNames := paperOptions()
		printerNames := append([]string{followPrinter}, p.printerNames()...)
		for i, e := range it.schemes {
			i, e := i, e
			box := ui.Column(c.Key(fmt.Sprintf("scheme-%d", e.id))).Gap(6).Padding(8).Radius(8).Border(1, t.Border)
			box.Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.NumberInput(c.Key("copies"), &e.copies, 1, 999, 1).Width(104)
					ui.Text(c, "份").FontSize(12).TextColor(t.TextMuted)
					ui.Select(c.Key("paper"), &e.paper, paperNames).Grow(1)
					del := ui.Column(c.Key("del")).Width(24).Height(24).Shrink(0).Radius(6).Center().Tooltip("删除这条方案")
					if len(it.schemes) > 1 {
						if del.Hovered() {
							del.Background(t.SurfaceHover)
						}
						del.Children(func() { ui.Icon(c, iconClose) })
						if del.Clicked() {
							p.later(func() { it.schemes = slices.Delete(it.schemes, i, i+1) })
						}
					}
				})
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Segmented(c.Key("color"), &e.color, "彩色", "黑白")
					ui.Segmented(c.Key("duplex"), &e.duplex, "单面", "双面")
				})
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					if e.duplex == 1 {
						ui.Select(c.Key("flip"), &e.flip, flipNames).Width(130).
							Tooltip("长边翻页：像书一样左右翻（常用）；短边翻页：像便签本一样上下翻")
					}
					ui.Select(c.Key("printer"), &e.printer, printerNames).Grow(1)
				})
				p.sheetPicker(c, t, it, e)
				if w := p.paperWarning(e); w != "" {
					ui.Text(c, w).FontSize(11).TextColor(t.Warning).Wrap()
				}
			})
		}
	})
}

// sheetPicker 是方案里的工作表选择：平时一行摘要，点开后逐张勾选。
func (p *page) sheetPicker(c *ui.Context, t *ui.Theme, it *item, e *schemeEdit) {
	if len(e.sheets) == 0 {
		return
	}
	names, total := e.pickedSheets()
	label := fmt.Sprintf("工作表：全部 %d 张", total)
	if len(names) < total {
		label = fmt.Sprintf("工作表：已选 %d / %d 张", len(names), total)
	}
	arrow := " ▾"
	if e.sheetsOpen {
		arrow = " ▴"
	}
	if ui.Button(c.Key("sheets"), label+arrow).FillWidth().Tooltip("选择这条方案打印哪几张工作表").Clicked() {
		p.later(func() { e.sheetsOpen = !e.sheetsOpen })
	}
	if e.sheetsOpen {
		ui.Column(c.Key("sheetList")).Gap(6).Padding(4).Children(func() {
			for i := range e.sheets {
				s := &e.sheets[i]
				ui.Row(c.Key(fmt.Sprintf("sheet-%d", i))).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Checkbox(c, &s.on, s.Name).Grow(1).Disabled(p.busy || s.Count == 0)
					ui.Text(c, s.PagesLabel()).FontSize(11).TextColor(t.TextMuted).Shrink(0)
				})
			}
			all := len(names) == total
			toggle := "全选"
			if all {
				toggle = "全不选"
			}
			if ui.Button(c.Key("sheetAll"), toggle).Disabled(p.busy).Clicked() {
				p.later(func() {
					for i := range e.sheets {
						e.sheets[i].on = !all && e.sheets[i].Count > 0
					}
				})
			}
		})
	}
	if msg := it.schemeErr(e); msg != "" {
		ui.Text(c, msg).FontSize(11).TextColor(t.Danger).Wrap()
	}
}

// paperWarning 在方案所用打印机不支持所选纸张时给出提示。
func (p *page) paperWarning(e *schemeEdit) string {
	name := e.printer
	if name == followPrinter {
		pr, ok := p.selectedPrinter()
		if !ok {
			return ""
		}
		name = pr.Name
	}
	ps, ok := p.papers[name]
	if !ok {
		go p.loadPapers(name)
		p.papers[name] = nil // 读取中，避免重复发起
		return ""
	}
	if ps == nil {
		return ""
	}
	if pp, ok := printing.PaperByName(e.paper); ok && !slices.Contains(ps, pp) {
		return fmt.Sprintf("「%s」不支持 %s 纸", name, pp.Name)
	}
	return ""
}

func (p *page) loadPapers(name string) {
	ps := printing.PaperSizes(name)
	p.later(func() { p.papers[name] = ps })
	p.invalidate()
}

func paperOptions() []string {
	var out []string
	for _, pp := range printing.Papers {
		out = append(out, pp.Name)
	}
	return out
}

// applyToAll 把 it 的方向、缩放与打印方案复制到其它文件。
func (p *page) applyToAll(src *item) {
	for _, it := range p.items {
		if it == src {
			continue
		}
		it.orient, it.scale = src.orient, src.scale
		it.schemes = nil
		for _, e := range src.schemes {
			p.nextID++
			it.addScheme(p.nextID, e.scheme())
		}
	}
	p.status = fmt.Sprintf("已把「%s」的方向、缩放与打印方案应用到其它 %d 个文件", src.name, len(p.items)-1)
}

// bottomBar 是底部：打印机、状态与开始打印。
func (p *page) bottomBar(c *ui.Context, t *ui.Theme) {
	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "打印机").FontSize(13).TextColor(t.TextMuted)
		names := p.printerOptions()
		if len(names) > 0 {
			ui.Select(c.Key("printer"), &p.printerSel, names).Width(230).Disabled(p.busy)
			if ui.Button(c.Key("reload"), "刷新").Disabled(p.busy).Clicked() {
				p.later(func() { p.papers = map[string][]printing.Paper{}; go p.loadPrinters() })
			}
		}
		msg, color := p.status, t.TextMuted
		if note := p.printerNote(); note != "" && msg == "" {
			msg, color = note, t.Warning
		}
		ui.Text(c, msg).FontSize(12).TextColor(color).Grow(1).MaxLines(2)
		if p.busy {
			if ui.Button(c.Key("stop"), "停止").Clicked() && p.cancel != nil {
				p.cancel()
			}
		}
		if n := p.doneCount(); n > 0 && !p.busy {
			label := "清空，打印下一批"
			if n < len(p.items) {
				label = fmt.Sprintf("移除已打印的 %d 个", n)
			}
			if ui.Button(c.Key("next"), label).Tooltip("已打印的文件留在列表里，再点打印会重复打印").Clicked() {
				p.later(p.removeDone)
			}
		}
		if ui.PrimaryButton(c.Key("print"), p.printLabel()).Disabled(!p.canPrint()).Clicked() {
			p.later(p.printAll)
		}
	})
}

func (p *page) canPrint() bool {
	if p.busy || len(p.printers) == 0 {
		return false
	}
	return slices.ContainsFunc(p.items, (*item).printable)
}

func (p *page) printLabel() string {
	if p.busy {
		return "打印中…"
	}
	copies := 0
	for _, it := range p.items {
		if it.printable() {
			copies += Copies(it.doc())
		}
	}
	if copies == 0 {
		return "开始打印"
	}
	return fmt.Sprintf("开始打印（%d 份）", copies)
}

func (p *page) printerOptions() []string {
	out := make([]string, len(p.printers))
	for i, pr := range p.printers {
		out[i] = printerLabel(pr)
	}
	return out
}

func (p *page) printerNames() []string {
	out := make([]string, len(p.printers))
	for i, pr := range p.printers {
		out[i] = pr.Name
	}
	return out
}

func printerLabel(pr printing.Printer) string {
	if pr.Default {
		return pr.Name + "（默认）"
	}
	return pr.Name
}

func (p *page) selectedPrinter() (printing.Printer, bool) {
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
		return "没有找到打印机，请先在系统设置里添加"
	}
	if pr, ok := p.selectedPrinter(); ok && pr.Problem != "" {
		return "打印机" + pr.Problem + "，请检查后再打印"
	}
	return ""
}

// loadPrinters 在后台读取打印机列表，并选中上次用的或默认的。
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
		if pr, ok := p.selectedPrinter(); ok {
			p.printerSel = printerLabel(pr)
		} else if len(ps) > 0 {
			p.printerSel = printerLabel(ps[0]) // 默认打印机排在最前
		}
	})
	p.invalidate()
}

// pick 打开文件选择对话框。
func (p *page) pick() {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:    "选择要打印的文件",
		Filters:  []mygo.FileFilter{{Name: "可打印的文件", Extensions: SupportedExts()}},
		Multiple: true,
	})
	if err != nil {
		p.status = err.Error()
		return
	}
	p.addFiles(paths)
}

// pickDir 选择文件夹，加入其中（含子文件夹）所有支持的文件。
func (p *page) pickDir() {
	dirs, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: "选择文件夹", Directory: true})
	if err != nil {
		p.status = err.Error()
		return
	}
	p.addFiles(dirs)
}

// maxFolderFiles 限制从文件夹一次加入的文件数（防止误选了整个磁盘）。
const maxFolderFiles = 300

// expand 把文件夹展开成其中支持的文件（按路径排序）；文件原样保留。
func expand(paths []string) []string {
	var out []string
	for _, path := range paths {
		st, err := os.Stat(path)
		if err != nil || !st.IsDir() {
			out = append(out, path)
			continue
		}
		var found []string
		filepath.WalkDir(path, func(f string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			name := d.Name()
			if d.IsDir() {
				if f != path && strings.HasPrefix(name, ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasPrefix(name, "~$") || strings.HasPrefix(name, ".") || !Supported(f) {
				return nil // 跳过 Office 的临时锁文件与隐藏文件
			}
			found = append(found, f)
			if len(found) >= maxFolderFiles {
				return filepath.SkipAll
			}
			return nil
		})
		slices.SortFunc(found, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
		out = append(out, found...)
	}
	return out
}

// addFiles 加入文件（文件夹会展开；按类型过滤、去重），并在后台准备。
func (p *page) addFiles(paths []string) {
	skipped, added := 0, 0
	for _, path := range expand(paths) {
		if !Supported(path) {
			skipped++
			continue
		}
		if slices.ContainsFunc(p.items, func(it *item) bool { return strings.EqualFold(it.path, path) }) {
			continue
		}
		p.nextID++
		it := &item{id: p.nextID, path: path, name: filepath.Base(path), kind: KindLabel(path),
			orient: p.orient, scale: p.scale}
		for _, s := range p.defaults {
			p.nextID++
			it.addScheme(p.nextID, s)
		}
		p.items = append(p.items, it)
		added++
		go p.prepare(it)
	}
	if p.sel < 0 && len(p.items) > 0 {
		p.sel = 0
	}
	p.status = ""
	if skipped > 0 {
		p.status = fmt.Sprintf("已跳过 %d 个不支持的文件", skipped)
	}
}

// prepare 在后台把文件准备成 PDF（办公文档转换），读出页数并生成缩略图。
func (p *page) prepare(it *item) {
	prep, err := Prepare(context.Background(), it.path)
	var thumb *ui.Bitmap
	if err == nil {
		if img, _, rerr := printing.RenderPage(prep.PDF, 1, 20); rerr == nil {
			thumb = ui.NewBitmap(shrink(img, 120))
		}
	}
	p.later(func() {
		if err != nil {
			it.state, it.msg = stBad, err.Error()
			return
		}
		it.prep, it.thumb, it.state, it.msg = prep, thumb, stReady, ""
		for _, e := range it.schemes {
			e.setSheets(prep.Worksheets)
		}
	})
	p.invalidate()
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
	sel := p.selected()
	it := p.items[from]
	p.items = slices.Delete(p.items, from, from+1)
	p.items = slices.Insert(p.items, to, it)
	p.sel = slices.Index(p.items, sel)
}

func (p *page) remove(i int) {
	if i < 0 || i >= len(p.items) {
		return
	}
	sel := p.selected()
	p.items = slices.Delete(p.items, i, i+1)
	p.sel = slices.Index(p.items, sel)
	if p.sel < 0 && len(p.items) > 0 {
		p.sel = min(i, len(p.items)-1)
	}
}

func (p *page) clear() { p.items, p.sel, p.status = nil, -1, "" }

func (p *page) doneCount() (n int) {
	for _, it := range p.items {
		if it.state == stDone {
			n++
		}
	}
	return n
}

// removeDone 移除已打印的文件，留下失败的与新加的。
func (p *page) removeDone() {
	sel := p.selected()
	p.items = slices.DeleteFunc(p.items, func(it *item) bool { return it.state == stDone })
	p.sel, p.status = slices.Index(p.items, sel), ""
	if p.sel < 0 && len(p.items) > 0 {
		p.sel = 0
	}
}

// printAll 依次打印所有可打印的文件（后台进行，可停止）。
func (p *page) printAll() {
	pr, ok := p.selectedPrinter()
	if !ok || p.busy {
		return
	}
	type task struct {
		it   *item
		doc  Doc
		prep Prepared
	}
	var tasks []task
	for _, it := range p.items {
		if it.printable() {
			it.state, it.msg = stQueued, ""
			tasks = append(tasks, task{it, it.doc(), it.prep})
		}
	}
	if len(tasks) == 0 {
		return
	}
	p.rememberChoices(pr.Name)
	ctx, cancel := context.WithCancel(context.Background())
	p.busy, p.cancel = true, cancel
	p.status = "正在发送到打印机…"
	go func() {
		defer cancel()
		sent, failed := 0, 0
		for _, tk := range tasks {
			if ctx.Err() != nil {
				break
			}
			it := tk.it
			p.later(func() { it.state = stPrinting })
			p.invalidate()
			err := printPrepared(ctx, tk.doc, tk.prep, pr.Name, func(i, n int) {
				if n > 1 {
					msg := fmt.Sprintf(" %d/%d", i+1, n)
					p.later(func() { it.msg = msg })
					p.invalidate()
				}
			})
			p.later(func() {
				if err != nil {
					it.state, it.msg = stFailed, err.Error()
				} else {
					it.state, it.msg = stDone, ""
				}
			})
			if err != nil {
				failed++
			} else {
				sent++
			}
		}
		stopped := ctx.Err() != nil
		p.later(func() {
			p.busy, p.cancel = false, nil
			for _, it := range p.items {
				if it.state == stQueued || it.state == stPrinting {
					it.state, it.msg = stReady, ""
				}
			}
			switch {
			case stopped:
				p.status = fmt.Sprintf("已停止：%d 个文件已发送到打印机", sent)
			case failed > 0:
				p.status = fmt.Sprintf("%d 个文件已发送，%d 个失败（点选查看原因）", sent, failed)
			default:
				p.status = fmt.Sprintf("全部 %d 个文件已发送到「%s」", sent, pr.Name)
			}
		})
		p.invalidate()
	}()
}

// rememberChoices 记住打印机与选中文件的设置，作为下次新文件的默认。
func (p *page) rememberChoices(printer string) {
	_ = settings.Update(func(cfg *settings.Config) {
		cfg.BatchPrinter = printer
		if it := p.selected(); it != nil {
			d := it.doc()
			for i := range d.Schemes {
				d.Schemes[i].Worksheets = nil // 表名只对这个文件有意义
			}
			p.defaults, p.orient, p.scale = d.Schemes, it.orient, it.scale
			cfg.BatchOrient = it.orient
			cfg.BatchScale = max(slices.Index(scaleNames, it.scale), 0)
			if b, err := json.Marshal(d.Schemes); err == nil {
				cfg.BatchSchemes = b
			}
		}
	})
}

// card 是带边框的分组卡片。
func card(c *ui.Context, t *ui.Theme, body func()) ui.Element {
	return ui.Column(c).Padding(12).Gap(10).Radius(10).Border(1, t.Border).Background(t.Surface).Children(body)
}

// optRow 是卡片中的一行：左侧名称 + 右侧控件。
func optRow(c *ui.Context, t *ui.Theme, label string, control func()) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(12).TextColor(t.TextMuted).Width(32).Shrink(0)
		control()
	})
}
