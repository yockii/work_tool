package screenshot

import (
	"errors"
	"fmt"
	"image"
	"math"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/appearance"
	"github.com/yockii/work_tool/internal/screencap"
)

// 截图时的覆盖层：每台显示器盖一层，上面是压暗的屏幕快照，用户在上面拖出选区。
// 覆盖层开了内容保护，截到的画面里没有它自己；长截图进行中，选区所在的那层
// 放掉鼠标（SetIgnoreMouseEvents），让滚轮落到下面的目标窗口上。
// 选区用物理像素记（虚拟桌面坐标），各覆盖层自己换算成逻辑坐标去画。

// 系统调用经变量注入，测试时换成假实现。
var (
	windowAt  = screencap.WindowAt
	cursorPos = screencap.Cursor
)

const (
	countdown = 3 * time.Second // 长截图开始前的倒计时

	uiMargin = 8 // 各种提示盒子离屏幕边、离选区的距离（逻辑单位）
	uiGap    = 10

	toolbarW = 340 // 选区下方工具条的尺寸（逻辑单位）
	toolbarH = 48
	labelH   = 26 // 尺寸标签
	hintBarH = 44 // 顶部操作提示那一行

	handleSize   = 12.0 // 手柄边长（逻辑单位）
	handleHitDIP = 8    // 手柄的命中半径（逻辑单位）

	selAccent = "#2F7CF6"
)

// pickState 是一次截图走到哪一步了。
type pickState int

const (
	pickSelect    pickState = iota // 选区中（可能已经拖出了选区）
	pickCountdown                  // 长截图前的倒计时
	pickScrolling                  // 长截图进行中
	pickStalled                    // 目标窗口不响应滚轮，等用户决定
)

type dragMode int

const (
	dragNone   dragMode = iota
	dragNew             // 拖出新选区
	dragMove            // 移动选区
	dragResize          // 拖手柄改大小
)

// session 是一次进行中的截图：从覆盖层出现到结束。
type session struct {
	long     bool            // 为长截图而选区
	state    pickState       // 当前阶段
	restore  func()          // 恢复本程序窗口
	overlays []*overlay      // 每台显示器一层
	active   *overlay        // 选区所在的覆盖层
	sel      image.Rectangle // 选区；没有选区时为空矩形

	mode   dragMode
	from   image.Point     // 按下处
	anchor image.Rectangle // 按下时的选区
	handle int             // 正在拖的手柄

	hover   *screencap.Window // 光标下的窗口（没有选区时高亮）
	hoverOn *overlay          // 它在哪一层上高亮
	hoverAt image.Point       // 光标最近的位置

	winSel *screencap.Window // 选区是单击选中的整个窗口：截窗口自己的画面，被挡住的部分也有

	picker *windowPicker // 「选择要截取的窗口」的小窗；没开着为 nil

	hud       *hud
	border    border // 长截图进行中的选区边框（贴在区域外侧的细窗口）
	ctrl      *scrollControl
	manual    bool        // 长截图用手动滚动
	scrollErr error       // 发滚轮失败的原因（「不响应」时给用户看）
	cursor0   image.Point // 进长截图前的光标位置
	countEnd  time.Time   // 倒计时结束时刻
}

func (s *session) hasSel() bool { return !s.sel.Empty() }

// press 是在覆盖层 o 上按下了左键。
func (s *session) press(o *overlay, p image.Point) {
	if s.state != pickSelect {
		return
	}
	s.winSel = nil // 选区一经拖动、缩放或重选，就不再等于那个窗口
	s.from, s.anchor, s.handle = p, s.sel, -1
	s.mode = dragNew
	if s.active == o && s.hasSel() {
		if h := handleHit(s.sel, p, hitRadius(o.scale)); h >= 0 {
			s.mode, s.handle = dragResize, h
			return
		}
		if p.In(s.sel) {
			s.mode = dragMove
			return
		}
	}
	s.active = o
	s.sel = image.Rectangle{}
}

// drag 是按着左键移到 p。
func (s *session) drag(o *overlay, p image.Point) {
	b := o.mon.Bounds
	switch s.mode {
	case dragNew:
		s.sel = rectBetween(s.from, p)
	case dragMove:
		// 整个选区跟着走，但不出显示器：位移夹在还留在屏内的范围里
		d := p.Sub(s.from)
		d.X = clampInt(d.X, b.Min.X-s.anchor.Min.X, b.Max.X-s.anchor.Max.X)
		d.Y = clampInt(d.Y, b.Min.Y-s.anchor.Min.Y, b.Max.Y-s.anchor.Max.Y)
		s.sel = fitRect(s.anchor.Add(d), b)
		return
	case dragResize:
		s.sel = resizeSel(s.anchor, s.handle, p)
	default:
		return
	}
	s.sel = fitRect(s.sel, b)
}

