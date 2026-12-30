package screenshot

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/appearance"
	"github.com/yockii/work_tool/internal/settings"
)

// 面板的无头测试：不碰用户设置文件，不开真窗口。

func fakeSettings(t *testing.T) {
	t.Helper()
	oldLoad, oldUpdate := loadSettings, updateSettings
	loadSettings = settings.Load
	updateSettings = func(func(*settings.Config)) error { return nil }
	t.Cleanup(func() { loadSettings, updateSettings = oldLoad, oldUpdate })
}

func TestPanelDrawUndoRedo(t *testing.T) {
	appearance.Headless()
	fakeSettings(t)
	p := newPage()
	p.img = solidRGBA(400, 300, 7)
	p.doc = newDoc(400, 300)
	p.cur = &entry{ID: "shot-test", W: 400, H: 300, Kind: kindShot}
	p.hist = openHistory(t.TempDir())
	p.fit = true
	tt := ui.NewTester(p.View, 1100, 760)
	tt.Frame()
	tt.Advance(time.Millisecond)
	tt.Frame()
	if p.stageW <= 0 || p.stageH <= 0 {
		t.Fatalf("第二帧应量到舞台尺寸：%v × %v", p.stageW, p.stageH)
	}
	if !tt.HasText("400 × 300") {
		t.Fatalf("状态栏应有尺寸：%v", tt.Texts())
	}
	// 用矩形工具拖一个框：完成后回到选择工具并选中它
	p.choices.Tool = 1
	tt.Frame()
	ax, ay := p.toWindow(image.Pt(20, 30))
	bx, by := p.toWindow(image.Pt(120, 90))
	tt.Press(ax, ay)
	tt.Move(bx, by)
	tt.Release(bx, by)
	tt.Frame()
	if len(p.doc.shapes) != 1 || p.doc.shapes[0].Kind != shapeRect || p.doc.shapes[0].rect() != image.Rect(20, 30, 120, 90) {
		t.Fatalf("应画出一个矩形：%+v", p.doc.shapes)
	}
	if p.tool != toolSelect || p.sel != 0 {
		t.Fatalf("画完应回到选择工具并选中：tool %d sel %d", p.tool, p.sel)
	}
	// 撤销、重做
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if len(p.doc.shapes) != 0 {
		t.Fatalf("撤销后不应还有标注：%+v", p.doc.shapes)
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	tt.Frame()
	if len(p.doc.shapes) != 1 || p.sel != -1 {
		t.Fatalf("重做应恢复标注：%+v sel %d", p.doc.shapes, p.sel)
	}
	// 选择工具：点在矩形边上拖动，整个矩形挪走
	p.sel = 0
	tt.Frame()
	mx, my := p.toWindow(image.Pt(70, 30))
	nx, ny := p.toWindow(image.Pt(90, 50))
	tt.Press(mx, my)
	tt.Move(nx, ny)
	tt.Release(nx, ny)
	tt.Frame()
	if r := p.doc.shapes[0].rect(); r != image.Rect(40, 50, 140, 110) {
		t.Fatalf("拖动后矩形应在 %v：%v", image.Rect(40, 50, 140, 110), r)
	}
	if len(p.doc.undo) != 2 {
		t.Fatalf("拖动应记一次撤销：undo %d", len(p.doc.undo))
	}
	// Delete 删除
	tt.Key(0, ui.KeyDelete)
	tt.Frame()
	if len(p.doc.shapes) != 0 || p.sel != -1 {
		t.Fatalf("Delete 应删掉选中标注：%+v", p.doc.shapes)
	}
}

func TestPanelEmptyState(t *testing.T) {
	appearance.Headless()
	fakeSettings(t)
	p := newPage()
	p.hotkey = "Ctrl+Alt+P"
	tt := ui.NewTester(p.View, 1100, 760)
	tt.Frame()
	tt.Advance(time.Millisecond)
	tt.Frame()
	if !tt.HasText("还没有截图") || !tt.HasText("Ctrl+Alt+P") {
		t.Fatalf("空状态应提示怎么开始：%v", tt.Texts())
	}
}

func TestCanvasHitTesting(t *testing.T) {
	shapes := []shape{
		{Kind: shapeRect, A: [2]int{10, 10}, B: [2]int{100, 60}},
		{Kind: shapeArrow, A: [2]int{0, 100}, B: [2]int{200, 100}, Width: 4},
		{Kind: shapeText, A: [2]int{50, 150}, Size: 20, Text: "你好"},
	}
	if shapeAt(shapes, image.Pt(50, 30), 3) != 0 || shapeAt(shapes, image.Pt(5, 5), 3) != -1 {
		t.Fatal("矩形命中不对")
	}
	if shapeAt(shapes, image.Pt(100, 102), 3) != 1 || shapeAt(shapes, image.Pt(100, 115), 3) != -1 {
		t.Fatal("箭头命中不对")
	}
	if shapeAt(shapes, image.Pt(55, 155), 3) != 2 {
		t.Fatal("文字命中不对")
	}
	// 后画的在上面：重叠处取序号大的
	if shapeAt(shapes, image.Pt(60, 152), 3) != 2 {
		t.Fatal("重叠处应取最上面的")
	}
}

func TestPyramidDraw(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 1000, 500))
	for y := 0; y < 500; y++ {
		for x := 0; x < 1000; x++ {
			i := (y*1000 + x) * 4
			src.Pix[i], src.Pix[i+1], src.Pix[i+2], src.Pix[i+3] = byte(x/4), byte(y/2), 0, 255
		}
	}
	var pyr pyramid
	dst := image.NewRGBA(image.Rect(0, 0, 300, 200))
	fillRGBA(dst, [4]uint8{9, 9, 9, 255})
	pyr.draw(dst, image.Rect(0, 0, 250, 125), src) // 缩小到 1/4：从缓存的那一级画
	if dst.Pix[(10*300+260)*4] != 9 || dst.Pix[(130*300+10)*4] != 9 {
		t.Fatal("目标矩形之外不该被画到")
	}
	// 目标 x=120 对应源图 x≈480，红分量≈120
	if got := int(dst.Pix[(60*300+120)*4]); got < 117 || got > 123 {
		t.Fatalf("缩小后的红分量应在 120 附近：%d", got)
	}
	big := image.NewRGBA(image.Rect(0, 0, 2000, 1200)) // 放大两倍：最近邻，像素值原样
	pyr.draw(big, image.Rect(0, 0, 2000, 1000), src)
	if big.Pix[(200*2000+400)*4] != byte(50) || big.Pix[(200*2000+400)*4+1] != byte(50) {
		t.Fatal("最近邻放大应保持像素值")
	}
}

