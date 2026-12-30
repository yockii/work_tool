package screenshot

import (
	"errors"
	"image"
	"image/color"
	"testing"

	"github.com/yockii/work_tool/internal/screencap"
)

// 「截这个窗口」的取舍：窗口自己的画面 vs 屏幕快照。窗口画面、窗口边界、窗口列表都换成假的。

type fakeWinCap struct {
	img     *image.RGBA        // CaptureWindow 交出的画面；nil 表示截不到
	err     error              // 截不到的原因
	bounds  image.Rectangle    // WindowBounds 现在报的边界（空 = 窗口没了）
	snap    *image.RGBA        // 屏幕快照（比对用）；nil 表示一张有内容的图
	windows []screencap.Window // Windows() 列出的窗口，从上层到下层
}

func installWinCap(t *testing.T, f *fakeWinCap) {
	t.Helper()
	oldCap, oldBounds, oldList, oldRect := captureWindow, windowBounds, listWindows, captureRect
	t.Cleanup(func() {
		captureWindow, windowBounds, listWindows, captureRect = oldCap, oldBounds, oldList, oldRect
	})
	captureWindow = func(uintptr) (*image.RGBA, error) { return f.img, f.err }
	windowBounds = func(uintptr) (image.Rectangle, bool) { return f.bounds, f.bounds.Dx() > 0 }
	listWindows = func() []screencap.Window { return f.windows }
	captureRect = func(r image.Rectangle) (*image.RGBA, error) { // 别去截真屏幕
		if f.snap != nil {
			return f.snap, nil
		}
		return gradient(r), nil
	}
}

// gradient 造一张每个像素都不同的图（按位置算颜色），拿来认「成图是不是它」。
func gradient(r image.Rectangle) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	for y := 0; y < r.Dy(); y++ {
		for x := 0; x < r.Dx(); x++ {
			img.SetRGBA(x, y, color.RGBA{uint8(x*7%200 + 40), uint8(y*5%200 + 40), uint8((x+y)*3%200 + 40), 255})
		}
	}
	return img
}

func solidWin(r image.Rectangle, v uint8) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = v, v, v, 255
	}
	return img
}

var (
	winRect   = image.Rect(100, 100, 500, 400) // 窗口的可见边界（400 × 300）
	theWindow = screencap.Window{Handle: 7, Bounds: winRect}
)

// 窗口画面截得到、也像样：成图就是它——哪怕快照里它被别的窗口挡了一半。
func TestWindowImagePrefersOwnPicture(t *testing.T) {
	snap := solidWin(winRect, 230) // 快照上：挡它的窗口是浅色的
	own := gradient(winRect)
	installWinCap(t, &fakeWinCap{img: own, bounds: winRect})
	got, ok := windowImage(theWindow, snap, winRect)
	if !ok || got == snap {
		t.Fatal("窗口自己的画面截到了就该用它")
	}
	if got.Rect != own.Rect || got.RGBAAt(123, 45) != own.RGBAAt(123, 45) {
		t.Fatalf("成图应是窗口自己的画面：%v vs %v", got.RGBAAt(123, 45), own.RGBAAt(123, 45))
	}
}

// 截不到（最小化、卡死、系统拒绝）：退回快照。
func TestWindowImageFallsBackOnError(t *testing.T) {
	snap := gradient(winRect)
	installWinCap(t, &fakeWinCap{err: errors.New("窗口已最小化")})
	if got, ok := windowImage(theWindow, snap, winRect); ok || got != snap {
		t.Fatal("截不到窗口画面时应退回快照")
	}
	// 截图期间窗口挪了位置：画面和选区对不上，也退回
	installWinCap(t, &fakeWinCap{img: gradient(winRect), bounds: winRect.Add(image.Pt(300, 0))})
	if got, ok := windowImage(theWindow, snap, winRect); ok || got != snap {
		t.Fatal("窗口挪过位置时应退回快照")
	}
}

// Chrome 这类 GPU 合成的窗口偶尔交出一张全黑：露在屏幕上的部分快照并不黑，就是截坏了。
func TestWindowImageRejectsBlackCapture(t *testing.T) {
	snap := gradient(winRect) // 屏幕上看得见的部分有内容
	installWinCap(t, &fakeWinCap{img: solidWin(winRect, 0), bounds: winRect})
	if got, ok := windowImage(theWindow, snap, winRect); ok || got != snap {
		t.Fatal("全黑的窗口画面应判为截坏了，退回快照")
	}
	// 窗口本来就是黑的（终端、视频）：屏幕上它也黑，不算截坏
	installWinCap(t, &fakeWinCap{img: solidWin(winRect, 0), bounds: winRect, snap: solidWin(winRect, 0)})
	if got, ok := windowImage(theWindow, gradient(winRect), winRect); !ok || got.RGBAAt(50, 50) != (color.RGBA{0, 0, 0, 255}) {
		t.Fatal("本来就黑的窗口不该被当成截坏了")
	}
}

