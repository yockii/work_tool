//go:build windows

// render_windows.go 用系统自带的 Windows.Data.Pdf（WinRT）把 PDF 页渲染成图片：
// 预览与 GDI 打印都用它。纯 syscall 调 COM 虚表，不引入 cgo。
package printing

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

type guid struct {
	d1     uint32
	d2, d3 uint16
	d4     [8]byte
}

func mustGUID(s string) guid {
	var g guid
	var b [16]byte
	j := 0
	for i := 0; i < len(s) && j < 32; i++ {
		c := s[i]
		var v byte
		switch {
		case c >= '0' && c <= '9':
			v = c - '0'
		case c >= 'a' && c <= 'f':
			v = c - 'a' + 10
		case c >= 'A' && c <= 'F':
			v = c - 'A' + 10
		default:
			continue
		}
		b[j/2] = b[j/2]<<4 | v
		j++
	}
	g.d1 = uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	g.d2 = uint16(b[4])<<8 | uint16(b[5])
	g.d3 = uint16(b[6])<<8 | uint16(b[7])
	copy(g.d4[:], b[8:])
	return g
}

var (
	combase  = syscall.NewLazyDLL("combase.dll")
	shcore   = syscall.NewLazyDLL("shcore.dll")
	shlwapi  = syscall.NewLazyDLL("shlwapi.dll")
	pRoInit  = combase.NewProc("RoInitialize")
	pRoFact  = combase.NewProc("RoGetActivationFactory")
	pRoAct   = combase.NewProc("RoActivateInstance")
	pHStrNew = combase.NewProc("WindowsCreateString")
	pHStrDel = combase.NewProc("WindowsDeleteString")
	pOverStm = shcore.NewProc("CreateRandomAccessStreamOverStream")
	pMemStm  = shlwapi.NewProc("SHCreateMemStream")

	iidPdfDocStatics  = mustGUID("433A0B5F-C007-4788-90F2-08143D922599")
	iidRandomAccess   = mustGUID("905A0FE1-BC53-11DF-8C49-001E4FC686DA")
	iidAsyncInfo      = mustGUID("00000036-0000-0000-C000-000000000046")
	iidPdfRenderOpts  = mustGUID("3C98056F-B7CF-4C29-9A04-52D90267F425")
	errNoRenderer     = errors.New("此系统无法渲染 PDF 预览")
	errRenderTimeout  = errors.New("渲染 PDF 超时")
	renderPollTimeout = 60 * time.Second
)

// 虚表下标（IInspectable 占 0-5）。
const (
	vtRelease          = 2
	vtQueryInterface   = 0
	pdfStaticsFromStm  = 8 // IPdfDocumentStatics.LoadFromStreamAsync
	pdfDocGetPage      = 6 // IPdfDocument.GetPage
	pdfDocPageCount    = 7 // IPdfDocument.get_PageCount
	pdfPageRenderOpts  = 7 // IPdfPage.RenderWithOptionsToStreamAsync
	pdfPageSize        = 10
	renderOptsPutDestW = 9
	renderOptsPutDestH = 11
	asyncInfoStatus    = 7
	asyncInfoErrorCode = 8
	asyncGetResults    = 8 // IAsyncOperation/IAsyncAction.GetResults
	istreamRead        = 3
	istreamSeek        = 5
)

func hr(r uintptr) error {
	if int32(r) < 0 {
		return fmt.Errorf("HRESULT 0x%08X", uint32(r))
	}
	return nil
}

// call 调用 COM 对象虚表上的第 idx 个方法。
func call(obj uintptr, idx int, args ...uintptr) uintptr {
	// COM 对象位于系统分配的内存，不受 GC 移动影响；经由 &obj 取指针，避免 uintptr 直转
	this := *(*unsafe.Pointer)(unsafe.Pointer(&obj))
	fn := (*(**[1 << 10]uintptr)(this))[idx]
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{obj}, args...)...)
	return r
}

func release(obj uintptr) {
	if obj != 0 {
		call(obj, vtRelease)
	}
}

func hstring(s string) (uintptr, error) {
	u, _ := syscall.UTF16FromString(s)
	var h uintptr
	r, _, _ := pHStrNew.Call(uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&h)))
	return h, hr(r)
}

