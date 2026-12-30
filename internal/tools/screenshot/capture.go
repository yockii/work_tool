package screenshot

import (
	"image"
	"sync"
	"time"

	"github.com/yockii/work_tool/internal/screencap"
)

// 长截图的循环：滚一下、等画面停、截一帧、拼上去，直到滚到底或用户叫停。
// 它不碰界面：进展通过 report 回调报出去，用户的干预通过 scrollControl 送进来，
// 系统调用（截屏、滚轮、光标、时钟）经变量注入，测试用一块假屏幕就能跑通。

// 系统调用经变量注入，测试时换成假实现。
var (
	captureRect   = screencap.Capture
	sendWheel     = screencap.Wheel
	setCursorPos  = screencap.SetCursor
	activateWin   = screencap.Activate
	sleep         = time.Sleep
	now           = time.Now
	captureWindow = screencap.CaptureWindow // 截窗口自己的画面（被挡住也行）
	windowBounds  = screencap.WindowBounds
	listWindows   = screencap.Windows
)

// wheelPixels 是一格滚轮大约滚动的像素数（Windows 默认每格 3 行、每行 40 像素）。
const wheelPixels = 120

// 长截图循环的节奏。
const (
	pollInterval      = 60 * time.Millisecond  // 等画面稳定时的截图间隔
	scrollStartWait   = 250 * time.Millisecond // 发出滚轮后，等画面开始动的时间
	calmHold          = 400 * time.Millisecond // 画面连续这么久没有大变化，才算停稳
	calmHoldMax       = time.Second            // 页面很跳时，停稳时限最多加到这么久（见 slowDown）
	jitterWait        = 600 * time.Millisecond // 滚动之后画面持续动了超过这么久，就认定这页很跳
	settleMax         = 3 * time.Second        // 画面迟迟不停时最多等这么久
	settleNoteAfter   = 600 * time.Millisecond // 等超过这么久，就告诉界面「页面还在变化」
	defaultScrollStep = 3                      // 每步滚 3 格，约 360 像素
	defaultMaxFrames  = 200
	defaultMaxHeight  = 30000
)

// 「画面动没动」的判定：灰度差超过 calmPixelDiff 的采样点占比超过 calmShare 才算动。
// 加载转圈、闪烁的光标每一截都在变，但只占一小块，不算——否则永远等不到停稳。
const (
	calmPixelDiff = 6
	calmShare     = 0.02
)

// scrollOptions 是一次长截图的参数。
type scrollOptions struct {
	Notches   int  // 每步滚几格；0 为默认
	Manual    bool // 手动模式：不发滚轮，只盯着画面变化
	MaxFrames int  // 最多拼多少帧；0 为默认
	MaxHeight int  // 成图最多多高；0 为默认
}

func (o scrollOptions) normalized() scrollOptions {
	if o.Notches <= 0 {
		o.Notches = defaultScrollStep
	}
	if o.MaxFrames <= 0 {
		o.MaxFrames = defaultMaxFrames
	}
	if o.MaxHeight <= 0 {
		o.MaxHeight = defaultMaxHeight
	}
	return o
}

// stepFor 按区域高度挑每步滚几格：区域矮就少滚，保证相邻两帧有足够重叠。
func stepFor(regionH, notches int) int {
	for n := notches; n > 1; n-- {
		if n*wheelPixels*3 <= regionH*2 { // 重叠不少于三分之一
			return n
		}
	}
	return 1
}

// endReason 是长截图怎么结束的。
type endReason int

const (
	endDone      endReason = iota // 滚到底了，或用户按了完成
	endLimit                      // 到达帧数或长度上限
	endNoRespond                  // 目标窗口不响应滚轮
	endCancelled                  // 用户取消
	endFailed                     // 截不到画面
)

// scrollProgress 是长截图循环向界面报告的进展。
type scrollProgress struct {
	Paused   bool          // 画面变化对不上位，正等用户决定
	Settling time.Duration // 大于 0：画面迟迟不停，正等它停稳（已等了这么久）
	Frames   int           // 已拼接的帧数
	Height   int           // 当前成图高度
	Step     int           // 刚滚动了多少像素
	Segments int           // 因画面跳变断成的段数
}

// pauseChoice 是画面对不上位时用户的决定。
type pauseChoice int

const (
	pauseResume pauseChoice = iota // 跳过这次变化，从当前画面接着截
	pauseFinish                    // 到此为止，保留已拼好的部分
	pauseCancel                    // 放弃
)

// scrollControl 是用户对进行中的长截图的干预。各方法可在任意 goroutine 调用。
type scrollControl struct {
	mu        sync.Mutex
	finished  bool
	cancelled bool
	resumed   bool          // 暂停后按了「继续」；只管一次
	manual    bool          // 手动模式：不发滚轮，只盯着画面变化；中途可以切换
	wake      chan struct{} // 叫醒正在等决定的循环
}

