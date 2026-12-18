package docscan

import (
	"image"
	"image/color"
	"math"
)

// Enhance 平场校正式扫描增强：大半径模糊估计背景亮度，把背景压到白，
// 文字等深色内容保持对比（拍照发灰、灯光偏黄的文档观感显著改善）。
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
	return rgba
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