// await 轮询 WinRT 异步对象直到完成（IAsyncInfo.Status：0 进行中 1 完成 2 取消 3 出错）。
func await(op uintptr) error {
	var info uintptr
	if err := hr(call(op, vtQueryInterface, uintptr(unsafe.Pointer(&iidAsyncInfo)), uintptr(unsafe.Pointer(&info)))); err != nil {
		return err
	}
	defer release(info)
	deadline := time.Now().Add(renderPollTimeout)
	for {
		var st int32
		if err := hr(call(info, asyncInfoStatus, uintptr(unsafe.Pointer(&st)))); err != nil {
			return err
		}
		switch st {
		case 1:
			return nil
		case 2:
			return errors.New("已取消")
		case 3:
			var code int32
			call(info, asyncInfoErrorCode, uintptr(unsafe.Pointer(&code)))
			return fmt.Errorf("HRESULT 0x%08X", uint32(code))
		}
		if time.Now().After(deadline) {
			return errRenderTimeout
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// memStream 创建内存 IStream 与其上的 IRandomAccessStream。
func memStream(data []byte) (istm, ras uintptr, err error) {
	var p, n uintptr
	if len(data) > 0 {
		p, n = uintptr(unsafe.Pointer(&data[0])), uintptr(len(data))
	}
	istm, _, _ = pMemStm.Call(p, n)
	if istm == 0 {
		return 0, 0, errors.New("SHCreateMemStream 失败")
	}
	if err := hr2(pOverStm.Call(istm, 0, uintptr(unsafe.Pointer(&iidRandomAccess)), uintptr(unsafe.Pointer(&ras)))); err != nil {
		release(istm)
		return 0, 0, err
	}
	return istm, ras, nil
}

func hr2(r, _ uintptr, _ error) error { return hr(r) }

// readAll 从头读出 IStream 的全部内容。
func readAll(istm uintptr) ([]byte, error) {
	if err := hr(call(istm, istreamSeek, 0, 0, 0)); err != nil { // STREAM_SEEK_SET
		return nil, err
	}
	var out bytes.Buffer
	buf := make([]byte, 1<<16)
	for {
		var n uint32
		r := call(istm, istreamRead, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&n)))
		out.Write(buf[:n])
		if int32(r) < 0 {
			return nil, hr(r)
		}
		if n == 0 || r == 1 { // S_FALSE：读到末尾
			return out.Bytes(), nil
		}
	}
}

// RenderPDF 把 PDF 的页面渲染成图片（dpi 为渲染分辨率；maxPages≤0 表示全部）。
func RenderPDF(path string, dpi float64, maxPages int) ([]image.Image, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var imgs []image.Image
	err = renderPDFPages(data, firstPages(maxPages), fixedDPI(dpi), func(_ int, img image.Image) error {
		imgs = append(imgs, img)
		return nil
	})
	return imgs, err
}

// RenderPage 渲染第 page 页（从 1 开始），并返回文档总页数。
func RenderPage(path string, page int, dpi float64) (image.Image, int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, err
	}
	var img image.Image
	total := 0
	err = renderPDFPages(data, func(n int) []int {
		total = n
		if page < 1 || page > n {
			return nil
		}
		return []int{page}
	}, fixedDPI(dpi), func(_ int, im image.Image) error {
		img = im
		return nil
	})
	if err == nil && img == nil {
		err = fmt.Errorf("没有第 %d 页（共 %d 页）", page, total)
	}
	return img, total, err
}

// pageSel 由文档总页数给出要渲染的页（从 1 开始）；dpiFor 由页面尺寸（英寸）给出渲染分辨率。
type (
	pageSel func(count int) []int
	dpiFunc func(wIn, hIn float64) float64
)

func fixedDPI(dpi float64) dpiFunc { return func(float64, float64) float64 { return dpi } }

// firstPages 选前 n 页（n≤0 为全部）。
func firstPages(n int) pageSel {
	return func(count int) []int {
		if n > 0 && n < count {
			count = n
		}
		pages := make([]int, count)
		for i := range pages {
			pages[i] = i + 1
		}
		return pages
	}
}

// renderPDFPages 逐页渲染并回调（打印时逐页处理，避免整份文档的位图同时驻留内存）。
// WinRT 调用都在同一个锁定的系统线程上完成；回调也在该线程上执行。
func renderPDFPages(data []byte, sel pageSel, dpi dpiFunc, each func(page int, img image.Image) error) error {
	if pRoInit.Find() != nil || pOverStm.Find() != nil || pMemStm.Find() != nil {
		return errNoRenderer
	}
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		pRoInit.Call(1) // RO_INIT_MULTITHREADED；已初始化时返回 S_FALSE/模式不同，均可继续
		done <- renderOnThread(data, sel, dpi, each)
	}()
	return <-done
}