// release 是松开了左键。拖出新选区但没拖出大小的，当作单击，选取光标下的窗口。
func (s *session) release(o *overlay, p image.Point) {
	mode := s.mode
	s.mode = dragNone
	if mode == dragNone {
		return
	}
	s.active = o
	if s.sel.Dx() >= minSel(o.scale) && s.sel.Dy() >= minSel(o.scale) {
		s.hover, s.hoverOn = nil, nil
		return
	}
	s.sel = image.Rectangle{}
	if mode != dragNew {
		return
	}
	if w, ok := windowAt(p); ok {
		if r := fitRect(w.Bounds, o.mon.Bounds); r.Dx() >= minSel(o.scale) && r.Dy() >= minSel(o.scale) {
			s.sel = r
			s.winSel = &w
		}
	}
}

func (s *session) clearSel() {
	s.sel = image.Rectangle{}
	s.winSel = nil
	s.hover, s.hoverOn = nil, nil
}

// refresh 让全部覆盖层重画。
func (s *session) refresh() {
	for _, o := range s.overlays {
		if o.win != nil {
			o.win.Invalidate()
		}
	}
}

// cursorLayer 返回光标所在的覆盖层。
func (s *session) cursorLayer() *overlay {
	p := cursorPos()
	for _, o := range s.overlays {
		if p.In(o.mon.Bounds) {
			return o
		}
	}
	return nil
}

// confirm 确认选区：普通截图从整幅快照上裁下选区；长截图先倒计时。
func (s *session) confirm() {
	if !s.hasSel() {
		return
	}
	if s.long {
		s.beginCountdown()
		return
	}
	img, err := s.shot()
	if err != nil {
		s.cancel("截不到屏幕画面，截图已取消。")
		return
	}
	s.finish(img, kindShot, "")
}

// shot 是普通截图的成图：整幅快照上裁下选区。选区是单击选中的整个窗口时，改取窗口
// 自己的画面——被别的窗口挡住的部分也截得到，见 windowImage。
func (s *session) shot() (*image.RGBA, error) {
	o := s.active
	if o == nil || o.full == nil {
		return nil, errors.New("截不到屏幕画面")
	}
	r := s.sel.Sub(o.mon.Bounds.Min).Intersect(o.full.Rect)
	if r.Empty() {
		return nil, errors.New("选区不在屏幕上")
	}
	img := cloneRGBA(o.full.SubImage(r).(*image.RGBA))
	if s.winSel != nil {
		img, _ = windowImage(*s.winSel, img, r.Add(o.mon.Bounds.Min))
	}
	return img, nil
}

// beginCountdown 进入倒计时，到点后开始自动滚动。
func (s *session) beginCountdown() {
	if !s.hasSel() || s.state != pickSelect {
		return
	}
	s.state = pickCountdown
	s.countEnd = now().Add(countdown)
	s.refresh()
}

// startScroll 开始长截图：选区所在的那层整层藏起来（用户直接看底下在滚，我们也没有东西
// 盖在截取区域上），选区边框改由贴在区域外侧的细窗口画，再弹状态条，循环在后台跑。
// 不能在界面的构建或输入处理里直接调（要开窗、关窗），经 onMainSoon 排过去。
func (s *session) startScroll(manual bool) {
	if !s.hasSel() {
		s.close()
		return
	}
	s.manual = manual
	s.state = pickScrolling
	s.cursor0 = cursorPos()
	s.scrollErr = nil
	// 任务栏从来不是要截的内容，半透明的它还每帧随底下的页面微微在变，会搅乱拼接：
	// 滚动的区域夹到显示器工作区里（普通截图不受影响，照用户选的来）
	if o := s.active; o != nil && !o.mon.Work.Empty() {
		if r := s.sel.Intersect(o.mon.Work); !r.Empty() {
			s.sel = r
		}
	}
	var target uintptr
	if w, ok := windowAt(centerOf(s.sel)); ok {
		target = w.Handle
	}
	s.border.close()
	s.border = newBorder(s)
	// 先弹状态条、再藏覆盖层：状态条趁本程序还是前台时拿到焦点，Enter/Esc 才有地方收；
	// 覆盖层一藏，前台就可能是别的程序了
	s.hud.close() // 「不响应」改手动时，换掉之前那条
	s.hud = newHUD(s)
	if o := s.active; o != nil && o.win != nil {
		o.win.Hide()
	}
	s.ctrl = newScrollControl()
	s.ctrl.SetManual(manual)
	screencap.Flush() // 等藏起覆盖层的那一帧合成完，第一帧才截不到它
	screencap.Flush()
	run := newScrollRun(s.sel, target, scrollOptions{}, s.ctrl, s.progress)
	go func() {
		img, stats, why := run.run()
		mygo.RunOnMain(func() { s.scrolled(img, stats, why) })
	}()
	s.refresh()
}