func newScrollControl() *scrollControl {
	return &scrollControl{wake: make(chan struct{}, 1)}
}

// Finish 保留已拼好的部分并结束。
func (c *scrollControl) Finish() { c.flag(&c.finished) }

// Cancel 放弃这次长截图。
func (c *scrollControl) Cancel() { c.flag(&c.cancelled) }

// Resume 在画面变化对不上位而暂停后，从当前画面接着截。
func (c *scrollControl) Resume() { c.flag(&c.resumed) }

// SetManual 切换自动滚动与手动滚动。
func (c *scrollControl) SetManual(v bool) {
	c.mu.Lock()
	c.manual = v
	c.mu.Unlock()
}

// Manual 报告当前是不是手动滚动。
func (c *scrollControl) Manual() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.manual
}

func (c *scrollControl) flag(p *bool) {
	c.mu.Lock()
	*p = true
	c.mu.Unlock()
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *scrollControl) flags() (finished, cancelled bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.finished, c.cancelled
}

func (c *scrollControl) takeResume() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.resumed
	c.resumed = false
	return r
}

// scrollRun 是一次进行中的长截图。run 在后台 goroutine 里跑。
type scrollRun struct {
	opts   scrollOptions
	region image.Rectangle // 截哪一块（物理像素）
	target uintptr         // 目标窗口；第一次不响应滚轮时把它切到前台
	ctrl   *scrollControl
	report func(scrollProgress) // 进展回调，可为 nil

	segments []*stitcher   // 画面跳变时另起一段
	last     *image.RGBA   // 最近截到的一帧
	fails    int           // 连续截不到的次数
	failed   bool          // 截不到画面，循环到此为止
	wheelErr error         // 发滚轮时的错误，界面据此说明为什么没滚动
	hold     time.Duration // 自动滚动时每步等画面停稳的时限；页面越跳越大（见 slowDown）
}

func newScrollRun(region image.Rectangle, target uintptr, opts scrollOptions, ctrl *scrollControl,
	report func(scrollProgress)) *scrollRun {
	ctrl.SetManual(opts.Manual)
	return &scrollRun{opts: opts.normalized(), region: region, target: target, ctrl: ctrl, report: report,
		hold: calmHold}
}

// run 跑完整个循环，返回拼好的长图与结束原因。
func (r *scrollRun) run() (*image.RGBA, stitchStats, endReason) {
	if !r.start() {
		return nil, stitchStats{}, endFailed
	}
	first := r.segments[0]
	noRespond := 0
	for {
		if fin, canc := r.ctrl.flags(); canc || fin {
			return r.image(endOr(canc, endCancelled, endDone))
		}
		if s := r.stats(); s.Frames >= r.opts.MaxFrames || s.Height >= r.opts.MaxHeight {
			return r.image(endLimit)
		}
		if !r.ctrl.Manual() {
			setCursorPos(centerOf(r.region)) // 每一步都把光标放回区域中央，中途挪动过也会复位
			if err := sendWheel(centerOf(r.region), stepFor(r.region.Dy(), r.opts.Notches)); err != nil && r.wheelErr == nil {
				r.wheelErr = err
			}
			if fin, _ := r.ctrl.flags(); fin {
				return r.image(endDone) // 按了完成：这一步还没滚完，不等了
			}
		}
		frame, moved := r.waitSettled()
		if _, canc := r.ctrl.flags(); canc {
			return r.image(endCancelled)
		}
		if r.failed {
			return r.image(endFailed)
		}
		scrolled := false
		if moved && frame != nil {
			noRespond = 0
			switch dy, st := r.addFrame(frame); st {
			case addChanged:
				scrolled = true
				r.emit(dy)
			case addSame:
				// 画面是动了（动图、悬停高亮），内容却没滚：下面按「没滚」处理
			case addNoMatch:
				if r.failed {
					return r.image(endFailed)
				}
				switch r.pause(frame) {
				case pauseFinish:
					return r.image(endDone)
				case pauseCancel:
					return r.image(endCancelled)
				}
				scrolled = true
			}
		}
		if scrolled || r.ctrl.Manual() {
			continue
		}
		// 滚了却没动：第一下没动多半是目标窗口不在前台收不到滚轮，切过去再试一次；之后不动就是到底了
		noRespond++
		if len(r.segments) == 1 && len(first.dy) == 0 {
			if noRespond == 1 && r.target != 0 {
				_ = activateWin(r.target)
				continue
			}
			return r.image(endNoRespond)
		}
		if noRespond >= 2 {
			return r.image(endDone) // 连滚两下都不动：到底了
		}
	}
}

