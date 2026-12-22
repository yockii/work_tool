package img2pdf

import (
	"image"
	"image/color"
	"math"

	"github.com/egoist/mygo/ui"

	"golang.org/x/image/draw"
)

// 结果视图（mode 0）与框选视图（mode 2）的合成层：
// 把结果大图按「适配×vzoom + 平移」画进舞台；框选模式下叠加
// 选区外压暗与选区描边。与调整视图（composeEdit）同样的位图合成路线。

// viewSig 合成参数签名：任一变化才重新合成。
type viewSig struct {
	version                    int
	mode                       int
	zoom                       float32
	panX, panY                 float32
	selX0, selY0, selX1, selY1 float64
	hasSel                     bool
}

// needView 判断结果视图是否需要重新合成。
func (pw *imageEditor) needView() bool {
	if pw.resultImg == nil || pw.viewBmp == nil {
		return true
	}
	sig := viewSig{
		version: pw.version, mode: pw.mode,
		zoom: pw.vzoom, panX: pw.vpanX, panY: pw.vpanY,
	}
	if pw.mode == 2 {
		x0, y0, x1, y1 := pw.cropRectStage()
		sig.selX0, sig.selY0, sig.selX1, sig.selY1 = x0, y0, x1, y1
		sig.hasSel = true
	}
	return sig != pw.lastVSig
}

// composeView 合成结果视图（含框选叠加）。
func (pw *imageEditor) composeView() {
	if pw.resultImg == nil {
		return
	}
	if pw.viewBuf == nil || pw.viewBuf.Bounds().Dx() != int(stageW) || pw.viewBuf.Bounds().Dy() != int(stageH) {
		pw.viewBuf = image.NewRGBA(image.Rect(0, 0, int(stageW), int(stageH)))
	}
	buf := pw.viewBuf
	for i := range buf.Pix {
		buf.Pix[i] = 0
	}
	dx, dy, dw, dh := pw.viewLayout()
	pw.viewMip.draw(buf,
		image.Rect(int(dx), int(dy), int(math.Round(dx+dw)), int(math.Round(dy+dh))),
		pw.resultImg)

	if pw.mode == 2 {
		x0, y0, x1, y1 := pw.cropRectStage()
		dimOutside(buf, dx, dy, dw, dh, x0, y0, x1, y1)
		ac := color.RGBA{R: 59, G: 130, B: 246, A: 255} // 主题蓝描边
		stampLine(buf, image.Point{X: int(x0), Y: int(y0)}, image.Point{X: int(x1), Y: int(y0)}, 1.5, ac)
		stampLine(buf, image.Point{X: int(x1), Y: int(y0)}, image.Point{X: int(x1), Y: int(y1)}, 1.5, ac)
		stampLine(buf, image.Point{X: int(x1), Y: int(y1)}, image.Point{X: int(x0), Y: int(y1)}, 1.5, ac)
		stampLine(buf, image.Point{X: int(x0), Y: int(y1)}, image.Point{X: int(x0), Y: int(y0)}, 1.5, ac)
	}
	pw.viewBmp = ui.NewBitmap(buf)
	pw.lastVSig = viewSig{
		version: pw.version, mode: pw.mode,
		zoom: pw.vzoom, panX: pw.vpanX, panY: pw.vpanY,
	}
	if pw.mode == 2 {
		x0, y0, x1, y1 := pw.cropRectStage()
		pw.lastVSig.selX0, pw.lastVSig.selY0 = x0, y0
		pw.lastVSig.selX1, pw.lastVSig.selY1 = x1, y1
		pw.lastVSig.hasSel = true
	}
}

// viewLayout 结果图在舞台中的位置（适配 × vzoom + 平移）。
func (pw *imageEditor) viewLayout() (dx, dy, dw, dh float64) {
	if pw.resultImg == nil {
		return 0, 0, stageW, stageH
	}
	rw := float64(pw.resultImg.Bounds().Dx())
	rh := float64(pw.resultImg.Bounds().Dy())
	s0 := math.Min(stageW/rw, stageH/rh)
	z := float64(pw.vzoom)
	if z <= 0 { // 零值兜底：未初始化的缩放会把结果图画成 0×0（大图空白）
		z = 1
	}
	s := s0 * z
	dw, dh = rw*s, rh*s
	dx = (stageW-dw)/2 + float64(pw.vpanX)
	dy = (stageH-dh)/2 + float64(pw.vpanY)
	return
}

// viewZoomAt 以舞台坐标 (px, py) 为锚缩放结果视图。
func (pw *imageEditor) viewZoomAt(px, py float64, factor float64) {
	if pw.resultImg == nil {
		return
	}
	dx, dy, dw, dh := pw.viewLayout()
	if dw <= 0 || dh <= 0 {
		return
	}
	fx := (px - dx) / dw // 光标下的归一化位置（缩放前）
	fy := (py - dy) / dh
	z := math.Min(8, math.Max(1, float64(pw.vzoom)*factor))
	if z == float64(pw.vzoom) {
		return
	}
	pw.vzoom = float32(z)
	ndx, ndy, ndw, ndh := pw.viewLayout()
	pw.vpanX = float32(px - fx*ndw - ndx)
	pw.vpanY = float32(py - fy*ndh - ndy)
}

// viewFit 结果视图回到适配。
func (pw *imageEditor) viewFit() { pw.vzoom, pw.vpanX, pw.vpanY = 1, 0, 0 }

// cropRectStage 当前框选矩形（舞台坐标；拖动方向归一化）。
func (pw *imageEditor) cropRectStage() (x0, y0, x1, y1 float64) {
	x0, x1 = math.Min(pw.cropFromX, pw.cropToX), math.Max(pw.cropFromX, pw.cropToX)
	y0, y1 = math.Min(pw.cropFromY, pw.cropToY), math.Max(pw.cropFromY, pw.cropToY)
	return
}

