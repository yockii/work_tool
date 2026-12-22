//go:build windows

// print_windows.go 是 Windows 打印：枚举已安装的打印机（winspool），
// 用系统 PDF 渲染把拼版页转成位图，再经 GDI 交给打印机驱动。
// 打印机的连接（USB/网络/WSD）由 Windows 与驱动负责，这里只用打印机名。
package invoiceprint

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"os"
	"strings"
	"syscall"
	"unsafe"
)

var (
	winspool         = syscall.NewLazyDLL("winspool.drv")
	gdi32            = syscall.NewLazyDLL("gdi32.dll")
	pEnumPrinters    = winspool.NewProc("EnumPrintersW")
	pGetDefPrinter   = winspool.NewProc("GetDefaultPrinterW")
	pOpenPrinter     = winspool.NewProc("OpenPrinterW")
	pClosePrinter    = winspool.NewProc("ClosePrinter")
	pDocProps        = winspool.NewProc("DocumentPropertiesW")
	pCreateDC        = gdi32.NewProc("CreateDCW")
	pDeleteDC        = gdi32.NewProc("DeleteDC")
	pStartDoc        = gdi32.NewProc("StartDocW")
	pEndDoc          = gdi32.NewProc("EndDoc")
	pAbortDoc        = gdi32.NewProc("AbortDoc")
	pStartPage       = gdi32.NewProc("StartPage")
	pEndPage         = gdi32.NewProc("EndPage")
	pGetDeviceCaps   = gdi32.NewProc("GetDeviceCaps")
	pStretchDIBits   = gdi32.NewProc("StretchDIBits")
	pSetStretchMode  = gdi32.NewProc("SetStretchBltMode")
	pSetBrushOrg     = gdi32.NewProc("SetBrushOrgEx")
	errPrinterAbsent = errors.New("找不到打印机")
)

// printerInfo2 对应 PRINTER_INFO_2W（字段布局与 C 结构一致）。
type printerInfo2 struct {
	serverName, printerName, shareName, portName, driverName, comment, location           uintptr
	devMode, sepFile, printProcessor, datatype, parameters, securityDescriptor            uintptr
	attributes, priority, defaultPriority, startTime, untilTime, status, jobs, averagePPM uint32
}

const (
	printerEnumLocal       = 0x2
	printerEnumConnections = 0x4
	attrWorkOffline        = 0x400
)

// 打印机状态位 → 提示文字（按严重程度排列）。
var printerProblems = []struct {
	bit  uint32
	text string
}{
	{0x80, "脱机"},
	{0x1000, "不可用"},
	{0x8, "卡纸"},
	{0x10, "缺纸"},
	{0x40, "纸张有问题"},
	{0x400000, "机盖打开"},
	{0x40000, "墨粉/墨水用尽"},
	{0x100000, "需要人工处理"},
	{0x1, "已暂停"},
	{0x2, "出错"},
}

// strIn 读出 EnumPrinters 写在 buf 内的 UTF-16 字符串（p 指向 buf 内部）。
func strIn(buf []byte, p uintptr) string {
	base := uintptr(unsafe.Pointer(&buf[0]))
	if p < base || p >= base+uintptr(len(buf)) {
		return ""
	}
	var u []uint16
	for i := int(p - base); i+1 < len(buf); i += 2 {
		c := uint16(buf[i]) | uint16(buf[i+1])<<8
		if c == 0 {
			break
		}
		u = append(u, c)
	}
	return syscall.UTF16ToString(u)
}

// Printers 列出已安装的打印机（含网络连接的打印机），默认打印机排在最前。
func Printers() ([]Printer, error) {
	flags := uintptr(printerEnumLocal | printerEnumConnections)
	var need, n uint32
	pEnumPrinters.Call(flags, 0, 2, 0, 0, uintptr(unsafe.Pointer(&need)), uintptr(unsafe.Pointer(&n)))
	if need == 0 {
		return nil, nil
	}
	buf := make([]byte, need)
	r, _, err := pEnumPrinters.Call(flags, 0, 2, uintptr(unsafe.Pointer(&buf[0])), uintptr(need),
		uintptr(unsafe.Pointer(&need)), uintptr(unsafe.Pointer(&n)))
	if r == 0 {
		return nil, fmt.Errorf("读取打印机列表失败：%w", err)
	}
	def := defaultPrinter()
	infos := unsafe.Slice((*printerInfo2)(unsafe.Pointer(&buf[0])), n)
	out := make([]Printer, 0, n)
	for _, in := range infos {
		p := Printer{Name: strIn(buf, in.printerName)}
		p.Default = p.Name == def
		var probs []string
		if in.attributes&attrWorkOffline != 0 {
			probs = append(probs, "脱机")
		}
		for _, pb := range printerProblems {
			if in.status&pb.bit != 0 && !containsStr(probs, pb.text) {
				probs = append(probs, pb.text)
			}
		}
		p.Problem = strings.Join(probs, "、")
		out = append(out, p)
	}
	// 默认打印机排最前，其余保持系统顺序
	for i, p := range out {
		if p.Default && i > 0 {
			copy(out[1:i+1], out[:i])
			out[0] = p
			break
		}
	}
	return out, nil
}

