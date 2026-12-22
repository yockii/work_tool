//go:build !windows && !darwin

package invoiceprint

import "image"

// RenderPDF 把 PDF 的页面渲染成图片（预览用；maxPages≤0 表示全部）。
func RenderPDF(path string, dpi float64, maxPages int) ([]image.Image, error) {
	return renderPoppler(path, dpi, maxPages)
}
