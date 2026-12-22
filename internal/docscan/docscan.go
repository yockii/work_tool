// Package docscan 对手机拍摄的文档照片做纸张检测、透视矫正与扫描增强。
// 纯 Go 实现，无 cgo：亮度掩膜找纸张区域 → 联通域 → 凸包 → 最大面积四边形
// → 单应变换矫正 → 背景压白。检测失败时调用方回退原图。
package docscan

import (
	"image"
	"image/color"
	"math"
	"sort"
)

// Detect 在照片中寻找最大的亮色纸张区域，返回按 左上、右上、右下、左下
// 排列的四角（原图坐标）。找不到合理的四边形时 ok 为 false。
//
// 策略链：1) 中性掩膜（亮+低饱和+色度中性，纸 vs 彩色/暖色桌面）；
// 2) Hough 边缘直线（白纸遇上亮桌面等颜色失效的场景，靠结构特征）；
// 3) 仅亮度掩膜（纸 vs 深色背景）。
func Detect(src image.Image) (quad [4]image.Point, ok bool) {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	if w < 16 || h < 16 {
		return quad, false
	}

	// 降采样到最长边 ≤480：检测精度足够，速度稳定
	scale := 1.0
	if m := max(w, h); m > 480 {
		scale = 480 / float64(m)
	}
	dw, dh := int(float64(w)*scale), int(float64(h)*scale)
	if dw < 8 || dh < 8 {
		return quad, false
	}
	small := resize(src, dw, dh)

	// 亮度/饱和度/色度各自模糊（逐像素噪声会摊平直方图，模糊后 Otsu 才稳）
	lum := blurU8(luminance(small), dw, dh, 3)
	sat := blurU8(saturation(small), dw, dh, 3)
	cb := blurU8(cbChannel(small), dw, dh, 3)

	// 1) 中性掩膜：亮 + 低饱和 + 色度中性 = 纸张本体
	//    （暖色木纹桌面被 Cb 条件排除，白色笔记本页等另行连通域竞争）
	if lumStdDev(lum) >= 15 {
		if q, found := tryQuad(neutralMask(lum, sat, cb, dw, dh), dw, dh, scale); found {
			return q, true
		}
	}

	// 2) Hough 边缘直线：颜色分不开时靠“纸张边界是长直线”的结构特征
	if q, found := detectQuadByHough(small); found {
		for i := range q { // 检测在小图上，换算回原图坐标
			q[i].X = int(float64(q[i].X)/scale + 0.5)
			q[i].Y = int(float64(q[i].Y)/scale + 0.5)
		}
		return orderCorners(q), true
	}

	// 3) 仅亮度：纸 vs 深色背景
	if lumStdDev(lum) < 15 {
		return quad, false // 亮度几乎均匀（无纸/糊图），没有可分的目标
	}
	if q, found := tryQuad(brightMask(lum, dw, dh), dw, dh, scale); found {
		return q, true
	}
	return quad, false
}

// neutralMask 亮 + 低饱和 + 色度中性的像素（纸张本体）。
// 阈值没 isolate 出纸张（占比过高/过低）时返回 nil。
func neutralMask(lum, sat, cb []uint8, dw, dh int) []bool {
	thV, thS, thCb := uint8(otsu(lum)), uint8(otsu(sat)), uint8(otsu(cb))
	mask := make([]bool, dw*dh)
	on := 0
	for i := range mask {
		if lum[i] >= thV && sat[i] <= thS && cb[i] >= thCb {
			mask[i] = true
			on++
		}
	}
	if on > dw*dh*85/100 || on < dw*dh*5/100 {
		return nil
	}
	return mask
}

// brightMask 仅按亮度的纸张掩膜（回退）。
func brightMask(lum []uint8, dw, dh int) []bool {
	th := uint8(otsu(lum))
	mask := make([]bool, dw*dh)
	on := 0
	for i, v := range lum {
		if v >= th {
			mask[i] = true
			on++
		}
	}
	if on > dw*dh*85/100 || on < dw*dh*5/100 {
		return nil
	}
	return mask
}

