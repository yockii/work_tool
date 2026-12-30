package screenshot

import (
	"image"
	"math"

	"github.com/egoist/mygo/ui"
	"golang.org/x/image/draw"

	"github.com/yockii/work_tool/internal/uiutil"
)

// 画布：舞台上的缩放、平移与标注交互，以及舞台位图的合成。
// 视图把原图像素映射到舞台逻辑坐标：先乘 scale 再加 (ox, oy)；合成时再乘上设备像素比 ds，
// 这样高分屏上文字和线条都是清晰的。

type dragKind int

const (
	cDragNone     dragKind = iota
	cDragPan               // 拖空白处或右键：平移
	cDragDraw              // 用标注工具拖出一个新标注
	cDragMove              // 拖动已有标注
	cDragResize            // 拖角手柄改大小
	cDragTextSize          // 拖文字的字号手柄
)

const (
	canvasMargin = 24.0 // 适配时图像离舞台边的距离（逻辑单位）
	handleR      = 5.0  // 标注手柄的半径（逻辑单位）
	hitTol       = 7.0  // 命中容差（逻辑单位）
	minZoom      = 0.05
	maxZoom      = 16.0
	minDrawPx    = 3 // 拖出的标注至少这么大（原图像素），否则当作单击
)

// toolSelect 是「选择」工具的编号；其它工具就是 shapeKind。
const toolSelect = -1

func (p *page) toImg(x, y float32) image.Point {
	return image.Pt(
		int(math.Round((float64(x)-p.ox)/p.scale)),
		int(math.Round((float64(y)-p.oy)/p.scale)))
}

func (p *page) toStage(pt image.Point) (x, y float32) {
	return float32(float64(pt.X)*p.scale + p.ox), float32(float64(pt.Y)*p.scale + p.oy)
}

// tolPx 是命中容差换算到原图像素。
func (p *page) tolPx() float64 { return hitTol / p.scale }

// clampPt 把原图坐标的点夹在图内。
func (p *page) clampPt(pt image.Point) image.Point {
	return image.Pt(clampInt(pt.X, 0, p.img.Rect.Dx()), clampInt(pt.Y, 0, p.img.Rect.Dy()))
}

// fitView 把整张图适配到舞台里。
func (p *page) fitView() {
	if p.img == nil || p.stageW <= 0 || p.stageH <= 0 {
		return
	}
	w, h := float64(p.img.Rect.Dx()), float64(p.img.Rect.Dy())
	s := math.Min((float64(p.stageW)-2*canvasMargin)/w, (float64(p.stageH)-2*canvasMargin)/h)
	s = math.Min(s, 1)
	p.scale = s
	p.ox = (float64(p.stageW) - w*s) / 2
	p.oy = (float64(p.stageH) - h*s) / 2
	p.fit = true
}

// zoomAt 以舞台上的 (x, y) 为中心缩放。
func (p *page) zoomAt(x, y float32, factor float64) {
	ns := clampF(p.scale*factor, minZoom, maxZoom)
	if ns == p.scale {
		return
	}
	ix, iy := (float64(x)-p.ox)/p.scale, (float64(y)-p.oy)/p.scale
	p.scale = ns
	p.ox = float64(x) - ix*ns
	p.oy = float64(y) - iy*ns
	p.fit = false
}

