package screenshot

import (
	"fmt"
	"image"
	"strconv"
	"sync"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/appearance"
	"github.com/yockii/work_tool/internal/screencap"
)

// 「选一个窗口来截」：覆盖层上按 Tab 弹出的小窗。把所有打开的窗口列成带缩略图的格子——
// 被别的窗口挡住的也在，不用在屏幕上点得到它——点一个就截它自己的画面。
// 缩略图就是后台取的窗口画面，在后台逐个取（PrintWindow 一个要几十毫秒），先出标题、后出图。

const (
	pickCardW = 200.0 // 卡片最小宽度（逻辑单位）
	pickRowH  = 150.0 // 一行的高度：缩略图 + 标题
	pickHeadH = 52.0  // 标题栏
	pickPad   = 16.0

	pickMaxW  = 880 // 小窗的最大尺寸（逻辑单位）
	pickMaxH  = 560
	pickLimit = 60 // 最多列这么多窗口
	pickMinW  = 120
	pickMinH  = 80 // 比这还小的窗口不列（托盘、悬浮小件）
)

var runOnMain = mygo.RunOnMain // 测试换成直接调用

type pickerItem struct {
	w     screencap.Window
	thumb *ui.Bitmap // 窗口画面的缩略图；后台取，取到前为 nil
	fail  bool       // 缩略图取不到
}

type windowPicker struct {
	items   []pickerItem
	grid    ui.GridState
	sel     int // 格子里选中的那个；-1 为没有
	mu      sync.Mutex
	closed  bool
	busy    string                              // 正在截的窗口标题；空 = 没在截
	note    string                              // 截不到时的说明
	hovered int                                 // 这一帧光标所在的卡片的序号；-1 为不在卡片上
	onPick  func(screencap.Window, *image.RGBA) // 截到了，在主线程调；关掉不选就不调
	onClose func()                              // 小窗关掉（没选）时调，主线程
	win     *mygo.Window
}

// pickableWindows 列出可以选的窗口：从上层到下层，太小的不要，最多 pickLimit 个。
func pickableWindows() []screencap.Window {
	var out []screencap.Window
	for _, w := range listWindows() {
		if w.Bounds.Dx() < pickMinW || w.Bounds.Dy() < pickMinH {
			continue
		}
		out = append(out, w)
		if len(out) >= pickLimit {
			break
		}
	}
	return out
}

func newWindowPicker(ws []screencap.Window) *windowPicker {
	p := &windowPicker{sel: -1}
	for _, w := range ws {
		p.items = append(p.items, pickerItem{w: w})
	}
	p.grid.Key = func(i int) any { return p.items[i].w.Handle }
	p.grid.Selected = &p.sel
	p.grid.Label = func(i int) string { return p.items[i].w.Title }
	return p
}

// pickSize 算小窗多大：按 4 列估行数，窗口少就矮，多了在格子里滚。
// 高度 = 标题栏 52 + 上下留白 32 + 行数 × (行高 150 + 间距 8)。
func pickSize(n int) (w, h int) {
	rows := max(1, (n+3)/4)
	return pickMaxW, min(pickMaxH, 52+32+rows*158)
}

// show 开窗，摆在显示器工作区正中。
func (p *windowPicker) show(disp mygo.Display) {
	wa := disp.WorkArea
	if wa.Width <= 0 || wa.Height <= 0 {
		wa = disp.Bounds
	}
	w, h := pickSize(len(p.items))
	w = max(320, min(w, wa.Width-32))
	h = max(200, min(h, wa.Height-32))
	p.win = mygo.NewWindow(mygo.WindowOptions{
		Title:         "选择要截取的窗口",
		X:             wa.X + (wa.Width-w)/2,
		Y:             wa.Y + (wa.Height-h)/2,
		Width:         w,
		Height:        h,
		Frameless:     true,
		AlwaysOnTop:   true,
		SkipTaskbar:   true,
		DisableResize: true,
		DisableMove:   true,
		DisableShadow: true,
		Content:       ui.View(p.view),
	})
	if p.win == nil {
		return
	}
	p.win.Show()
	p.win.Focus()
	go p.loadThumbs()
}

// loadThumbs 逐个取窗口画面做缩略图；小窗关了就停。items 只在主线程改。
func (p *windowPicker) loadThumbs() {
	for i := range p.items {
		if p.isClosed() {
			return
		}
		img, err := captureWindow(p.items[i].w.Handle)
		var bmp *ui.Bitmap
		if err == nil && img != nil {
			bmp = ui.NewBitmap(thumbOf(img, 200))
		}
		runOnMain(func() {
			if p.closed {
				return
			}
			p.items[i].thumb, p.items[i].fail = bmp, bmp == nil
			p.invalidate()
		})
	}
}

func (p *windowPicker) isClosed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closed
}

func (p *windowPicker) close() {
	if p.isClosed() {
		return
	}
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	if p.win != nil {
		p.win.Close()
		p.win = nil
	}
	if p.onClose != nil {
		p.onClose()
	}
}

