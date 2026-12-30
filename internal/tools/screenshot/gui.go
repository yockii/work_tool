package screenshot

import (
	"encoding/json"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"golang.org/x/image/draw"

	"github.com/yockii/work_tool/internal/appearance"
	"github.com/yockii/work_tool/internal/registry"
	"github.com/yockii/work_tool/internal/settings"
)

// 面板：截图截完留在这里，可以圈重点、加文字。
// 布局：两行工具条、画布、状态栏、历史条。标注是对象、不改原图，
// 与原图一起存在历史目录里，随时可以回来改；关掉「显示标注」就是原图。

// choices 是面板记住的选择，存进设置的 screenshot 一节。
type choices struct {
	AutoCopy   bool `json:"autoCopy"` // 截完自动复制到剪贴板
	Tool       int  `json:"tool"`     // 工具序号：0 选择，1 起对应矩形、椭圆、箭头、文字、马赛克
	Color      int  `json:"color"`    // 调色板序号
	Width      int  `json:"width"`    // 粗细序号
	Size       int  `json:"size"`     // 字号序号
	Block      int  `json:"block"`    // 马赛克块序号
	ShowShapes bool `json:"showShapes"`
}

func defaultChoices() choices {
	return choices{AutoCopy: true, Width: 1, Size: 1, Block: 1, ShowShapes: true}
}

// loadChoices 读出记住的选择；没记过、记坏了、越了界都用默认值兜底。
func loadChoices() choices {
	ch := defaultChoices()
	if raw := loadSettings().Screenshot; len(raw) > 0 {
		if c := ch; json.Unmarshal(raw, &c) == nil {
			ch = c
		}
	}
	if ch.Tool < 0 || ch.Tool > len(kindNames) {
		ch.Tool = 0
	}
	ch.Color = clampInt(ch.Color, 0, len(paletteHex)-1)
	ch.Width = clampInt(ch.Width, 0, len(widths)-1)
	ch.Size = clampInt(ch.Size, 0, len(fontSizes)-1)
	ch.Block = clampInt(ch.Block, 0, len(mosaicBlocks)-1)
	return ch
}

// toolOf 把工具序号换成工具编号（0 为选择，其余为 shapeKind）。
func toolOf(idx int) int {
	if idx <= 0 {
		return toolSelect
	}
	return idx - 1
}

type page struct {
	win   *mygo.Window
	hist  *history
	items []entry // 历史，最新的在前
	cur   *entry  // 当前显示的截图
	doc   *doc
	img   *image.RGBA
	pyr   pyramid

	fit            bool // 还在「适配」状态：舞台大小变了就重新适配
	scale          float64
	ox, oy         float64
	stageX, stageY float32 // 上一帧量到的舞台位置（窗口坐标）
	stageW, stageH float32 // 上一帧量到的舞台尺寸（逻辑单位）
	ds             float64 // 设备像素比

	choices     choices
	lastChoices choices // 上次存盘时的选择：变了才再存
	tool        int     // 当前工具编号（见 toolOf）
	showShapes  bool
	sel         int    // 选中的标注；-1 为无
	note        string // 状态栏里的一句话提示
	hotkey      string // 设置里的截图热键，空状态提示用

	drag       dragKind
	dragPt     image.Point
	dragShape  shape
	dragBefore []shape
	dragHandle int
	panX, panY float32
	texting    bool
	textAt     image.Point
	textDraft  string

	buf *image.RGBA
	bmp *ui.Bitmap
	sig viewSig

	thumbs       map[string]*ui.Bitmap
	thumbPending map[string]bool
	loading      string // 正在后台读入的截图
}

func newPage() *page {
	ch := loadChoices() // 记住的上次选择（没记过就是默认）
	return &page{sel: -1, choices: ch, lastChoices: ch, tool: toolOf(ch.Tool), showShapes: ch.ShowShapes,
		thumbs: map[string]*ui.Bitmap{}, thumbPending: map[string]bool{}}
}

