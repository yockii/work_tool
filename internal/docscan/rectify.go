package docscan

import (
	"image"
	"image/color"
	"math"
)

// Rectify 以 quad（左上、右上、右下、左下，src 坐标）为纸张四角做透视
// 矫正。outW/outH 传 0 时按对边长度自动推算（上限 4096）。
func Rectify(src image.Image, quad [4]image.Point, outW, outH int) *image.RGBA {
	if outW <= 0 || outH <= 0 {
		outW, outH = OutputSize(quad)
	}
	dstC := [4]vec{
		{0, 0},
		{float64(outW - 1), 0},
		{float64(outW - 1), float64(outH - 1)},
		{0, float64(outH - 1)},
	}
	srcC := [4]vec{
		{float64(quad[0].X), float64(quad[0].Y)},
		{float64(quad[1].X), float64(quad[1].Y)},
		{float64(quad[2].X), float64(quad[2].Y)},
		{float64(quad[3].X), float64(quad[3].Y)},
	}
	H := homography(dstC, srcC)

	rgba := toRGBA(src)
	b := rgba.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, outW, outH))
	for y := 0; y < outH; y++ {
		for x := 0; x < outW; x++ {
			sx, sy := applyH(H, float64(x)+0.5, float64(y)+0.5)
			r, g, bl := sampleBilinear(rgba, b, sx, sy)
			out.SetRGBA(x, y, color.RGBA{r, g, bl, 255})
		}
	}
	return out
}

// sampleBilinear 双线性采样，越界按边缘延展。
func sampleBilinear(img *image.RGBA, b image.Rectangle, x, y float64) (uint8, uint8, uint8) {
	minX, minY := float64(b.Min.X), float64(b.Min.Y)
	maxX, maxY := float64(b.Max.X-1), float64(b.Max.Y-1)
	x0, y0 := math.Floor(x-0.5), math.Floor(y-0.5)
	fx, fy := x-0.5-x0, y-0.5-y0

	x0 = math.Min(math.Max(x0, minX), maxX)
	y0 = math.Min(math.Max(y0, minY), maxY)
	x1 := math.Min(x0+1, maxX)
	y1 := math.Min(y0+1, maxY)
	ix0, iy0 := int(x0), int(y0)
	ix1, iy1 := int(x1), int(y1)

	get := func(px, py int) (r, g, bl float64) {
		i := (py-b.Min.Y)*img.Stride + (px - b.Min.X)*4
		return float64(img.Pix[i]), float64(img.Pix[i+1]), float64(img.Pix[i+2])
	}
	r0, g0, b0 := get(ix0, iy0)
	r1, g1, b1 := get(ix1, iy0)
	r2, g2, b2 := get(ix0, iy1)
	r3, g3, b3 := get(ix1, iy1)
	w00, w10 := (1 - fx) * (1 - fy), fx * (1 - fy)
	w01, w11 := (1 - fx) * fy, fx * fy
	lerp := func(a, b_, c, d float64) uint8 {
		v := a*w00 + b_*w10 + c*w01 + d*w11
		return uint8(math.Min(255, math.Max(0, v)) + 0.5)
	}
	return lerp(r0, r1, r2, r3), lerp(g0, g1, g2, g3), lerp(b0, b1, b2, b3)
}

// homography 解 4 组对应点（dst→src）的单应矩阵，返回 9 个系数
// （h8=1）：sx = (h0*u+h1*v+h2)/(h6*u+h7*v+1)。
func homography(dstC, srcC [4]vec) [9]float64 {
	var A [][]float64
	var b []float64
	for i := 0; i < 4; i++ {
		u, v := dstC[i].X, dstC[i].Y
		x, y := srcC[i].X, srcC[i].Y
		A = append(A, []float64{u, v, 1, 0, 0, 0, -x * u, -x * v})
		b = append(b, x)
		A = append(A, []float64{0, 0, 0, u, v, 1, -y * u, -y * v})
		b = append(b, y)
	}
	h := solve8(A, b)
	return [9]float64{h[0], h[1], h[2], h[3], h[4], h[5], h[6], h[7], 1}
}

// applyH 用 dst→src 的单应矩阵换算采样坐标。
func applyH(H [9]float64, u, v float64) (x, y float64) {
	w := H[6]*u + H[7]*v + H[8]
	return (H[0]*u + H[1]*v + H[2]) / w, (H[3]*u + H[4]*v + H[5]) / w
}

// solve8 高斯消元解 8×8 线性方程组（带列主元）。
func solve8(A [][]float64, b []float64) [8]float64 {
	n := len(A)
	// 增广矩阵
	m := make([][]float64, n)
	for i := range A {
		m[i] = append(append([]float64{}, A[i]...), b[i])
	}
	for col := 0; col < n; col++ {
		// 选主元
		piv := col
		for r := col + 1; r < n; r++ {
			if math.Abs(m[r][col]) > math.Abs(m[piv][col]) {
				piv = r
			}
		}
		m[col], m[piv] = m[piv], m[col]
		p := m[col][col]
		if math.Abs(p) < 1e-12 {
			continue // 对应点退化；结果由其余方程决定
		}
		for r := 0; r < n; r++ {
			if r == col {
				continue
			}
			f := m[r][col] / p
			for c := col; c <= n; c++ {
				m[r][c] -= f * m[col][c]
			}
		}
	}
	var out [8]float64
	for i := 0; i < n; i++ {
		out[i] = m[i][n] / m[i][i]
	}
	return out
}
