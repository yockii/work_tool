package screenshot

import (
	"errors"
	"image"
	"strings"
	"testing"
	"time"
)

// fakeScreen 是一块假屏幕：一张长页面、一个当前滚动位置。滚轮让位置滑到目标
// （glide 大于 0 时每截一次滑一点，模拟平滑滚动），截图返回页面在当前位置的一块。
type fakeScreen struct {
	page    *image.RGBA
	region  image.Rectangle
	at      int  // 当前的滚动位置
	target  int  // 滚动要到的位置
	glide   int  // 每截一次滑多少像素；0 为一下到位
	respond bool // 是否理滚轮
	// afterActivate 为 true 时，被切到前台之后才开始理滚轮
	afterActivate bool
	activated     int // 被切到前台的次数
	steps         int // 发过的滚轮次数
	// jumpAt 大于 0 时，第 jumpAt 次滚动之后画面换成 other（模拟用户点了别处）
	jumpAt int
	other  *image.RGBA
	jumped bool
	// settle 模拟网页下拉后的动态效果：返回滚完之后第 polls 截画面上「动画块」的亮度
	// （0 为已停稳），step 是第几次滚动；每次滚动后 polls 从 0 数起。nil 表示一滚就停。
	// anim 是常驻的小块动画（加载转圈、动图），每一截都在变。
	settle    func(step, polls int) int
	scroll    int  // 理过的滚轮次数
	animOn    bool // 滚过之后正在跳
	anim      image.Rectangle
	animDelta int
	polls     int // 自上次滚动起截了几次
	ticks     int // 一共截了几次
	// onWheel、onSleep 让测试在特定时刻扮演用户
	onWheel func(n int)
	onSleep func(n int)
	sleeps  int
}

func (f *fakeScreen) wheel(image.Point, int) error {
	f.steps++
	if f.onWheel != nil {
		f.onWheel(f.steps)
	}
	if !f.respond {
		return nil
	}
	f.target += defaultScrollStep * wheelPixels
	f.scroll++
	if f.at < f.page.Rect.Dy()-f.region.Dy() {
		f.polls, f.animOn = 0, f.settle != nil // 还没到底：这一滚之后画面又要跳一阵
	}
	if f.jumpAt > 0 && f.steps == f.jumpAt {
		f.jumped = true
	}
	return nil
}

func (f *fakeScreen) capture(r image.Rectangle) (*image.RGBA, error) {
	if step := f.target - f.at; step > 0 {
		if f.glide > 0 {
			step = min(step, f.glide)
		}
		f.at += step
	}
	page := f.page
	if f.jumped && f.other != nil {
		page = f.other
	}
	f.at = min(f.at, page.Rect.Dy()-r.Dy())
	out := frameOf(page, f.at, r.Dy(), 0, 0)
	if f.animOn {
		if phase := f.settle(f.scroll, f.polls); phase > 0 {
			fillBlock(out, 20, 100, 200, 150, phase)
			f.polls++
		} else {
			f.animOn = false
		}
	}
	f.ticks++
	if f.anim.Dx() > 0 && f.ticks%2 == 0 {
		paintBlock(out, f.anim.Min.X, f.anim.Min.Y, f.anim.Dx(), f.anim.Dy(), f.animDelta)
	}
	return out, nil
}

// fillBlock 把帧上的一块涂成灰色 v：一大块实心的「动画」，占画面一成多，算得上大变化。
func fillBlock(f *image.RGBA, x, y, w, h, v int) {
	for r := y; r < y+h; r++ {
		for c := x; c < x+w; c++ {
			i := r*f.Stride + c*4
			f.Pix[i], f.Pix[i+1], f.Pix[i+2], f.Pix[i+3] = byte(v), byte(v), byte(v), 255
		}
	}
}

// paintBlock 给帧上的一块加 delta（负数为减），模拟动画、动态效果。
func paintBlock(f *image.RGBA, x, y, w, h, delta int) {
	for r := y; r < y+h; r++ {
		for c := x; c < x+w; c++ {
			i := r*f.Stride + c*4
			for ch := 0; ch < 3; ch++ {
				f.Pix[i+ch] = byte(clampInt(int(f.Pix[i+ch])+delta, 0, 255))
			}
		}
	}
}

