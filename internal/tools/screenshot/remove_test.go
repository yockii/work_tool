package screenshot

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/appearance"
)

// queueMain 把「排到主线程下一轮」的函数攒起来，测试再亲手跑。
func queueMain(t *testing.T) *[]func() {
	t.Helper()
	var q []func()
	old := onMainSoon
	onMainSoon = func(fn func()) { q = append(q, fn) }
	t.Cleanup(func() { onMainSoon = old })
	return &q
}

// 历史条上右键「删除」当前这张：列表在构建过程中变短，历史条不能越界崩溃
// （用户实测一点删除整个程序退出）；删完自动打开剩下的第一张。
func TestPanelRemoveFromContextMenu(t *testing.T) {
	appearance.Headless()
	fakeSettings(t)
	h := openHistory(t.TempDir())
	h.add(solidRGBA(400, 300, 1), kindShot)
	h.add(solidRGBA(300, 200, 2), kindShot)
	p := newPage()
	p.hist = h
	p.reload()
	items := p.hist.list() // 新的在前
	p.cur, p.img, p.doc = &items[0], solidRGBA(300, 200, 2), newDoc(300, 200)
	p.fit = true
	queued := queueMain(t)
	tt := ui.NewTester(p.View, 1100, 760)
	tt.Frame()
	tt.Advance(time.Millisecond)
	tt.Frame()
	// 右键第一张缩略图（历史条在窗口底部），点「删除」
	tt.RightClickAt(40, 735)
	tt.Frame()
	tt.Frame()
	if err := tt.ChooseMenuItem("删除"); err != nil {
		t.Fatalf("菜单里应能选「删除」：%v（菜单 %v）", err, tt.Menu())
	}
	tt.Frame() // 选中的回调在这一帧的构建里跑：这里以前会越界崩溃
	tt.Frame()
	for len(*queued) > 0 {
		fn := (*queued)[0]
		*queued = (*queued)[1:]
		fn()
	}
	tt.Frame()
	tt.Advance(time.Millisecond)
	tt.Frame()
	if got := h.list(); len(got) != 1 || got[0].W != 400 || len(p.items) != 1 {
		t.Fatalf("应只剩 400 宽的那张：历史 %+v 面板 %d", got, len(p.items))
	}
}