// progress 是循环报上来的进展：记进状态条，由它重画。在后台 goroutine 里调。
func (s *session) progress(p scrollProgress) {
	if h := s.hud; h != nil {
		h.set(p)
	}
}

// scrolled 是循环跑完了。
func (s *session) scrolled(img *image.RGBA, stats stitchStats, why endReason) {
	s.hud.close()
	s.hud = nil
	s.border.close()
	switch why {
	case endCancelled:
		s.close()
	case endFailed:
		s.cancel("截不到屏幕画面，长截图已取消。")
	case endNoRespond:
		// 目标窗口不理滚轮：把覆盖层放回来，让用户改用手动滚动或取消
		s.state = pickStalled
		s.scrollErr = stats.WheelErr
		setCursorPos(s.cursor0)
		s.releaseMouse()
		s.hud = newHUD(s)
		s.refresh()
	default:
		note := fmt.Sprintf("共 %d 屏", stats.Frames)
		if why == endLimit {
			note = fmt.Sprintf("已达长度上限，已自动完成，共 %d 屏", stats.Frames)
		}
		s.finish(img, kindLong, note)
	}
}

func (s *session) finishScroll() {
	if s.ctrl != nil {
		s.ctrl.Finish()
	}
}

func (s *session) cancelScroll() {
	if s.ctrl != nil {
		s.ctrl.Cancel()
	}
}

// toggleManual 在自动滚动与手动滚动之间切换。
func (s *session) toggleManual() {
	if s.ctrl == nil {
		return
	}
	s.manual = !s.ctrl.Manual()
	s.ctrl.SetManual(s.manual)
	if s.hud != nil && s.hud.win != nil {
		s.hud.win.Invalidate()
	}
}

// resumeScroll 是画面变化对不上位而暂停后，选择接着截。
func (s *session) resumeScroll() {
	if s.ctrl != nil {
		s.ctrl.Resume()
	}
}

// releaseMouse 把藏起来的那层覆盖层放回来（「不响应滚轮」时让用户重新选）。
func (s *session) releaseMouse() {
	if o := s.active; o != nil && o.win != nil {
		o.win.Show()
		o.win.Focus()
	}
}

// cancel 放弃这次截图；msg 非空时顺带报个错。收窗口的事排到主线程下一轮做。
func (s *session) cancel(msg string) {
	onMainSoon(func() {
		s.close()
		if msg != "" {
			mygo.Dialog.Error("截图", msg)
		}
	})
}

// close 收起全部覆盖层、边框、状态条与选窗口的小窗，光标与本程序窗口复原。
func (s *session) close() {
	if p := s.picker; p != nil {
		s.picker = nil
		p.close()
	}
	if h := s.hud; h != nil {
		h.close()
		s.hud = nil
	}
	s.border.close()
	scrolling := s.state == pickScrolling || (s.state == pickStalled && s.ctrl != nil)
	for _, o := range s.overlays {
		if o.win != nil {
			o.win.Close()
		}
	}
	s.overlays, s.active = nil, nil
	s.sel = image.Rectangle{}
	if scrolling {
		setCursorPos(s.cursor0) // 滚动时每步都把光标放到区域中央，结束后放回去
	}
	if s.restore != nil {
		s.restore()
		s.restore = nil
	}
	endSession()
}

// onMainSoon 把 fn 排到主线程的下一轮执行：开窗、关窗、改列表这类事不能在界面的构建与
// 输入处理里直接做。是变量，测试换成排队。
var onMainSoon = func(fn func()) { go mygo.RunOnMain(fn) }

