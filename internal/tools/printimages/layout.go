// printimages 把图片按版式合成页面并打印/导出 PDF。
// 发票打印是典型场景：拍照或扫描的发票图，拼版到 A4 纸打印。
package printimages

import (
	"image"
	"image/color"
	"math"

	"golang.org/x/image/draw"
)

// PrintOptions 是打印/导出的版式选项。
type PrintOptions struct {
	Copies    int     // 打印份数（仅打印用；导出忽略）
	Landscape bool    // 横向
	PerPage   int     // 每页张数：1、2、4
	MarginsMM float64 // 页边距（毫米）
	CropMarks bool    // 裁剪线（在每张图四角画角线）
}

// PageDPI 打印合成的分辨率（200dpi：A4=1654×2339，发票等文字件足够清晰，内存友好）。
const PageDPI = 200

// a4Pixels 返回 A4 纸在 PageDPI 下的像素尺寸（含方向）。
func a4Pixels(landscape bool) (w, h int) {
	// A4 = 210×297mm
	px := func(mm float64) int { return int(mm / 25.4 * PageDPI) }
	w, h = px(210), px(297)
	if landscape {
		w, h = h, w
	}
	return
}

// mmToPx 毫米转像素。
func mmToPx(mm float64) int { return int(mm / 25.4 * PageDPI) }

// ComposePages 把图片按版式合成页面位图（自上而下、每页 PerPage 张）。
// 返回每页的 RGBA 位图。Orientations 里的方向（纵/横）逐页生效。
func ComposePages(paths []string, decode func(string) (image.Image, error), opts PrintOptions) (pages []*image.RGBA, reports []ImageReport)

// —— 以下函数签名在实现时确定 ——