// SetWindow 在工具窗口创建后调用：读历史，显示刚截的那张或最近一张。
func (p *page) SetWindow(w *mygo.Window) {
	p.win = w
	live = p
	p.hist = shotStore()
	p.hotkey = hotkeyLabel()
	p.ds = deviceScale(w)
	p.reload()
	switch {
	case pending != nil:
		e := *pending
		pending = nil
		p.open(e)
	case len(p.items) > 0:
		p.open(p.items[0])
	}
}

// show 显示一张刚截完的图（面板已经开着时由截图流程调用）。
func (p *page) show(e *entry) {
	if p.hist == nil {
		p.hist = shotStore()
	}
	p.reload()
	p.open(*e)
}

func (p *page) curID() string {
	if p.cur != nil {
		return p.cur.ID
	}
	return ""
}

func deviceScale(w *mygo.Window) float64 {
	if w == nil {
		return 1
	}
	if s := float64(mygo.Screen.DisplayMatching(w.Bounds()).ScaleFactor); s > 0 {
		return s
	}
	return 1
}

func hotkeyLabel() string {
	h := loadSettings().Hotkeys[QuickID]
	switch h {
	case "":
		return DefaultHotkey
	case "off":
		return ""
	}
	return h
}

func (p *page) View(c *ui.Context) {
	t := appearance.Apply(c)
	p.keys(c)
	ui.Column(c).Fill().Children(func() {
		p.toolbar(c, t)
		ui.Row(c).Height(1).Background(t.Border)
		p.canvas(c, t)
		ui.Row(c).Height(1).Background(t.Border)
		p.statusBar(c, t)
		if len(p.items) > 0 {
			p.historyStrip(c, t)
		}
	})
}

func (p *page) keys(c *ui.Context) {
	if p.doc == nil {
		return
	}
	c.OnWindowShortcut(ui.Cmd, ui.KeyZ, p.undo)
	c.OnWindowShortcut(ui.Cmd|ui.Shift, ui.KeyZ, p.redo)
	c.OnWindowShortcut(ui.Cmd, ui.KeyY, p.redo)
	c.OnWindowShortcut(ui.Cmd, ui.KeyC, p.copy)
	c.OnWindowShortcut(ui.Cmd, ui.KeyS, p.save)
	c.OnWindowShortcut(0, ui.KeyDelete, p.deleteSel)
	c.OnWindowShortcut(0, ui.KeyBackspace, p.deleteSel)
	c.OnWindowShortcut(0, ui.KeyEscape, func() {
		if p.texting {
			p.texting = false
		} else {
			p.sel = -1
		}
	})
}

// --- 工具条 ---

