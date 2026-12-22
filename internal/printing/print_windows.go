//go:build windows

// print_windows.go 是 Windows 打印：枚举已安装的打印机（winspool），
// 用系统 PDF 渲染把页面转成位图，再经 GDI 交给打印机驱动。
package printing

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"math"
	"os"
	"slices"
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
	pDevCaps         = winspool.NewProc("DeviceCapabilitiesW")
	pResetDC         = gdi32.NewProc("ResetDCW")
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
	dmOffColor       = 92
	dmOffDuplex      = 94
	dmOffCollate     = 100
	dmFieldOrient    = 0x1
	dmFieldPaper     = 0x2
	dmFieldCopies    = 0x100
	dmFieldColor     = 0x800
	dmFieldDuplex    = 0x1000
	dmFieldCollate   = 0x8000
	dmOutBuffer      = 2
	dmInPrompt       = 4
	dmInBuffer       = 8
	idOK             = 1
	dcPapers         = 2
)

func get16(b []byte, off int) uint16    { return uint16(b[off]) | uint16(b[off+1])<<8 }
func put16(b []byte, off int, v uint16) { b[off], b[off+1] = byte(v), byte(v>>8) }

// devMode 取打印机的 DEVMODE：base 非空时以它为起点（用户改过的首选项），
// 再按任务覆盖纸张、方向、份数、颜色与双面，交驱动校验后返回。prompt=true 时弹出驱动的首选项窗口。
func devMode(hwnd uintptr, printer string, base []byte, job *Job, landscape bool, prompt bool) ([]byte, error) {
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
	in := make([]byte, size)
	if len(base) > 0 && len(base) <= int(size) {
		copy(in, base)
	} else if r, _, _ := pDocProps.Call(hwnd, h, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&in[0])), 0, dmOutBuffer); int32(r) < 0 {
		return nil, fmt.Errorf("读取打印机「%s」设置失败", printer)
	}
	if job != nil {
		fields := uint32(get16(in, dmOffFields)) | uint32(get16(in, dmOffFields+2))<<16
		fields |= dmFieldOrient | dmFieldPaper | dmFieldCopies | dmFieldCollate
		orient := uint16(1)
		if landscape {
			orient = 2
		}
		put16(in, dmOffOrientation, orient)
		put16(in, dmOffPaperSize, job.paper().dm)
		put16(in, dmOffCopies, uint16(job.copies()))
		put16(in, dmOffCollate, 1) // 逐份打印
		switch job.Color {
		case ColorColor:
			fields |= dmFieldColor
			put16(in, dmOffColor, 2)
		case ColorMono:
			fields |= dmFieldColor
			put16(in, dmOffColor, 1)
		}
		if job.Duplex != DuplexDefault {
			fields |= dmFieldDuplex
			put16(in, dmOffDuplex, map[Duplex]uint16{DuplexNone: 1, DuplexLong: 2, DuplexShort: 3}[job.Duplex])
		}
		put16(in, dmOffFields, uint16(fields))
		put16(in, dmOffFields+2, uint16(fields>>16))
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

// PaperSizes 返回打印机支持的常用纸张（只含 Papers 里的）；读不到时返回 nil（视为不限制）。
func PaperSizes(printer string) []Paper {
	if printer == "" {
		printer = defaultPrinter()
	}
	name, _ := syscall.UTF16PtrFromString(printer)
	n, _, _ := pDevCaps.Call(uintptr(unsafe.Pointer(name)), 0, dcPapers, 0, 0)
	if int32(n) <= 0 || n > 4096 {
		return nil
	}
	codes := make([]uint16, n)
	if r, _, _ := pDevCaps.Call(uintptr(unsafe.Pointer(name)), 0, dcPapers, uintptr(unsafe.Pointer(&codes[0])), 0); int32(r) <= 0 {
		return nil
	}
	var ps []Paper
	for _, p := range Papers {
		for _, c := range codes {
			if c == p.dm {
				ps = append(ps, p)
				break
			}
		}
	}
	return ps
}

// PrinterSettingsDialog 弹出打印机驱动自带的首选项窗口（双面、纸盒、彩色等），
// 返回用户确认后的设置；取消时返回 nil, nil。
func PrinterSettingsDialog(hwnd uintptr, printer string, current []byte) ([]byte, error) {
	if printer == "" {
		printer = defaultPrinter()
	}
	return devMode(hwnd, printer, current, nil, false, true)
}

// GDI GetDeviceCaps 索引。
const (
	capHorzRes   = 8
	capVertRes   = 10
	capLogPixX   = 88
	capLogPixY   = 90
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

// Print 把 PDF 交给打印机：逐页用系统 PDF 渲染成位图，经 GDI 打印。
// 纸张方向为「自动」时逐页按页面形状切换（ResetDC），横版页不会被缩在纵向纸上。
func Print(ctx context.Context, pdfPath string, job Job) error {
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
	paper := job.paper()
	if ps := PaperSizes(printer); ps != nil && !slices.Contains(ps, paper) {
		return fmt.Errorf("打印机「%s」不支持 %s 纸", printer, paper.Name)
	}
	landscape := job.Orient == OrientLandscape
	dm, err := devMode(0, printer, job.Settings, &job, landscape, false)
	if err != nil {
		return err
	}
	// 另备一份横纵相反的设置，自动方向时按页切换
	dmFlip, err := devMode(0, printer, job.Settings, &job, !landscape, false)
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

	var g sheetGeom
	readGeom := func() error {
		caps := func(i uintptr) float64 { r, _, _ := pGetDeviceCaps.Call(hdc, i); return float64(int32(r)) }
		g = sheetGeom{DPIX: caps(capLogPixX), DPIY: caps(capLogPixY), PhysW: caps(capPhysW), PhysH: caps(capPhysH),
			OffX: caps(capPhysOffX), OffY: caps(capPhysOffY), PrintW: caps(capHorzRes), PrintH: caps(capVertRes)}
		if g.DPIX <= 0 || g.DPIY <= 0 || g.PhysW <= 0 || g.PhysH <= 0 || g.PrintW <= 0 || g.PrintH <= 0 {
			return fmt.Errorf("打印机「%s」返回的纸张信息无效", printer)
		}
		return nil
	}
	if err := readGeom(); err != nil {
		return err
	}

	title := job.Title
	if title == "" {
		title = "文档"
	}
	di := docInfo{docName: mustUTF16(title)}
	di.size = int32(unsafe.Sizeof(di))
	if job.OutputFile != "" {
		di.output = mustUTF16(job.OutputFile)
	}
	if r, _, _ := pStartDoc.Call(hdc, uintptr(unsafe.Pointer(&di))); int32(r) <= 0 {
		return fmt.Errorf("打印机「%s」拒绝了打印任务", printer)
	}
	setup := func() {
		pSetStretchMode.Call(hdc, stretchHalft)
		pSetBrushOrg.Call(hdc, 0, 0, 0)
	}
	setup()

	curLandscape := landscape
	var dest [4]float64 // 本页目标矩形，由 dpiFor 算好
	dpiFor := func(wIn, hIn float64) float64 {
		if job.Orient == OrientAuto && wIn != hIn && (wIn > hIn) != curLandscape {
			// 换方向：在两页之间重设设备上下文
			next := dm
			if (wIn > hIn) != landscape {
				next = dmFlip
			}
			if r, _, _ := pResetDC.Call(hdc, uintptr(unsafe.Pointer(&next[0]))); r != 0 {
				curLandscape = wIn > hIn
				setup()
				if err := readGeom(); err != nil {
					return 0
				}
			}
		}
		x, y, w, h, scale := place(wIn, hIn, g, job.Scale)
		dest = [4]float64{x, y, w, h}
		// 位图在纸面上的像素密度不超过打印机分辨率与 PrintDPI
		return scale * min(g.DPIX, PrintDPI)
	}
	sel := func(count int) []int {
		if job.Pages == nil {
			return firstPages(0)(count)
		}
		return job.Pages
	}
	printed := 0
	err = renderPDFPages(data, sel, dpiFor, func(_ int, img image.Image) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if r, _, _ := pStartPage.Call(hdc); int32(r) <= 0 {
			return errors.New("打印机开始新页失败")
		}
		if err := stretch(hdc, img, dest, job.Color == ColorMono); err != nil {
			return err
		}
		if r, _, _ := pEndPage.Call(hdc); int32(r) <= 0 {
			return errors.New("打印机结束本页失败")
		}
		printed++
		return nil
	})
	if err == nil && printed == 0 {
		err = errors.New("没有要打印的页")
	}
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

// stretch 把图片按 32 位 BGRA（自上而下）画到设备上下文的目标矩形；gray 时先转灰度
// （不少驱动不理会黑白设置，自己转一遍最可靠）。
func stretch(hdc uintptr, img image.Image, dest [4]float64, gray bool) error {
	b := img.Bounds()
	rgba, ok := img.(*image.RGBA)
	if !ok || rgba.Stride != b.Dx()*4 {
		rgba = image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)
	}
	pix := make([]byte, len(rgba.Pix))
	for i := 0; i+3 < len(pix); i += 4 { // RGBA → BGRA
		r, g, bl := rgba.Pix[i], rgba.Pix[i+1], rgba.Pix[i+2]
		if gray {
			y := byte((299*int(r) + 587*int(g) + 114*int(bl) + 500) / 1000)
			r, g, bl = y, y, y
		}
		pix[i], pix[i+1], pix[i+2], pix[i+3] = bl, g, r, 255
	}
	bi := bitmapInfoHeader{width: int32(b.Dx()), height: -int32(b.Dy()), planes: 1, bitCount: 32}
	bi.size = uint32(unsafe.Sizeof(bi))
	round := func(v float64) uintptr { return uintptr(int32(math.Round(v))) }
	r, _, _ := pStretchDIBits.Call(hdc, round(dest[0]), round(dest[1]), round(dest[2]), round(dest[3]),
		0, 0, uintptr(b.Dx()), uintptr(b.Dy()),
		uintptr(unsafe.Pointer(&pix[0])), uintptr(unsafe.Pointer(&bi)),
		0,          // DIB_RGB_COLORS
		0x00CC0020) // SRCCOPY
	if int32(r) <= 0 {
		return errors.New("向打印机输出页面失败")
	}
	return nil
}
