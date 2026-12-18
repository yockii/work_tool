package docscan

import (
	"image"
	"math"
	"sort"
)

// houghLine 是一条霍夫直线：theta 是角度分箱下标（每箱 0.5°），
// rho = x·cosθ + y·sinθ（像素，含符号，原点为图像左上角）。
type houghLine struct {
	theta int
	rho   int
	votes int
}

// detectQuadByHough 用 Sobel 梯度 + 霍夫直线找纸张四边形。
// 返回四角（src 坐标）；找不到合理四边形时 ok 为 false。
//
// 该策略不依赖颜色/亮度对比（白纸遇上亮桌面时颜色法失效），
// 只依赖“纸张边界是长直线”这一结构特征。
func detectQuadByHough(src *image.RGBA) ([4]image.Point, bool) {
	var quad [4]image.Point
	b := src.Bounds()
	dw, dh := b.Dx(), b.Dy()
	if dw < 24 || dh < 24 {
		return quad, false
	}

	// 1) Sobel 梯度幅值（用模糊后的亮度，噪声已抑制）
	mag := sobelMag(src)

	// 2) 自适应二值化：Otsu 切出边缘像素（忽略 2px 边框，避免画布边界产生假直线）
	th := uint8(otsu(mag))
	edge := make([]bool, dw*dh)
	edges := 0
	for y := 2; y < dh-2; y++ {
		for x := 2; x < dw-2; x++ {
			if mag[y*dw+x] >= th {
				edge[y*dw+x] = true
				edges++
			}
		}
	}
	if edges < dw*dh/100 {
		return quad, false
	}

	// 3) 霍夫变换：θ 0..180° 每 0.5° 一箱（nTheta=360），ρ 2px 一档（含负值域）
	diag := dw + dh
	nTheta, nRho := 360, diag+1
	acc := make([]int32, nTheta*nRho)
	cosT := make([]float64, nTheta)
	sinT := make([]float64, nTheta)
	for t := 0; t < nTheta; t++ {
		cosT[t] = math.Cos(float64(t) * math.Pi / 360)
		sinT[t] = math.Sin(float64(t) * math.Pi / 360)
	}
	for y := 0; y < dh; y++ {
		for x := 0; x < dw; x++ {
			if !edge[y*dw+x] {
				continue
			}
			for t := 0; t < nTheta; t++ {
				r := int(float64(x)*cosT[t]+float64(y)*sinT[t]) + diag
				bin := r / 2
				if bin >= 0 && bin < nRho {
					acc[t*nRho+bin]++
				}
			}
		}
	}

	// 4) 峰值提取：±1°×±3ρ 邻域局部最大，按票数排序，近邻去重
	minVotes := max(40, int(0.09*float64(max(dw, dh))))
	type peak struct{ t, r, votes int }
	var peaks []peak
	for t := 0; t < nTheta; t++ {
		for r := 0; r < nRho; r++ {
			v := int(acc[t*nRho+r])
			if v < minVotes {
				continue
			}
			isMax := true
		nms:
			for dt := -2; dt <= 2; dt++ {
				for dr := -3; dr <= 3; dr++ {
					tt, rr := t+dt, r+dr
					if tt < 0 || tt >= nTheta || rr < 0 || rr >= nRho {
						continue
					}
					if int(acc[tt*nRho+rr]) > v {
						isMax = false
						break nms
					}
				}
			}
			if isMax {
				peaks = append(peaks, peak{t, r*2 - diag, v})
			}
		}
	}
	sort.Slice(peaks, func(i, j int) bool { return peaks[i].votes > peaks[j].votes })

	// 近邻去重：θ±4°（8 箱）且 ρ±14px 视为同一条线
	var lines []houghLine
	for _, p := range peaks {
		dup := false
		for _, l := range lines {
			dt := abs(p.t - l.theta)
			if dt > nTheta/2 {
				dt = nTheta - dt
			}
			if dt <= 8 && abs(p.r-l.rho) <= 14 {
				dup = true
				break
			}
		}
		if !dup {
			lines = append(lines, houghLine{p.t, p.r, p.votes})
		}
		if len(lines) >= 90 {
			break
		}
	}
	if len(lines) < 4 {
		return quad, false
	}

	// 5) 四线组合 → 四边形，按边缘覆盖率选最优
	cosL := make([]float64, len(lines))
	sinL := make([]float64, len(lines))
	for i, l := range lines {
		cosL[i] = math.Cos(float64(l.theta) * math.Pi / 360)
		sinL[i] = math.Sin(float64(l.theta) * math.Pi / 360)
	}
	margin := 0.25 * float64(max(dw, dh))
	bestArea := 0.0
	found := false
	n := len(lines)
	for a := 0; a < n-3; a++ {
		for b := a + 1; b < n-2; b++ {
			for c := b + 1; c < n-1; c++ {
				for d := c + 1; d < n; d++ {
					idx := [4]int{a, b, c, d}
					corners, ok := quadCorners(lines, idx, cosL, sinL, dw, dh, margin)
					if !ok {
						continue
					}
					if !quadPlausible(&corners, dw, dh) {
						continue
					}
					cov := edgeCoverage(corners, edge, dw, dh)
					if cov < 0.55 {
						continue
					}
					if area := quadArea(corners); area > bestArea {
						bestArea = area
						found = true
						quad = corners
					}
				}
			}
		}
	}
	return quad, found
}