func (f *fakeScreen) sleep(time.Duration) {
	f.sleeps++
	if f.onSleep != nil {
		f.onSleep(f.sleeps)
	}
}

// fakeEnv 把假屏幕与假时钟装进循环用的变量里。假时钟里 sleep 按时长推进时间，不真等。
type fakeEnv struct {
	t       *testing.T
	f       *fakeScreen
	ctrl    *scrollControl
	log     []scrollProgress
	onPause func() // 循环暂停时调用，测试在这里替用户做决定
	start   time.Time
}

// elapsed 是循环一共用了多少假时间。
func (e *fakeEnv) elapsed() time.Duration { return now().Sub(e.start) }

func newFakeEnv(t *testing.T, f *fakeScreen) *fakeEnv {
	t.Helper()
	oldCap, oldWheel, oldCursor, oldAct := captureRect, sendWheel, setCursorPos, activateWin
	oldSleep, oldNow := sleep, now
	clock := time.Unix(0, 0)
	sleep = func(d time.Duration) { clock = clock.Add(d); f.sleep(d) }
	now = func() time.Time { return clock }
	captureRect = f.capture
	sendWheel = f.wheel
	setCursorPos = func(image.Point) {}
	activateWin = func(uintptr) error {
		f.activated++
		f.respond = f.respond || f.afterActivate
		return nil
	}
	t.Cleanup(func() {
		captureRect, sendWheel, setCursorPos, activateWin = oldCap, oldWheel, oldCursor, oldAct
		sleep, now = oldSleep, oldNow
	})
	return &fakeEnv{t: t, f: f, ctrl: newScrollControl(), start: clock}
}

func (e *fakeEnv) run(opts scrollOptions) (*image.RGBA, stitchStats, endReason) {
	e.t.Helper()
	if e.onPause == nil { // 没安排用户决定的测试：意外暂停就取消，别干等
		e.onPause = func() {
			e.t.Log("意外暂停（对不上位），取消")
			e.ctrl.Cancel()
		}
	}
	r := newScrollRun(e.f.region, 42, opts, e.ctrl, func(p scrollProgress) {
		e.log = append(e.log, p)
		if p.Paused && e.onPause != nil {
			e.onPause()
		}
	})
	return r.run()
}

func newFake(seed int64, pageH int, respond bool) *fakeScreen {
	return &fakeScreen{page: synthPage(400, pageH, seed), region: image.Rect(0, 0, 400, 600),
		respond: respond, glide: 120}
}

// 自动滚到底：成图与整页一致，最后一步不到 360 像素也能拼。
func TestScrollRunToEnd(t *testing.T) {
	f := newFake(11, 3000, true)
	e := newFakeEnv(t, f)
	img, stats, why := e.run(scrollOptions{})
	if why != endDone {
		t.Fatalf("应滚到底结束：%v", why)
	}
	if stats.Frames != 8 || stats.Height != 3000 || img.Bounds().Dy() != 3000 || stats.Segments != 1 {
		t.Fatalf("帧数 %d 高度 %d 成图 %v 段数 %d", stats.Frames, stats.Height, img.Bounds(), stats.Segments)
	}
	if !rowsEqual(img, f.page, 0, 0, 3000) {
		t.Fatal("成图应与整页一致")
	}
	if e.log[len(e.log)-1].Paused || e.log[len(e.log)-1].Frames != 8 {
		t.Fatalf("最后一次进展：%+v", e.log[len(e.log)-1])
	}
}

// 目标不理滚轮：先试着把它切到前台，再不行就报「不响应」。
func TestScrollRunNoRespond(t *testing.T) {
	f := newFake(12, 3000, false)
	e := newFakeEnv(t, f)
	_, _, why := e.run(scrollOptions{})
	if why != endNoRespond || f.activated != 1 {
		t.Fatalf("应报不响应且切过一次前台：%v（%d 次）", why, f.activated)
	}
}

// 不理滚轮，但切到前台后就理了：照常拼完。
func TestScrollRunActivateThenWorks(t *testing.T) {
	f := newFake(13, 2000, false)
	f.afterActivate = true
	e := newFakeEnv(t, f)
	img, stats, why := e.run(scrollOptions{})
	if why != endDone || stats.Frames != 5 || img.Rect.Dy() != 2000 {
		t.Fatalf("切到前台后应正常：%v %+v %v", why, stats, img.Bounds())
	}
}

