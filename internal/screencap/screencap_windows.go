//go:build windows

// screencap_windows.go 是 Windows 上的截屏与桌面查询：GDI 截屏、
// EnumDisplayMonitors 列显示器、EnumWindows 找光标下的窗口、SendInput 发滚轮。
package screencap

import (
	"errors"
	"fmt"
	"image"
	"slices"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	gdi32  = windows.NewLazySystemDLL("gdi32.dll")
	dwmapi = windows.NewLazySystemDLL("dwmapi.dll")
	shcore = windows.NewLazySystemDLL("shcore.dll")

	pGetDC                 = user32.NewProc("GetDC")
	pReleaseDC             = user32.NewProc("ReleaseDC")
	pEnumDisplayMonitors   = user32.NewProc("EnumDisplayMonitors")
	pGetMonitorInfoW       = user32.NewProc("GetMonitorInfoW")
	pMonitorFromWindow     = user32.NewProc("MonitorFromWindow")
	pEnumWindows           = user32.NewProc("EnumWindows")
	pIsWindowVisible       = user32.NewProc("IsWindowVisible")
	pIsIconic              = user32.NewProc("IsIconic")
	pGetWindowLongW        = user32.NewProc("GetWindowLongW")
	pGetWindowThreadProcID = user32.NewProc("GetWindowThreadProcessId")
	pGetWindowTextW        = user32.NewProc("GetWindowTextW")
	pGetWindowRect         = user32.NewProc("GetWindowRect")
	pSetForegroundWindow   = user32.NewProc("SetForegroundWindow")
	pGetCursorPos          = user32.NewProc("GetCursorPos")
	pSetCursorPos          = user32.NewProc("SetCursorPos")
	pSendInput             = user32.NewProc("SendInput")
	pPrintWindow           = user32.NewProc("PrintWindow")

	pCreateCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	pCreateDIBSection   = gdi32.NewProc("CreateDIBSection")
	pSelectObject       = gdi32.NewProc("SelectObject")
	pDeleteObject       = gdi32.NewProc("DeleteObject")
	pDeleteDC           = gdi32.NewProc("DeleteDC")
	pBitBlt             = gdi32.NewProc("BitBlt")
	pGdiFlush           = gdi32.NewProc("GdiFlush")

	pDwmGetWindowAttribute = dwmapi.NewProc("DwmGetWindowAttribute")
	pDwmSetWindowAttribute = dwmapi.NewProc("DwmSetWindowAttribute")
	pDwmFlush              = dwmapi.NewProc("DwmFlush")

	pSetProcessDpiAwareness = shcore.NewProc("SetProcessDpiAwareness")
	pGetDpiForMonitor       = shcore.NewProc("GetDpiForMonitor")
)

func init() {
	// 命令行与 MCP 服务端没有清单，默认不感知 DPI：高分屏上拿到的坐标是缩过的，
	// 截出来的图也是缩过的。先声明按显示器感知；图形界面那份已有清单，这里会失败，不影响。
	_, _, _ = pSetProcessDpiAwareness.Call(perMonitorDpiAware)
}

const (
	srcCopy    = 0x00CC0020
	captureBlt = 0x40000000 // 连分层窗口（透明、无边框的窗口）一起截

	gwlExStyle            = -20
	wsExLayered           = 0x00080000
	wsExTransparent       = 0x00000020
	monitorInfoPrimary    = 0x1
	monitorDefaultNearest = 2 // MONITOR_DEFAULTTONEAREST
	perMonitorDpiAware    = 2 // PROCESS_PER_MONITOR_DPI_AWARE
	mdtEffectiveDpi       = 0

	dwmwaExtendedFrameBounds = 9
	dwmwaCloaked             = 14
	dwmwaCornerPreference    = 33
	dwmwaBorderColor         = 34
	dwmcpDoNotRound          = 1
	dwmwaColorNone           = 0xFFFFFFFE

	inputMouse       = 0
	mouseEventFWheel = 0x0800
	wheelDelta       = 120

	pwRenderFullContent = 0x00000002 // PrintWindow 的标志：连 GPU 合成的内容一起取，窗口被挡住也行

	printWindowTimeout = 2 * time.Second // 等窗口交出画面的时间；界面线程卡死的窗口会一直等
)