// 窗口被别的窗口整个挡住：快照里看不到它，没法比，就信窗口自己的画面。
func TestWindowImageCannotCompareWhenCovered(t *testing.T) {
	snap := solidWin(winRect, 230) // 快照里是挡它的那个窗口
	cover := screencap.Window{Handle: 9, Bounds: winRect}
	own := solidWin(winRect, 0) // 黑色的终端窗口
	installWinCap(t, &fakeWinCap{img: own, bounds: winRect, windows: []screencap.Window{cover, theWindow}})
	got, ok := windowImage(theWindow, snap, winRect)
	if !ok || got == snap {
		t.Fatal("挡住的部分没法比对，应采用窗口自己的画面")
	}
}

// 窗口伸出显示器（最大化的看不见的边）：选区被裁过，窗口画面也按同样位置裁。
func TestWindowImageCropsToSelection(t *testing.T) {
	sel := image.Rect(0, 0, 1920, 1080) // 选区：整台显示器
	big := screencap.Window{Handle: 8, Bounds: image.Rect(-8, -8, 1928, 1088)}
	own := gradient(big.Bounds)
	installWinCap(t, &fakeWinCap{img: own, bounds: big.Bounds})
	snap := solidWin(sel, 230)
	got, ok := windowImage(big, snap, sel)
	if !ok || got.Rect != snap.Rect {
		t.Fatalf("应按选区裁出 %v：%v（采用 %v）", snap.Rect, got.Rect, ok)
	}
	if want := own.RGBAAt(8+300, 8+200); got.RGBAAt(300, 200) != want {
		t.Fatalf("裁的位置不对：%v vs %v", got.RGBAAt(300, 200), want)
	}
}

// 从一张图上裁下来的一块（SubImage）复制后像素要一模一样：行距还是原图的，
// 整块拷贝会把右边和下一行的像素拷进来——框选截图只要比屏幕窄，成图每一行都是歪的。
func TestCloneSubImage(t *testing.T) {
	full := gradient(image.Rect(0, 0, 300, 200))
	for _, r := range []image.Rectangle{image.Rect(20, 30, 120, 90), image.Rect(0, 0, 300, 50), image.Rect(250, 150, 300, 200)} {
		c := cloneRGBA(full.SubImage(r).(*image.RGBA))
		if c.Rect != image.Rect(0, 0, r.Dx(), r.Dy()) {
			t.Fatalf("大小 %v，应为 %v", c.Rect, r.Size())
		}
		for _, p := range []image.Point{{0, 0}, {1, 1}, {r.Dx() - 1, r.Dy() - 1}, {r.Dx() / 2, r.Dy() / 3}} {
			if got, want := c.RGBAAt(p.X, p.Y), full.RGBAAt(r.Min.X+p.X, r.Min.Y+p.Y); got != want {
				t.Fatalf("裁 %v 后 %v 处 %v，应为 %v", r, p, got, want)
			}
		}
	}
}

// 单击选中的是整个窗口时，普通截图取窗口自己的画面；拖过、缩过选区就只是屏幕快照。
func TestSessionShotUsesWindowPicture(t *testing.T) {
	s, o := newTestSession(t)
	o.full = gradient(image.Rect(0, 0, 1920, 1080)) // 有纹理的快照：行拷歪了能看出来
	windowAt = func(image.Point) (screencap.Window, bool) { return theWindow, true }
	s.press(o, image.Pt(200, 200))
	s.release(o, image.Pt(200, 200))
	if s.winSel == nil || s.winSel.Handle != 7 {
		t.Fatal("单击选窗口后应记下这个窗口")
	}
	own := gradient(winRect)
	installWinCap(t, &fakeWinCap{img: own, bounds: winRect})
	img, err := s.shot()
	if err != nil || img == nil || img.RGBAAt(10, 10) != own.RGBAAt(10, 10) {
		t.Fatalf("成图应是窗口自己的画面：%v", err)
	}
	// 移动过选区：不再是那个窗口，截快照
	s.press(o, image.Pt(200, 200))
	s.drag(o, image.Pt(260, 260))
	s.release(o, image.Pt(260, 260))
	if s.winSel != nil {
		t.Fatal("拖过选区后不该再当成整个窗口")
	}
	img, err = s.shot()
	for _, p := range []image.Point{{10, 10}, {399, 299}, {200, 100}} {
		if err != nil || img == nil || img.RGBAAt(p.X, p.Y) != o.full.RGBAAt(160+p.X, 160+p.Y) {
			t.Fatalf("拖过之后应是快照 %v 处：%v（%v）", p, img.RGBAAt(p.X, p.Y), err)
		}
	}
	// 右键清掉再单击选回窗口：又截窗口画面
	s.clearSel()
	s.press(o, image.Pt(200, 200))
	s.release(o, image.Pt(200, 200))
	img, err = s.shot()
	if err != nil || img == nil || img.RGBAAt(10, 10) != own.RGBAAt(10, 10) {
		t.Fatalf("重新选回窗口后应是窗口画面：%v", err)
	}
}