// 用户在第 3 次滚动后按「完成」：保留已拼好的部分，不等这一步滚完。
func TestScrollRunFinish(t *testing.T) {
	f := newFake(15, 6000, true)
	e := newFakeEnv(t, f)
	f.onWheel = func(n int) {
		if n == 3 {
			e.ctrl.Finish()
		}
	}
	img, stats, why := e.run(scrollOptions{})
	if why != endDone || stats.Frames != 3 || img.Rect.Dy() != 600+720 {
		t.Fatalf("完成：%v %+v %v", why, stats, img.Bounds())
	}
}

// 用户在第 2 次滚动后按「取消」。
func TestScrollRunCancel(t *testing.T) {
	f := newFake(16, 6000, true)
	e := newFakeEnv(t, f)
	f.onWheel = func(n int) {
		if n == 2 {
			e.ctrl.Cancel()
		}
	}
	_, _, why := e.run(scrollOptions{})
	if why != endCancelled {
		t.Fatalf("取消：%v", why)
	}
}

// 到达长度上限：自动结束并保留已有的部分。
func TestScrollRunLimit(t *testing.T) {
	f := newFake(17, 6000, true)
	e := newFakeEnv(t, f)
	img, stats, why := e.run(scrollOptions{MaxHeight: 2000})
	if why != endLimit || stats.Height != 2040 || img.Rect.Dy() != 2040 {
		t.Fatalf("上限：%v %+v %v", why, stats, img.Bounds())
	}
}

// 画面突然变了（用户点了别处）：暂停等用户；选「继续」就另起一段接着截。
func TestScrollRunPauseResume(t *testing.T) {
	f := newFake(19, 6000, true)
	f.jumpAt, f.other = 2, synthPage(400, 2000, 20)
	e := newFakeEnv(t, f)
	pauses := 0
	e.onPause = func() { pauses++; e.ctrl.Resume() }
	img, stats, why := e.run(scrollOptions{})
	if why != endDone || pauses != 1 || stats.Segments != 2 {
		t.Fatalf("应暂停一次、分两段、滚到底：%v 暂停 %d 段 %d", why, pauses, stats.Segments)
	}
	// 第一段：首帧加一步 360；第二段：另一页从 720 起到底（再滚 360 与 320）
	if want := 960 + 600 + 360 + 320; img.Rect.Dy() != want {
		t.Fatalf("成图高 %d，应为 %d：%+v", img.Rect.Dy(), want, stats)
	}
}

// 暂停时选「完成」：只保留暂停前拼好的部分。
func TestScrollRunPauseFinish(t *testing.T) {
	f := newFake(21, 6000, true)
	f.jumpAt, f.other = 2, synthPage(400, 2000, 22)
	e := newFakeEnv(t, f)
	e.onPause = func() { e.ctrl.Finish() }
	img, stats, why := e.run(scrollOptions{})
	if why != endDone || stats.Segments != 1 || img.Rect.Dy() != 960 {
		t.Fatalf("暂停后完成：%v %+v %v", why, stats, img.Bounds())
	}
}

func TestScrollRunPauseCancel(t *testing.T) {
	f := newFake(23, 6000, true)
	f.jumpAt, f.other = 2, synthPage(400, 2000, 24)
	e := newFakeEnv(t, f)
	e.onPause = func() { e.ctrl.Cancel() }
	if _, _, why := e.run(scrollOptions{}); why != endCancelled {
		t.Fatalf("暂停后取消：%v", why)
	}
}

// 手动模式：不发滚轮，画面由用户自己滚动，滚几次后按完成。
func TestScrollRunManual(t *testing.T) {
	f := newFake(25, 4000, false)
	f.glide = 0
	e := newFakeEnv(t, f)
	scrolls := 0
	f.onSleep = func(n int) {
		switch {
		case n%2 == 1 && scrolls < 5: // 每隔一次等待用户滚 300 像素
			f.target += 300
			scrolls++
		case scrolls == 5:
			e.ctrl.Finish()
		}
	}
	img, stats, why := e.run(scrollOptions{Manual: true})
	if why != endDone || f.steps != 0 || stats.Frames != 6 || img.Rect.Dy() != 2100 {
		t.Fatalf("手动：%v 滚轮 %d 次 %+v %v", why, f.steps, stats, img.Bounds())
	}
	if !rowsEqual(img, f.page, 0, 0, 2100) {
		t.Fatal("成图应与页面开头一致")
	}
}

