//go:build windows

package screencap

import (
	"image"
	"os"
	"testing"
)

// 截的是真实屏幕：只在明确要求时跑（WORK_TOOL_SCREENCAP_TEST=1），
// 而且只做只读检查——不动光标、不发滚轮。
func TestScreen(t *testing.T) {
	if os.Getenv("WORK_TOOL_SCREENCAP_TEST") == "" {
		t.Skip("设置 WORK_TOOL_SCREENCAP_TEST=1 后才截取真实屏幕")
	}
	ms := Monitors()
	if len(ms) == 0 {
		t.Fatal("没有找到显示器")
	}
	if !ms[0].Primary {
		t.Fatalf("主显示器应排在最前，实际是 %+v", ms[0])
	}
	for _, m := range ms {
		inside := m.Work.Min.In(m.Bounds) && m.Work.Max.Add(image.Pt(-1, -1)).In(m.Bounds)
		if m.Bounds.Empty() || !inside {
			t.Errorf("显示器 %+v 的工作区不在屏幕范围内", m)
		}
		if m.Scale < 0.5 || m.Scale > 5 {
			t.Errorf("显示器 %s 的缩放不合理：%v", m.Name, m.Scale)
		}
	}
	// 窗口列表里不该有托盘、占位用的小窗口
	for _, w := range Windows() {
		if w.Bounds.Dx() < 40 || w.Bounds.Dy() < 40 {
			t.Errorf("混进了小窗口 %q：%v", w.Title, w.Bounds)
		}
	}
	c := ms[0].Bounds.Min.Add(image.Pt(ms[0].Bounds.Dx()/2, ms[0].Bounds.Dy()/2))
	if _, ok := WindowAt(c); !ok {
		t.Log("主屏中央没找到窗口（可能是空桌面），不算错")
	}

	img, err := Capture(image.Rect(0, 0, 64, 64))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds() != image.Rect(0, 0, 64, 64) {
		t.Fatalf("尺寸不对：%v", img.Bounds())
	}
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] != 255 {
			t.Fatal("截屏的 alpha 应一律是不透明")
		}
	}

	// 光标一定落在某台显示器上；那一点下方应当找得到窗口（至少是桌面）
	p := Cursor()
	on := false
	for _, m := range ms {
		on = on || p.In(m.Bounds)
	}
	if !on {
		t.Errorf("光标 %v 不在任何显示器上：%+v", p, ms)
	}
	Flush()
}

// 逐个窗口取它自己的画面（PrintWindow）：截到时尺寸必须与可见边界一致。成败与黑图
// 比例因软件而异（Chrome 这类 GPU 合成的窗口偶尔给一张全黑），只记录、不断言。
func TestCaptureWindows(t *testing.T) {
	if os.Getenv("WORK_TOOL_SCREENCAP_TEST") == "" {
		t.Skip("设置 WORK_TOOL_SCREENCAP_TEST=1 后才截取真实屏幕")
	}
	ws := Windows()
	if len(ws) == 0 {
		t.Log("没有窗口，没得测")
		return
	}
	got, black := 0, 0
	for _, w := range ws {
		if w.Bounds.Dx() < 200 || w.Bounds.Dy() < 200 {
			continue
		}
		img, err := CaptureWindow(w.Handle)
		if err != nil {
			t.Logf("%-26q %v 截不到：%v", truncRunes(w.Title, 24), w.Bounds.Size(), err)
			continue
		}
		if img.Bounds().Dx() != w.Bounds.Dx() || img.Bounds().Dy() != w.Bounds.Dy() {
			t.Errorf("%q 截出 %v，应为 %v", w.Title, img.Bounds().Size(), w.Bounds.Size())
		}
		got++
		d := darkShare(img)
		if d >= 0.95 {
			black++
		}
		t.Logf("%-26q %v 截到，黑 %.0f%%", truncRunes(w.Title, 24), w.Bounds.Size(), d*100)
	}
	t.Logf("共 %d 个窗口：截到 %d 个，其中全黑 %d 个", len(ws), got, black)
}

func truncRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// darkShare 是几乎黑的像素占比（每 16 个像素看一个）。
func darkShare(img *image.RGBA) float64 {
	dark, n := 0, 0
	for i := 0; i+3 < len(img.Pix); i += 64 {
		if img.Pix[i] < 8 && img.Pix[i+1] < 8 && img.Pix[i+2] < 8 {
			dark++
		}
		n++
	}
	if n == 0 {
		return 0
	}
	return float64(dark) / float64(n)
}

// 滚轮方向：Windows 里正数是向上翻页，往下翻要给负数。第一版给反了，页面停在顶上不动。
func TestWheelData(t *testing.T) {
	if got := int32(wheelData(3)); got != -360 {
		t.Errorf("向下 3 格应为 -360，得到 %d", got)
	}
	if got := int32(wheelData(-1)); got != 120 {
		t.Errorf("向上 1 格应为 120，得到 %d", got)
	}
}
