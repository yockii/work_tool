package img2pdf

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestEditorAdjustRender 无头渲染编辑器的调整视图，核对合成位图里
// 确实画上了原图、四边形轮廓连线与空心圆手柄（防 UI 改动破坏显示）。
func TestEditorAdjustRender(t *testing.T) {
	// 合成“照片”：灰木色桌面 + 白纸矩形（四角即锚定四角）
	fw, fh := 600, 640
	scene := image.NewRGBA(image.Rect(0, 0, fw, fh))
	for i := 0; i < fw*fh; i++ {
		scene.Pix[i*4], scene.Pix[i*4+1], scene.Pix[i*4+2] = 150, 120, 90
		scene.Pix[i*4+3] = 255
	}
	quad := [4]image.Point{{30, 30}, {570, 30}, {570, 610}, {30, 610}}
	for y := 30; y <= 610; y++ {
		for x := 30; x <= 570; x++ {
			scene.SetRGBA(x, y, color.RGBA{232, 230, 226, 255})
		}
	}

	p := newPage()
	it := &item{
		id: 1, name: "test.jpg",
		fw: fw, fh: fh,
		small:  scene,
		rectOK: true,
		quad:   quad,
	}
	p.items = append(p.items, it)

	pw := &imageEditor{page: p, itemID: 1, title: "test", mode: 1, zoom: 1}
	pw.enterAdjust()

	img := ui.Render(pw.view, 824, 952, 1)
	if img == nil {
		t.Fatal("渲染结果为空")
	}

	if pw.editBmp == nil {
		t.Fatal("合成位图未生成")
	}
	buf := pw.editBuf

	// 原图应画进合成位图：采一张纯木色像素（舞台左上角附近）
	wood := 0
	for y := 0; y < 40; y++ {
		for x := 0; x < 40; x++ {
			i := y*buf.Stride + x*4
			if buf.Pix[i+3] == 255 && buf.Pix[i] > 100 && buf.Pix[i+2] < buf.Pix[i] {
				wood++
			}
		}
	}
	if wood < 500 {
		t.Fatalf("原图未画进合成位图（木色像素 %d）", wood)
	}

	// 标注层应为蓝系（主题色）像素：轮廓线 + 四个圆环
	blue := 0
	for y := 0; y < buf.Bounds().Dy(); y++ {
		for x := 0; x < buf.Bounds().Dx(); x++ {
			i := y*buf.Stride + x*4
			if buf.Pix[i+3] > 200 && int(buf.Pix[i+2]) > int(buf.Pix[i])+20 {
				blue++
			}
		}
	}
	if blue < 800 { // 轮廓约 2000px + 四个圆环约 800px
		t.Fatalf("轮廓/手柄像素过少: %d", blue)
	}

	// 可选导出快照供人工检查
	if dir := os.Getenv("WORK_TOOL_EDITOR_PNG"); dir != "" {
		f, err := os.Create(filepath.Join(dir, "editor.png"))
		if err == nil {
			defer f.Close()
			png.Encode(f, img)
		}
	}
}
