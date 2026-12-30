package screenshot

import (
	"image"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/appearance"
	"github.com/yockii/work_tool/internal/screencap"
)

// 选区逻辑与提示摆位：不开真窗口，只测 session/overlay 的几何与交互（物理像素）。

func newTestSession(t *testing.T) (*session, *overlay) {
	t.Helper()
	oldWin, oldCur := windowAt, cursorPos
	t.Cleanup(func() { windowAt, cursorPos = oldWin, oldCur })
	windowAt = func(image.Point) (screencap.Window, bool) { return screencap.Window{}, false }
	cursorPos = func() image.Point { return image.Pt(10, 10) }
	o := &overlay{mon: screencap.Monitor{Bounds: image.Rect(0, 0, 1920, 1080)}, scale: 1.5,
		disp: mygo.Display{Bounds: mygo.Rectangle{Width: 1280, Height: 720}, ScaleFactor: 1.5}}
	s := &session{active: o}
	o.s = s
	s.overlays = []*overlay{o}
	return s, o
}

func TestSessionDragNewSelection(t *testing.T) {
	s, o := newTestSession(t)
	s.press(o, image.Pt(100, 100))
	s.drag(o, image.Pt(500, 400))
	if got := s.sel; got != image.Rect(100, 100, 500, 400) {
		t.Fatalf("拖动中选区 %v", got)
	}
	s.release(o, image.Pt(500, 400))
	if s.mode != dragNone || !s.hasSel() || s.active != o {
		t.Fatalf("松手后：mode %v sel %v active %v", s.mode, s.sel, s.active)
	}
	// 反方向拖也一样（先清掉旧选区，免得按在它的角手柄上）
	s.clearSel()
	s.press(o, image.Pt(500, 400))
	s.drag(o, image.Pt(100, 100))
	if got := s.sel; got != image.Rect(100, 100, 500, 400) {
		t.Fatalf("反向拖动选区 %v", got)
	}
}

func TestSessionClickPicksWindow(t *testing.T) {
	s, o := newTestSession(t)
	windowAt = func(image.Point) (screencap.Window, bool) {
		return screencap.Window{Handle: 7, Bounds: image.Rect(50, 50, 850, 650)}, true
	}
	s.press(o, image.Pt(200, 200))
	s.release(o, image.Pt(200, 200))
	if s.sel != image.Rect(50, 50, 850, 650) {
		t.Fatalf("单击应选中光标下的窗口：%v", s.sel)
	}
	// 窗口伸出显示器（最大化的看不见的边）：夹到显示器内
	s.clearSel()
	windowAt = func(image.Point) (screencap.Window, bool) {
		return screencap.Window{Handle: 8, Bounds: image.Rect(-8, -8, 1928, 1088)}, true
	}
	s.press(o, image.Pt(200, 200))
	s.release(o, image.Pt(200, 200))
	if s.sel != image.Rect(0, 0, 1920, 1080) {
		t.Fatalf("应夹到显示器内：%v", s.sel)
	}
}

func TestSessionClickOutsideClears(t *testing.T) {
	s, o := newTestSession(t)
	s.sel = image.Rect(10, 10, 50, 50)
	s.press(o, image.Pt(300, 300)) // 按在选区外：开始拖新选区，旧的没了
	if s.hasSel() {
		t.Fatal("按下时旧选区应清掉")
	}
	s.release(o, image.Pt(300, 300))
	if s.hasSel() {
		t.Fatalf("空白处单击不该留下选区：%v", s.sel)
	}
}

func TestSessionMoveAndResize(t *testing.T) {
	s, o := newTestSession(t)
	s.sel = image.Rect(100, 100, 300, 200)
	// 拖右下角手柄
	s.press(o, image.Pt(303, 204))
	if s.mode != dragResize || s.handle != 2 {
		t.Fatalf("应抓住右下角手柄：mode %v handle %d", s.mode, s.handle)
	}
	s.drag(o, image.Pt(400, 260))
	s.release(o, image.Pt(400, 260))
	if s.sel != image.Rect(100, 100, 400, 260) {
		t.Fatalf("缩放后 %v", s.sel)
	}
	// 在选区里按住拖动：整个选区挪走
	s.press(o, image.Pt(200, 150))
	if s.mode != dragMove {
		t.Fatalf("选区里按下应是移动：%v", s.mode)
	}
	s.drag(o, image.Pt(250, 180))
	s.release(o, image.Pt(250, 180))
	if s.sel != image.Rect(150, 130, 450, 290) {
		t.Fatalf("移动后 %v", s.sel)
	}
	// 拖到显示器外：夹回来，大小不变
	s.press(o, image.Pt(200, 150))
	s.drag(o, image.Pt(-500, 1900))
	s.release(o, image.Pt(-500, 1900))
	if s.sel != image.Rect(0, 920, 300, 1080) {
		t.Fatalf("应夹在显示器内且大小不变：%v", s.sel)
	}
}