// pause 是画面对不上位时停下来等用户决定；选了「继续」就另起一段、从这一帧接着截。
func (r *scrollRun) pause(frame *image.RGBA) pauseChoice {
	r.reportPause()
	choice := r.waitChoice()
	if choice == pauseResume {
		r.newSegment().Add(frame)
		r.emit(0)
	}
	return choice
}

func endOr[T any](cond bool, a, b T) T {
	if cond {
		return a
	}
	return b
}

// start 截下第一帧。
func (r *scrollRun) start() bool {
	frame := r.grab()
	if r.failed || frame == nil {
		return false
	}
	r.last = frame
	r.newSegment().Add(frame)
	r.emit(0)
	return true
}

func (r *scrollRun) newSegment() *stitcher {
	s := &stitcher{Expect: stepFor(r.region.Dy(), r.opts.Notches) * wheelPixels}
	r.segments = append(r.segments, s)
	return s
}

// waitSettled 等画面动起来，再等它停稳，返回停稳的那一帧；moved 为 false 表示
// （自动模式下）等了一会儿画面根本没动。
func (r *scrollRun) waitSettled() (frame *image.RGBA, moved bool) {
	start := now()
	for {
		if _, canc := r.ctrl.flags(); canc {
			return nil, false
		}
		f := r.grab()
		if r.failed {
			return nil, false
		}
		if f == nil {
			sleep(pollInterval)
			continue
		}
		if r.last == nil || frameMoved(newFrameData(r.last), newFrameData(f)) {
			frame, stilled := r.waitCalm(f, r.calmHoldFor())
			if stilled > jitterWait {
				r.slowDown() // 滚完了还在动这么久：这页下拉后要跳一阵，之后每步多等一会儿
			}
			return frame, true
		}
		if !r.ctrl.Manual() && now().Sub(start) >= scrollStartWait {
			return nil, false
		}
		sleep(pollInterval)
	}
}

// calmHoldFor 是当前模式下「连续多久没大变化才算停稳」。自动滚动时节奏在我们手里，
// 等久一点让网页的下拉动画、懒加载先跳完；手动滚动时用户看得见画面、自己掌握节奏，
// 等久了会把连续的滚动并成一大步、反而拼不上，所以只看相邻两截。
func (r *scrollRun) calmHoldFor() time.Duration {
	if r.ctrl.Manual() {
		return pollInterval
	}
	return r.hold
}

// slowDown 让之后每一步多等一会儿再截。这一页下拉之后要跳好一阵——滚完还持续在动，
// 或者对不上位重试过——跳与跳之间的停顿如果超过一个停稳时限，会被当成停稳、截走半截。
// 正常页面滚完很快就静下来，不会走到这里，不多等。
func (r *scrollRun) slowDown() {
	r.hold = min(r.hold*2, calmHoldMax)
}

// waitCalm 等动着的画面停下来：连续 hold 这么久没有大变化才算停稳，返回停稳的那一帧
// 和「滚动之后画面持续动了多久」。网页下拉之后常有一两秒的动静——平滑滚动、滚动触发的
// 渐显、懒加载的图冒出来把内容顶开——中途还常有短暂停顿，只看相邻两截会把停顿当成
// 停稳、截走半截动画，所以要看一小段时间。
// 一直动个不停（视频、大块动图之类）就等到 settleMax，按最后的画面算。等的时候按了完成：
// 画面此刻已经静止就把这一帧收下（手动滚到底立刻按 Enter 是常事，不能把最后一步丢掉），
// 还在动就不要——多半是滚到一半、带着半截动画的；按了取消同理返回 nil。
func (r *scrollRun) waitCalm(f *image.RGBA, hold time.Duration) (*image.RGBA, time.Duration) {
	start := now()
	deadline := start.Add(settleMax)
	ref := newFrameData(f) // 最近一次大变化时的画面：之后只有小块在变才算停稳
	quiet := start         // 最近一次大变化的时刻
	for {
		sleep(pollInterval)
		if fin, canc := r.ctrl.flags(); fin || canc {
			if canc && !fin {
				return nil, 0
			}
			next := r.grab()
			if r.failed || next == nil || frameMoved(ref, newFrameData(next)) {
				return nil, 0
			}
			r.last = next
			return next, quiet.Sub(start)
		}
		next := r.grab()
		if r.failed {
			return nil, 0
		}
		if next == nil {
			continue
		}
		fd := newFrameData(next)
		if frameMoved(ref, fd) {
			f, ref, quiet = next, fd, now()
			if now().After(deadline) {
				r.last = f
				return f, quiet.Sub(start)
			}
		} else if now().Sub(quiet) >= hold {
			r.last = next
			return next, quiet.Sub(start)
		}
		if waited := now().Sub(start); waited >= settleNoteAfter {
			r.settling(waited)
		}
	}
}

