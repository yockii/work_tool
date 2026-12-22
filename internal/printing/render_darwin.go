//go:build darwin

// render_darwin.go 用系统自带的 CoreGraphics 渲染 PDF（经 purego 调用，不需要 cgo）；
// 加载失败时退回 poppler。
package printing

import (
	"image"
	"os"
	"sync"

	"github.com/ebitengine/purego"
)

type cgRect struct{ X, Y, W, H float64 }

var cg struct {
	once sync.Once
	ok   bool

	cfDataCreate     func(alloc uintptr, bytes *byte, length int) uintptr
	cfRelease        func(obj uintptr)
	providerWithData func(data uintptr) uintptr
	providerRelease  func(p uintptr)
	docWithProvider  func(p uintptr) uintptr
	docRelease       func(doc uintptr)
	docPageCount     func(doc uintptr) uint
	docPage          func(doc uintptr, n uint) uintptr
	pageBoxRect      func(page uintptr, box int32) cgRect
	rgbSpace         func() uintptr
	spaceRelease     func(cs uintptr)
	bitmapContext    func(data *byte, w, h, bpc, bpr uint, cs uintptr, info uint32) uintptr
	contextRelease   func(ctx uintptr)
	scaleCTM         func(ctx uintptr, sx, sy float64)
	translateCTM     func(ctx uintptr, tx, ty float64)
	drawPDFPage      func(ctx, page uintptr)
}

func loadCG() bool {
	cg.once.Do(func() {
		core, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		defer func() {
			if recover() != nil { // 符号缺失时 RegisterLibFunc 会 panic
				cg.ok = false
			}
		}()
		purego.RegisterLibFunc(&cg.cfDataCreate, cf, "CFDataCreate")
		purego.RegisterLibFunc(&cg.cfRelease, cf, "CFRelease")
		purego.RegisterLibFunc(&cg.providerWithData, core, "CGDataProviderCreateWithCFData")
		purego.RegisterLibFunc(&cg.providerRelease, core, "CGDataProviderRelease")
		purego.RegisterLibFunc(&cg.docWithProvider, core, "CGPDFDocumentCreateWithProvider")
		purego.RegisterLibFunc(&cg.docRelease, core, "CGPDFDocumentRelease")
		purego.RegisterLibFunc(&cg.docPageCount, core, "CGPDFDocumentGetNumberOfPages")
		purego.RegisterLibFunc(&cg.docPage, core, "CGPDFDocumentGetPage")
		purego.RegisterLibFunc(&cg.pageBoxRect, core, "CGPDFPageGetBoxRect")
		purego.RegisterLibFunc(&cg.rgbSpace, core, "CGColorSpaceCreateDeviceRGB")
		purego.RegisterLibFunc(&cg.spaceRelease, core, "CGColorSpaceRelease")
		purego.RegisterLibFunc(&cg.bitmapContext, core, "CGBitmapContextCreate")
		purego.RegisterLibFunc(&cg.contextRelease, core, "CGContextRelease")
		purego.RegisterLibFunc(&cg.scaleCTM, core, "CGContextScaleCTM")
		purego.RegisterLibFunc(&cg.translateCTM, core, "CGContextTranslateCTM")
		purego.RegisterLibFunc(&cg.drawPDFPage, core, "CGContextDrawPDFPage")
		cg.ok = true
	})
	return cg.ok
}

// RenderPDF 把 PDF 的页面渲染成图片（预览用；maxPages≤0 表示全部）。
func RenderPDF(path string, dpi float64, maxPages int) ([]image.Image, error) {
	imgs, _, err := renderCG(path, dpi, 1, maxPages)
	if err != nil || len(imgs) == 0 {
		return renderPoppler(path, dpi, maxPages)
	}
	return imgs, nil
}

// RenderPage 渲染第 page 页（从 1 开始），并返回文档总页数。
func RenderPage(path string, page int, dpi float64) (image.Image, int, error) {
	imgs, n, err := renderCG(path, dpi, page, page)
	if err != nil || len(imgs) == 0 {
		return popplerPage(path, page, dpi)
	}
	return imgs[0], n, nil
}

// renderCG 用 CoreGraphics 渲染第 first 到 last 页（last≤0 到最后一页），并返回总页数。
func renderCG(path string, dpi float64, first, last int) ([]image.Image, int, error) {
	if !loadCG() {
		return nil, 0, errNoRenderer
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, err
	}
	if len(data) == 0 {
		return nil, 0, errNoRenderer
	}
	cfData := cg.cfDataCreate(0, &data[0], len(data))
	if cfData == 0 {
		return nil, 0, errNoRenderer
	}
	defer cg.cfRelease(cfData)
	prov := cg.providerWithData(cfData)
	defer cg.providerRelease(prov)
	doc := cg.docWithProvider(prov)
	if doc == 0 {
		return nil, 0, errNoRenderer
	}
	defer cg.docRelease(doc)
	cs := cg.rgbSpace()
	defer cg.spaceRelease(cs)

	n := int(cg.docPageCount(doc))
	if last <= 0 || last > n {
		last = n
	}
	scale := dpi / 72
	var imgs []image.Image
	for i := max(first, 1); i <= last; i++ {
		page := cg.docPage(doc, uint(i))
		if page == 0 {
			continue
		}
		box := cg.pageBoxRect(page, 1) // kCGPDFCropBox
		w, h := int(box.W*scale+0.5), int(box.H*scale+0.5)
		if w <= 0 || h <= 0 {
			continue
		}
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		for j := range img.Pix {
			img.Pix[j] = 0xFF // 白底
		}
		// kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big：内存即 RGBA，首行是图像顶部
		ctx := cg.bitmapContext(&img.Pix[0], uint(w), uint(h), 8, uint(img.Stride), cs, 1|4<<12)
		if ctx == 0 {
			continue
		}
		cg.scaleCTM(ctx, scale, scale)
		cg.translateCTM(ctx, -box.X, -box.Y)
		cg.drawPDFPage(ctx, page)
		cg.contextRelease(ctx)
		imgs = append(imgs, img)
	}
	return imgs, n, nil
}
