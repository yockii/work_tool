package qrcode

import (
	"image/color"
	"os"
	"path/filepath"
	"testing"
)

// TestDebugDots 导出各样式位图供人工检查（跳过条件：未设置输出目录）。
func TestDebugDots(t *testing.T) {
	dir := os.Getenv("WORK_TOOL_QR_DEBUG")
	if dir == "" {
		t.Skip("未设置 WORK_TOOL_QR_DEBUG")
	}
	fg := color.RGBA{R: 20, G: 60, B: 160, A: 255}
	variants := []struct {
		name  string
		style QRStyle
	}{
		{"dots", QRStyle{FG: fg, BG: color.RGBA{255, 255, 255, 255}, Dots: true}},
		{"gradient", QRStyle{FG: fg, BG: color.RGBA{255, 255, 255, 255}, Gradient: true}},
		{"dots-gradient", QRStyle{FG: fg, BG: color.RGBA{255, 255, 255, 255}, Dots: true, Gradient: true}},
	}
	if _, err := os.Stat("../../../assets/icon.png"); err == nil {
		logo, err := loadImageFile("../../../assets/icon.png")
		if err != nil {
			t.Fatal(err)
		}
		bg := color.RGBA{255, 255, 255, 255}
		variants = append(variants,
			struct {
				name  string
				style QRStyle
			}{"logo", QRStyle{FG: fg, BG: bg, Logo: logo}},
			struct {
				name  string
				style QRStyle
			}{"dots-logo", QRStyle{FG: fg, BG: bg, Dots: true, Logo: logo}},
		)
	}
	for _, v := range variants {
		data, err := GenerateStyled("styled-dots-test", 512, 3, 4, v.style)
		if err != nil {
			t.Fatalf("%s: %v", v.name, err)
		}
		if err := os.WriteFile(filepath.Join(dir, v.name+".png"), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