// pickWindow 弹出「选择要截取的窗口」的小窗：所有打开的窗口都在列表里，被别的窗口挡住的
// 也选得到，选中的截它自己的画面。在屏幕上点只能点到最上层的窗口，这里是按窗口选。
// 已经开着就把它提到前面。
func (s *session) pickWindow() {
	if s.state != pickSelect {
		return
	}
	if p := s.picker; p != nil {
		if p.win != nil {
			p.win.Show()
			p.win.Focus()
		}
		return
	}
	p := newWindowPicker(pickableWindows())
	p.onPick = func(_ screencap.Window, img *image.RGBA) {
		s.picker = nil
		s.finish(img, kindShot, "")
	}
	p.onClose = func() { s.picker = nil } // 没选，回到覆盖层
	s.picker = p
	p.show(s.cursorDisplay())
}

// cursorDisplay 是光标所在显示器；说不清就主屏。
func (s *session) cursorDisplay() mygo.Display {
	if o := s.cursorLayer(); o != nil {
		return o.disp
	}
	return mygo.Screen.PrimaryDisplay()
}

// --- 选区几何（纯函数，物理像素） ---

// rectBetween 是 a、b 两点围成的矩形，不限方向。
func rectBetween(a, b image.Point) image.Rectangle {
	if a.X > b.X {
		a.X, b.X = b.X, a.X
	}
	if a.Y > b.Y {
		a.Y, b.Y = b.Y, a.Y
	}
	return image.Rect(a.X, a.Y, b.X, b.Y)
}

// fitRect 把 r 夹在 bounds 里，夹没了就返回空矩形。
func fitRect(r, bounds image.Rectangle) image.Rectangle {
	r = r.Intersect(bounds)
	if r.Dx() <= 0 || r.Dy() <= 0 {
		return image.Rectangle{}
	}
	return r
}

// handles 是选区的 8 个手柄：左上、右上、右下、左下四个角，再上、下、左、右四个边中点。
func handles(r image.Rectangle) [8]image.Point {
	cx, cy := (r.Min.X+r.Max.X)/2, (r.Min.Y+r.Max.Y)/2
	return [8]image.Point{
		{r.Min.X, r.Min.Y}, {r.Max.X, r.Min.Y}, {r.Max.X, r.Max.Y}, {r.Min.X, r.Max.Y},
		{cx, r.Min.Y}, {cx, r.Max.Y}, {r.Min.X, cy}, {r.Max.X, cy},
	}
}

var handleCursors = [8]ui.Cursor{
	ui.CursorResizeNWSE, ui.CursorResizeNESW, ui.CursorResizeNWSE, ui.CursorResizeNESW,
	ui.CursorResizeNS, ui.CursorResizeNS, ui.CursorResizeEW, ui.CursorResizeEW,
}

// handleHit 返回 p 落在哪个手柄的 radius 像素内，没有为 -1。
func handleHit(r image.Rectangle, p image.Point, radius int) int {
	for i, h := range handles(r) {
		if absDiff(h.X, p.X) <= radius && absDiff(h.Y, p.Y) <= radius {
			return i
		}
	}
	return -1
}

// resizeSel 是把手柄 handle 拖到 p 之后的选区：手柄所在的边跟着走，其余不动。
func resizeSel(a image.Rectangle, handle int, p image.Point) image.Rectangle {
	l, t, r, b := a.Min.X, a.Min.Y, a.Max.X, a.Max.Y
	switch handle {
	case 0, 3, 6:
		l = p.X
	case 1, 2, 7:
		r = p.X
	}
	switch handle {
	case 0, 1, 4:
		t = p.Y
	case 2, 3, 5:
		b = p.Y
	}
	return rectBetween(image.Pt(l, t), image.Pt(r, b))
}

// minSel 是选区至少要多大（物理像素）才算拖出了选区，不到就当作单击。
func minSel(scale float64) int { return int(math.Round(4 * scale)) }

// hitRadius 是手柄的命中半径（物理像素）。
func hitRadius(scale float64) int { return int(math.Round(handleHitDIP * scale)) }

// --- 提示盒子的摆位（逻辑坐标，纯函数） ---