func solidRGBA(w, h int, v byte) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	fillRGBA(img, [4]uint8{v, v, v, 255})
	return img
}

// 只是重绘不该写设置文件：工具与属性没变就不存盘。
func TestPanelPersistsOnlyOnChange(t *testing.T) {
	appearance.Headless()
	oldLoad, oldUpdate := loadSettings, updateSettings
	t.Cleanup(func() { loadSettings, updateSettings = oldLoad, oldUpdate })
	loadSettings = settings.Load
	writes := 0
	updateSettings = func(func(*settings.Config)) error { writes++; return nil }

	p := newPage()
	p.img = solidRGBA(100, 100, 1)
	p.doc = newDoc(100, 100)
	p.choices.Tool = 1 // 矩形工具（当作是用户之前选好的）
	p.lastChoices = p.choices
	tt := ui.NewTester(p.View, 900, 600)
	for i := 0; i < 5; i++ {
		tt.Frame()
		tt.Advance(time.Millisecond)
	}
	if writes != 0 {
		t.Fatalf("什么都没改却写了 %d 次设置", writes)
	}
}

// 图片放大到超出舞台：被舞台裁掉的部分，源图也要按比例裁掉，不能把整张图压进可见部分。
func TestPyramidDrawClipped(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 100, 100))
	fillRGBA(src, [4]uint8{200, 0, 0, 255})
	for y := 45; y < 55; y++ { // 正中一个 10×10 的黑块
		for x := 45; x < 55; x++ {
			i := (y*100 + x) * 4
			src.Pix[i], src.Pix[i+1], src.Pix[i+2] = 0, 0, 0
		}
	}
	// 目标 200×200，但舞台只有 100×100：应看到源图正中的 50×50 放大 2 倍，黑块变成 20×20
	dst := image.NewRGBA(image.Rect(0, 0, 100, 100))
	var pyr pyramid
	pyr.draw(dst, image.Rect(-50, -50, 150, 150), src)
	black := func(x, y int) bool {
		c := dst.RGBAAt(x, y)
		return c.R < 20 && c.G < 20 && c.B < 20
	}
	if !black(50, 50) || !black(50, 59) || black(50, 62) || !black(41, 50) || black(38, 50) {
		t.Fatalf("黑块应放大成约 20×20 居中：(50,50)%v (50,59)%v (50,62)%v (41,50)%v (38,50)%v",
			dst.RGBAAt(50, 50), dst.RGBAAt(50, 59), dst.RGBAAt(50, 62), dst.RGBAAt(41, 50), dst.RGBAAt(38, 50))
	}
	if c := dst.RGBAAt(5, 50); c.R < 180 {
		t.Fatalf("黑块外应是放大后的红底，实际 %v", c)
	}
	// 走缩小缓存的那条路也一样：目标 200×200 落在 150×150 的画布右下角外面一部分
	big := image.NewRGBA(image.Rect(0, 0, 400, 400))
	for y := range 400 {
		for x := range 400 {
			i := (y*400 + x) * 4
			big.Pix[i], big.Pix[i+1], big.Pix[i+2], big.Pix[i+3] = byte(x/2), byte(y/2), byte((x+y)/4), 255
		}
	}
	small := image.NewRGBA(image.Rect(0, 0, 150, 150))
	pyr.draw(small, image.Rect(100, 100, 300, 300), big)
	level := halfSize(big) // 400→200：可见的 50×50 应与 200 那一级的 (0,0)-(50,50) 一致
	for _, p := range []image.Point{{0, 0}, {120, 120}, {149, 149}, {110, 130}} {
		if got, want := small.RGBAAt(p.X, p.Y), level.RGBAAt(p.X-100, p.Y-100); got != want {
			t.Fatalf("%v 处 %v，应为缓存那一级的 %v", p, got, want)
		}
	}
}

// 滚轮向前（DY 为负）放大，向后缩小，与常见看图软件一致。
func TestPanelWheelZoomDirection(t *testing.T) {
	appearance.Headless()
	fakeSettings(t)
	p := newPage()
	p.img = solidRGBA(400, 300, 1)
	p.doc = newDoc(400, 300)
	p.cur = &entry{ID: "shot-test", W: 400, H: 300, Kind: kindShot}
	p.hist = openHistory(t.TempDir())
	p.fit = true
	tt := ui.NewTester(p.View, 1100, 760)
	tt.Frame()
	tt.Advance(time.Millisecond)
	tt.Frame()
	before := p.scale
	tt.Scroll(550, 400, 0, -100) // 向前滚
	tt.Frame()
	if !(p.scale > before) {
		t.Fatalf("向前滚应放大：%v → %v", before, p.scale)
	}
	tt.Scroll(550, 400, 0, 100) // 向后滚
	tt.Frame()
	tt.Scroll(550, 400, 0, 100)
	tt.Frame()
	if !(p.scale < before) {
		t.Fatalf("向后滚应缩小：%v → %v", before, p.scale)
	}
}