func TestSessionTooSmallIsClick(t *testing.T) {
	s, o := newTestSession(t)
	s.press(o, image.Pt(200, 200))
	s.drag(o, image.Pt(202, 201)) // 不到 4 个逻辑单位
	s.release(o, image.Pt(202, 201))
	if s.hasSel() {
		t.Fatalf("没拖出大小不算选区：%v", s.sel)
	}
}

func TestSessionIgnoresInputWhileScrolling(t *testing.T) {
	s, o := newTestSession(t)
	s.state = pickScrolling
	s.press(o, image.Pt(100, 100))
	s.drag(o, image.Pt(500, 500))
	s.release(o, image.Pt(500, 500))
	if s.hasSel() || s.mode != dragNone {
		t.Fatal("长截图进行中不该响应选区操作")
	}
}

func TestOverlayCoordinates(t *testing.T) {
	// 副屏在主屏右边，150% 缩放：逻辑 (100,40) 是物理 (1920+150, 60)
	o := &overlay{mon: screencap.Monitor{Bounds: image.Rect(1920, 0, 4480, 2160)}, scale: 1.5,
		disp: mygo.Display{Bounds: mygo.Rectangle{X: 1280, Y: 0, Width: 1706, Height: 1440}}}
	if got := o.toPhys(image.Pt(100, 40)); got != image.Pt(2070, 60) {
		t.Fatalf("toPhys: %v", got)
	}
	if got := o.toLocal(image.Rect(1920, 0, 2070, 60)); got != image.Rect(0, 0, 100, 40) {
		t.Fatalf("toLocal: %v", got)
	}
	if got := o.toScreen(image.Pt(100, 40)); got != image.Pt(1380, 40) {
		t.Fatalf("toScreen: %v", got)
	}
}

func TestHandleGeometry(t *testing.T) {
	r := image.Rect(10, 20, 110, 70)
	hs := handles(r)
	want := [8]image.Point{{10, 20}, {110, 20}, {110, 70}, {10, 70}, {60, 20}, {60, 70}, {10, 45}, {110, 45}}
	if hs != want {
		t.Fatalf("手柄位置 %v", hs)
	}
	if handleHit(r, image.Pt(13, 24), 5) != 0 || handleHit(r, image.Pt(50, 50), 5) != -1 {
		t.Fatal("手柄命中不对")
	}
	for h, p := range []image.Point{{0, 0}, {200, 0}, {200, 100}, {0, 100}, {60, 0}, {60, 100}, {0, 45}, {200, 45}} {
		got, want := resizeSel(r, h, p), expand(r, h, p)
		if h < 4 {
			want = rectBetween(p, hs[(h+2)%4]) // 角手柄：对面那个角不动
		}
		if got != want {
			t.Fatalf("手柄 %d 拖到 %v：%v，应为 %v", h, p, got, want)
		}
	}
}

// expand 是边手柄拖动后的期望：只动那一条边。
func expand(r image.Rectangle, handle int, p image.Point) image.Rectangle {
	switch handle {
	case 4:
		return rectBetween(image.Pt(r.Min.X, p.Y), image.Pt(r.Max.X, r.Max.Y))
	case 5:
		return rectBetween(image.Pt(r.Min.X, r.Min.Y), image.Pt(r.Max.X, p.Y))
	case 6:
		return rectBetween(image.Pt(p.X, r.Min.Y), image.Pt(r.Max.X, r.Max.Y))
	default:
		return rectBetween(image.Pt(r.Min.X, r.Min.Y), image.Pt(p.X, r.Max.Y))
	}
}

func TestPlaceBoxAndLabel(t *testing.T) {
	// 选区靠下：工具条翻到上方
	if x, y := placeBox(image.Rect(500, 1000, 700, 1070), 340, 48, 1920, 1080); y != 942 || x != 430 {
		t.Fatalf("靠下应翻到上方：x %d y %d", x, y)
	}
	// 选区靠左：工具条不越过左边
	if x, _ := placeBox(image.Rect(0, 100, 50, 200), 340, 48, 1920, 1080); x != 8 {
		t.Fatalf("靠左应贴边：x %d", x)
	}
	// 选区靠右：不越过右边
	if x, _ := placeBox(image.Rect(1800, 100, 1900, 200), 340, 48, 1920, 1080); x != 1920-8-340 {
		t.Fatalf("靠右应贴边：x %d", x)
	}
	// 标签在右下角外；靠右翻到左侧外；再不行放到选区里
	if x, y := placeLabel(image.Rect(100, 100, 200, 200), 80, 26, 1920, 1080); x != 210 || y != 210 {
		t.Fatalf("标签应在右下角外：%d %d", x, y)
	}
	if x, _ := placeLabel(image.Rect(1800, 100, 1910, 200), 80, 26, 1920, 1080); x != 1800-10-80 {
		t.Fatalf("标签应翻到左侧外：x %d", x)
	}
	// 选区贴着左上角：右下方放得下就放右下
	if x, y := placeLabel(image.Rect(0, 0, 30, 30), 80, 26, 1920, 1080); x != 40 || y != 40 {
		t.Fatalf("右下方放得下：%d %d", x, y)
	}
	// 选区贴着右下角：标签翻到左侧、上方外
	if x, y := placeLabel(image.Rect(1850, 1040, 1910, 1070), 80, 26, 1920, 1080); x != 1760 || y != 1004 {
		t.Fatalf("右下角应翻到左上：%d %d", x, y)
	}
}

