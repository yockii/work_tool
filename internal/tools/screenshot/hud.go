package screenshot

import (
	"fmt"
	"image"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/appearance"
	"github.com/yockii/work_tool/internal/screencap"
)

// 长截图进行中的三个小件：选区边框、状态条、完成提示。
// 都是普通的不透明窗口，不用透明窗口也不用内容保护——那两样在 MyGo（DirectComposition
// 合成）的窗口上是否可靠没法在这台机器上自动验证，所以设计成根本不需要它们：
// 边框贴在截取区域外侧，状态条摆在区域外的空地，截到的画面里自然没有它们。

const (
	hudW = 600 // 状态条的尺寸（逻辑单位）
	hudH = 68

	borderPx  = 4                       // 选区边框的粗细（逻辑单位）
	toastTime = 2400 * time.Millisecond // 完成提示停留的时间
)

// --- 选区边框 ---

// border 是长截图进行中的选区边框：四条贴在选区外侧的细窗口，强调色填满。
// 不接收鼠标，不影响用户操作。
type border struct {
	wins [4]*mygo.Window
}

// borderRects 返回上、下、左、右四条边框的位置：紧贴选区外侧（逻辑坐标，选区所在那层内）。
func borderRects(lr image.Rectangle) [4]mygo.Rectangle {
	return [4]mygo.Rectangle{
		{X: lr.Min.X - borderPx, Y: lr.Min.Y - borderPx, Width: lr.Dx() + 2*borderPx, Height: borderPx},
		{X: lr.Min.X - borderPx, Y: lr.Max.Y, Width: lr.Dx() + 2*borderPx, Height: borderPx},
		{X: lr.Min.X - borderPx, Y: lr.Min.Y, Width: borderPx, Height: lr.Dy()},
		{X: lr.Max.X, Y: lr.Min.Y, Width: borderPx, Height: lr.Dy()},
	}
}

func newBorder(s *session) (b border) {
	o := s.active
	if o == nil || o.win == nil {
		return b
	}
	col := ui.Hex(selAccent)
	for i, r := range borderRects(o.toLocal(s.sel)) {
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:             "滚动截图边框",
			X:                 o.disp.Bounds.X + r.X,
			Y:                 o.disp.Bounds.Y + r.Y,
			Width:             r.Width,
			Height:            r.Height,
			Frameless:         true,
			AlwaysOnTop:       true,
			SkipTaskbar:       true,
			DisableResize:     true,
			DisableMove:       true,
			DisableShadow:     true,
			IgnoreMouseEvents: true,
			Content: ui.View(func(c *ui.Context) {
				ui.Box(c).Fill().Background(col)
			}),
		})
		if win == nil {
			continue
		}
		if h := win.NativeHandle(); h != 0 {
			screencap.PolishOverlay(h) // 几像素高的窗口不要圆角
		}
		b.wins[i] = win
	}
	return b
}

func (b *border) close() {
	for i, w := range b.wins {
		if w != nil {
			w.Close()
			b.wins[i] = nil
		}
	}
}

// --- 状态条 ---

// 长截图的状态条：一小片置顶的窗口，告诉用户正在滚动、拼了多少、怎么结束，
// 画面跳变暂停、目标不响应滚轮时也在这里给出选择。
type hud struct {
	s    *session
	win  *mygo.Window
	mu   sync.Mutex
	prog scrollProgress // 循环报上来的最近一次进展
}

// newHUD 给进行中的长截图弹一条状态条，摆在选区外的空地上。
func newHUD(s *session) *hud {
	h := &hud{s: s}
	r, overlaps := hudPlace(s)
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:         "滚动截图",
		X:             r.X,
		Y:             r.Y,
		Width:         r.Width,
		Height:        r.Height,
		Frameless:     true,
		AlwaysOnTop:   true,
		SkipTaskbar:   true,
		DisableResize: true,
		DisableMove:   true,
		DisableShadow: true,
		Content:       ui.View(h.view),
	})
	if win == nil {
		return h
	}
	h.win = win
	if overlaps {
		// 实在没地方、只能盖在选区上：开内容保护尽力一搏（这块的可靠性没验证过）
		win.SetContentProtection(true)
	}
	win.Show()
	win.Focus()
	return h
}

