package qrcode

import (
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/makiuchi-d/gozxing/qrcode/decoder"
	"github.com/makiuchi-d/gozxing/qrcode/encoder"
)

func TestGradientT(t *testing.T) {
	const n = 21
	lin := func(d GradientDir) QRStyle { return QRStyle{Gradient: true, GradDir: d} }
	cases := []struct {
		name string
		st   QRStyle
		x, y int
		want float64
	}{
		{"对角起点", lin(GradDiagonal), 0, 0, 0},
		{"对角终点", lin(GradDiagonal), n - 1, n - 1, 1},
		{"横向右端", lin(GradHorizontal), n - 1, 0, 1},
		{"横向不随 y 变", lin(GradHorizontal), 0, n - 1, 0},
		{"纵向底端", lin(GradVertical), 0, n - 1, 1},
		{"反对角左下", lin(GradAntiDiagonal), 0, n - 1, 0},
		{"反对角右上", lin(GradAntiDiagonal), n - 1, 0, 1},
		{"径向中心", QRStyle{Gradient: true, GradKind: GradRadial}, n / 2, n / 2, 0},
		{"径向角落", QRStyle{Gradient: true, GradKind: GradRadial}, 0, 0, 1},
	}
	for _, c := range cases {
		if got := gradientT(c.st, c.x, c.y, n); got < c.want-1e-9 || got > c.want+1e-9 {
			t.Errorf("%s: t=%v want %v", c.name, got, c.want)
		}
	}
	// 指定终点色时渐变到它；未指定时到自动加深色（兼容旧行为）
	red, blue := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}
	if c := moduleColor(QRStyle{FG: red, FG2: blue, Gradient: true}, n-1, n-1, n); c != blue {
		t.Errorf("终点色 = %v", c)
	}
	if c := moduleColor(QRStyle{FG: red, Gradient: true}, n-1, n-1, n); c != darker(red, 0.55) {
		t.Errorf("默认终点色 = %v", c)
	}
}

// 定位角单独配色只作用于三个定位块。
func TestEyeColor(t *testing.T) {
	eye := color.RGBA{224, 86, 126, 255}
	st := QRStyle{FG: color.RGBA{0, 0, 0, 255}, BG: color.RGBA{255, 255, 255, 255}, EyeColor: eye}
	code, err := encoder.Encoder_encode("eye", decoder.ErrorCorrectionLevel_M, nil)
	if err != nil {
		t.Fatal(err)
	}
	const scale, qz = 8, 4
	img := renderQR(code.GetMatrix(), st, scale, qz)
	at := func(mx, my int) color.RGBA {
		return img.RGBAAt((mx+qz)*scale+scale/2, (my+qz)*scale+scale/2)
	}
	if got := at(0, 0); got != eye {
		t.Fatalf("定位角颜色 = %v", got)
	}
	if _, err := ReadImage(img); err != nil {
		t.Fatalf("定位角换色后应仍可扫出: %v", err)
	}
}

// 对比不足的配色在预览上给出提示；正常配色不提示。
func TestScanWarning(t *testing.T) {
	p := newPage()
	p.text = "scan me"
	p.refreshPreview()
	if p.genPNG == nil || p.scanWarn {
		t.Fatalf("默认黑白不应提示: warn=%v", p.scanWarn)
	}
	p.fg = ui.Hex("#F4F4F4") // 几乎和白底一样
	p.refreshPreview()
	if !p.scanWarn {
		t.Fatal("浅色前景在白底上应提示可能扫不出")
	}
}

// 圆形定位角：不再先画方块（否则方块外框和圆环叠在一起），且仍可扫出。
func TestRoundEyesScan(t *testing.T) {
	code, err := encoder.Encoder_encode("round eyes", decoder.ErrorCorrectionLevel_M, nil)
	if err != nil {
		t.Fatal(err)
	}
	st := QRStyle{FG: color.RGBA{0, 0, 0, 255}, BG: color.RGBA{255, 255, 255, 255}, RoundLogos: true}
	img := renderQR(code.GetMatrix(), st, 8, 4)
	if c := img.RGBAAt(4*8+1, 4*8+1); c != st.BG { // 定位块外框的最左上角：圆环外，应是背景
		t.Fatalf("圆形定位角外仍画了方块: %v", c)
	}
	if got, err := ReadImage(img); err != nil || got != "round eyes" {
		t.Fatalf("圆形定位角扫不出: %q %v", got, err)
	}
}