func TestHudPlace(t *testing.T) {
	o := &overlay{scale: 1, disp: mygo.Display{Bounds: mygo.Rectangle{Width: 1920, Height: 1080},
		WorkArea: mygo.Rectangle{Width: 1920, Height: 1040}}}
	s := &session{active: o, overlays: []*overlay{o}}
	// 选区靠下：下方放不下，放上方
	s.sel = image.Rect(500, 900, 900, 1050)
	if r, over := hudPlace(s); over || r.Y != 900-10-hudH || r.X != 500+200-300 {
		t.Fatalf("应放上方且水平居中：%+v overlaps %v", r, over)
	}
	// 选区居中：放下方；选区靠左时不越过左边
	s.sel = image.Rect(100, 100, 200, 300)
	if r, over := hudPlace(s); over || r.Y != 300+10 || r.X != 8 {
		t.Fatalf("应放下方并贴左边：%+v overlaps %v", r, over)
	}
	// 选区占满整屏高度：本显示器没地方，放别的显示器
	s.sel = image.Rect(0, 0, 1920, 1080)
	other := &overlay{disp: mygo.Display{Bounds: mygo.Rectangle{X: 1920, Width: 1920, Height: 1080},
		WorkArea: mygo.Rectangle{X: 1920, Width: 1920, Height: 1040}}}
	s.overlays = []*overlay{o, other}
	if r, over := hudPlace(s); over || r.X != 1920+(1920-hudW)/2 || r.Y != (1040-hudH)/2 {
		t.Fatalf("应放到另一台显示器中央：%+v overlaps %v", r, over)
	}
	// 只有一台显示器：只能盖在选区上，标记出来
	s.overlays = []*overlay{o}
	if _, over := hudPlace(s); !over {
		t.Fatal("没地方时应标记为盖在选区上")
	}
}

func TestBorderRects(t *testing.T) {
	rs := borderRects(image.Rect(100, 200, 300, 500))
	want := [4]mygo.Rectangle{
		{X: 96, Y: 196, Width: 208, Height: 4},  // 上
		{X: 96, Y: 500, Width: 208, Height: 4},  // 下
		{X: 96, Y: 200, Width: 4, Height: 300},  // 左
		{X: 300, Y: 200, Width: 4, Height: 300}, // 右
	}
	if rs != want {
		t.Fatalf("边框位置 %v，应为 %v", rs, want)
	}
	// 没有一条伸进选区里面
	for i, r := range rs {
		b := image.Rect(r.X, r.Y, r.X+r.Width, r.Y+r.Height)
		if b.Intersect(image.Rect(100, 200, 300, 500)).Empty() == false {
			t.Fatalf("第 %d 条边框伸进了选区：%v", i, b)
		}
	}
}

// 覆盖层的构建：没选区时给提示，拖出选区后有尺寸标签与工具条。
func TestOverlayView(t *testing.T) {
	s, o := newTestSession(t)
	o.s.state = pickSelect
	tt := ui.NewTester(o.view, 1280, 720)
	tt.Frame()
	if !tt.HasText("拖拽框选") {
		t.Fatal("没选区时应有操作提示")
	}
	s.press(o, image.Pt(300, 300))
	s.drag(o, image.Pt(900, 780))
	s.release(o, image.Pt(900, 780))
	tt.Frame()
	if !tt.HasText("600 × 480") || !tt.HasText("完成 ⏎") || !tt.HasText("长截图 A") {
		t.Fatalf("选出后应有尺寸标签与工具条：%v", tt.Texts())
	}
	s.long = true
	tt.Frame()
	if !tt.HasText("开始长截图 ⏎") {
		t.Fatalf("长截图模式主按钮应变：%v", tt.Texts())
	}
}