func (p *page) toolbar(c *ui.Context, t *ui.Theme) {
	hasImg := p.img != nil
	ui.Column(c).Children(func() {
		ui.Row(c).Height(46).Padding(0, 10).Gap(6).AlignItems(ui.Center).Children(func() {
			if ui.PrimaryButton(c.Key("shot"), "截图").Clicked() {
				onMainSoon(func() { startCapture(false) })
			}
			if ui.Button(c.Key("long"), "长截图").Clicked() {
				onMainSoon(func() { startCapture(true) })
			}
			sep(c, t)
			// 加减号用 SVG 图标：+/− 字形可能缺字（img2pdf 踩过）
			zout := ui.Button(c.Key("zoom-out"), "").Width(30).Disabled(!hasImg)
			zout.Children(func() { ui.Icon(c, iconMinus) })
			if zout.Clicked() {
				p.zoomAt(p.stageW/2, p.stageH/2, 1/1.25)
			}
			if ui.Button(c.Key("zoom-pct"), fmt.Sprintf("%d%%", int(p.scale*100+0.5))).Width(58).Disabled(!hasImg).Clicked() {
				p.zoomAt(p.stageW/2, p.stageH/2, 1/p.scale) // 回到 100%
			}
			zin := ui.Button(c.Key("zoom-in"), "").Width(30).Disabled(!hasImg)
			zin.Children(func() { ui.Icon(c, iconPlus) })
			if zin.Clicked() {
				p.zoomAt(p.stageW/2, p.stageH/2, 1.25)
			}
			if ui.Button(c.Key("fit"), "适配").Disabled(!hasImg).Clicked() {
				p.fitView()
			}
			sep(c, t)
			if ui.Checkbox(c.Key("show"), &p.showShapes, "显示标注").Changed() {
				p.choices.ShowShapes = p.showShapes
				p.persistChoices()
			}
			if ui.Button(c.Key("undo"), "撤销").Disabled(p.doc == nil || len(p.doc.undo) == 0).Clicked() {
				p.undo()
			}
			if ui.Button(c.Key("redo"), "重做").Disabled(p.doc == nil || len(p.doc.redo) == 0).Clicked() {
				p.redo()
			}
			ui.Text(c, "").Grow(1)
			if ui.Button(c.Key("pdf"), "发到图片转 PDF").Disabled(!hasImg).Clicked() {
				p.sendToPDF()
			}
			if ui.Button(c.Key("save"), "保存").Disabled(!hasImg).Clicked() {
				onMainSoon(p.save)
			}
			if ui.Button(c.Key("copy"), "复制").Disabled(!hasImg).Clicked() {
				p.copy()
			}
		})
		ui.Row(c).Height(42).Padding(0, 10).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Segmented(c.Key("tool"), &p.choices.Tool, toolNames()...)
			p.tool = toolOf(p.choices.Tool)
			if p.tool != toolSelect {
				for i, hex := range paletteHex {
					sw := ui.Box(c.Key(fmt.Sprintf("color-%d", i))).Width(18).Height(18).Radius(4).Background(ui.Hex(hex))
					if i == p.choices.Color {
						sw = sw.Border(2, t.Text)
					}
					if sw.Clicked() {
						p.choices.Color = i
					}
				}
			}
			switch p.tool {
			case int(shapeText):
				ui.Text(c, "字号").FontSize(12).TextColor(t.TextMuted)
				ui.Segmented(c.Key("size"), &p.choices.Size, "小", "中", "大")
			case int(shapeMosaic):
				ui.Text(c, "块大小").FontSize(12).TextColor(t.TextMuted)
				ui.Segmented(c.Key("block"), &p.choices.Block, "小", "中", "大")
			case toolSelect:
			default:
				ui.Text(c, "粗细").FontSize(12).TextColor(t.TextMuted)
				ui.Segmented(c.Key("width"), &p.choices.Width, "细", "中", "粗")
			}
			ui.Text(c, "").Grow(1)
			if ui.Button(c.Key("delete"), "删除标注").Disabled(p.sel < 0 || p.doc == nil || p.sel >= len(p.doc.shapes)).Clicked() {
				p.deleteSel()
			}
		})
	})
	// 工具、颜色、粗细这些选择变了才存盘，别每帧都写设置文件
	if p.choices != p.lastChoices {
		p.lastChoices = p.choices
		p.persistChoices()
	}
}

func toolNames() []string {
	return append([]string{"选择"}, kindNames[:]...)
}

func sep(c *ui.Context, t *ui.Theme) {
	ui.Box(c).Width(1).Height(20).Background(t.Border)
}

// --- 画布 ---

func (p *page) canvas(c *ui.Context, t *ui.Theme) {
	area := ui.Box(c).Grow(1).Fill().Background(t.Background).HandleInput(p.stageInput)
	b := area.Bounds()
	if b.W > 0 && b.H > 0 && (b.W != p.stageW || b.H != p.stageH) {
		p.stageX, p.stageY, p.stageW, p.stageH = b.X, b.Y, b.W, b.H
		p.ds = deviceScale(p.win)
		if p.fit {
			p.fitView()
		}
	}
	if p.stageW <= 0 {
		c.After(time.Millisecond) // 第一帧还不知道舞台多大，下一帧再画
	}
	area.Children(func() {
		if p.img == nil {
			p.emptyState(c, t)
			return
		}
		if p.stageW > 0 && p.sig != p.signature() {
			p.compose([4]uint8{t.Background.R, t.Background.G, t.Background.B, 255})
		}
		if p.bmp != nil {
			ui.Image(c, p.bmp).Absolute().Left(0).Top(0).Width(p.stageW).Height(p.stageH)
		}
		p.drawSelection(c, t)
		p.textInput(c)
	})
}