// dimOutside 把结果区域外（以及选区外）压暗，突出框选范围。
func dimOutside(buf *image.RGBA, dx, dy, dw, dh, x0, y0, x1, y1 float64) {
	ix0, iy0 := int(dx), int(dy)
	ix1, iy1 := int(math.Round(dx+dw)), int(math.Round(dy+dh))
	sx0, sy0 := int(x0), int(y0)
	sx1, sy1 := int(math.Round(x1)), int(math.Round(y1))
	for y := iy0; y < iy1; y++ {
		for x := ix0; x < ix1; x++ {
			if x >= sx0 && x <= sx1 && y >= sy0 && y <= sy1 {
				continue
			}
			i := y*buf.Stride + x*4
			buf.Pix[i] /= 2
			buf.Pix[i+1] /= 2
			buf.Pix[i+2] /= 2
		}
	}
}

// applyCrop 把框选矩形按结果图比例存入条目，重新生成（导出同管线裁剪）。
func (pw *imageEditor) applyCrop() {
	p, it := pw.page, pw.page.itemByID(pw.itemID)
	if it == nil || pw.resultImg == nil {
		return
	}
	dx, dy, dw, dh := pw.viewLayout()
	if dw <= 0 || dh <= 0 {
		return
	}
	x0, y0, x1, y1 := pw.cropRectStage()
	fx0 := clamp01((x0 - dx) / dw)
	fy0 := clamp01((y0 - dy) / dh)
	fx1 := clamp01((x1 - dx) / dw)
	fy1 := clamp01((y1 - dy) / dh)
	if (fx1-fx0)*dw < 24 || (fy1-fy0)*dh < 24 {
		pw.note = "框选太小，请拖出一个更大的区域"
		return
	}
	it.crop = &[4]float64{fx0, fy0, fx1, fy1}
	pw.note = ""
	pw.mode = 0
	pw.viewFit()
	pw.generateResult()
	go func() {
		p.rebuildThumb(it)
		p.win.Invalidate()
	}()
}

// clearCrop 取消框选裁剪，恢复完整图。
func (pw *imageEditor) clearCrop() {
	p, it := pw.page, pw.page.itemByID(pw.itemID)
	if it == nil || it.crop == nil {
		return
	}
	it.crop = nil
	pw.generateResult()
	go func() {
		p.rebuildThumb(it)
		p.win.Invalidate()
	}()
}

// rotate 顺时针旋转 steps×90°：四角与框选的坐标空间随之失效，一并清除，
// 需要时重新自动检测/手动锚定。
func (pw *imageEditor) rotate(steps int) {
	p, it := pw.page, pw.page.itemByID(pw.itemID)
	if it == nil {
		return
	}
	it.rot = (it.rot + steps + 4) % 4
	if steps%2 == 1 {
		it.fw, it.fh = it.fh, it.fw
	}
	it.quad, it.rectOK, it.userQuad, it.crop = [4]image.Point{}, false, nil, nil
	if it.small != nil {
		if r, ok2 := rotImage(it.small, steps).(*image.RGBA); ok2 {
			it.small = r
		}
	}
	pw.loadSrc()
	pw.viewFit()
	pw.mode = 0
	pw.generateResult()
	go func() {
		p.rebuildThumb(it)
		p.win.Invalidate()
	}()
}

// loadSrc 装载调整视图的原图展示源（按本图旋转）。
func (pw *imageEditor) loadSrc() {
	it := pw.page.itemByID(pw.itemID)
	if it == nil {
		return
	}
	if src, err := decodeImageFile(it.path); err == nil {
		if it.rot != 0 {
			src = rotImage(src, it.rot)
		}
		pw.srcRGBA = downscale(src, 1600)
	} else if it.small != nil {
		pw.srcRGBA = downscale(it.small, 1600)
	}
	pw.srcReady = true
}

func clamp01(v float64) float64 {
	return math.Min(math.Max(v, 0), 1)
}

// mipmap 是一张图逐级减半的缓存，供舞台每帧合成使用。
//
// 舞台合成在交互中逐帧发生（缩放、平移、拖手柄），抗混叠的 BiLinear
// 内核直接从 1600px 缩到舞台要 ~60ms，会卡顿；而快速的 ApproxBiLinear
// 在缩小超过一半时会跳过源像素，扫描件的表格细线断断续续。
// 所以预先（每张源图一次）用 BiLinear 生成 1/2、1/4… 级，合成时挑
// “刚好不小于目标尺寸”的一级再用 ApproxBiLinear：缩放比始终 ≥0.5，
// 不跳像素，又只有几毫秒。
type mipmap struct {
	src    *image.RGBA
	levels []*image.RGBA // levels[0] 为原图，其后逐级减半
}

// draw 把 src 缩放画进 dst 的 dr（src 变化时重建缓存）。
func (m *mipmap) draw(dst *image.RGBA, dr image.Rectangle, src *image.RGBA) {
	if m.src != src {
		m.src = src
		m.levels = []*image.RGBA{src}
		for l := src; max(l.Bounds().Dx(), l.Bounds().Dy()) > 256; {
			l = downscale(l, max(l.Bounds().Dx(), l.Bounds().Dy())/2)
			m.levels = append(m.levels, l)
		}
	}
	pick := m.levels[0]
	for _, l := range m.levels[1:] {
		if l.Bounds().Dx() < dr.Dx() || l.Bounds().Dy() < dr.Dy() {
			break
		}
		pick = l
	}
	draw.ApproxBiLinear.Scale(dst, dr, pick, pick.Bounds(), draw.Over, nil)
}