// 覆盖层真的把压暗图铺满了：无头渲染后抽样像素应是压暗色而不是背景。
func TestOverlayDrawsDimImage(t *testing.T) {
	appearance.Headless()
	_, o := newTestSession(t)
	src := image.NewRGBA(image.Rect(0, 0, 8, 8))
	fillRGBA(src, [4]uint8{200, 100, 50, 255})
	o.full = src
	o.fullBmp = ui.NewBitmap(src)
	o.dimBmp = ui.NewBitmap(dimImage(src))
	tt := ui.NewTester(o.view, 200, 150)
	tt.Frame()
	img := tt.Image()
	if img == nil {
		t.Fatal("没有渲染出图像")
	}
	for _, p := range []image.Point{{20, 120}, {100, 130}, {180, 140}} { // 避开顶部的提示条
		c := img.RGBAAt(p.X, p.Y)
		// 200,100,50 的 55% = 110,55,27
		if absDiff(int(c.R), 110) > 3 || absDiff(int(c.G), 55) > 3 || absDiff(int(c.B), 27) > 3 {
			t.Fatalf("%v 处像素 %v，应为压暗后的 (110,55,27)", p, c)
		}
	}
}

// 拖出选区后：选区里露出原图，外面仍是压暗的；顶部提示条只在顶部一行，不盖住中间。
func TestOverlaySelectionHole(t *testing.T) {
	appearance.Headless()
	_, o := newTestSession(t)
	o.scale = 1
	src := image.NewRGBA(image.Rect(0, 0, 8, 8))
	fillRGBA(src, [4]uint8{200, 100, 50, 255})
	o.full, o.fullBmp, o.dimBmp = src, ui.NewBitmap(src), ui.NewBitmap(dimImage(src))
	s := o.s
	s.press(o, image.Pt(120, 150))
	s.drag(o, image.Pt(280, 240))
	s.release(o, image.Pt(280, 240))
	tt := ui.NewTester(o.view, 400, 300)
	tt.Frame()
	img := tt.Image()
	want := map[image.Point][4]uint8{
		{200, 200}: {200, 100, 50, 255}, // 选区里：原图
		{60, 280}:  {110, 55, 27, 255},  // 选区外：压暗
		{60, 40}:   {110, 55, 27, 255},  // 提示条那一行的两侧：没有选区后提示条已消失
	}
	for p, w := range want {
		if got := img.RGBAAt(p.X, p.Y); got.R != w[0] || got.G != w[1] || got.B != w[2] {
			t.Errorf("%v 处像素 %v，应为 %v", p, got, w)
		}
	}
}

// 在选区里双击就该直接确认；第一次单击落在选区外、或还没选出选区时不算。
func TestDoubleClickConfirms(t *testing.T) {
	s, o := newTestSession(t)
	s.sel, s.active = image.Rect(100, 100, 500, 400), o
	if !s.doubleConfirm(o, image.Pt(200, 200), 2) {
		t.Fatal("选区里双击应确认")
	}
	if s.doubleConfirm(o, image.Pt(200, 200), 1) {
		t.Fatal("单击不确认")
	}
	if s.doubleConfirm(o, image.Pt(600, 200), 2) {
		t.Fatal("选区外双击不确认")
	}
	s.state = pickScrolling
	if s.doubleConfirm(o, image.Pt(200, 200), 2) {
		t.Fatal("长截图进行中不确认")
	}
}

// 倒计时只罩住选区：选区外仍是压暗的桌面，选区里是半透明的黑罩。
func TestOverlayCountdownInsideSelection(t *testing.T) {
	appearance.Headless()
	_, o := newTestSession(t)
	o.scale = 1
	src := image.NewRGBA(image.Rect(0, 0, 8, 8))
	fillRGBA(src, [4]uint8{200, 100, 50, 255})
	o.full, o.fullBmp, o.dimBmp = src, ui.NewBitmap(src), ui.NewBitmap(dimImage(src))
	s := o.s
	s.press(o, image.Pt(400, 250))
	s.drag(o, image.Pt(880, 550))
	s.release(o, image.Pt(880, 550))
	s.beginCountdown()
	tt := ui.NewTester(o.view, 1280, 720)
	tt.Frame()
	img := tt.Image()
	if c := img.RGBAAt(100, 100); c.R != 110 || c.G != 55 || c.B != 27 {
		t.Fatalf("选区外应仍是压暗色，实际 %v", c)
	}
	// 选区边框还在（强调色）
	if c := img.RGBAAt(400, 400); c.R != 0x2F || c.G != 0x7C || c.B != 0xF6 {
		t.Fatalf("选区左边框应还在，实际 %v", c)
	}
	// 选区里：原图被半透明罩压暗（约 45% 亮度），但还看得见底色，不是纯黑
	if c := img.RGBAAt(640, 400); c.R < 40 || c.R > 180 {
		t.Fatalf("选区里应被半透明罩住，实际 %v", c)
	}
}
