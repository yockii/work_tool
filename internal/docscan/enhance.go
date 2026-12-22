package docscan

import (
	"image"
	"image/color"
	"math"
)

// Enhance 平场校正式扫描增强：大半径模糊估计背景亮度，把背景压到白，
// 文字等深色内容保持对比（拍照发灰、灯光偏黄的文档观感显著改善）；
// 再把接近纸色的浅灰推到白，压掉扫描件背面透过来的字（有色内容不动）。
func Enhance(src image.Image) *image.RGBA {
	rgba := toRGBA(src)
	b := rgba.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 4 || h < 4 {
		return rgba
	}

	// 各通道背景估计：两次大半径盒式模糊 ≈ 高斯
	radius := clampInt(max(w, h)/25, 8, 200)
	for _, c := range [3]int{0, 1, 2} {
		bg := blurChannel(rgba, b, c, radius)
		for i := 0; i < w*h; i++ {
			g := 245.0 / math.Max(60, float64(bg[i]))
			g = math.Min(3.5, math.Max(1, g))
			v := math.Min(255, float64(rgba.Pix[i*4+c])*g)
			rgba.Pix[i*4+c] = uint8(v + 0.5)
		}
	}
	liftShowThrough(rgba.Pix)
	return rgba
}

// 透字压白的亮度区间：平场校正后纸面≈245，背面透过来的字通常是纸面的
// 80%–93%（≈195–228），正面文字远低于 showLo。
const (
	showLo = 165.0 // 低于它的不动（正面文字）
	showHi = 215.0 // 高于它的直接压成白
	// 色度（max-min）低于 grayChroma 视为灰（透字是灰的）；超过 colorChroma
	// 视为有色内容（红章、蓝色表格线），保持原样；之间渐变过渡
	grayChroma  = 24.0
	colorChroma = 48.0
)

// liftShowThrough 把接近纸色的浅灰（背面透字、纸纹、阴影残留）推到白，
// 有色内容不动：亮度在 [showLo, showHi] 之间平滑过渡，避免出现硬边。
func liftShowThrough(pix []uint8) {
	for i := 0; i+3 < len(pix); i += 4 {
		r, g, b := float64(pix[i]), float64(pix[i+1]), float64(pix[i+2])
		hi, lo := max(r, g, b), min(r, g, b)
		chroma := hi - lo
		if chroma >= colorChroma {
			continue
		}
		l := 0.299*r + 0.587*g + 0.114*b
		if l <= showLo {
			continue
		}
		t := math.Min(1, (l-showLo)/(showHi-showLo))
		k := t * t * (3 - 2*t) // smoothstep
		if chroma > grayChroma {
			k *= 1 - (chroma-grayChroma)/(colorChroma-grayChroma)
		}
		for c := 0; c < 3; c++ {
			v := float64(pix[i+c])
			pix[i+c] = uint8(v + (255-v)*k + 0.5)
		}
	}
}

// blurChannel 单通道盒式模糊（水平+垂直滚动和，重复两遍近似高斯）。
func blurChannel(img *image.RGBA, b image.Rectangle, c, radius int) []float32 {
	w, h := b.Dx(), b.Dy()
	src := make([]float32, w*h)
	for y := 0; y < h; y++ {
		row := y * w
		for x := 0; x < w; x++ {
			src[row+x] = float32(img.Pix[(y+b.Min.Y)*img.Stride+(x+b.Min.X)*4+c])
		}
	}
	tmp := make([]float32, w*h)
	for pass := 0; pass < 2; pass++ {
		// 水平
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
		// 垂直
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
	return src
}

// toRGBA 把任意图像转为紧凑的 *image.RGBA（已是 RGBA 且无偏移则原样返回）。
func toRGBA(src image.Image) *image.RGBA {
	if r, ok := src.(*image.RGBA); ok && r.Bounds().Min == (image.Point{}) && r.Stride == r.Bounds().Dx()*4 {
		return r
	}
	b := src.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			r, g, bl, _ := src.At(b.Min.X+x, b.Min.Y+y).RGBA()
			out.SetRGBA(x, y, color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(bl >> 8), 255})
		}
	}
	return out
}