// placeBox 把 tw×th 的盒子放在选区下方居中，下方放不下就放上方，再出界就贴边。
func placeBox(sel image.Rectangle, tw, th, w, h int) (x, y int) {
	x = clampInt(sel.Min.X+sel.Dx()/2-tw/2, uiMargin, w-uiMargin-tw)
	if y = sel.Max.Y + uiGap; y+th > h-uiMargin {
		y = sel.Min.Y - uiGap - th
	}
	return x, max(y, uiMargin)
}

// placeLabel 把尺寸标签放在选区右下角外，出界就翻到左、上，再不行就放到选区里。
func placeLabel(sel image.Rectangle, lw, lh, w, h int) (x, y int) {
	x, y = sel.Max.X+uiGap, sel.Max.Y+uiGap
	if x+lw > w-uiMargin {
		x = sel.Min.X - uiGap - lw
	}
	if x < uiMargin {
		x = max(sel.Max.X-lw-uiGap, uiMargin)
	}
	if y+lh > h-uiMargin {
		y = sel.Min.Y - uiGap - lh
	}
	if y < uiMargin {
		y = max(sel.Max.Y-lh-uiGap, uiMargin)
	}
	return x, y
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// --- 覆盖层 ---

type overlay struct {
	s       *session
	win     *mygo.Window
	disp    mygo.Display
	mon     screencap.Monitor
	scale   float64 // 物理像素 / 逻辑单位
	full    *image.RGBA
	fullBmp *ui.Bitmap
	dimBmp  *ui.Bitmap
}

// newOverlay 在显示器 d 上建一层隐藏的覆盖层并截下整屏。
func newOverlay(s *session, d mygo.Display) *overlay {
	b := d.Bounds
	o := &overlay{s: s, disp: d, mon: screencap.Monitor{Bounds: physRect(b, d.ScaleFactor), Primary: d.Primary}}
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:         "截图",
		X:             b.X,
		Y:             b.Y,
		Width:         b.Width,
		Height:        b.Height,
		Frameless:     true,
		AlwaysOnTop:   true,
		SkipTaskbar:   true,
		DisableResize: true,
		DisableMove:   true,
		DisableShadow: true,
		Hidden:        true,
		Content:       ui.View(o.view),
	})
	if win == nil {
		return nil
	}
	o.win = win
	if h := win.NativeHandle(); h != 0 {
		screencap.PolishOverlay(h) // 铺满显示器：去圆角、去边框
		if m, ok := screencap.MonitorOf(h); ok {
			o.mon = m
		}
	}
	o.scale = float64(o.mon.Bounds.Dx()) / float64(b.Width)
	if img, err := screencap.Capture(o.mon.Bounds); err == nil {
		o.full = img
		o.fullBmp = ui.NewBitmap(img)
		o.dimBmp = ui.NewBitmap(dimImage(img))
	}
	return o
}

// physRect 把逻辑坐标的矩形按缩放换成物理像素。
func physRect(b mygo.Rectangle, scale float64) image.Rectangle {
	f := func(v int) int { return int(math.Round(float64(v) * scale)) }
	return image.Rect(f(b.X), f(b.Y), f(b.X+b.Width), f(b.Y+b.Height))
}

// dimKeep 是压暗后保留的亮度百分比。
const dimKeep = 55

// dimImage 是压暗的屏幕快照：选区外面盖着它，选区里露出原图。
// 乘法要先转成 int：uint8 乘 55 会回绕，200 变成 248，整张图就成近黑的了。
func dimImage(src *image.RGBA) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, src.Rect.Dx(), src.Rect.Dy()))
	for i, n := 0, len(src.Pix); i < n; i += 4 {
		out.Pix[i] = uint8(int(src.Pix[i]) * dimKeep / 100)
		out.Pix[i+1] = uint8(int(src.Pix[i+1]) * dimKeep / 100)
		out.Pix[i+2] = uint8(int(src.Pix[i+2]) * dimKeep / 100)
		out.Pix[i+3] = 255
	}
	return out
}

func (o *overlay) toPhys(p image.Point) image.Point {
	return image.Pt(
		o.mon.Bounds.Min.X+int(math.Round(float64(p.X)*o.scale)),
		o.mon.Bounds.Min.Y+int(math.Round(float64(p.Y)*o.scale)))
}

// toLocal 把物理像素的矩形换算成本层内的逻辑坐标。
func (o *overlay) toLocal(r image.Rectangle) image.Rectangle {
	f := func(v int) int { return int(math.Round(float64(v) / o.scale)) }
	return image.Rect(f(r.Min.X-o.mon.Bounds.Min.X), f(r.Min.Y-o.mon.Bounds.Min.Y), f(r.Max.X-o.mon.Bounds.Min.X), f(r.Max.Y-o.mon.Bounds.Min.Y))
}