type point struct{ X, Y int32 }

type rect struct{ Left, Top, Right, Bottom int32 }

func (r rect) image() image.Rectangle {
	return image.Rect(int(r.Left), int(r.Top), int(r.Right), int(r.Bottom))
}

type monitorInfoEx struct {
	Size    uint32
	Monitor rect
	Work    rect
	Flags   uint32
	Device  [32]uint16
}

// bitmapInfo 对应 BITMAPINFO（32 位色没有调色板，只用到表头）。
type bitmapInfo struct {
	Header bitmapInfoHeader
	Colors [1]rgbQuad
}

type bitmapInfoHeader struct {
	size          uint32
	width, height int32
	planes, bits  uint16
	compression   uint32
	sizeImage     uint32
	xPels, yPels  int32
	clrUsed       uint32
	clrImportant  uint32
}

type rgbQuad struct{ blue, green, red, reserved byte }

// mouseInput 对应 MOUSEINPUT；input 对应 INPUT：联合体在 C 里按 8 字节对齐排在
// type 之后，Go 的自然对齐与之相同（64 位下共 40 字节）。
type mouseInput struct {
	Dx, Dy    int32
	Data      uint32
	Flags     uint32
	Time      uint32
	ExtraInfo uintptr
}

type input struct {
	Type uint32
	Mi   mouseInput
}

// Monitors 列出所有显示器，主显示器在前。
func Monitors() []Monitor {
	var out []Monitor
	enumMonitors(func(hmon uintptr) bool {
		if m, ok := monitorInfo(hmon); ok {
			out = append(out, m)
		}
		return true // 继续枚举
	})
	slices.SortStableFunc(out, func(a, b Monitor) int {
		return boolToInt(b.Primary) - boolToInt(a.Primary)
	})
	return out
}

// 枚举用的回调只在第一次用时建一次：syscall.NewCallback 每建一个占一个名额，
// 整个进程只有两千个左右，悬停时反复查窗口不能每次都新建。
var (
	enumMu      sync.Mutex
	enumMon     func(hmon uintptr) bool
	enumWin     func(hwnd uintptr) bool
	enumMonOnce = sync.OnceValue(func() uintptr {
		return syscall.NewCallback(func(hmon, _, _, _ uintptr) uintptr {
			if enumMon(hmon) {
				return 1
			}
			return 0
		})
	})
	enumWinOnce = sync.OnceValue(func() uintptr {
		return syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
			if enumWin(hwnd) {
				return 1
			}
			return 0
		})
	})
)

// enumMonitors 枚举显示器，fn 返回 false 停止。枚举是同步的，fn 在本 goroutine 里被调。
func enumMonitors(fn func(hmon uintptr) bool) {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumMon = fn
	_, _, _ = pEnumDisplayMonitors.Call(0, 0, enumMonOnce(), 0)
}

// enumWindows 按从上层到下层枚举顶层窗口，fn 返回 false 停止。
func enumWindows(fn func(hwnd uintptr) bool) {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumWin = fn
	_, _, _ = pEnumWindows.Call(enumWinOnce(), 0)
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func monitorInfo(hmon uintptr) (Monitor, bool) {
	var mi monitorInfoEx
	mi.Size = uint32(unsafe.Sizeof(mi))
	r, _, _ := pGetMonitorInfoW.Call(hmon, uintptr(unsafe.Pointer(&mi)))
	if r == 0 {
		return Monitor{}, false
	}
	return Monitor{
		Bounds:  mi.Monitor.image(),
		Work:    mi.Work.image(),
		Primary: mi.Flags&monitorInfoPrimary != 0,
		Name:    windows.UTF16ToString(mi.Device[:]),
		Scale:   monitorScale(hmon),
	}, true
}

// monitorScale 是显示器的缩放：每英寸点数 / 96。查不到（老系统）按 1 算。
func monitorScale(hmon uintptr) float64 {
	var dx, dy uint32
	r, _, _ := pGetDpiForMonitor.Call(hmon, mdtEffectiveDpi, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy)))
	if r != 0 || dx == 0 {
		return 1
	}
	return float64(dx) / 96
}