func renderOnThread(data []byte, sel pageSel, dpi dpiFunc, each func(int, image.Image) error) error {
	cls, err := hstring("Windows.Data.Pdf.PdfDocument")
	if err != nil {
		return err
	}
	defer pHStrDel.Call(cls)
	var statics uintptr
	if err := hr2(pRoFact.Call(cls, uintptr(unsafe.Pointer(&iidPdfDocStatics)), uintptr(unsafe.Pointer(&statics)))); err != nil {
		return errNoRenderer
	}
	defer release(statics)

	inIStm, inRAS, err := memStream(data)
	if err != nil {
		return err
	}
	defer release(inIStm)
	defer release(inRAS)

	var op uintptr
	if err := hr(call(statics, pdfStaticsFromStm, inRAS, uintptr(unsafe.Pointer(&op)))); err != nil {
		return fmt.Errorf("打开 PDF 失败：%w", err)
	}
	defer release(op)
	if err := await(op); err != nil {
		return fmt.Errorf("打开 PDF 失败：%w", err)
	}
	var doc uintptr
	if err := hr(call(op, asyncGetResults, uintptr(unsafe.Pointer(&doc)))); err != nil {
		return fmt.Errorf("打开 PDF 失败：%w", err)
	}
	defer release(doc)

	var count uint32
	if err := hr(call(doc, pdfDocPageCount, uintptr(unsafe.Pointer(&count)))); err != nil {
		return err
	}

	optsCls, err := hstring("Windows.Data.Pdf.PdfPageRenderOptions")
	if err != nil {
		return err
	}
	defer pHStrDel.Call(optsCls)

	for _, p := range sel(int(count)) {
		if p < 1 || p > int(count) {
			continue
		}
		img, err := renderPage(doc, uint32(p-1), dpi, optsCls)
		if err != nil {
			return fmt.Errorf("渲染第 %d 页失败：%w", p, err)
		}
		if err := each(p, img); err != nil {
			return err
		}
	}
	return nil
}

func renderPage(doc uintptr, index uint32, dpiFor dpiFunc, optsCls uintptr) (image.Image, error) {
	var page uintptr
	if err := hr(call(doc, pdfDocGetPage, uintptr(index), uintptr(unsafe.Pointer(&page)))); err != nil {
		return nil, err
	}
	defer release(page)

	// get_Size 返回 DIP（1/96 英寸）；按目标 dpi 换算像素
	var size struct{ W, H float32 }
	if err := hr(call(page, pdfPageSize, uintptr(unsafe.Pointer(&size)))); err != nil {
		return nil, err
	}
	dpi := dpiFor(float64(size.W)/96, float64(size.H)/96)
	w := uint32(float64(size.W)*dpi/96 + 0.5)
	h := uint32(float64(size.H)*dpi/96 + 0.5)
	if w == 0 || h == 0 {
		return nil, errors.New("页面尺寸为 0")
	}

	var insp uintptr
	if err := hr2(pRoAct.Call(optsCls, uintptr(unsafe.Pointer(&insp)))); err != nil {
		return nil, err
	}
	defer release(insp)
	var opts uintptr
	if err := hr(call(insp, vtQueryInterface, uintptr(unsafe.Pointer(&iidPdfRenderOpts)), uintptr(unsafe.Pointer(&opts)))); err != nil {
		return nil, err
	}
	defer release(opts)
	call(opts, renderOptsPutDestW, uintptr(w))
	call(opts, renderOptsPutDestH, uintptr(h))

	outIStm, outRAS, err := memStream(nil)
	if err != nil {
		return nil, err
	}
	defer release(outIStm)
	defer release(outRAS)

	var action uintptr
	if err := hr(call(page, pdfPageRenderOpts, outRAS, opts, uintptr(unsafe.Pointer(&action)))); err != nil {
		return nil, err
	}
	defer release(action)
	if err := await(action); err != nil {
		return nil, err
	}
	data, err := readAll(outIStm)
	if err != nil {
		return nil, err
	}
	return png.Decode(bytes.NewReader(data)) // 默认编码为 PNG
}
