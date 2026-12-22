package qrcode

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestGenLivePreview 输入内容即实时预览，预览与保存按钮都在窗口可见范围内
// （改版前结果画在窗口底部以外，点「生成」看起来没反应）。
func TestGenLivePreview(t *testing.T) {
	p := newPage()
	const w, h = 880, 580
	tt := ui.NewTester(p.View, w, h)
	if p.genPNG != nil || p.genErr != "" {
		t.Fatal("空内容不应生成预览或报错")
	}
	p.text = "https://example.com"
	tt.Frame()
	if p.genPNG == nil || p.genErr != "" {
		t.Fatalf("输入后没有预览: err=%q", p.genErr)
	}
	r, ok := tt.Find("保存 PNG")
	if !ok || r.Y+r.H > h || r.H <= 0 {
		t.Fatalf("保存按钮不在可见范围: %+v", r)
	}
	// 改样式会刷新预览
	old := p.genPNG
	p.dots = "圆点"
	tt.Frame()
	if p.genPNG == old {
		t.Fatal("改样式后预览未刷新")
	}
}