// MonitorOf 返回窗口所在的显示器（窗口跨几台时取离它最近的那台）。
func MonitorOf(hwnd uintptr) (Monitor, bool) {
	hmon, _, _ := pMonitorFromWindow.Call(hwnd, monitorDefaultNearest)
	if hmon == 0 {
		return Monitor{}, false
	}
	return monitorInfo(hmon)
}

// Capture 截取屏幕上的一块矩形，可跨越几台显示器。
func Capture(r image.Rectangle) (*image.RGBA, error) {
	w, h := r.Dx(), r.Dy()
	if w <= 0 || h <= 0 {
		return nil, errors.New("截取区域为空")
	}
	hdc, _, _ := pGetDC.Call(0)
	if hdc == 0 {
		return nil, errors.New("无法访问屏幕")
	}
	defer pReleaseDC.Call(0, hdc)

	var bi bitmapInfo
	bi.Header = bitmapInfoHeader{width: int32(w), height: -int32(h), planes: 1, bits: 32} // 负高度：自上而下
	bi.Header.size = uint32(unsafe.Sizeof(bi))
	var pixels *byte // 系统直接把像素地址写进来，不经 uintptr 转换
	bmp, _, _ := pCreateDIBSection.Call(hdc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&pixels)), 0, 0)
	if bmp == 0 || pixels == nil {
		return nil, errors.New("无法创建截屏位图")
	}
	defer pDeleteObject.Call(bmp)
	mdc, _, _ := pCreateCompatibleDC.Call(hdc)
	if mdc == 0 {
		return nil, errors.New("无法创建截屏用的设备上下文")
	}
	defer pDeleteDC.Call(mdc)
	pSelectObject.Call(mdc, bmp)
	ok, _, _ := pBitBlt.Call(mdc, 0, 0, uintptr(w), uintptr(h), hdc,
		uintptr(int32(r.Min.X)), uintptr(int32(r.Min.Y)), srcCopy|captureBlt)
	pGdiFlush.Call()
	if ok == 0 {
		return nil, errors.New("截取屏幕失败")
	}
	// BGRA → RGBA；GDI 不写 alpha，一律置为不透明
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	src := unsafe.Slice(pixels, w*h*4)
	for i := 0; i < len(src); i += 4 {
		out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = src[i+2], src[i+1], src[i], 255
	}
	return out, nil
}

// Cursor 返回光标位置（物理像素）。
func Cursor() image.Point {
	var p point
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	return image.Point{X: int(p.X), Y: int(p.Y)}
}