func (p *page) emptyState(c *ui.Context, t *ui.Theme) {
	ui.Column(c).Fill().Center().Gap(8).Children(func() {
		ui.Box(c).Width(56).Height(56).Radius(14).Background(t.Surface).Center().Children(func() {
			ui.Icon(c, iconShot).Width(28).Height(28)
		})
		ui.Text(c, "还没有截图").FontSize(16).Bold().TextColor(t.Text)
		hint := "点上面的「截图」开始"
		if p.hotkey != "" {
			hint = "按 " + p.hotkey + " 或点上面的「截图」开始"
		}
		if p.loading != "" {
			hint = "正在读入…"
		}
		ui.Text(c, hint).FontSize(13).TextColor(t.TextMuted)
	})
}

// drawSelection 给选中的标注画手柄：主题色的小圆点，盖在舞台位图上面。
func (p *page) drawSelection(c *ui.Context, t *ui.Theme) {
	if p.sel < 0 || p.sel >= len(p.doc.shapes) || p.drag == cDragDraw {
		return
	}
	s := p.doc.shapes[p.sel]
	col := ui.Hex(selAccent)
	if s.Kind != shapeArrow && s.Kind != shapeText {
		x0, y0 := p.toStage(s.rect().Min)
		x1, y1 := p.toStage(s.rect().Max)
		w, h := x1-x0, y1-y0
		ui.Box(c).Absolute().Left(x0-1).Top(y0-1).Size(w+2, 1).Background(col)
		ui.Box(c).Absolute().Left(x0-1).Top(y1).Size(w+2, 1).Background(col)
		ui.Box(c).Absolute().Left(x0-1).Top(y0-1).Size(1, h+2).Background(col)
		ui.Box(c).Absolute().Left(x1).Top(y0-1).Size(1, h+2).Background(col)
	}
	for _, h := range shapeHandles(s) {
		x, y := p.toStage(h)
		ui.Box(c).Absolute().Left(x-handleR).Top(y-handleR).Size(2*handleR, 2*handleR).Radius(handleR).
			Background(t.Background).Border(1.5, col)
	}
}

// textInput 是文字工具点下去之后跟在光标处的输入框；Enter 确定，Esc 取消。
func (p *page) textInput(c *ui.Context) {
	if !p.texting {
		return
	}
	x, y := p.toStage(p.textAt)
	px := float32(fontSizes[p.choices.Size]) * float32(p.scale)
	ti := ui.TextInput(c, &p.textDraft).Absolute().Left(x).Top(y).Width(280).FontSize(px).
		Placeholder("输入文字，Enter 确定，Esc 取消").Focus()
	ti.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind != ui.InputKeyDown {
			return false
		}
		switch ev.Key {
		case ui.KeyEnter:
			p.commitText()
		case ui.KeyEscape:
			p.texting = false
		}
		return false
	})
}

func (p *page) commitText() {
	p.texting = false
	s := newShape(shapeText, p.textAt, p.choices)
	s.Text = strings.TrimSpace(p.textDraft)
	p.textDraft = ""
	if s.Text == "" || p.doc == nil {
		return
	}
	p.doc.edit(func(l *[]shape) { *l = append(*l, s) })
	p.sel = len(p.doc.shapes) - 1
	p.choices.Tool = 0 // 画完回到选择工具
	p.tool = toolSelect
	p.persist()
}

// --- 动作 ---