// toScreen 把本层内的逻辑坐标换成屏幕逻辑坐标（mygo 摆窗口用的）。
func (o *overlay) toScreen(p image.Point) image.Point {
	return image.Pt(o.disp.Bounds.X+p.X, o.disp.Bounds.Y+p.Y)
}

func (o *overlay) input(ev ui.InputEvent) bool {
	s := o.s
	p := o.toPhys(image.Pt(int(ev.X), int(ev.Y)))
	switch ev.Kind {
	case ui.InputPointerDown:
		switch ev.Button {
		case 0:
			// 在选区里双击：直接确认，不用再去点工具条（单击选窗口后再双击也是截这个窗口）
			if s.doubleConfirm(o, p, ev.Clicks) {
				s.mode = dragNone
				onMainSoon(s.confirm)
				return true
			}
			s.press(o, p)
		case 1: // 右键：有选区就清掉，没有就取消
			if s.state != pickSelect {
				return true
			}
			if s.hasSel() {
				s.clearSel()
			} else {
				o.s.cancel("")
			}
		}
	case ui.InputPointerMove:
		if p == s.hoverAt {
			return true // 没挪地方就不重画
		}
		if s.mode != dragNone {
			s.drag(o, p)
		} else if s.state == pickSelect {
			o.hover(p)
		}
	case ui.InputPointerUp:
		s.release(o, p)
	default:
		return false
	}
	s.hoverAt = p
	s.refresh()
	return true
}

// hover 记下光标下的窗口，没有选区时高亮它。
func (o *overlay) hover(p image.Point) {
	s := o.s
	if w, ok := windowAt(p); ok && !fitRect(w.Bounds, o.mon.Bounds).Empty() {
		s.hover, s.hoverOn = &w, o
	} else {
		s.hover, s.hoverOn = nil, nil
	}
}

func (o *overlay) cursor() ui.Cursor {
	s := o.s
	if s.state != pickSelect {
		return ui.CursorDefault
	}
	p := s.hoverAt
	switch s.mode {
	case dragMove:
		return ui.CursorMove
	case dragResize:
		return handleCursors[s.handle]
	}
	if s.hasSel() && s.active == o {
		if h := handleHit(s.sel, p, hitRadius(o.scale)); h >= 0 {
			return handleCursors[h]
		}
		if p.In(s.sel) {
			return ui.CursorMove
		}
	}
	return ui.CursorCrosshair
}

func (o *overlay) view(c *ui.Context) {
	t := appearance.ApplyLocal(c)
	c.Root().Background(t.Background) // 不透明窗口：压暗图铺满，没画到的地方露出主题背景
	o.keys(c)
	s := o.s
	if s.state == pickCountdown {
		if now().Before(s.countEnd) {
			c.After(50 * time.Millisecond)
		} else {
			s.state = pickScrolling // 先占住，免得排两次
			onMainSoon(func() { s.startScroll(false) })
		}
	}
	w, h := c.Size()
	area := ui.Box(c).Fill().Cursor(o.cursor()).HandleInput(o.input)
	area.Children(func() {
		if o.showDim() {
			ui.Image(c, o.dimBmp).Fill().Fit(ui.FillBox)
		}
		o.draw(c, t, int(w), int(h))
	})
}

// showDim 是不是盖着压暗的快照。长截图进行中选区所在的那层整层藏着，走不到这里。
func (o *overlay) showDim() bool { return o.dimBmp != nil }

func (o *overlay) keys(c *ui.Context) {
	s := o.s
	c.OnWindowShortcut(0, ui.KeyEscape, func() { s.cancel("") })
	switch s.state {
	case pickSelect:
		c.OnWindowShortcut(0, ui.KeyEnter, func() { onMainSoon(s.confirm) })
		c.OnWindowShortcut(0, ui.KeyTab, func() { onMainSoon(s.pickWindow) })
		c.OnWindowShortcut(0, ui.KeyA, func() {
			if s.hasSel() {
				s.long = !s.long
				s.refresh()
			}
		})
	case pickScrolling:
		c.OnWindowShortcut(0, ui.KeyEnter, s.finishScroll)
		c.OnWindowShortcut(0, ui.KeyM, s.toggleManual)
	case pickStalled:
		c.OnWindowShortcut(0, ui.KeyEnter, func() { onMainSoon(func() { s.startScroll(true) }) })
		c.OnWindowShortcut(0, ui.KeyM, func() { onMainSoon(func() { s.startScroll(true) }) })
	}
}