// hudPlace 算状态条摆在哪：选区下方的空地，没有就上方，再没有就别的显示器，
// 都不行才盖在选区底部（此时 overlaps 为 true）。
func hudPlace(s *session) (r mygo.Rectangle, overlaps bool) {
	r = mygo.Rectangle{X: 100, Y: 100, Width: hudW, Height: hudH}
	o := s.active
	if o == nil {
		return r, false
	}
	lr := o.toLocal(s.sel)
	d := o.disp.Bounds
	x := d.X + clampInt(lr.Min.X+lr.Dx()/2-hudW/2, uiMargin, max(d.Width-uiMargin-hudW, uiMargin))
	for _, y := range []int{lr.Max.Y + uiGap, lr.Min.Y - uiGap - hudH} {
		if y >= uiMargin && y+hudH <= d.Height-uiMargin {
			return mygo.Rectangle{X: x, Y: d.Y + y, Width: hudW, Height: hudH}, false
		}
	}
	for _, other := range s.overlays {
		if other == o {
			continue
		}
		wa := other.disp.WorkArea
		if wa.Width >= hudW+2*uiMargin && wa.Height >= hudH+2*uiMargin {
			return mygo.Rectangle{X: wa.X + (wa.Width-hudW)/2, Y: wa.Y + (wa.Height-hudH)/2, Width: hudW, Height: hudH}, false
		}
	}
	y := max(lr.Max.Y-hudH-uiGap, uiMargin)
	return mygo.Rectangle{X: x, Y: d.Y + y, Width: hudW, Height: hudH}, true
}

// set 记下循环报来的进展并重画；在后台 goroutine 里调。
func (h *hud) set(p scrollProgress) {
	h.mu.Lock()
	h.prog = p
	h.mu.Unlock()
	if h.win != nil {
		h.win.Invalidate()
	}
}

func (h *hud) close() {
	if h == nil {
		return
	}
	if h.win != nil {
		h.win.Close()
		h.win = nil
	}
}

// hudState 是状态条显示的四种情形。
type hudState int

const (
	hudAuto    hudState = iota // 自动滚动中
	hudManual                  // 手动滚动中
	hudPaused                  // 画面变化对不上位，暂停等决定
	hudStalled                 // 目标窗口不响应滚轮
)

func (h *hud) state() (hudState, scrollProgress) {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.prog
	if h.s.state == pickStalled {
		return hudStalled, p
	}
	if p.Paused {
		return hudPaused, p
	}
	if h.s.manual {
		return hudManual, p
	}
	return hudAuto, p
}

func (h *hud) view(c *ui.Context) {
	t := appearance.ApplyLocal(c)
	c.Root().Background(t.Surface) // 不透明窗口：整条就是一张卡片
	h.keys(c)
	st, p := h.state()
	title, detail := hudText(st, p, h.s.scrollErr)
	dot := ui.Hex(selAccent)
	if st == hudPaused || st == hudStalled {
		dot = t.Warning
	}
	ui.Row(c).Fill().AlignItems(ui.Center).Gap(12).Padding(10, 14).
		Border(1, t.Border).Children(func() {
		ui.Box(c).Size(10, 10).Radius(5).Background(dot).Shrink(0)
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			ui.Text(c, title).FontSize(14).Bold().TextColor(t.Text)
			ui.Text(c, detail).FontSize(12).TextColor(t.TextMuted)
		})
		h.buttons(c, st)
	})
}

