package img2pdf

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"testing"

	"github.com/egoist/mygo/ui"
)

const debugRealPhoto = `D:\fox-c\Documents\xwechat_files\yockii_96ee\temp\RWTemp\2026-12\ad6c02b3d8483a5957490262723d0d88.jpg`
const debugOutDir = `C:\Users\fox-c\AppData\Local\Temp\docdebug`

// TestDebugEditorRender 无头渲染编辑器的调整视图，人工核对连线与手柄。
func TestDebugEditorRender(t *testing.T) {
	os.MkdirAll(debugOutDir, 0o755)
	data, err := os.ReadFile(debugRealPhoto)
	if err != nil {
		t.Skip("真实照片不存在")
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}

	p := newPage()
	it := &item{
		id: 1, path: debugRealPhoto, name: "test.jpg",
		fw: src.Bounds().Dx(), fh: src.Bounds().Dy(),
		small:  downscale(src, 800),
		rectOK: true,
		quad:   [4]image.Point{{446, 765}, {1216, 710}, {1246, 2396}, {259, 2408}},
	}
	p.items = append(p.items, it)

	pw := &imageEditor{page: p, itemID: 1, title: "test", path: debugRealPhoto, mode: 1, zoom: 1}
	pw.enterAdjust()

	img := ui.Render(pw.view, 824, 952, 1)
	f, err := os.Create(debugOutDir + `\editor.png`)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	t.Log("saved " + debugOutDir + `\editor.png`)
}

func TestDebugEditorValues(t *testing.T) {
	data, err := os.ReadFile(debugRealPhoto)
	if err != nil {
		t.Skip("no photo")
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	p := newPage()
	it := &item{
		id: 1, path: debugRealPhoto, name: "test.jpg",
		fw: src.Bounds().Dx(), fh: src.Bounds().Dy(),
		small:  downscale(src, 800),
		rectOK: true,
		quad:   [4]image.Point{{446, 765}, {1216, 710}, {1246, 2396}, {259, 2408}},
	}
	p.items = append(p.items, it)
	pw := &imageEditor{page: p, itemID: 1, path: debugRealPhoto, mode: 1}
	pw.enterAdjust()
	t.Logf("srcRGBA=%v nil=%v", pw.srcRGBA.Bounds(), pw.srcRGBA == nil)
	s, offX, offY := pw.baseContain(it)
	t.Logf("base: s=%.4f off=(%.1f,%.1f)", s, offX, offY)
	for i := 0; i < 4; i++ {
		hx, hy := pw.disp(it, pw.corners[i])
		t.Logf("corner %d disp=(%.1f,%.1f)", i, hx, hy)
	}
	if pw.editBmp == nil {
		pw.composeEdit(it, ui.RGB(59, 130, 246))
	}
	t.Logf("editBmp ok=%v", pw.editBmp != nil)
}