// CaptureWindow 截取一个窗口自己的画面，不管它是不是被别的窗口挡着、是不是在前台：
// PrintWindow 带 PW_RENDERFULLCONTENT，由桌面合成器从窗口的画面里取，窗口不用重画、
// 也不用提到前台。返回的是窗口看得见的那一块（Window.Bounds 那么大，不含四周看不见的
// 拖拽边）。窗口最小化了就截不到。界面线程卡死的窗口会让这个调用一直等，所以放在
// 工作线程里、超时就放弃（那个线程等到调用返回为止，不额外收尾：它还在用的位图随它去）。
// Chrome、Electron 这类靠 GPU 合成的窗口偶尔交出一张全黑的图，调用方要拿屏幕快照比对。
func CaptureWindow(hwnd uintptr) (*image.RGBA, error) {
	if hwnd == 0 {
		return nil, errors.New("没有这样的窗口")
	}
	if min, _, _ := pIsIconic.Call(hwnd); min != 0 {
		return nil, errors.New("窗口已最小化，截不到它的画面")
	}
	var wr rect
	if ok, _, _ := pGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr))); ok == 0 {
		return nil, errors.New("无法取得窗口的位置和大小")
	}
	w, h := int(wr.Right-wr.Left), int(wr.Bottom-wr.Top)
	if w <= 0 || h <= 0 {
		return nil, errors.New("窗口的大小为空")
	}
	hdc, _, _ := pGetDC.Call(0)
	if hdc == 0 {
		return nil, errors.New("无法访问屏幕")
	}
	defer pReleaseDC.Call(0, hdc)

	var bi bitmapInfo
	bi.Header = bitmapInfoHeader{width: int32(w), height: -int32(h), planes: 1, bits: 32} // 负高度：自上而下
	bi.Header.size = uint32(unsafe.Sizeof(bi))
	var pixels *byte
	bmp, _, _ := pCreateDIBSection.Call(hdc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&pixels)), 0, 0)
	if bmp == 0 || pixels == nil {
		return nil, errors.New("无法创建截屏位图")
	}
	defer pDeleteObject.Call(bmp)
	mdc, _, _ := pCreateCompatibleDC.Call(hdc)
	if mdc == 0 {
		return nil, errors.New("无法创建截屏用的设备上下文")
	}
	defer pDeleteDC.Call(mdc)
	pSelectObject.Call(mdc, bmp)

	done := make(chan bool, 1)
	go func() {
		r, _, _ := pPrintWindow.Call(hwnd, mdc, pwRenderFullContent)
		done <- r != 0
	}()
	select {
	case ok := <-done:
		if !ok {
			return nil, errors.New("窗口不肯交出画面")
		}
	case <-time.After(printWindowTimeout):
		return nil, errors.New("窗口没有响应（它的界面可能卡住了）")
	}
	pGdiFlush.Call()

	full := image.NewRGBA(image.Rect(0, 0, w, h))
	src := unsafe.Slice(pixels, w*h*4)
	for i := 0; i < len(src); i += 4 { // BGRA → RGBA；alpha 一律不透明
		full.Pix[i], full.Pix[i+1], full.Pix[i+2], full.Pix[i+3] = src[i+2], src[i+1], src[i], 255
	}
	// 只留看得见的那一圈：去掉窗口四周看不见的拖拽边
	frame := windowBounds(hwnd).Sub(image.Pt(int(wr.Left), int(wr.Top))).Intersect(full.Rect)
	if frame.Empty() {
		return full, nil
	}
	out := image.NewRGBA(image.Rect(0, 0, frame.Dx(), frame.Dy()))
	for r := 0; r < frame.Dy(); r++ {
		copy(out.Pix[r*out.Stride:(r+1)*out.Stride],
			full.Pix[(frame.Min.Y+r)*full.Stride+frame.Min.X*4:(frame.Min.Y+r)*full.Stride+frame.Max.X*4])
	}
	return out, nil
}

// WindowBounds 是窗口看得见的边界（桌面合成器报告的，不含四周看不见的拖拽边）；
// 窗口已经没了或最小化了就返回 false。
func WindowBounds(hwnd uintptr) (image.Rectangle, bool) {
	if hwnd == 0 {
		return image.Rectangle{}, false
	}
	if min, _, _ := pIsIconic.Call(hwnd); min != 0 {
		return image.Rectangle{}, false
	}
	r := windowBounds(hwnd)
	return r, r.Dx() > 0 && r.Dy() > 0
}

// SetCursor 把光标移到某处。
func SetCursor(p image.Point) {
	pSetCursorPos.Call(uintptr(int32(p.X)), uintptr(int32(p.Y)))
}

// WindowAt 找出某点下方最上层的窗口：跳过本程序自己的窗口（截图时盖着屏幕的
// 覆盖层）、点击穿透的窗口与被系统藏起来的窗口。
func WindowAt(p image.Point) (Window, bool) {
	self := windows.GetCurrentProcessId()
	var found Window
	enumWindows(func(hwnd uintptr) bool {
		if !shownWindow(hwnd, self) || !p.In(windowBounds(hwnd)) {
			return true
		}
		found = Window{Handle: hwnd, Bounds: windowBounds(hwnd), Title: windowText(hwnd)}
		return false // EnumWindows 按从上层到下层枚举，第一个命中的就是最上面的窗口
	})
	return found, found.Handle != 0
}

// Windows 按从上层到下层列出看得见、没最小化的顶层窗口（不含本程序自己的）。
// 小于 40×40 的不算：那是托盘、隐藏用的占位窗口，不是用户眼里的窗口。
func Windows() []Window {
	self := windows.GetCurrentProcessId()
	var out []Window
	enumWindows(func(hwnd uintptr) bool {
		if shownWindow(hwnd, self) {
			r := windowBounds(hwnd)
			if r.Dx() >= 40 && r.Dy() >= 40 {
				out = append(out, Window{Handle: hwnd, Bounds: r, Title: windowText(hwnd)})
			}
		}
		return true
	})
	return out
}