func clampF(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// shapes 是要画出来的标注：正在拖出的那个也临时算在内。
func (p *page) shapes() []shape {
	if p.drag == cDragDraw {
		return append(append([]shape(nil), p.doc.shapes...), p.dragShape)
	}
	return p.doc.shapes
}

func (p *page) stageInput(ev ui.InputEvent) bool {
	if p.img == nil {
		return false
	}
	switch ev.Kind {
	case ui.InputScroll:
		p.zoomAt(ev.X, ev.Y, uiutil.WheelZoom(ev.DY))
	case ui.InputPointerDown:
		p.pointerDown(ev)
	case ui.InputPointerMove:
		p.pointerMove(ev)
	case ui.InputPointerUp:
		p.pointerUp()
	}
	return true
}

func (p *page) pointerDown(ev ui.InputEvent) {
	if ev.Button == 1 { // 右键拖动：平移
		p.drag, p.panX, p.panY = cDragPan, ev.X, ev.Y
		return
	}
	if ev.Button != 0 {
		return
	}
	if p.texting {
		p.commitText()
	}
	ip := p.toImg(ev.X, ev.Y)
	if p.tool == toolSelect {
		p.pointerSelect(ev, ip)
		return
	}
	if p.tool == int(shapeText) {
		p.texting, p.textAt, p.textDraft = true, p.clampPt(ip), ""
		return
	}
	p.drag, p.dragPt = cDragDraw, p.clampPt(ip)
	p.dragShape = newShape(shapeKind(p.tool), p.dragPt, p.choices)
}

// pointerSelect 是选择工具下按下：手柄改大小、按在标注上移动、按在空白处平移。
func (p *page) pointerSelect(ev ui.InputEvent, ip image.Point) {
	if p.sel >= 0 && p.sel < len(p.doc.shapes) {
		s := p.doc.shapes[p.sel]
		if s.Kind == shapeText && textSizeHandle(s, ip, p.tolPx()) {
			p.beginDrag(cDragTextSize, ip)
			return
		}
		if h := handleIndex(s, ip, p.tolPx()); h >= 0 {
			p.beginDrag(cDragResize, ip)
			p.dragHandle = h
			return
		}
	}
	if i := shapeAt(p.doc.shapes, ip, p.tolPx()); i >= 0 {
		p.sel = i
		p.beginDrag(cDragMove, ip)
		return
	}
	p.sel = -1
	p.drag, p.panX, p.panY = cDragPan, ev.X, ev.Y
}

func (p *page) beginDrag(kind dragKind, ip image.Point) {
	p.dragPt = ip
	p.drag, p.dragShape = kind, p.doc.shapes[p.sel]
	p.dragBefore = cloneShapes(p.doc.shapes)
}

func (p *page) pointerMove(ev ui.InputEvent) {
	ip := p.toImg(ev.X, ev.Y)
	switch p.drag {
	case cDragPan:
		p.ox += float64(ev.X - p.panX)
		p.oy += float64(ev.Y - p.panY)
		p.panX, p.panY = ev.X, ev.Y
		p.fit = false
	case cDragDraw:
		p.dragShape.B = [2]int{p.clampPt(ip).X, p.clampPt(ip).Y}
	case cDragMove:
		p.doc.shapes[p.sel] = p.dragShape.moved(ip.X-p.dragPt.X, ip.Y-p.dragPt.Y)
	case cDragResize:
		p.doc.shapes[p.sel] = resizeShape(p.dragShape, p.dragHandle, ip)
	case cDragTextSize:
		s := p.dragShape
		s.Size = clampInt(ip.Y-s.A[1], fontSizes[0], 160)
		p.doc.shapes[p.sel] = s
	}
}

func (p *page) pointerUp() {
	switch p.drag {
	case cDragDraw:
		r := p.dragShape.rect()
		if r.Dx() >= minDrawPx || r.Dy() >= minDrawPx {
			sh := normalizeShape(p.dragShape)
			p.doc.edit(func(l *[]shape) { *l = append(*l, sh) })
			p.sel = len(p.doc.shapes) - 1
			p.choices.Tool = 0 // 画完一个回到选择工具，Snipaste 也是这样
			p.tool = toolSelect
			p.persist()
		}
	case cDragMove, cDragResize, cDragTextSize:
		p.doc.commit(p.dragBefore)
		p.persist()
	}
	p.drag, p.dragShape, p.dragBefore = cDragNone, shape{}, nil
}

// newShape 是在 pt 落下的新标注：还没有大小，颜色、粗细、字号、块大小取当前选择。
func newShape(kind shapeKind, pt image.Point, ch choices) shape {
	s := shape{Kind: kind, A: [2]int{pt.X, pt.Y}, B: [2]int{pt.X, pt.Y}, Color: paletteHex[ch.Color]}
	switch kind {
	case shapeText:
		s.Size = fontSizes[ch.Size]
	case shapeMosaic:
		s.Blk = mosaicBlocks[ch.Block]
	default:
		s.Width = widths[ch.Width]
	}
	return s
}

// normalizeShape 让矩形类的标注 A 在左上、B 在右下。
func normalizeShape(s shape) shape {
	if s.Kind == shapeArrow || s.Kind == shapeText {
		return s
	}
	r := s.rect()
	s.A, s.B = [2]int{r.Min.X, r.Min.Y}, [2]int{r.Max.X, r.Max.Y}
	return s
}

// shapeHandles 返回标注的手柄位置：矩形类四个角，箭头两端，文字左上角与右下角。
func shapeHandles(s shape) []image.Point {
	switch s.Kind {
	case shapeArrow:
		return []image.Point{{s.A[0], s.A[1]}, {s.B[0], s.B[1]}}
	case shapeText:
		r := textBoxRect(s)
		return []image.Point{{r.Min.X, r.Min.Y}, {r.Max.X, r.Max.Y}}
	}
	r := s.rect()
	return []image.Point{{r.Min.X, r.Min.Y}, {r.Max.X, r.Min.Y}, {r.Max.X, r.Max.Y}, {r.Min.X, r.Max.Y}}
}

// handleIndex 返回 p 落在哪个手柄上，没有为 -1。
func handleIndex(s shape, p image.Point, tol float64) int {
	for i, h := range shapeHandles(s) {
		if math.Hypot(float64(h.X-p.X), float64(h.Y-p.Y)) <= tol {
			return i
		}
	}
	return -1
}

// textSizeHandle 报告 p 是否落在文字的字号手柄（右下角）上。
func textSizeHandle(s shape, p image.Point, tol float64) bool {
	r := textBoxRect(s)
	return math.Hypot(float64(r.Max.X-p.X), float64(r.Max.Y-p.Y)) <= tol
}

// resizeShape 是把手柄 handle 拖到 p 之后的标注：其余的手柄不动。
func resizeShape(a shape, handle int, p image.Point) shape {
	switch a.Kind {
	case shapeArrow:
		if handle == 0 {
			a.A = [2]int{p.X, p.Y}
		} else {
			a.B = [2]int{p.X, p.Y}
		}
		return a
	case shapeText:
		if handle == 1 {
			a.Size = clampInt(p.Y-a.A[1], fontSizes[0], 160)
		} else {
			a.A = [2]int{p.X, p.Y}
		}
		return a
	}
	l, t, r, b := a.rect().Min.X, a.rect().Min.Y, a.rect().Max.X, a.rect().Max.Y
	switch handle {
	case 0:
		l, t = p.X, p.Y
	case 1:
		r, t = p.X, p.Y
	case 2:
		r, b = p.X, p.Y
	case 3:
		l, b = p.X, p.Y
	}
	a.A, a.B = [2]int{l, t}, [2]int{r, b}
	return normalizeShape(a)
}

// shapeAt 返回 p 落在哪个标注上（上面的优先），没有为 -1。
func shapeAt(shapes []shape, p image.Point, tol float64) int {
	for i := len(shapes) - 1; i >= 0; i-- {
		s := shapes[i]
		switch s.Kind {
		case shapeArrow:
			if distSeg(float64(p.X), float64(p.Y), float64(s.A[0]), float64(s.A[1]), float64(s.B[0]), float64(s.B[1])) <= tol+float64(s.Width)/2 {
				return i
			}
		case shapeText:
			if p.In(textBoxRect(s)) {
				return i
			}
		default:
			if p.In(s.rect()) {
				return i
			}
		}
	}
	return -1
}

// --- 合成 ---

// viewSig 是舞台位图的签名：任何一项变了才重新合成。
type viewSig struct {
	id                string
	version           int
	w, h              int
	scale, ox, oy, ds float64
	show              bool
	drawing           bool
}

func (p *page) signature() viewSig {
	return viewSig{id: p.curID(), version: p.doc.version, w: int(p.stageW), h: int(p.stageH),
		scale: p.scale, ox: p.ox, oy: p.oy, ds: p.ds, show: p.showShapes, drawing: p.drag == cDragDraw}
}

// compose 把当前截图与标注画进舞台位图（按设备像素分配）。
func (p *page) compose(bg [4]uint8) {
	W := max(1, int(math.Ceil(float64(p.stageW)*p.ds)))
	H := max(1, int(math.Ceil(float64(p.stageH)*p.ds)))
	if p.buf == nil || p.buf.Rect.Dx() != W || p.buf.Rect.Dy() != H {
		p.buf = image.NewRGBA(image.Rect(0, 0, W, H))
	}
	fillRGBA(p.buf, bg)
	x0, y0 := int(math.Round(p.ox*p.ds)), int(math.Round(p.oy*p.ds))
	x1, y1 := int(math.Round((p.ox+float64(p.img.Rect.Dx())*p.scale)*p.ds)), int(math.Round((p.oy+float64(p.img.Rect.Dy())*p.scale)*p.ds))
	p.pyr.draw(p.buf, image.Rect(x0, y0, x1, y1), p.img)
	if p.showShapes {
		drawShapes(p.buf, p.shapes(), view{Scale: p.scale * p.ds, OX: p.ox * p.ds, OY: p.oy * p.ds})
	}
	p.bmp = ui.NewBitmap(p.buf)
	p.sig = p.signature()
}

func fillRGBA(dst *image.RGBA, c [4]uint8) {
	for i := 0; i < len(dst.Pix); i += 4 {
		dst.Pix[i], dst.Pix[i+1], dst.Pix[i+2], dst.Pix[i+3] = c[0], c[1], c[2], c[3]
	}
}

// pyramid 是源图逐级减半的缓存：缩小时挑「刚好不小于目标尺寸」的一级再用 ApproxBiLinear，
// 缩放比始终 ≥ 0.5 不跳像素，几毫秒就画完；放大或原大时用最近邻，像素分明。
type pyramid struct {
	src    *image.RGBA
	levels []*image.RGBA // levels[0] 为原图，其后逐级减半
}

func (m *pyramid) draw(dst *image.RGBA, dr image.Rectangle, src *image.RGBA) {
	if dr.Empty() || src == nil {
		return
	}
	vis := dr.Intersect(dst.Bounds())
	if vis.Empty() {
		return
	}
	// 目标矩形被舞台边界裁掉的部分，源图也要按比例裁掉：否则整张图会被压进剩下的可见部分，
	// 放大到超出舞台后宽还在长、高却停在舞台高度，看着就不成比例了
	sr := sourceRect(dr, vis, src.Bounds())
	if sr.Empty() {
		return
	}
	ratio := float64(vis.Dx()) / float64(sr.Dx())
	if ratio >= 0.999 {
		draw.NearestNeighbor.Scale(dst, vis, src, sr, draw.Src, nil)
		return
	}
	if m.src != src {
		m.src = src
		m.levels = []*image.RGBA{src}
		for l := src; max(l.Rect.Dx(), l.Rect.Dy()) > 256; {
			l = halfSize(l)
			m.levels = append(m.levels, l)
		}
	}
	// 挑「刚好不小于目标尺寸」的那一级，取它上面对应的子矩形
	pick, lr := m.levels[0], sr
	for _, l := range m.levels[1:] {
		r := sourceRect(src.Bounds(), sr, l.Bounds())
		if r.Dx() < vis.Dx() || r.Dy() < vis.Dy() {
			break
		}
		pick, lr = l, r
	}
	draw.ApproxBiLinear.Scale(dst, vis, pick, lr, draw.Src, nil)
}

// sourceRect 把 outer 里的 inner 按比例映射到 scale 上（裁掉的部分相应裁掉）。
func sourceRect(outer, inner, scale image.Rectangle) image.Rectangle {
	if inner == outer {
		return scale
	}
	fx := float64(scale.Dx()) / float64(outer.Dx())
	fy := float64(scale.Dy()) / float64(outer.Dy())
	r := image.Rect(
		int(math.Floor(float64(inner.Min.X-outer.Min.X)*fx)),
		int(math.Floor(float64(inner.Min.Y-outer.Min.Y)*fy)),
		int(math.Ceil(float64(inner.Max.X-outer.Min.X)*fx)),
		int(math.Ceil(float64(inner.Max.Y-outer.Min.Y)*fy)))
	return r.Intersect(scale)
}
func halfSize(src *image.RGBA) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, max(1, src.Rect.Dx()/2), max(1, src.Rect.Dy()/2)))
	draw.BiLinear.Scale(out, out.Bounds(), src, src.Bounds(), draw.Src, nil)
	return out
}

// toWindow 把原图坐标换算成窗口坐标（测试里往舞台上送鼠标事件用）。
func (p *page) toWindow(pt image.Point) (float32, float32) {
	x, y := p.toStage(pt)
	return x + p.stageX, y + p.stageY
}
