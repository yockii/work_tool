// printimages 把图片按版式合成页面并打印/导出 PDF。
// 发票打印是典型场景：电子发票 PDF 渲染成的页面图，拼版到 A4 纸打印。
package printimages

import (
	"image"
	"math"

	"golang.org/x/image/draw"
)

// PrintOptions 是打印/导出的版式选项。
type PrintOptions struct {
	Copies    int     // 打印份数（仅打印；导出忽略）
	Landscape bool    // 横向
	PerPage   int     // 每页张数：1、2、4
	MarginsMM float64 // 页边距（毫米）
	CropMarks bool    // 裁剪线（在每张图四角画角线，便于裁切）
}

// PageDPI 打印合成的分辨率（200dpi：A4=1654×2339，发票等文字件足够清晰，内存友好）。
const PageDPI = 200

// a4Pixels 返回 A4 纸在 PageDPI 下的像素尺寸（含方向）。
func a4Pixels(landscape bool) (w, h int) {
	px := func(mm float64) int { return int(mm / 25.4 * PageDPI) }
	w, h = px(210), px(297)
	if landscape {
		w, h = h, w
	}
	return
}

// mmToPx 毫米转像素。
func mmToPx(mm float64) int { return int(mm / 25.4 * PageDPI) }

// ComposePages 把页面图片按版式合成到 A4 页面位图上（自上而下，每页 PerPage 张）。
// pageImgs 为已经渲染好的整页图（如发票 PDF 的页面渲染结果）；
// 超出页数的输入自动分页，空列表返回空。
func ComposePages(pageImgs []image.Image, opts PrintOptions) []*image.RGBA {
	if opts.PerPage != 1 && opts.PerPage != 2 && opts.PerPage != 4 {
		opts.PerPage = 1
	}
	if opts.MarginsMM <= 0 {
		opts.MarginsMM = 10
	}

	pw, ph := a4Pixels(opts.Landscape)
	margin := mmToPx(opts.MarginsMM)
	contentW, contentH := pw-2*margin, ph-2*margin

	// 单元格划分：2 张=左右两格；4 张=2×2；1 张=整页
	var cells [][4]int
	switch opts.PerPage {
	case 2:
		half := contentW / 2
		cells = [][4]int{{margin, margin, margin + half, margin + contentH},
			{margin + half, margin, margin + contentW, margin + contentH}}
	case 4:
		halfW, halfH := contentW/2, contentH/2
		cells = [][4]int{
			{margin, margin, margin + halfW, margin + halfH},
			{margin + halfW, margin, margin + contentW, margin + halfH},
			{margin, margin + halfH, margin + halfW, margin + contentH},
			{margin + halfW, margin + halfH, margin + contentW, margin + contentH},
		}
	default:
		cells = [][4]int{{margin, margin, margin + contentW, margin + contentH}}
	}

	var pages []*image.RGBA
	for start := 0; start < len(pageImgs); start += opts.PerPage {
		page := image.NewRGBA(image.Rect(0, 0, pw, ph))
		fillWhite(page)
		end := start + opts.PerPage
		if end > len(pageImgs) {
			end = len(pageImgs)
		}
		for cell, img := range pageImgs[start:end] {
			fitInto(page, img, cells[cell], opts.CropMarks)
		}
		pages = append(pages, page)
	}
	return pages
}

// fillWhite 全页填白（打印底色）。
func fillWhite(img *image.RGBA) {
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 255, 255, 255, 255
	}
}

// fitInto 把图片等比缩放放进单元格并居中；带裁剪线时在图角画角线。
func fitInto(page *image.RGBA, img image.Image, cell [4]int, cropMarks bool) {
	cw, ch := cell[2]-cell[0], cell[3]-cell[1]
	iw, ih := img.Bounds().Dx(), img.Bounds().Dy()
	scale := math.Min(float64(cw)/float64(iw), float64(ch)/float64(ih))
	dw, dh := int(float64(iw)*scale), int(float64(ih)*scale)
	ox := cell[0] + (cw-dw)/2
	oy := cell[1] + (ch-dh)/2

	draw.ApproxBiLinear.Scale(page,
		image.Rect(ox, oy, ox+dw, oy+dh).Intersect(page.Bounds()),
		img, img.Bounds(), draw.Over, nil)

	if cropMarks {
		// 角线：离图 3mm 起，长 5mm，灰
		arm, off := mmToPx(5), mmToPx(3)
		for _, c := range [4][2]int{{ox, oy}, {ox + dw, oy}, {ox, oy + dh}, {ox + dw, oy + dh}} {
			cx, cy := float64(c[0]), float64(c[1])
			sx := -1.0
			if cx-float64(cell[0]) >= float64(cw)/2 {
				sx = 1.0
			}
			sy := -1.0
			if cy-float64(cell[1]) >= float64(ch)/2 {
				sy = 1.0
			}
			for s := float64(off); s <= float64(off+arm); s++ {
				setGray(page, int(cx+sx*s), int(cy))
				setGray(page, int(cx), int(cy+sy*s))
			}
		}
	}
}

func setGray(img *image.RGBA, x, y int) {
	if x < 0 || y < 0 || x >= img.Bounds().Dx() || y >= img.Bounds().Dy() {
		return
	}
	i := y*img.Stride + x*4
	img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 80, 80, 80, 255
}