// quadCorners 计算四条直线依次相交的四个角；任一角越界过多或近平行则失败。
func quadCorners(lines []houghLine, idx [4]int, cosL, sinL []float64, dw, dh int, margin float64) ([4]image.Point, bool) {
	var corners [4]image.Point
	limit := float64(max(dw, dh)) + margin
	for k := 0; k < 4; k++ {
		l1 := lines[idx[k]]
		l2 := lines[idx[(k+1)%4]]
		det := cosL[idx[k]]*sinL[idx[(k+1)%4]] - sinL[idx[k]]*cosL[idx[(k+1)%4]]
		if math.Abs(det) < 1e-6 {
			return corners, false // 近平行，组不成四边形
		}
		x := (float64(l1.rho)*sinL[idx[(k+1)%4]] - float64(l2.rho)*sinL[idx[k]]) / det
		y := (float64(l2.rho)*cosL[idx[k]] - float64(l1.rho)*cosL[idx[(k+1)%4]]) / det
		if x < -margin || x > float64(dw)+margin || y < -margin || y > float64(dh)+margin {
			return corners, false
		}
		if x < -1 || y < -1 || x > limit+1 || y > limit+1 {
			return corners, false
		}
		corners[k] = image.Point{X: int(x + 0.5), Y: int(y + 0.5)}
	}
	return corners, true
}

// edgeCoverage 沿四边形周长采样，统计落在边缘像素（±3px）内的比例。
func edgeCoverage(corners [4]image.Point, edge []bool, dw, dh int) float64 {
	total, hit := 0, 0
	for e := 0; e < 4; e++ {
		a, b := corners[e], corners[(e+1)%4]
		steps := 2 + int(dist(a, b)/3)
	sample:
		for s := 0; s <= steps; s++ {
			t := float64(s) / float64(steps)
			x := a.X + int(float64(b.X-a.X)*t)
			y := a.Y + int(float64(b.Y-a.Y)*t)
			total++
			for dy := -3; dy <= 3; dy++ {
				for dx := -3; dx <= 3; dx++ {
					xx, yy := x+dx, y+dy
					if xx >= 0 && yy >= 0 && xx < dw && yy < dh && edge[yy*dw+xx] {
						hit++
						break sample // 命中一次即可
					}
				}
			}
		}
	}
	if total == 0 {
		return 0
	}
	return float64(hit) / float64(total)
}


// sideContrast 四条边的“内中性 − 外中性”对比度均值。
// 真纸张：边内是中性白纸，边外是桌面/背景（非中性），对比度高；
// 切在纸张内部的假四边形两侧都是纸，对比度趋近 0。
func sideContrast(q [4]image.Point, neutral []bool, dw, dh int) float64 {
	if neutral == nil {
		return 1
	}
	var cx, cy float64
	for _, p := range q {
		cx += float64(p.X)
		cy += float64(p.Y)
	}
	cx, cy = cx/4, cy/4
	sum, sides := 0.0, 0
	for e := 0; e < 4; e++ {
		a, b := q[e], q[(e+1)%4]
		steps := 2 + int(dist(a, b)/4)
		inN, inOK, outN, outOK := 0, 0, 0, 0
		for s := 1; s < steps; s++ {
			t := float64(s) / float64(steps)
			x := float64(a.X) + (float64(b.X)-float64(a.X))*t
			y := float64(a.Y) + (float64(b.Y)-float64(a.Y))*t
			nx, ny := cx-x, cy-y
			l := math.Sqrt(nx*nx + ny*ny)
			if l < 1 {
				continue
			}
			nx, ny = nx/l, ny/l
			ix, iy := int(x+nx*5+0.5), int(y+ny*5+0.5)
			ox, oy := int(x-nx*5+0.5), int(y-ny*5+0.5)
			if ix >= 0 && iy >= 0 && ix < dw && iy < dh {
				inN++
				if neutral[iy*dw+ix] {
					inOK++
				}
			}
			if ox >= 0 && oy >= 0 && ox < dw && oy < dh {
				outN++
				if neutral[oy*dw+ox] {
					outOK++
				}
			}
		}
		if inN > 0 && outN > 0 {
			sum += math.Abs(float64(inOK)/float64(inN) - float64(outOK)/float64(outN))
			sides++
		}
	}
	if sides == 0 {
		return 0
	}
	return sum / float64(sides)
}

// sobelMag 计算亮度图的 Sobel 梯度幅值（0-255 标度）。

// sobelMag 计算亮度图的 Sobel 梯度幅值（0-255 标度）。
func sobelMag(img *image.RGBA) []uint8 {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	lum := blurU8(luminance(img), w, h, 2)
	out := make([]uint8, w*h)
	for y := 1; y < h-1; y++ {
		for x := 1; x < w-1; x++ {
			gx := -int(lum[(y-1)*w+x-1]) - 2*int(lum[y*w+x-1]) - int(lum[(y+1)*w+x-1]) +
				int(lum[(y-1)*w+x+1]) + 2*int(lum[y*w+x+1]) + int(lum[(y+1)*w+x+1])
			gy := -int(lum[(y-1)*w+x-1]) - 2*int(lum[(y-1)*w+x]) - int(lum[(y-1)*w+x+1]) +
				int(lum[(y+1)*w+x-1]) + 2*int(lum[(y+1)*w+x]) + int(lum[(y+1)*w+x+1])
			out[y*w+x] = uint8(min(255, int(math.Sqrt(float64(gx*gx+gy*gy)))))
		}
	}
	return out
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