func hudText(st hudState, p scrollProgress, wheelErr error) (title, detail string) {
	switch st {
	case hudPaused:
		return "画面变化对不上位，已暂停", fmt.Sprintf("「继续」会从当前画面接着截 · 已拼接 %d 屏", p.Frames)
	case hudStalled:
		if wheelErr != nil {
			return "滚轮发不出去", wheelErr.Error() + " · 可改用手动滚动：你自己滚，工具只管拼接 · Esc 取消"
		}
		return "目标窗口没有响应滚轮", "先把要滚的窗口点到前台再试；或改用手动滚动：你自己滚，工具只管拼接 · Esc 取消"
	}
	if p.Settling > 0 { // 网页的下拉动画、懒加载要跳一两秒：说一声是在等，不是卡住了
		return "页面还在变化，等它停稳再截", fmt.Sprintf("已等 %.1f 秒 · 已拼接 %d 屏 · 请勿操作鼠标键盘", p.Settling.Seconds(), p.Frames)
	}
	if st == hudManual {
		return "请自己向下滚动，滚到底后按 Enter 完成", fmt.Sprintf("已拼接 %d 屏 · 高 %d px", p.Frames, p.Height)
	}
	return "正在滚动截图，请勿操作鼠标键盘", fmt.Sprintf("已拼接 %d 屏 · 高 %d px", p.Frames, p.Height)
}

func (h *hud) buttons(c *ui.Context, st hudState) {
	s := h.s
	if st == hudStalled {
		if ui.PrimaryButton(c.Key("hud-manual"), "手动滚动").Clicked() {
			onMainSoon(func() { s.startScroll(true) })
		}
		if ui.Button(c.Key("hud-cancel"), "取消 Esc").Clicked() {
			onMainSoon(s.close)
		}
		return
	}
	if st == hudPaused {
		if ui.PrimaryButton(c.Key("hud-resume"), "继续").Clicked() {
			s.resumeScroll()
		}
	} else {
		label := "手动 M"
		if st == hudManual {
			label = "自动 M"
		}
		if ui.Button(c.Key("hud-mode"), label).Clicked() {
			s.toggleManual()
		}
	}
	if ui.Button(c.Key("hud-done"), "完成 ⏎").Clicked() {
		s.finishScroll()
	}
	if ui.Button(c.Key("hud-cancel"), "取消 Esc").Clicked() {
		s.cancelScroll()
	}
}

func (h *hud) keys(c *ui.Context) {
	s := h.s
	if s.state == pickStalled {
		c.OnWindowShortcut(0, ui.KeyEscape, func() { onMainSoon(s.close) })
		c.OnWindowShortcut(0, ui.KeyEnter, func() { onMainSoon(func() { s.startScroll(true) }) })
		c.OnWindowShortcut(0, ui.KeyM, func() { onMainSoon(func() { s.startScroll(true) }) })
		return
	}
	c.OnWindowShortcut(0, ui.KeyEscape, s.cancelScroll)
	c.OnWindowShortcut(0, ui.KeyEnter, s.finishScroll)
	c.OnWindowShortcut(0, ui.KeyM, s.toggleManual)
}

// --- 完成提示 ---

// showToast 在显示器右下角短暂显示一句提示。不接收鼠标。
func showToast(text string, disp mygo.Display) {
	w := clampInt(28+13*utf8.RuneCountInString(text), 160, 460)
	h := 44
	wa := disp.WorkArea
	if wa.Width <= 0 {
		wa = disp.Bounds
	}
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:             "截图",
		X:                 wa.X + wa.Width - w - 24,
		Y:                 wa.Y + wa.Height - h - 24,
		Width:             w,
		Height:            h,
		Frameless:         true,
		AlwaysOnTop:       true,
		SkipTaskbar:       true,
		DisableResize:     true,
		DisableMove:       true,
		DisableShadow:     true,
		IgnoreMouseEvents: true,
		Content: ui.View(func(c *ui.Context) {
			t := appearance.ApplyLocal(c)
			c.Root().Background(t.Surface)
			ui.Box(c).Fill().Center().Children(func() {
				ui.Text(c, text).FontSize(13).TextColor(t.Text)
			})
		}),
	})
	if win == nil {
		return
	}
	win.Show()
	time.AfterFunc(toastTime, func() { mygo.RunOnMain(win.Close) })
}
