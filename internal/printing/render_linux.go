//go:build !windows && !darwin

package printing

import "image"

// RenderPDF 把 PDF 的页面渲染成图片（预览用；maxPages≤0 表示全部）。
func RenderPDF(path string, dpi float64, maxPages int) ([]image.Image, error) {
	return renderPoppler(path, dpi, maxPages)
}

// RenderPage 渲染第 page 页（从 1 开始），并返回文档总页数。
func RenderPage(path string, page int, dpi float64) (image.Image, int, error) {
	return popplerPage(path, page, dpi)
}