func (p *page) undo() {
	if p.doc != nil && p.doc.Undo() {
		p.sel = -1
		p.persistShapes()
	}
}

func (p *page) redo() {
	if p.doc != nil && p.doc.Redo() {
		p.persistShapes()
	}
}

func (p *page) deleteSel() {
	if p.doc == nil || p.sel < 0 || p.sel >= len(p.doc.shapes) {
		return
	}
	i := p.sel
	p.doc.edit(func(l *[]shape) { *l = append((*l)[:i], (*l)[i+1:]...) })
	p.sel = -1
	p.persistShapes()
}

// copy 把当前效果（含标注，除非关了「显示标注」）复制到剪贴板。
func (p *page) copy() {
	if p.img == nil {
		return
	}
	img, with := p.img, p.showShapes
	shapes := append([]shape(nil), p.doc.shapes...)
	go func() {
		data, err := pngBytes(exportImage(img, shapes, with))
		if err == nil {
			err = mygo.Clipboard.WriteImage(data)
		}
		mygo.RunOnMain(func() {
			if err != nil {
				p.note = "复制失败：" + err.Error()
			} else if with && len(shapes) > 0 {
				p.note = "已复制（带标注）"
			} else {
				p.note = "已复制"
			}
			p.win.Invalidate()
		})
	}()
}

// save 把当前效果存成 PNG。
func (p *page) save() {
	if p.img == nil || p.doc == nil {
		return
	}
	name := "截图.png"
	if p.cur != nil {
		name = "截图-" + p.cur.Time.Format("20060102-150405") + ".png"
	}
	out, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Title:       "保存截图",
		DefaultPath: name,
		Filters:     []mygo.FileFilter{{Name: "PNG 图片", Extensions: []string{"png"}}},
	})
	if err != nil || out == "" {
		return
	}
	if filepath.Ext(out) == "" {
		out += ".png"
	}
	data, err := pngBytes(exportImage(p.img, p.doc.shapes, p.showShapes))
	if err != nil {
		mygo.Dialog.Error("截图", "保存失败："+err.Error())
		return
	}
	if err := os.WriteFile(out, data, 0o644); err != nil {
		mygo.Dialog.Error("截图", "保存失败："+err.Error())
	}
}

// sendToPDF 把当前效果导出成临时 PNG，交给图片转 PDF 工具。
func (p *page) sendToPDF() {
	if p.img == nil || p.doc == nil || registry.Hooks.OpenToolWithFiles == nil {
		return
	}
	img, with := p.img, p.showShapes
	shapes := append([]shape(nil), p.doc.shapes...)
	go func() {
		data, err := pngBytes(exportImage(img, shapes, with))
		if err != nil {
			return
		}
		f, err := os.CreateTemp("", "work-tool-shot-*.png")
		if err != nil {
			return
		}
		_, err = f.Write(data)
		f.Close()
		if err != nil {
			return
		}
		path := f.Name()
		mygo.RunOnMain(func() { registry.Hooks.OpenToolWithFiles("img2pdf", []string{path}) })
	}()
}

// persist 记住面板的选择，并把当前截图的标注存盘（有改动时）。
func (p *page) persist() {
	p.persistChoices()
	p.persistShapes()
}

func (p *page) persistChoices() {
	p.choices.ShowShapes = p.showShapes
	p.lastChoices = p.choices
	if raw, err := json.Marshal(p.choices); err == nil {
		_ = updateSettings(func(cfg *settings.Config) { cfg.Screenshot = raw })
	}
}

func (p *page) persistShapes() {
	if p.doc == nil || p.cur == nil || p.hist == nil || !p.doc.Dirty() {
		return
	}
	if p.hist.saveShapes(p.cur.ID, p.doc.shapes) == nil {
		p.doc.saved = p.doc.version
	}
}

// --- 状态栏、历史条 ---