func (p *windowPicker) invalidate() {
	if p.win != nil {
		p.win.Invalidate()
	}
}

// pick 截第 i 个窗口：画面在后台取（PrintWindow 可能要等两秒），取到了交给 onPick。
// 取不到就留在小窗里说明原因，不退回屏幕快照——快照上那一块可能是挡它的别的窗口。
func (p *windowPicker) pick(i int) {
	if i < 0 || i >= len(p.items) || p.busy != "" || p.isClosed() {
		return
	}
	w := p.items[i].w
	p.busy, p.note = w.Title, ""
	p.invalidate()
	go func() {
		img, _, err := ownPicture(w)
		runOnMain(func() {
			if p.closed {
				return
			}
			p.busy = ""
			if err != nil {
				p.note = fmt.Sprintf("「%s」的画面取不到：%v", clipTitle(w.Title, 16), err)
				p.invalidate()
				return
			}
			p.close()
			if p.onPick != nil {
				p.onPick(w, img)
			}
		})
	}()
}

func (p *windowPicker) view(c *ui.Context) {
	t := appearance.ApplyLocal(c)
	c.Root().Background(t.Surface)
	c.OnWindowShortcut(0, ui.KeyEscape, p.close)
	ui.Column(c).Fill().Padding(pickPad/2, pickPad).Gap(10).Children(func() {
		p.header(c, t)
		if p.note != "" {
			ui.Text(c, p.note).FontSize(12).TextColor(t.Warning).MaxLines(2)
		}
		p.gridArea(c, t)
	})
}

func (p *windowPicker) header(c *ui.Context, t *ui.Theme) {
	hint := "点一个就截它自己的画面，被挡住的也行 · 方向键选、Enter 确定 · Esc 返回"
	if p.busy != "" {
		hint = "正在截取「" + clipTitle(p.busy, 16) + "」…"
	}
	ui.Row(c).Height(pickHeadH).AlignItems(ui.Center).Gap(12).Children(func() {
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			ui.Text(c, "选择要截取的窗口").FontSize(15).Bold().TextColor(t.Text)
			ui.Text(c, hint).FontSize(12).TextColor(t.TextMuted)
		})
		if ui.Button(c.Key("pick-back"), "返回 Esc").Clicked() {
			p.close()
		}
	})
}

func (p *windowPicker) gridArea(c *ui.Context, t *ui.Theme) {
	if len(p.items) == 0 {
		ui.Box(c).Grow(1).Center().Children(func() {
			ui.Text(c, "没有可以截的窗口").FontSize(13).TextColor(t.TextMuted)
		})
		return
	}
	// 格子把每张卡片包成一格，按下的事件归格子（点击不冒泡），卡片自己的 Clicked 收不到；
	// 格子的 PressedInside 不抢指针、只报「在它里面按下过」，配合「光标在哪张卡片上」认单击。
	// Enter 与双击由格子报 Submitted；小窗一开就把键盘焦点给格子，方向键立刻能用。
	p.hovered = -1
	g := ui.GridView(c, &p.grid, len(p.items), pickCardW, pickRowH, func(i int) { p.card(c, t, i) }).Grow(1).AutoFocus()
	switch {
	case g.PressedInside() && p.hovered >= 0: // 按在某张卡片上：单击就截
		p.pick(p.hovered)
	case g.Submitted() && p.sel >= 0: // Enter 或双击
		p.pick(p.sel)
	}
}

// card 是一个窗口：缩略图 + 标题 + 尺寸。单击就截。
func (p *windowPicker) card(c *ui.Context, t *ui.Theme, i int) {
	it := &p.items[i]
	title := it.w.Title
	if title == "" {
		title = "（无标题）"
	}
	card := ui.Box(c.Key("pick-" + strconv.FormatUint(uint64(it.w.Handle), 10))).Fill().
		Radius(8).Background(t.Surface).Padding(6)
	if card.Hovered() || p.sel == i {
		card.Border(1, ui.Hex(selAccent))
	} else {
		card.Border(1, t.Border)
	}
	if card.Hovered() {
		p.hovered = i
	}
	card.Children(func() {
		ui.Box(c).Height(96).Radius(4).Background(t.Background).Center().Children(func() {
			switch {
			case it.thumb != nil:
				ui.Image(c, it.thumb).Fit(ui.Contain).Width(176).Height(92)
			case it.fail:
				ui.Text(c, "画面取不到").FontSize(12).TextColor(t.TextMuted)
			default:
				ui.Text(c, "正在取画面…").FontSize(12).TextColor(t.TextMuted)
			}
		})
		ui.Text(c, clipTitle(title, 22)).FontSize(12).TextColor(t.Text)
		ui.Text(c, fmt.Sprintf("%d × %d", it.w.Bounds.Dx(), it.w.Bounds.Dy())).FontSize(11).TextColor(t.TextMuted)
	})
}

// clipTitle 把标题截到 n 个字以内，长了加省略号。
func clipTitle(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}