// 区域矮的时候少滚几格，保证相邻两帧重叠够多。
func TestStepFor(t *testing.T) {
	for h, want := range map[int]int{200: 1, 400: 2, 600: 3, 1200: 3} {
		if got := stepFor(h, 3); got != want {
			t.Errorf("高 %d：每步 %d 格，应为 %d", h, got, want)
		}
	}
	if got := stepFor(600, 6); got != 3 {
		t.Errorf("区域装不下 6 格时应减到 3，实际 %d", got)
	}
}

// 发滚轮失败（目标以管理员身份运行等）：原因要带到结果里，界面好说明。
func TestScrollRunWheelError(t *testing.T) {
	f := newFake(27, 3000, true)
	e := newFakeEnv(t, f)
	oldWheel := sendWheel
	t.Cleanup(func() { sendWheel = oldWheel })
	sendWheel = func(image.Point, int) error { return errors.New("被系统拦下") }
	_, stats, why := e.run(scrollOptions{})
	if why != endNoRespond || stats.WheelErr == nil || stats.WheelErr.Error() != "被系统拦下" {
		t.Fatalf("应报不响应并带上原因：%v %+v", why, stats.WheelErr)
	}
}

// paused 报告循环过程中有没有暂停过。
func (e *fakeEnv) paused() bool {
	for _, p := range e.log {
		if p.Paused {
			return true
		}
	}
	return false
}

// jumpy 是一段「下拉后的动画」：滚完之后先停 300ms，换一副样子再停 180ms，再换一副停
// 300ms，到第 17 截才真停稳——只看相邻两截的等待会截在第一个停顿里。
func jumpy(_, polls int) int {
	switch {
	case polls >= 17:
		return 0
	case polls >= 11:
		return 30
	case polls >= 8:
		return 60
	}
	return 100
}

// 网页下拉后要跳 1 秒多才停稳，中途还有停顿：要等到真停稳再截，成图里不能带半截动画。
func TestScrollRunWaitsForSettle(t *testing.T) {
	f := newFake(29, 3000, true)
	f.settle = jumpy
	e := newFakeEnv(t, f)
	img, stats, why := e.run(scrollOptions{})
	if why != endDone || e.paused() {
		t.Fatalf("应不等用户、一路滚到底：%v 暂停 %v", why, e.paused())
	}
	if stats.Frames != 8 || stats.Height != 3000 || !rowsEqual(img, f.page, 0, 0, 3000) {
		t.Fatalf("成图应与整页一致：%+v %v", stats, img.Bounds())
	}
	settling := false
	for _, p := range e.log {
		settling = settling || p.Settling > 0
	}
	if last := e.log[len(e.log)-1]; !settling || last.Settling != 0 {
		t.Fatalf("等的时候应通报「页面还在变化」，拼上后清掉：%+v", e.log)
	}
}

// 这页很跳：第一步滚完还连着跳了 700 多毫秒。工具认出这一点后，之后每步的停稳时限加倍——
// 后面每步跳与跳之间有 420ms 的停顿，超过基础的 400ms 时限，不加倍就会截在停顿里。
func TestScrollRunLearnsJumpyPage(t *testing.T) {
	f := newFake(33, 3000, true)
	f.settle = func(step, polls int) int {
		if step == 1 { // 一直跳到第 12 截才停，中间的停顿都不到 200ms
			switch {
			case polls >= 12:
				return 0
			case polls >= 9:
				return 100
			case polls >= 6:
				return 30
			case polls >= 3:
				return 60
			}
			return 100
		}
		switch { // 之后每一步：先停 420ms，再跳两下才停稳
		case polls >= 22:
			return 0
		case polls >= 13:
			return 30
		case polls >= 10:
			return 60
		}
		return 100
	}
	e := newFakeEnv(t, f)
	img, stats, why := e.run(scrollOptions{})
	if why != endDone || e.paused() || stats.Frames != 8 || !rowsEqual(img, f.page, 0, 0, 3000) {
		t.Fatalf("认出这页很跳之后应等到真停稳：%v 暂停 %v %+v", why, e.paused(), stats)
	}
}