// tryQuad 从掩膜走形态学 → 联通域 → 凸包 → 四边形 → 校验的完整链路。
func tryQuad(mask []bool, dw, dh int, scale float64) ([4]image.Point, bool) {
	var quad [4]image.Point
	if mask == nil {
		return quad, false
	}
	closeMask(mask, dw, dh, 12)
	erodeMask(mask, dw, dh, 12)

	region := largestComponent(mask, dw, dh)
	if len(region) < dw*dh*15/100 {
		return quad, false // 纸张占比太小，检测不可靠
	}

	hull := convexHull(region)
	q, idx := maxQuad(hull)
	if q == nil || !quadPlausible(q, dw, dh) {
		return quad, false
	}
	refined := refineCorners(hull, idx, *q, math.Max(float64(dw), float64(dh)))
	if !quadPlausible(&refined, dw, dh) {
		refined = *q
	}

	ordered := orderCorners(refined)
	for i := range ordered {
		quad[i] = image.Point{
			X: int(float64(ordered[i].X)/scale + 0.5),
			Y: int(float64(ordered[i].Y)/scale + 0.5),
		}
	}
	return quad, true
}

// OutputSize 按四边形对边长度推算矫正后的输出尺寸（上限 4096）。
func OutputSize(quad [4]image.Point) (outW, outH int) {
	tl, tr, br, bl := quad[0], quad[1], quad[2], quad[3]
	outW = int(math.Max(dist(tl, tr), dist(bl, br)) + 0.5)
	outH = int(math.Max(dist(tl, bl), dist(tr, br)) + 0.5)
	return clampInt(outW, 16, 4096), clampInt(outH, 16, 4096)
}

// ---- 基础图像运算 ----

// resize 按最近邻降采样（检测用途，精度足够）。
func resize(src image.Image, dw, dh int) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, dw, dh))
	b := src.Bounds()
	sx := float64(b.Dx()) / float64(dw)
	sy := float64(b.Dy()) / float64(dh)
	for y := 0; y < dh; y++ {
		syy := b.Min.Y + int((float64(y)+0.5)*sy)
		for x := 0; x < dw; x++ {
			sxx := b.Min.X + int((float64(x)+0.5)*sx)
			r, g, bl, _ := src.At(sxx, syy).RGBA()
			out.SetRGBA(x, y, rgba8(r, g, bl))
		}
	}
	return out
}

func rgba8(r, g, b uint32) color.RGBA {
	return color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), 255}
}

// vec 是二维向量（几何与透视计算用）。
type vec struct{ X, Y float64 }

func (v vec) len() float64 {
	return math.Sqrt(v.X*v.X + v.Y*v.Y)
}

// saturation 计算每像素饱和度（(max-min)*255/max，0-255）。
// 纸张是中性白（S 低），桌面/木纹亮但偏色（S 高），两者由此区分。
func saturation(img *image.RGBA) []uint8 {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	out := make([]uint8, w*h)
	for i := range out {
		p := img.Pix[i*4:]
		mx := max(max(p[0], p[1]), p[2])
		mn := min(min(p[0], p[1]), p[2])
		if mx == 0 {
			continue
		}
		out[i] = uint8(uint32(mx-mn) * 255 / uint32(mx))
	}
	return out
}

// cbChannel 计算 YCbCr 的 Cb 通道（蓝-黄色度）：中性白 ≈128，
// 暖色（木纹/灯光）偏黄 <128，冷色偏蓝 >128。纸张与暖色桌面由此区分。
func cbChannel(img *image.RGBA) []uint8 {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	out := make([]uint8, w*h)
	for i := range out {
		p := img.Pix[i*4:]
		cb := -0.168736*float64(p[0]) - 0.331264*float64(p[1]) + 0.5*float64(p[2]) + 128
		out[i] = uint8(min(255, max(0, cb)))
	}
	return out
}

// luminance 计算每像素亮度（0-255）。
func luminance(img *image.RGBA) []uint8 {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	out := make([]uint8, w*h)
	for i := range out {
		p := img.Pix[i*4:]
		out[i] = uint8((299*int(p[0]) + 587*int(p[1]) + 114*int(p[2])) / 1000)
	}
	return out
}

// blurU8 盒式模糊（水平+垂直滚动和，两遍近似高斯），用于稳定 Otsu 阈值。
func blurU8(lum []uint8, w, h, radius int) []uint8 {
	src := make([]float32, len(lum))
	for i, v := range lum {
		src[i] = float32(v)
	}
	tmp := make([]float32, len(lum))
	for pass := 0; pass < 2; pass++ {
		for y := 0; y < h; y++ {
			row := y * w
			var sum float32
			for x := -radius; x <= radius; x++ {
				sum += src[row+clampInt(x, 0, w-1)]
			}
			n := float32(2*radius + 1)
			for x := 0; x < w; x++ {
				tmp[row+x] = sum / n
				sum -= src[row+clampInt(x-radius, 0, w-1)]
				sum += src[row+clampInt(x+radius+1, 0, w-1)]
			}
		}
		for x := 0; x < w; x++ {
			var sum float32
			for y := -radius; y <= radius; y++ {
				sum += tmp[clampInt(y, 0, h-1)*w+x]
			}
			n := float32(2*radius + 1)
			for y := 0; y < h; y++ {
				src[y*w+x] = sum / n
				sum -= tmp[clampInt(y-radius, 0, h-1)*w+x]
				sum += tmp[clampInt(y+radius+1, 0, h-1)*w+x]
			}
		}
	}
	out := make([]uint8, len(lum))
	for i, v := range src {
		out[i] = uint8(v + 0.5)
	}
	return out
}