func (o *overlay) draw(c *ui.Context, t *ui.Theme, w, h int) {
	s := o.s
	switch s.state {
	case pickCountdown:
		// 倒计时只罩在选区里，别的显示器照旧压暗着
		if s.active == o && s.hasSel() {
			o.drawHole(c, t, w, h, false)
			o.drawCountdown(c, o.toLocal(s.sel))
		}
	case pickScrolling, pickStalled:
		if s.active == o {
			drawBorder(c, o.toLocal(s.sel), true)
		}
	default:
		if !s.hasSel() {
			o.drawHover(c, t, w)
			o.drawHint(c, t, w)
		} else if s.active == o {
			o.drawHole(c, t, w, h, true)
		}
	}
}

// drawHole 画选区：里面露出没压暗的画面、外框强调色边框；chrome 为真时再画手柄、尺寸标签与工具条。
func (o *overlay) drawHole(c *ui.Context, t *ui.Theme, w, h int, chrome bool) {
	s := o.s
	lr := o.toLocal(s.sel)
	if o.fullBmp != nil {
		ui.Box(c).Absolute().Left(f32(lr.Min.X)).Top(f32(lr.Min.Y)).Size(f32(lr.Dx()), f32(lr.Dy())).Clip().Children(func() {
			ui.Image(c, o.fullBmp).Absolute().Left(f32(-lr.Min.X)).Top(f32(-lr.Min.Y)).Size(f32(w), f32(h))
		})
	}
	drawBorder(c, lr, false)
	if !chrome {
		return
	}
	for _, hp := range handles(s.sel) {
		lp := o.toLocal(image.Rect(hp.X, hp.Y, hp.X, hp.Y))
		ui.Box(c).Absolute().Left(f32(lp.Min.X)-handleSize/2).Top(f32(lp.Min.Y)-handleSize/2).
			Size(handleSize, handleSize).Background(t.Background).Border(1.5, ui.Hex(selAccent)).Radius(2)
	}
	text := fmt.Sprintf("%d × %d", s.sel.Dx(), s.sel.Dy())
	lw := 16 + 9*len(text)
	x, y := placeLabel(lr, lw, labelH, w, h)
	ui.Box(c).Absolute().Left(f32(x)).Top(f32(y)).Size(f32(lw), labelH).Center().
		Background(t.Surface).Border(1, t.Border).Radius(6).Children(func() {
		ui.Text(c, text).FontSize(12).TextColor(t.Text)
	})
	o.drawToolbar(c, t, lr, w, h)
}

// drawBorder 画选区的边框：四条边的盒子拼成，不遮住里面的内容。busy 为滚动进行中的样式。
func drawBorder(c *ui.Context, lr image.Rectangle, busy bool) {
	bw := float32(2)
	if busy {
		bw = 3
	}
	col := ui.Hex(selAccent)
	x, y, w, h := f32(lr.Min.X), f32(lr.Min.Y), f32(lr.Dx()), f32(lr.Dy())
	ui.Box(c).Absolute().Left(x).Top(y).Size(w, bw).Background(col)
	ui.Box(c).Absolute().Left(x).Top(y+h-bw).Size(w, bw).Background(col)
	ui.Box(c).Absolute().Left(x).Top(y).Size(bw, h).Background(col)
	ui.Box(c).Absolute().Left(x+w-bw).Top(y).Size(bw, h).Background(col)
}

func (o *overlay) drawToolbar(c *ui.Context, t *ui.Theme, lr image.Rectangle, w, h int) {
	s := o.s
	x, y := placeBox(lr, toolbarW, toolbarH, w, h)
	ui.Box(c).Absolute().Left(f32(x)).Top(f32(y)).Size(toolbarW, toolbarH).
		Background(t.Surface).Border(1, t.Border).Radius(10).Padding(6).Children(func() {
		ui.Row(c).Fill().Gap(6).Children(func() {
			if ui.PrimaryButton(c.Key("shot-done"), doneLabel(s.long)).Grow(1).Clicked() {
				onMainSoon(s.confirm)
			}
			// 第二个按钮在长截图与普通截图之间切换；真正开始滚动的是主按钮或 Enter
			if ui.Button(c.Key("shot-long"), longLabel(s.long)).Grow(1).Clicked() {
				onMainSoon(func() {
					s.long = !s.long
					s.refresh()
				})
			}
			if ui.Button(c.Key("shot-cancel"), "取消").Clicked() {
				onMainSoon(func() { s.cancel("") })
			}
		})
	})
}

