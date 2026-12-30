package img2pdf

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// 编辑器三个视图里滚轮向前都是放大、向后缩小，步幅与截图面板一致（共用 uiutil.WheelZoom）。
// 早先写的是 DY 为正时放大，而 MyGo 的 DY 向前滚是负数，结果向前滚反而缩小。
func TestEditorWheelZoomDirection(t *testing.T) {
	const notch = -99 // Windows 上一格滚轮向前的 DY（每格 3 行、每行 33）
	p := newPage()
	src := tiltedLines(400, 300)
	p.items = append(p.items, &item{id: 1, name: "scan.png", small: src})
	pw := &imageEditor{page: p, itemID: 1, title: "scan.png", zoom: 2, vzoom: 2}
	pw.resultImg = src

	scroll := func(mode int, dy float32) {
		pw.mode = mode
		if !pw.stageInput(ui.InputEvent{Kind: ui.InputScroll, X: 100, Y: 100, DY: dy}) {
			t.Fatalf("视图 %d 应处理滚轮", mode)
		}
	}
	for _, mode := range []int{0, 1, 2} { // 结果视图、调整视图、框选视图
		zoom := func() float64 {
			if mode == 1 {
				return float64(pw.zoom)
			}
			return float64(pw.vzoom)
		}
		before := zoom()
		scroll(mode, notch)
		if got := zoom(); !(got > before && got < before*1.3) {
			t.Fatalf("视图 %d：向前滚一格应放大约 1.22 倍：%v → %v", mode, before, got)
		}
		scroll(mode, -notch)
		scroll(mode, -notch)
		if got := zoom(); !(got < before) {
			t.Fatalf("视图 %d：向后滚应缩小：%v → %v", mode, before, got)
		}
		pw.zoom, pw.vzoom = 2, 2
	}
}