// lumStdDev 亮度标准差。
func lumStdDev(lum []uint8) float64 {
	var sum float64
	for _, v := range lum {
		sum += float64(v)
	}
	mean := sum / float64(len(lum))
	var sq float64
	for _, v := range lum {
		d := float64(v) - mean
		sq += d * d
	}
	return math.Sqrt(sq / float64(len(lum)))
}

// otsu 按直方图类间方差取阈值。
func otsu(lum []uint8) int {
	var hist [256]int
	for _, v := range lum {
		hist[v]++
	}
	total := float64(len(lum))
	sum := 0.0
	for v, n := range hist {
		sum += float64(v) * float64(n)
	}
	var sumB, wB float64
	best, bestVar := 0, -1.0
	for v := 0; v < 256; v++ {
		wB += float64(hist[v])
		if wB == 0 {
			continue
		}
		wF := total - wB
		if wF == 0 {
			break
		}
		sumB += float64(v) * float64(hist[v])
		mB := sumB / wB
		mF := (sum - sumB) / wF
		if between := wB * wF * (mB - mF) * (mB - mF); between > bestVar {
			bestVar = between
			best = v
		}
	}
	return best
}

// closeMask 膨胀后腐蚀（填小洞）；erodeMask 单纯腐蚀（收边界）。
func closeMask(mask []bool, w, h, rounds int) {
	for i := 0; i < rounds; i++ {
		dilate(mask, w, h)
	}
	for i := 0; i < rounds; i++ {
		erode(mask, w, h)
	}
}

func erodeMask(mask []bool, w, h, rounds int) {
	for i := 0; i < rounds; i++ {
		erode(mask, w, h)
	}
}

func dilate(mask []bool, w, h int) {
	src := make([]bool, len(mask))
	copy(src, mask)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			mask[y*w+x] = src[y*w+x] ||
				at(src, w, h, x-1, y) || at(src, w, h, x+1, y) ||
				at(src, w, h, x, y-1) || at(src, w, h, x, y+1)
		}
	}
}

func erode(mask []bool, w, h int) {
	src := make([]bool, len(mask))
	copy(src, mask)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			mask[y*w+x] = src[y*w+x] &&
				at(src, w, h, x-1, y) && at(src, w, h, x+1, y) &&
				at(src, w, h, x, y-1) && at(src, w, h, x, y+1)
		}
	}
}

func at(mask []bool, w, h, x, y int) bool {
	if x < 0 || y < 0 || x >= w || y >= h {
		return false
	}
	return mask[y*w+x]
}

// largestComponent 返回最大 4-联通域的全部像素点。
func largestComponent(mask []bool, w, h int) []image.Point {
	visited := make([]bool, len(mask))
	var best []image.Point
	for i, on := range mask {
		if !on || visited[i] {
			continue
		}
		var comp []image.Point
		queue := []int{i}
		visited[i] = true
		for len(queue) > 0 {
			j := queue[len(queue)-1]
			queue = queue[:len(queue)-1]
			comp = append(comp, image.Point{X: j % w, Y: j / w})
			x, y := j%w, j/w
			for _, n := range [4]int{
				idx(x-1, y, w, h), idx(x+1, y, w, h),
				idx(x, y-1, w, h), idx(x, y+1, w, h),
			} {
				if n >= 0 && mask[n] && !visited[n] {
					visited[n] = true
					queue = append(queue, n)
				}
			}
		}
		if len(comp) > len(best) {
			best = comp
		}
	}
	return best
}

func idx(x, y, w, h int) int {
	if x < 0 || y < 0 || x >= w || y >= h {
		return -1
	}
	return y*w + x
}