func containsStr(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func defaultPrinter() string {
	var n uint32
	pGetDefPrinter.Call(0, uintptr(unsafe.Pointer(&n)))
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n)
	if r, _, _ := pGetDefPrinter.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); r == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

// DEVMODEW 里用到的字段偏移与常量。
const (
	dmOffFields      = 72
	dmOffOrientation = 76
	dmOffPaperSize   = 78
	dmOffCopies      = 86
	dmOffCollate     = 100
	dmFieldOrient    = 0x1
	dmFieldPaper     = 0x2
	dmFieldCopies    = 0x100
	dmFieldCollate   = 0x8000
	dmPaperA4        = 9
	dmOutBuffer      = 2
	dmInPrompt       = 4
	dmInBuffer       = 8
	idOK             = 1
)

// devMode 取打印机的 DEVMODE：base 非空时以它为起点（用户改过的首选项），
// 再按任务覆盖纸张 A4、方向与份数，交驱动校验后返回。prompt=true 时弹出驱动的首选项窗口。
func devMode(hwnd uintptr, printer string, base []byte, job *PrintJob, prompt bool) ([]byte, error) {
	name, _ := syscall.UTF16PtrFromString(printer)
	var h uintptr
	if r, _, err := pOpenPrinter.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&h)), 0); r == 0 {
		return nil, fmt.Errorf("%w「%s」：%v", errPrinterAbsent, printer, err)
	}
	defer pClosePrinter.Call(h)
	size, _, _ := pDocProps.Call(hwnd, h, uintptr(unsafe.Pointer(name)), 0, 0, 0)
	if int32(size) <= 0 {
		return nil, fmt.Errorf("读取打印机「%s」设置失败", printer)
	}
	out := make([]byte, size)
	var in []byte
	if len(base) > 0 && len(base) <= int(size) {
		in = make([]byte, size)
		copy(in, base)
	} else {
		in = make([]byte, size)
		if r, _, _ := pDocProps.Call(hwnd, h, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&in[0])), 0, dmOutBuffer); int32(r) < 0 {
			return nil, fmt.Errorf("读取打印机「%s」设置失败", printer)
		}
	}
	if job != nil {
		put16 := func(off int, v uint16) { in[off], in[off+1] = byte(v), byte(v>>8) }
		fields := uint32(in[dmOffFields]) | uint32(in[dmOffFields+1])<<8 | uint32(in[dmOffFields+2])<<16 | uint32(in[dmOffFields+3])<<24
		fields |= dmFieldOrient | dmFieldPaper | dmFieldCopies | dmFieldCollate
		in[dmOffFields], in[dmOffFields+1], in[dmOffFields+2], in[dmOffFields+3] = byte(fields), byte(fields>>8), byte(fields>>16), byte(fields>>24)
		orient := uint16(1)
		if job.Landscape {
			orient = 2
		}
		put16(dmOffOrientation, orient)
		put16(dmOffPaperSize, dmPaperA4)
		copies := job.Copies
		if copies < 1 {
			copies = 1
		}
		put16(dmOffCopies, uint16(copies))
		put16(dmOffCollate, 1) // 逐份打印
	}
	mode := uintptr(dmInBuffer | dmOutBuffer)
	if prompt {
		mode |= dmInPrompt
	}
	r, _, _ := pDocProps.Call(hwnd, h, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&out[0])), uintptr(unsafe.Pointer(&in[0])), mode)
	if int32(r) < 0 {
		return nil, fmt.Errorf("打印机「%s」设置无效", printer)
	}
	if prompt && r != idOK {
		return nil, nil // 用户取消
	}
	return out, nil
}

// PrinterSettingsDialog 弹出打印机驱动自带的首选项窗口（双面、纸盒、彩色等），
// 返回用户确认后的设置；取消时返回 nil, nil。
func PrinterSettingsDialog(hwnd uintptr, printer string, current []byte) ([]byte, error) {
	if printer == "" {
		printer = defaultPrinter()
	}
	return devMode(hwnd, printer, current, nil, true)
}

// GDI GetDeviceCaps 索引。
const (
	capLogPixX   = 88
	capPhysW     = 110
	capPhysH     = 111
	capPhysOffX  = 112
	capPhysOffY  = 113
	stretchHalft = 4
)

