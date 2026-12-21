package img2pdf

import (
	"image"
	"image/color"
	"math"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"

	"golang.org/x/image/draw"

	"github.com/egoist/mygo/ui"
)

// editSig 调整视图合成位图的参数签名：任一变化才重新合成。
type editSig struct {
	quad    [4]image.Point
	zoom    float32
	panX    float32
	panY    float32
	version int
	accent  ui.Color
}

// needCompose 判断调整视图是否需要重新合成。
func (pw *imageEditor) needCompose(it *item, accent ui.Color) bool {
	if pw.editBmp == nil || !pw.srcReady {
		return true
	}
	sig := editSig{
		quad: pw.corners, zoom: pw.zoom, panX: pw.panX, panY: pw.panY,
		version: pw.version, accent: accent,
	}
	return sig != pw.lastSig
}

// composeEdit 合成调整视图：按 zoom/pan 把原图画进舞台，再叠加
// 四边形轮廓与四个空心圆手柄（全部位图绘制，GPU/软件渲染一致）。
func (pw *imageEditor) composeEdit(it *item, accent ui.Color) {
	ac := color.RGBA{R: accent.R, G: accent.G, B: accent.B, A: 255}
	if pw.editBuf == nil || pw.editBuf.Bounds().Dx() != int(stageW) || pw.editBuf.Bounds().Dy() != int(stageH) {
		pw.editBuf = image.NewRGBA(image.Rect(0, 0, int(stageW), int(stageH)))
	}
	buf := pw.editBuf
	for i := range buf.Pix { // 清成全透明
		buf.Pix[i] = 0
	}

	s, offX, offY := pw.baseContain(it)
	z := float64(pw.zoom)
	dx := int(float64(pw.panX) + z*offX)
	dy := int(float64(pw.panY) + z*offY)
	dw := int(float64(it.fw)*s*z) + 1
	dh := int(float64(it.fh)*s*z) + 1
	draw.ApproxBiLinear.Scale(buf, image.Rect(dx, dy, dx+dw, dy+dh),
		pw.srcRGBA, pw.srcRGBA.Bounds(), draw.Over, nil)

	var dp [4]image.Point
	for i := range dp {
		dp[i] = image.Point{
			X: int(float64(pw.panX) + z*(offX+float64(pw.corners[i].X)*s)),
			Y: int(float64(pw.panY) + z*(offY+float64(pw.corners[i].Y)*s)),
		}
	}
	for e := 0; e < 4; e++ { // 轮廓线
		stampLine(buf, dp[e], dp[(e+1)%4], 2, ac)
	}
	for i := range dp { // 空心圆手柄：外径 16、孔径 ~11
		stampRing(buf, float64(dp[i].X), float64(dp[i].Y), 8, 2.5, ac)
	}

	pw.editBmp = ui.NewBitmap(buf)
	pw.lastSig = editSig{
		quad: pw.corners, zoom: pw.zoom, panX: pw.panX, panY: pw.panY,
		version: pw.version, accent: accent,
	}
}

// stampDisc 在位图上画实心圆。
func stampDisc(buf *image.RGBA, cx, cy, r float64, c color.RGBA) {
	x0, x1 := int(cx-r), int(cx+r)
	y0, y1 := int(cy-r), int(cy+r)
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			if x < 0 || y < 0 || x >= buf.Bounds().Dx() || y >= buf.Bounds().Dy() {
				continue
			}
			ddx, ddy := float64(x)-cx, float64(y)-cy
			if ddx*ddx+ddy*ddy <= r*r {
				i := y*buf.Stride + x*4
				buf.Pix[i], buf.Pix[i+1], buf.Pix[i+2] = c.R, c.G, c.B
				buf.Pix[i+3] = 255
			}
		}
	}
}

// stampLine 画粗线段（沿线段逐点盖圆）。
func stampLine(buf *image.RGBA, a, b image.Point, r float64, c color.RGBA) {
	steps := 2 + int(math.Hypot(float64(b.X-a.X), float64(b.Y-a.Y)))
	for s := 0; s <= steps; s++ {
		t := float64(s) / float64(steps)
		x := float64(a.X) + (float64(b.X)-float64(a.X))*t
		y := float64(a.Y) + (float64(b.Y)-float64(a.Y))*t
		stampDisc(buf, x, y, r, c)
	}
}

// stampRing 画空心圆环：沿圆周逐点盖小圆（环厚 = 2×stamp 半径）。
func stampRing(buf *image.RGBA, cx, cy, r, sr float64, c color.RGBA) {
	const seg = 32
	for i := 0; i < seg; i++ {
		a := float64(i) / seg * 2 * math.Pi
		stampDisc(buf, cx+r*math.Cos(a), cy+r*math.Sin(a), sr, c)
	}
}

// copyTextToClipboard 把文本写入系统剪贴板。
func copyTextToClipboard(text string) {
	mygo.Clipboard.Write(transfer.TextData(text))
}
