package screenshot

import (
	"errors"
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/appearance"
	"github.com/yockii/work_tool/internal/screencap"
)

var pickWins = []screencap.Window{
	{Handle: 11, Bounds: image.Rect(0, 0, 1200, 800), Title: "记事本"},
	{Handle: 12, Bounds: image.Rect(100, 100, 1300, 900), Title: "yockii - 文件资源管理器"},
	{Handle: 13, Bounds: image.Rect(-1920, 0, 0, 1080), Title: "Google Chrome"},
	{Handle: 14, Bounds: image.Rect(0, 0, 300, 200), Title: ""},
}

// directMain 让后台线程的「排到主线程」变成把函数交给测试，测试再亲手调——顺序确定，不带竞争。
func directMain(t *testing.T) <-chan func() {
	t.Helper()
	fns := make(chan func(), 16)
	old := runOnMain
	runOnMain = func(fn func()) { fns <- fn }
	t.Cleanup(func() { runOnMain = old })
	return fns
}

func TestPickSize(t *testing.T) {
	for n, wantH := range map[int]int{0: 242, 1: 242, 4: 242, 5: 400, 8: 400, 9: 558, 40: 560} {
		if w, h := pickSize(n); w != pickMaxW || h != wantH {
			t.Errorf("%d 个窗口：%d×%d，高度应为 %d", n, w, h, wantH)
		}
	}
}

// 选中一个窗口：后台取它自己的画面，取到了交给 onPick，小窗关掉。
func TestWindowPickerPick(t *testing.T) {
	f := &fakeWinCap{img: gradient(image.Rect(0, 0, 1200, 800)), windows: pickWins}
	installWinCap(t, f)
	fns := directMain(t)
	p := newWindowPicker(pickableWindows())
	if len(p.items) != 4 || p.items[1].w.Handle != 12 {
		t.Fatalf("应列出 4 个窗口：%+v", p.items)
	}
	var gotW screencap.Window
	var gotImg *image.RGBA
	p.onPick = func(w screencap.Window, img *image.RGBA) { gotW, gotImg = w, img }
	closed := 0
	p.onClose = func() { closed++ }

	f.bounds = pickWins[1].Bounds
	p.pick(1)
	if p.busy == "" {
		t.Fatal("截取期间应显示正在截")
	}
	select {
	case fn := <-fns:
		fn()
	case <-time.After(time.Second):
		t.Fatal("没把结果排回来")
	}
	if gotW.Handle != 12 || gotImg == nil || gotImg.Rect.Dx() != 1200 || closed != 1 {
		t.Fatalf("应截到第 2 个窗口自己的画面：%+v %v 关窗 %d", gotW, gotImg.Bounds(), closed)
	}
	if !p.isClosed() || p.busy != "" {
		t.Fatalf("截到后小窗应关掉：%v %q", p.isClosed(), p.busy)
	}
	p.close()
	if closed != 1 {
		t.Fatalf("关两次只该通知一次：%d", closed)
	}
}

// 取不到画面（最小化、卡死、黑图）：留在小窗里说明原因，不退回屏幕快照，也不交给 onPick。
func TestWindowPickerPickFails(t *testing.T) {
	f := &fakeWinCap{err: errors.New("窗口没有响应（它的界面可能卡住了）"), windows: pickWins}
	installWinCap(t, f)
	fns := directMain(t)
	p := newWindowPicker(pickableWindows())
	picked := false
	p.onPick = func(screencap.Window, *image.RGBA) { picked = true }
	p.pick(0)
	(<-fns)()
	if picked || p.isClosed() || p.note == "" {
		t.Fatalf("取不到应留在小窗里说明：picked=%v closed=%v note=%q", picked, p.isClosed(), p.note)
	}
	// 截出黑图而屏幕上它并不黑：同样算取不到
	f.err = nil
	f.img, f.bounds = solidWin(pickWins[0].Bounds, 0), pickWins[0].Bounds
	p.pick(0)
	(<-fns)()
	if picked || p.isClosed() || p.note == "" {
		t.Fatalf("黑图应算取不到：picked=%v note=%q", picked, p.note)
	}
}

// 小窗的画面：列出窗口标题，点一个卡片就截它。
func TestWindowPickerView(t *testing.T) {
	appearance.Headless()
	f := &fakeWinCap{img: gradient(image.Rect(0, 0, 1200, 800)), bounds: pickWins[0].Bounds, windows: pickWins}
	installWinCap(t, f)
	fns := directMain(t)
	p := newWindowPicker(pickableWindows())
	for i := range p.items {
		p.items[i].thumb = ui.NewBitmap(thumbOf(gradient(pickWins[i].Bounds), 200))
	}
	picked := -1
	p.onPick = func(w screencap.Window, _ *image.RGBA) { picked = int(w.Handle) }
	w, h := pickSize(len(p.items))
	tt := ui.NewTester(p.view, w, h)
	tt.Frame()
	tt.Advance(time.Millisecond)
	tt.Frame()
	for _, want := range []string{"选择要截取的窗口", "记事本", "文件资源管理器", "（无标题）", "1200 × 800"} {
		if !tt.HasText(want) {
			t.Fatalf("小窗应显示 %q：%v", want, tt.Texts())
		}
	}
	// 按在第一张卡片（左上角那张）上：真实的点击按下与松开隔着一帧，ClickAt 是同一瞬间的
	tt.Press(110, 150)
	tt.Frame()
	tt.Release(110, 150)
	tt.Frame()
	select {
	case fn := <-fns:
		fn()
	case <-time.After(time.Second):
		t.Fatal("点卡片应开始截取")
	}
	if picked != 11 {
		t.Fatalf("应截第一张卡片对应的窗口，实际 %d", picked)
	}
}

// 键盘也能选：小窗一开焦点就在格子上，方向键选中、Enter 截取。
func TestWindowPickerKeyboard(t *testing.T) {
	appearance.Headless()
	f := &fakeWinCap{img: gradient(image.Rect(0, 0, 1200, 800)), bounds: pickWins[1].Bounds, windows: pickWins}
	installWinCap(t, f)
	fns := directMain(t)
	p := newWindowPicker(pickableWindows())
	picked := -1
	p.onPick = func(w screencap.Window, _ *image.RGBA) { picked = int(w.Handle) }
	w, h := pickSize(len(p.items))
	tt := ui.NewTester(p.view, w, h)
	tt.Frame()
	tt.Advance(time.Millisecond)
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if p.sel != 1 || picked != -1 {
		t.Fatalf("方向键只移动选择：%d（已截 %d）", p.sel, picked)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame() // 「确定」是这一帧输入处理完才记下的，下一帧构建时才看得到
	select {
	case fn := <-fns:
		fn()
	case <-time.After(time.Second):
		t.Fatal("Enter 应截取选中的窗口")
	}
	if picked != 12 {
		t.Fatalf("Enter 应截第 2 个窗口，实际 %d", picked)
	}
}