// convexHullAndrew monotone chain，返回逆时针顺序的凸包。
func convexHull(pts []image.Point) []image.Point {
	if len(pts) < 4 {
		return pts
	}
	sorted := make([]image.Point, len(pts))
	copy(sorted, pts)
	sortPoints(sorted)
	// 去重
	uniq := sorted[:1]
	for _, p := range sorted[1:] {
		if p != uniq[len(uniq)-1] {
			uniq = append(uniq, p)
		}
	}
	if len(uniq) < 4 {
		return uniq
	}
	cross := func(o, a, b image.Point) int64 {
		return int64(a.X-o.X)*int64(b.Y-o.Y) - int64(a.Y-o.Y)*int64(b.X-o.X)
	}
	var lower, upper []image.Point
	for _, p := range uniq {
		for len(lower) >= 2 && cross(lower[len(lower)-2], lower[len(lower)-1], p) <= 0 {
			lower = lower[:len(lower)-1]
		}
		lower = append(lower, p)
	}
	for i := len(uniq) - 1; i >= 0; i-- {
		p := uniq[i]
		for len(upper) >= 2 && cross(upper[len(upper)-2], upper[len(upper)-1], p) <= 0 {
			upper = upper[:len(upper)-1]
		}
		upper = append(upper, p)
	}
	return append(lower[:len(lower)-1], upper[:len(upper)-1]...)
}

func sortPoints(pts []image.Point) {
	sort.Slice(pts, func(i, j int) bool {
		if pts[i].X != pts[j].X {
			return pts[i].X < pts[j].X
		}
		return pts[i].Y < pts[j].Y
	})
}

// maxQuad 在凸包点中搜索面积最大的四边形（抽稀到 ≤96 点），
// 返回四角及其在凸包中的下标（供角点细化取邻边散点）。
func maxQuad(hull []image.Point) (best *[4]image.Point, bestIdx [4]int) {
	for len(hull) > 96 {
		var thin []image.Point
		for i := 0; i < len(hull); i += 2 {
			thin = append(thin, hull[i])
		}
		hull = thin
	}
	n := len(hull)
	if n < 4 {
		return nil, bestIdx
	}
	bestArea := 0.0
	for a := 0; a < n-3; a++ {
		for b := a + 1; b < n-2; b++ {
			for c := b + 1; c < n-1; c++ {
				for d := c + 1; d < n; d++ {
					q := [4]image.Point{hull[a], hull[b], hull[c], hull[d]}
					if !isConvex(q) {
						continue
					}
					if ar := quadArea(q); ar > bestArea {
						bestArea = ar
						cp := q
						best = &cp
						bestIdx = [4]int{a, b, c, d}
					}
				}
			}
		}
	}
	return best, bestIdx
}

// refineCorners 用每个角两侧边缘散点的最小二乘拟合直线相交来细化角点，
// 消除形态学闭运算圆角与凸包抽稀带来的角点内缩。退化时保留原角点。
func refineCorners(hull []image.Point, idx [4]int, orig [4]image.Point, maxDim float64) [4]image.Point {
	n := len(hull)
	if n < 8 {
		return orig
	}
	var out [4]image.Point
	for k := 0; k < 4; k++ {
		i, prev, next := idx[k], idx[(k+3)%4], idx[(k+1)%4]
		l1 := fitEdge(collectEdge(hull, i, prev, -1, 12))
		l2 := fitEdge(collectEdge(hull, i, next, +1, 12))
		p, ok := intersectLines(l1, l2)
		if !ok {
			out[k] = orig[k]
			continue
		}
		// 交点跑飞（>15% 画布尺寸）视为拟合失败
		if dist(p, orig[k]) > 0.15*maxDim {
			out[k] = orig[k]
			continue
		}
		out[k] = p
	}
	return out
}

// collectEdge 沿凸包从 start（不含）朝 dir 方向收集散点，
// 到 end（不含）为止，至多 maxN 个（都是同一条边缘上的点）。
func collectEdge(hull []image.Point, start, end, dir, maxN int) []image.Point {
	pts := make([]image.Point, 0, maxN)
	j := (start + dir + len(hull)) % len(hull)
	for len(pts) < maxN && j != end {
		pts = append(pts, hull[j])
		j = (j + dir + len(hull)) % len(hull)
	}
	return pts
}

// lineFit 是最小二乘拟合的直线：基准点 + 单位方向。
type lineFit struct{ px, py, dx, dy float64 }

// fitEdge 散点集的直线拟合（协方差矩阵主方向）。
func fitEdge(pts []image.Point) lineFit {
	n := float64(len(pts))
	var mx, my float64
	for _, p := range pts {
		mx += float64(p.X)
		my += float64(p.Y)
	}
	mx, my = mx/n, my/n
	var sxx, syy, sxy float64
	for _, p := range pts {
		dx, dy := float64(p.X)-mx, float64(p.Y)-my
		sxx += dx * dx
		syy += dy * dy
		sxy += dx * dy
	}
	theta := 0.5 * math.Atan2(2*sxy, sxx-syy)
	return lineFit{mx, my, math.Cos(theta), math.Sin(theta)}
}