// settling 是画面迟迟不停时告诉界面正在等。拼接有了进展（emit）会把等待状态清掉。
func (r *scrollRun) settling(waited time.Duration) {
	if r.report == nil {
		return
	}
	s := r.stats()
	r.report(scrollProgress{Settling: waited, Frames: s.Frames, Height: s.Height, Segments: len(r.segments)})
}

// frameMoved 判断画面是不是动了：灰度差超过 calmPixelDiff 的采样点占比超过 calmShare 才算。
// 不看整幅的平均差：一大块内容慢慢渐显时平均值几乎不变，会被当成没动。
func frameMoved(ref, cur *frameData) bool {
	if ref.w != cur.w || ref.h != cur.h {
		return true
	}
	changed := 0
	for i := range ref.gray {
		if absDiff(int(ref.gray[i]), int(cur.gray[i])) > calmPixelDiff {
			changed++
		}
	}
	return float64(changed) > calmShare*float64(len(ref.gray))
}

// grab 截一帧；连续截不到（屏幕锁了、远程会话断了）就记为失败，循环到此为止。
func (r *scrollRun) grab() *image.RGBA {
	f, err := captureRect(r.region)
	if err != nil || f == nil {
		if r.fails++; r.fails >= 20 {
			r.failed = true
		}
		return nil
	}
	r.fails = 0
	return f
}

// waitChoice 暂停，等用户决定；这期间按了完成或取消同样生效。
func (r *scrollRun) waitChoice() pauseChoice {
	for {
		if _, canc := r.ctrl.flags(); canc {
			return pauseCancel
		}
		if fin, _ := r.ctrl.flags(); fin {
			return pauseFinish
		}
		if r.ctrl.takeResume() {
			return pauseResume
		}
		select {
		case <-r.ctrl.wake:
		case <-time.After(pollInterval):
		}
	}
}

func (r *scrollRun) stats() stitchStats {
	var s stitchStats
	for _, seg := range r.segments {
		s.Frames += len(seg.frames)
		s.Steps = append(s.Steps, seg.dy...)
		if len(seg.rowStatic) > 0 {
			s.Header, s.Footer = bands(seg.rowStatic)
		}
	}
	s.Height = r.height()
	s.Segments = len(r.segments)
	s.WheelErr = r.wheelErr
	return s
}

// height 是当前成图的高度：各段首尾相接。
func (r *scrollRun) height() int {
	h := 0
	for _, seg := range r.segments {
		h += seg.height()
	}
	return h
}

// image 把各段拼起来并首尾相接。
func (r *scrollRun) image(reason endReason) (*image.RGBA, stitchStats, endReason) {
	stats := r.stats()
	if len(r.segments) == 0 {
		return nil, stats, reason
	}
	w := r.region.Dx()
	if len(r.segments) == 1 {
		img, st, err := r.segments[0].Image()
		if err != nil {
			return nil, stats, endFailed
		}
		st.WheelErr = stats.WheelErr // 单段时拼接器给的是它自己的说明，把发滚轮的错误带上
		return img, st, reason
	}
	out := image.NewRGBA(image.Rect(0, 0, w, stats.Height))
	y := 0
	for _, seg := range r.segments {
		img, _, err := seg.Image()
		if err != nil {
			continue
		}
		copyFrameRows(out, y, img, 0, img.Rect.Dy())
		y += img.Rect.Dy()
	}
	return out, stats, reason
}

func (r *scrollRun) emit(step int) {
	if r.report == nil {
		return
	}
	s := r.stats()
	r.report(scrollProgress{Frames: s.Frames, Height: s.Height, Step: step, Segments: len(r.segments)})
}

func (r *scrollRun) reportPause() {
	if r.report == nil {
		return
	}
	s := r.stats()
	r.report(scrollProgress{Paused: true, Frames: s.Frames, Height: s.Height, Segments: len(r.segments)})
}

func centerOf(r image.Rectangle) image.Point {
	return image.Pt(r.Min.X+r.Dx()/2, r.Min.Y+r.Dy()/2)
}

// addFrame 把一帧交给当前这一段。对不上位时不急着暂停：多半是画面还没真停稳
// （滚动动画的一瞬、悬停高亮、懒加载的图刚冒出来），认定这页很跳，等它停稳、重截一帧
// 试一次，还不行才是真的对不上。
func (r *scrollRun) addFrame(frame *image.RGBA) (int, addState) {
	seg := r.segments[len(r.segments)-1]
	dy, st := seg.Add(frame)
	if st == addNoMatch {
		r.slowDown()
		if calm, _ := r.waitCalm(frame, r.hold); calm != nil {
			dy, st = seg.Add(calm)
		}
	}
	return dy, st
}
