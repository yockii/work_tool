package uiutil

import (
	"math"
	"testing"
)

// 向前滚（DY 为负）放大、向后滚缩小；一格约 1.22 倍，来回一格回到原样。
func TestWheelZoom(t *testing.T) {
	const notch = 99 // Windows 默认每格 3 行、每行 33
	in, out := WheelZoom(-notch), WheelZoom(notch)
	if !(in > 1.15 && in < 1.3) {
		t.Fatalf("向前滚一格应放大约 1.22 倍，实际 %.3f", in)
	}
	if math.Abs(in*out-1) > 1e-9 {
		t.Fatalf("放大再缩小一格应回到原样：%v × %v", in, out)
	}
	if WheelZoom(0) != 1 {
		t.Fatal("DY 为 0 不该缩放")
	}
	// 触控板的零碎 DY：倍率随 DY 连续变化
	if half := WheelZoom(-notch / 2); !(half > 1 && half < in) {
		t.Fatalf("半格的倍率应介于 1 与一格之间：%v", half)
	}
}