func doneLabel(long bool) string {
	if long {
		return "开始长截图 ⏎"
	}
	return "完成 ⏎"
}

func longLabel(long bool) string {
	if long {
		return "改为普通截图 A"
	}
	return "长截图 A"
}

// drawHover 没有选区时，高亮光标下的窗口。
func (o *overlay) drawHover(c *ui.Context, t *ui.Theme, w int) {
	s := o.s
	if s.hoverOn != o || s.hover == nil {
		return
	}
	lr := o.toLocal(fitRect(s.hover.Bounds, o.mon.Bounds))
	drawBorder(c, lr, false)
	text := "单击选取此窗口"
	lw := 16 + 13*len(text)
	x := clampInt(lr.Min.X, uiMargin, max(w-uiMargin-lw, uiMargin))
	y := lr.Min.Y - uiGap - labelH
	if y < uiMargin {
		y = min(lr.Max.Y+uiGap, uiMargin+lr.Dy())
	}
	ui.Box(c).Absolute().Left(f32(x)).Top(f32(y)).Size(f32(lw), labelH).Center().
		Background(t.Surface).Border(1, t.Border).Radius(6).Children(func() {
		ui.Text(c, text).FontSize(12).TextColor(t.Text)
	})
}

// drawHint 没有选区时，在顶部居中给一句操作提示。
func (o *overlay) drawHint(c *ui.Context, t *ui.Theme, w int) {
	s := o.s
	text := "拖拽框选 · 单击选窗口 · Tab 选应用（被挡住的也行）· 选区里双击完成 · Esc 取消"
	if s.long {
		text = "拖拽框选要滚动的区域 · 双击或 Enter 开始 · Esc 取消"
	}
	if s.hoverOn == o && s.hover != nil {
		text = "单击选取此窗口 · 再双击直接截取 · Esc 取消"
	}
	// 定了顶边、撑满宽度的绝对盒子高度也会撑满，要把高度定死，胶囊才会待在顶部
	ui.Box(c).Absolute().Left(0).Top(uiMargin).Right(0).Height(hintBarH).Center().Children(func() {
		ui.Box(c).Padding(14, 8).Background(t.Surface).Border(1, t.Border).Radius(18).Children(func() {
			ui.Text(c, text).FontSize(13).TextColor(t.Text)
		})
	})
}

// drawCountdown 是长截图前的倒计时：只把选区罩起来，中间一个大数字。
// 选区小就缩小数字、不显示说明文字，免得撑出去。
func (o *overlay) drawCountdown(c *ui.Context, lr image.Rectangle) {
	x, y, w, h := f32(lr.Min.X), f32(lr.Min.Y), f32(lr.Dx()), f32(lr.Dy())
	// 罩子比选区缩进一圈，别把强调色边框也罩没了
	ui.Box(c).Absolute().Left(x+2).Top(y+2).Size(w-4, h-4).Background(ui.RGBA(0, 0, 0, 0.55))
	n := int(o.s.countEnd.Sub(now())/time.Second) + 1
	numPx := float32(clampF(float64(lr.Dy())/4, 20, 96))
	ui.Box(c).Absolute().Left(x).Top(y).Size(w, h).Center().Children(func() {
		ui.Column(c).Center().Gap(6).Children(func() {
			ui.Text(c, fmt.Sprint(max(n, 1))).FontSize(numPx).Bold().TextColor(ui.Hex("#FFFFFF"))
			if lr.Dx() >= 260 && lr.Dy() >= 130 {
				ui.Text(c, "即将开始滚动截图，请勿操作鼠标键盘").FontSize(15).TextColor(ui.Hex("#E5E5E5"))
			}
		})
	})
}

func f32(v int) float32 { return float32(v) }

// doubleConfirm 判断这次按下是不是「在选区里双击」——是就该直接确认截图。
func (s *session) doubleConfirm(o *overlay, p image.Point, clicks int) bool {
	return clicks >= 2 && s.state == pickSelect && s.active == o && s.hasSel() && p.In(s.sel)
}