// 常驻的小块动画（加载转圈、闪烁的光标）不该拖住整幅画面：每一步只等一个停稳时限，
// 不会等到 3 秒的上限。
func TestScrollRunSmallAnimationKeepsPace(t *testing.T) {
	f := newFake(30, 3000, true)
	f.anim, f.animDelta = image.Rect(380, 10, 396, 26), 40
	e := newFakeEnv(t, f)
	_, stats, why := e.run(scrollOptions{})
	if why != endDone || e.paused() || stats.Frames != 8 || stats.Height != 3000 {
		t.Fatalf("小块动画不该影响拼接：%v 暂停 %v %+v", why, e.paused(), stats)
	}
	if used := e.elapsed(); used > 8*(settleMax-500*time.Millisecond) {
		t.Fatalf("每步都在等到上限：共用 %.1f 秒", used.Seconds())
	}
}

// 页面底部有一大片在慢慢变（呼吸灯、渐变的横幅）：画面「动了」但内容没滚，
// 要按没滚处理——连滚两下都不动就是到底了，不能空转不停。
func TestScrollRunSubtleAnimationAtBottom(t *testing.T) {
	f := newFake(31, 3000, true)
	f.anim, f.animDelta = image.Rect(0, 0, 100, 120), 8 // 占画面 5%：算动了，但拼接器看来内容没变
	e := newFakeEnv(t, f)
	f.onSleep = func(n int) {
		if n > 3000 { // 旧实现在这里永远转下去
			e.ctrl.Cancel()
		}
	}
	_, stats, why := e.run(scrollOptions{})
	if why != endDone || e.paused() || stats.Frames != 8 {
		t.Fatalf("到底后应自动结束：%v 暂停 %v %+v", why, e.paused(), stats)
	}
}

// 等画面停稳的时候按了「完成」：还在滚的这一帧不要，保留已拼好的部分，也不干等到停稳。
func TestScrollRunFinishWhileSettling(t *testing.T) {
	f := newFake(32, 6000, true)
	f.glide = 40 // 慢慢滑：一次 360 像素要滑 9 截
	e := newFakeEnv(t, f)
	wheels, sinceWheel := 0, 0
	f.onWheel = func(int) { wheels++; sinceWheel = 0 }
	f.onSleep = func(int) {
		if sinceWheel++; wheels == 2 && sinceWheel == 3 { // 第 2 步滑到一半时按完成
			e.ctrl.Finish()
		}
	}
	_, stats, why := e.run(scrollOptions{})
	if why != endDone || e.paused() || stats.Frames != 2 {
		t.Fatalf("等待中按完成：%v 暂停 %v %+v", why, e.paused(), stats)
	}
}

// 状态条在等画面停稳时说明是在等、不是卡住；拼上了就恢复原来的文案。
func TestHudTextSettling(t *testing.T) {
	title, detail := hudText(hudAuto, scrollProgress{Frames: 3, Settling: 1200 * time.Millisecond}, nil)
	if title != "页面还在变化，等它停稳再截" || !strings.Contains(detail, "1.2 秒") || !strings.Contains(detail, "3 屏") {
		t.Fatalf("等待时的文案：%q / %q", title, detail)
	}
	if title, _ := hudText(hudManual, scrollProgress{Settling: time.Second}, nil); title != "页面还在变化，等它停稳再截" {
		t.Fatalf("手动模式等画面时也是这句：%q", title)
	}
	if title, _ := hudText(hudManual, scrollProgress{Frames: 3}, nil); title != "请自己向下滚动，滚到底后按 Enter 完成" {
		t.Fatalf("不等了应恢复原文案：%q", title)
	}
	if title, _ := hudText(hudPaused, scrollProgress{Paused: true, Settling: time.Second}, nil); title != "画面变化对不上位，已暂停" {
		t.Fatalf("暂停的提示优先：%q", title)
	}
}
