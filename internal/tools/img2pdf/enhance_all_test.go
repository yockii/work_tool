package img2pdf

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// 「全部压白」作用于已在列表里的图片，也作用于之后加入的图片。
func TestEnhanceAll(t *testing.T) {
	dir := t.TempDir()
	mk := func(name string) string {
		img := image.NewRGBA(image.Rect(0, 0, 40, 30))
		for i := range img.Pix {
			img.Pix[i] = 200
		}
		img.SetRGBA(5, 5, color.RGBA{0, 0, 0, 255})
		var b bytes.Buffer
		png.Encode(&b, img)
		p := filepath.Join(dir, name)
		os.WriteFile(p, b.Bytes(), 0o644)
		return p
	}
	p := newPage()
	p.addFiles([]string{mk("a.png"), mk("b.png")})
	p.enhanceAll = true
	p.applyEnhanceAll()
	p.addFiles([]string{mk("c.png")})
	for _, it := range p.items {
		if !it.enhance {
			t.Errorf("%s 未开启压白", it.name)
		}
	}
	p.enhanceAll = false
	p.applyEnhanceAll()
	for _, it := range p.items {
		if it.enhance {
			t.Errorf("%s 未关闭压白", it.name)
		}
	}
}