func (p *page) statusBar(c *ui.Context, t *ui.Theme) {
	left, right := "", ""
	if p.img != nil && p.cur != nil {
		left = fmt.Sprintf("%d × %d · %s · %s · %d 个标注 · %d%%",
			p.img.Rect.Dx(), p.img.Rect.Dy(), p.cur.Time.Format("2006-01-02 15:04"), p.cur.Kind,
			len(p.doc.shapes), int(p.scale*100+0.5))
		right = p.toolHint()
	} else if p.loading != "" {
		left = "正在读入…"
	}
	if p.note != "" {
		if left != "" {
			left += " · "
		}
		left += p.note
	}
	ui.Row(c).Height(26).Padding(0, 10).AlignItems(ui.Center).Children(func() {
		ui.Text(c, left).FontSize(12).TextColor(t.TextMuted)
		ui.Text(c, "").Grow(1)
		ui.Text(c, right).FontSize(12).TextColor(t.TextMuted)
	})
}

func (p *page) toolHint() string {
	switch p.tool {
	case toolSelect:
		return "滚轮缩放 · 拖动平移 · 点标注可移动、拖角改大小 · Delete 删除"
	case int(shapeText):
		return "在图上点一下输入文字 · Enter 确定 · Esc 取消"
	case toolSelect - 1:
		return ""
	}
	return "在图上拖出" + kindNames[p.tool] + " · 滚轮缩放 · 右键拖动平移"
}

const thumbH = 48 // 历史条缩略图的高度（逻辑单位）
const thumbLoadLimit = 60

func (p *page) historyStrip(c *ui.Context, t *ui.Theme) {
	// 先给列表拍个快照：卡片的右键菜单在这一帧的构建里就会执行「删除」，p.items 随之变短，
	// 循环若按旧次数去索引新切片就越界（用户实测一点删除就崩）。
	items := p.items
	ui.Row(c).Height(thumbH+20).Padding(0, 10).Children(func() {
		ui.ScrollHorizontal(c).Fill().Children(func() {
			ui.Row(c).Fill().AlignItems(ui.Center).Gap(6).Children(func() {
				for i := range items {
					p.thumbBox(c, t, &items[i], i < thumbLoadLimit)
				}
			})
		})
	})
}

func (p *page) thumbBox(c *ui.Context, t *ui.Theme, e *entry, load bool) {
	box := ui.Box(c.Key("hist-"+e.ID)).Height(thumbH+8).Padding(0, 4).Radius(6).Background(t.Surface).Border(1, t.Border)
	current := p.cur != nil && p.cur.ID == e.ID
	if current {
		box = box.Border(2, t.Accent)
	}
	box.ContextMenu(func(m *ui.Menu) {
		if m.Item("复制").Chosen() {
			p.copyEntry(*e)
		}
		if m.Item("保存…").Chosen() {
			p.saveEntry(*e)
		}
		if m.Item("打开所在文件夹").Chosen() {
			revealFile(p.hist.imagePath(e.ID))
		}
		m.Separator()
		if m.Item("删除").Danger().Chosen() {
			onMainSoon(func() { p.remove(*e) }) // 删在下一轮：别在这一帧的构建里改列表
		}
	})
	box.Children(func() {
		bmp := p.thumbs[e.ID]
		if bmp == nil {
			ui.Box(c).Width(thumbH * 4 / 3).Height(thumbH).Radius(3).Background(t.SurfaceHover)
			if load {
				p.ensureThumb(e)
			}
		} else {
			ui.Image(c, bmp).Height(thumbH)
		}
	})
	if box.Clicked() {
		p.open(*e)
	}
}

// ensureThumb 在后台读出缩略图；每个只排一次。
func (p *page) ensureThumb(e *entry) {
	if p.thumbs[e.ID] != nil || p.thumbPending[e.ID] || p.hist == nil {
		return
	}
	p.thumbPending[e.ID] = true
	h, id := p.hist, e.ID
	go func() {
		var bmp *ui.Bitmap
		if img, err := h.image(entry{ID: id}); err == nil {
			bmp = ui.NewBitmap(thumbOf(img, thumbH*2))
		}
		mygo.RunOnMain(func() {
			delete(p.thumbPending, id)
			if bmp != nil {
				p.thumbs[id] = bmp
			}
			p.invalidate()
		})
	}()
}

