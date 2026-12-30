package screenshot

import (
	"errors"
	"image"
	"image/color"

	"github.com/yockii/work_tool/internal/screencap"
)

// 「截这个窗口」的成图：先取窗口自己的画面，不行再退回屏幕快照。
//
// 普通截图截的是屏幕上看得见的东西：目标窗口被别的窗口挡住一半，成图里那一半就是挡它的
// 窗口。screencap.CaptureWindow 向桌面合成器要窗口自己的画面，挡住的部分也拿得到，还
// 不用把窗口提到前台。它不是百分百可靠——Chrome、Electron 这类靠 GPU 合成的窗口偶尔交出
// 一张全黑的图——所以拿到后要和屏幕快照比一比，不对劲就当没截到。

// ownPicture 取窗口 w 自己的整幅画面并校验：取不到、截图时窗口挪过或改过大小、截成了
// 一张黑图，都报错。比对用的屏幕快照顺带返回（截不到屏幕时为 nil，没法比就信窗口画面）。
func ownPicture(w screencap.Window) (cand, snap *image.RGBA, err error) {
	cand, err = captureWindow(w.Handle)
	if err != nil {
		return nil, nil, err
	}
	if cand == nil {
		return nil, nil, errors.New("窗口没有交出画面")
	}
	if cur, ok := windowBounds(w.Handle); !ok || cur != w.Bounds {
		return nil, nil, errors.New("截图时窗口挪了位置或改了大小，再试一次")
	}
	snap, _ = captureRect(w.Bounds)
	if snap != nil && brokenCapture(cand, snap, w, w.Bounds) {
		return nil, nil, errors.New("窗口交出的是一张黑图（靠 GPU 合成的窗口偶尔如此）")
	}
	return cand, snap, nil
}

// windowImage 是「截窗口 w」的成图，选区 sel 落在窗口里（屏幕坐标），snap 是屏幕快照上
// 按选区裁下来的那一块。先试窗口自己的画面；不行就退回 snap。第二个返回值说明成图是不是
// 窗口自己的画面。
func windowImage(w screencap.Window, snap *image.RGBA, sel image.Rectangle) (*image.RGBA, bool) {
	cand, _, err := ownPicture(w)
	if err != nil {
		return snap, false
	}
	// 窗口伸出显示器时选区被裁过：按选区在窗口里的位置裁出同样的一块
	local := sel.Sub(w.Bounds.Min).Intersect(cand.Rect)
	if local.Empty() || local.Dx() != snap.Rect.Dx() || local.Dy() != snap.Rect.Dy() {
		return snap, false
	}
	return cloneRGBA(cand.SubImage(local).(*image.RGBA)), true
}

// brokenCapture 判断窗口自己的画面是不是截坏了：露在屏幕上的那部分，快照里并不黑、
// 窗口画面却黑，就是截坏了（GPU 合成的窗口失败时给一张全黑）。只看露出来的部分——
// 挡在它前面的窗口下面是什么，快照里看不出来；窗口本来就是黑的（终端、视频）也不算。
func brokenCapture(cand, snap *image.RGBA, w screencap.Window, sel image.Rectangle) bool {
	var cover []image.Rectangle // 挡在它前面的窗口（Windows() 按从上层到下层列）
	for _, o := range listWindows() {
		if o.Handle == w.Handle {
			break
		}
		cover = append(cover, o.Bounds)
	}
	darkCand, darkSnap, n := 0, 0, 0
	for y := 0; y < cand.Rect.Dy(); y += 8 {
		for x := 0; x < cand.Rect.Dx(); x += 8 {
			at := sel.Min.Add(image.Pt(x, y))
			hidden := false
			for _, c := range cover {
				if at.In(c) {
					hidden = true
					break
				}
			}
			if hidden {
				continue
			}
			if isDark(cand.RGBAAt(x, y)) {
				darkCand++
			}
			if isDark(snap.RGBAAt(x, y)) {
				darkSnap++
			}
			n++
		}
	}
	return n >= 64 && float64(darkCand) >= float64(n)*0.95 && float64(darkSnap) < float64(n)*0.5
}

func isDark(c color.Color) bool {
	r, g, b, _ := c.RGBA()
	return r < 0x0800 && g < 0x0800 && b < 0x0800 // 16 位预乘值：约等于 8/255
}