// shownWindow 判断窗口是不是「用户眼中看得见的一个」：看得见、没最小化、不是本程序的、
// 不点击穿透、没被系统藏起（cloaked）。
func shownWindow(hwnd uintptr, self uint32) bool {
	if hwnd == 0 {
		return false
	}
	vis, _, _ := pIsWindowVisible.Call(hwnd)
	min, _, _ := pIsIconic.Call(hwnd)
	if vis == 0 || min != 0 {
		return false
	}
	pid, _, _ := pGetWindowThreadProcID.Call(hwnd, 0)
	if uint32(pid) == self {
		return false
	}
	idx := int32(gwlExStyle)
	ex, _, _ := pGetWindowLongW.Call(hwnd, uintptr(idx))
	if uint32(ex)&(wsExLayered|wsExTransparent) == wsExLayered|wsExTransparent {
		return false
	}
	var cloaked uint32
	pDwmGetWindowAttribute.Call(hwnd, dwmwaCloaked, uintptr(unsafe.Pointer(&cloaked)), unsafe.Sizeof(cloaked))
	return cloaked == 0
}

// windowBounds 取窗口的可见边界；桌面合成器不给（老系统）时退到 GetWindowRect。
func windowBounds(hwnd uintptr) image.Rectangle {
	var r rect
	if ok, _, _ := pDwmGetWindowAttribute.Call(hwnd, dwmwaExtendedFrameBounds,
		uintptr(unsafe.Pointer(&r)), unsafe.Sizeof(r)); ok == 0 {
		pGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	}
	return r.image()
}

func windowText(hwnd uintptr) string {
	var buf [256]uint16
	n, _, _ := pGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf[:n])
}

// Activate 把窗口带到前台。
func Activate(hwnd uintptr) error {
	r, _, _ := pSetForegroundWindow.Call(hwnd)
	if r == 0 {
		return errors.New("无法把目标窗口切到前台")
	}
	return nil
}

// wheelData 把滚轮格数换算成 MOUSEINPUT 的 mouseData。
func wheelData(notches int) uint32 { return uint32(int32(-notches * wheelDelta)) }

// Wheel 先把光标移到 p，再滚动滚轮：notches 为正向下滚（内容往上走），为负向上滚。
// 滚轮事件由光标下方的窗口接收（系统的「悬停时滚动非活动窗口」关着时则给前台窗口）。
func Wheel(p image.Point, notches int) error {
	SetCursor(p)
	// Windows 的约定：滚轮数据为正是滚轮向前、远离使用者，也就是页面向上翻。
	// 要往下翻页得给负数；早先给反了，页面停在顶上纹丝不动，被当成「不响应滚轮」。
	in := input{Type: inputMouse, Mi: mouseInput{
		Data:  wheelData(notches),
		Flags: mouseEventFWheel,
	}}
	n, _, err := pSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	if n != 1 {
		return fmt.Errorf("发送滚轮事件失败（目标窗口若以管理员身份运行，这里会被系统拦下）：%v", err)
	}
	return nil
}

// PolishOverlay 让窗口严丝合缝地贴在屏幕上：去掉圆角与边框（Windows 11）。
// 老系统不认识这两个属性，忽略错误即可。
func PolishOverlay(hwnd uintptr) {
	round := int32(dwmcpDoNotRound)
	pDwmSetWindowAttribute.Call(hwnd, dwmwaCornerPreference, uintptr(unsafe.Pointer(&round)), unsafe.Sizeof(round))
	border := uint32(dwmwaColorNone)
	pDwmSetWindowAttribute.Call(hwnd, dwmwaBorderColor, uintptr(unsafe.Pointer(&border)), unsafe.Sizeof(border))
}

// Flush 等桌面合成完当前这一帧再返回：刚隐藏的窗口要等这一帧才从屏幕上消失。
func Flush() {
	pDwmFlush.Call()
}