func (p *page) invalidate() {
	if p.win != nil {
		p.win.Invalidate()
	}
}

// thumbOf 把图缩成高 h 像素的缩略图（保持长宽比）。
func thumbOf(src *image.RGBA, h int) *image.RGBA {
	w := max(1, src.Rect.Dx()*h/max(1, src.Rect.Dy()))
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.BiLinear.Scale(out, out.Bounds(), src, src.Bounds(), draw.Src, nil)
	return out
}

// reload 重读历史列表。
func (p *page) reload() {
	p.items = p.hist.list()
	for i := range p.items {
		if i < thumbLoadLimit {
			p.ensureThumb(&p.items[i])
		}
	}
}

// open 显示历史里的一张：图在后台读，读完换上。
func (p *page) open(e entry) {
	if p.loading == e.ID || (p.cur != nil && p.cur.ID == e.ID && p.img != nil) {
		return
	}
	p.persistShapes() // 换图前把上一张的标注存盘
	p.loading = e.ID
	h := p.hist
	go func() {
		img, err := h.image(e)
		if err != nil {
			mygo.RunOnMain(func() {
				p.loading = ""
				p.note = "读不出这张截图：" + err.Error()
				p.invalidate()
			})
			return
		}
		shapes := h.loadShapes(e.ID)
		mygo.RunOnMain(func() {
			p.loading = ""
			p.cur = &e
			p.img = img
			p.doc = newDoc(img.Rect.Dx(), img.Rect.Dy())
			p.doc.shapes = shapes
			p.doc.saved = p.doc.version
			p.sel, p.texting, p.drag = -1, false, cDragNone
			p.note = ""
			p.fitView()
			p.invalidate()
		})
	}()
	p.invalidate()
}

func (p *page) remove(e entry) {
	wasCur := p.cur != nil && p.cur.ID == e.ID
	p.hist.remove(e.ID)
	delete(p.thumbs, e.ID)
	if wasCur {
		p.cur, p.img, p.doc, p.sel = nil, nil, nil, -1
	}
	p.reload()
	if wasCur && len(p.items) > 0 {
		p.open(p.items[0])
	}
	p.invalidate()
}

// copyEntry 把历史里的某张原图（带它的标注）复制到剪贴板。
func (p *page) copyEntry(e entry) {
	go func() {
		img, err := p.hist.image(e)
		if err == nil {
			var data []byte
			data, err = pngBytes(exportImage(img, p.hist.loadShapes(e.ID), true))
			if err == nil {
				err = mygo.Clipboard.WriteImage(data)
			}
		}
		mygo.RunOnMain(func() {
			if err != nil {
				p.note = "复制失败：" + err.Error()
			} else {
				p.note = "已复制"
			}
			p.invalidate()
		})
	}()
}

func (p *page) saveEntry(e entry) {
	out, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Title:       "保存截图",
		DefaultPath: "截图-" + e.Time.Format("20060102-150405") + ".png",
		Filters:     []mygo.FileFilter{{Name: "PNG 图片", Extensions: []string{"png"}}},
	})
	if err != nil || out == "" {
		return
	}
	if filepath.Ext(out) == "" {
		out += ".png"
	}
	go func() {
		img, err := p.hist.image(e)
		if err == nil {
			var data []byte
			data, err = pngBytes(exportImage(img, p.hist.loadShapes(e.ID), true))
			if err == nil {
				err = os.WriteFile(out, data, 0o644)
			}
		}
		if err != nil {
			mygo.RunOnMain(func() { mygo.Dialog.Error("截图", "保存失败："+err.Error()) })
		}
	}()
}

// 设置的读写经变量注入，测试时不碰用户真正的设置文件。
var (
	loadSettings   = settings.Load
	updateSettings = settings.Update
)