type docInfo struct {
	size     int32
	docName  *uint16
	output   *uint16
	datatype *uint16
	fType    uint32
}

type bitmapInfoHeader struct {
	size                         uint32
	width, height                int32
	planes, bitCount             uint16
	compression, sizeImage       uint32
	xPPM, yPPM, clrUsed, clrImpt int32
}

// Print 把拼版好的 PDF 交给打印机：逐页用系统 PDF 渲染成位图，经 GDI 打印。
func Print(ctx context.Context, pdfPath string, job PrintJob) error {
	data, err := os.ReadFile(pdfPath)
	if err != nil {
		return err
	}
	printer := job.Printer
	if printer == "" {
		if printer = defaultPrinter(); printer == "" {
			return errors.New("没有可用的打印机，请先在系统设置里添加打印机")
		}
	}
	dm, err := devMode(0, printer, job.Settings, &job, false)
	if err != nil {
		return err
	}
	drv, _ := syscall.UTF16PtrFromString("WINSPOOL")
	dev, _ := syscall.UTF16PtrFromString(printer)
	hdc, _, _ := pCreateDC.Call(uintptr(unsafe.Pointer(drv)), uintptr(unsafe.Pointer(dev)), 0, uintptr(unsafe.Pointer(&dm[0])))
	if hdc == 0 {
		return fmt.Errorf("无法连接打印机「%s」", printer)
	}
	defer pDeleteDC.Call(hdc)

	caps := func(i uintptr) int32 { r, _, _ := pGetDeviceCaps.Call(hdc, i); return int32(r) }
	physW, physH := caps(capPhysW), caps(capPhysH)
	offX, offY := caps(capPhysOffX), caps(capPhysOffY)
	dpi := float64(caps(capLogPixX))
	if dpi <= 0 || physW <= 0 || physH <= 0 {
		return fmt.Errorf("打印机「%s」返回的纸张信息无效", printer)
	}
	renderDPI := min(dpi, PrintDPI)

	title := job.Title
	if title == "" {
		title = "发票"
	}
	di := docInfo{docName: mustUTF16(title)}
	di.size = int32(unsafe.Sizeof(di))
	if job.OutputFile != "" {
		di.output = mustUTF16(job.OutputFile)
	}
	if r, _, _ := pStartDoc.Call(hdc, uintptr(unsafe.Pointer(&di))); int32(r) <= 0 {
		return fmt.Errorf("打印机「%s」拒绝了打印任务", printer)
	}
	pSetStretchMode.Call(hdc, stretchHalft)
	pSetBrushOrg.Call(hdc, 0, 0, 0)

	err = renderPDFPages(data, renderDPI, 0, func(img image.Image) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if r, _, _ := pStartPage.Call(hdc); int32(r) <= 0 {
			return errors.New("打印机开始新页失败")
		}
		// 位图铺满整张物理纸面；坐标系原点在可打印区左上角，故减去物理偏移
		if err := stretch(hdc, img, -offX, -offY, physW, physH); err != nil {
			return err
		}
		if r, _, _ := pEndPage.Call(hdc); int32(r) <= 0 {
			return errors.New("打印机结束本页失败")
		}
		return nil
	})
	if err != nil {
		pAbortDoc.Call(hdc)
		return err
	}
	if r, _, _ := pEndDoc.Call(hdc); int32(r) <= 0 {
		return errors.New("打印任务提交失败")
	}
	return nil
}

func mustUTF16(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

// stretch 把图片按 32 位 BGRA（自上而下）画到设备上下文的目标矩形。
func stretch(hdc uintptr, img image.Image, x, y, w, h int32) error {
	b := img.Bounds()
	rgba, ok := img.(*image.RGBA)
	if !ok || rgba.Stride != b.Dx()*4 {
		rgba = image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)
	}
	pix := make([]byte, len(rgba.Pix))
	for i := 0; i+3 < len(pix); i += 4 { // RGBA → BGRA
		pix[i], pix[i+1], pix[i+2], pix[i+3] = rgba.Pix[i+2], rgba.Pix[i+1], rgba.Pix[i], 255
	}
	bi := bitmapInfoHeader{width: int32(b.Dx()), height: -int32(b.Dy()), planes: 1, bitCount: 32}
	bi.size = uint32(unsafe.Sizeof(bi))
	r, _, _ := pStretchDIBits.Call(hdc, uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		0, 0, uintptr(b.Dx()), uintptr(b.Dy()),
		uintptr(unsafe.Pointer(&pix[0])), uintptr(unsafe.Pointer(&bi)),
		0,          // DIB_RGB_COLORS
		0x00CC0020) // SRCCOPY
	if int32(r) <= 0 {
		return errors.New("向打印机输出页面失败")
	}
	return nil
}