// intersectLines 求两条拟合直线的交点；近似平行时返回 false。
func intersectLines(l1, l2 lineFit) (image.Point, bool) {
	det := l1.dx*l2.dy - l1.dy*l2.dx
	if math.Abs(det) < 1e-9 {
		return image.Point{}, false
	}
	t := ((l2.px-l1.px)*l2.dy - (l2.py-l1.py)*l2.dx) / det
	return image.Point{
		X: int(l1.px + t*l1.dx + 0.5),
		Y: int(l1.py + t*l1.dy + 0.5),
	}, true
}

func quadArea(q [4]image.Point) float64 {
	s := 0.0
	for i := 0; i < 4; i++ {
		a, b := q[i], q[(i+1)%4]
		s += float64(a.X)*float64(b.Y) - float64(b.X)*float64(a.Y)
	}
	return math.Abs(s) / 2
}

func isConvex(q [4]image.Point) bool {
	sign := 0
	for i := 0; i < 4; i++ {
		o, a, b := q[i], q[(i+1)%4], q[(i+2)%4]
		cr := int64(a.X-o.X)*int64(b.Y-o.Y) - int64(a.Y-o.Y)*int64(b.X-o.X)
		switch {
		case cr > 0:
			if sign < 0 {
				return false
			}
			sign = 1
		case cr < 0:
			if sign > 0 {
				return false
			}
			sign = -1
		}
	}
	return sign != 0
}

// quadPlausible 校验四边形像一张“拍得还算正”的纸：
// 占比 ≥15% 且 ≤92%（≈全画布的“四边形”其实是没 isolate 出纸），
// 凸四边形，最短边 ≥ 画面短边的 20%，内角在 55°–125° 之间。
// 最短边守卫拦下退化/三角化的“四边形”——扫描件白底白纸时 Otsu 分割
// 失准会产出两个相同坐标的角，零长度边让角度算出 NaN，各角度比较对
// NaN 全为 false，四角就能一路漏到这里（实测 800×600 白底场景返回
// (92,147)(740,147)(740,147)(293,470) 这类三角形）。
func quadPlausible(q *[4]image.Point, w, h int) bool {
	area := quadArea(*q)
	if area < 0.15*float64(w*h) || area > 0.92*float64(w*h) {
		return false
	}
	if !isConvex(*q) {
		return false
	}
	minSide := float64(min(w, h)) * 0.20
	for i := 0; i < 4; i++ {
		a, b := q[i], q[(i+1)%4]
		if math.Hypot(float64(a.X-b.X), float64(a.Y-b.Y)) < minSide {
			return false
		}
	}
	for i := 0; i < 4; i++ {
		ang := cornerAngle(q[i], q[(i+1)%4], q[(i+3)%4])
		if math.IsNaN(ang) || ang < 55 || ang > 125 {
			return false
		}
	}
	return true
}

// cornerAngle 以 b 为顶点的角（度）。
func cornerAngle(b, a, c image.Point) float64 {
	v1 := vec{float64(a.X - b.X), float64(a.Y - b.Y)}
	v2 := vec{float64(c.X - b.X), float64(c.Y - b.Y)}
	cos := (v1.X*v2.X + v1.Y*v2.Y) / (v1.len() * v2.len())
	cos = math.Min(1, math.Max(-1, cos))
	return math.Acos(cos) * 180 / math.Pi
}

// orderCorners 按 左上、右上、右下、左下 排序四角。
func orderCorners(q [4]image.Point) [4]image.Point {
	var tl, br, tr, bl image.Point
	minSum, maxSum, maxDiff, minDiff := math.MaxInt, math.MinInt, math.MinInt, math.MaxInt
	for _, p := range q {
		if s := p.X + p.Y; s < minSum {
			minSum, tl = s, p
		}
		if s := p.X + p.Y; s > maxSum {
			maxSum, br = s, p
		}
		if d := p.X - p.Y; d > maxDiff {
			maxDiff, tr = d, p
		}
		if d := p.X - p.Y; d < minDiff {
			minDiff, bl = d, p
		}
	}
	return [4]image.Point{tl, tr, br, bl}
}

func dist(a, b image.Point) float64 {
	dx, dy := float64(a.X-b.X), float64(a.Y-b.Y)
	return math.Sqrt(dx*dx + dy*dy)
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
