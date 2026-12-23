package scanner

import (
	"fmt"
	"runtime"
	"slices"
	"syscall"
	"unsafe"

	"github.com/go-ole/go-ole"
	"golang.org/x/sys/windows"
)

// 本文件是 WIA 2.0 接口的最小封装（方法序号对应 wia_lh.h 里的虚表顺序）。

var (
	clsidDevMgr2       = ole.NewGUID("{B6C292BC-7C88-41EE-8B54-8EC92617E599}")
	iidDevMgr2         = ole.NewGUID("{79C07CF1-CBDD-41EE-8EC3-F00080CADA7A}")
	iidPropertyStorage = ole.NewGUID("{98B5E8A0-29CC-491A-AAC0-E6DB4FDCCEB6}")
	iidTransfer        = ole.NewGUID("{C39D6942-2F4E-4D04-92FE-4EF4D3A1DE5A}")
	iidCallback        = ole.NewGUID("{27D4EAAF-28A6-4CA5-9AAB-E678168B9527}")
	categoryFlatbed    = ole.NewGUID("{FB607B1F-43F3-488B-855B-FB703EC342A6}")
	categoryFeeder     = ole.NewGUID("{FE131934-F84C-42AD-8DA4-6129CDDD7288}")
	formatBMP          = ole.NewGUID("{B96B3CAB-0728-11D3-9D7B-0000F81EF32E}")
)

// 属性编号与取值（WiaDef.h）。
const (
	propDevID       = 2
	propDevType     = 5
	propDevName     = 7
	propHandlingCap = 3086 // 根项：进纸能力
	propHandling    = 3088 // 进纸方式
	propPages       = 3096 // 0=全部
	propPageSize    = 3097
	propDataType    = 4103
	propFormat      = 4106
	propTymed       = 4108
	propXRes        = 6147
	propYRes        = 6148
	propXPos        = 6149
	propYPos        = 6150
	propXExtent     = 6151
	propYExtent     = 6152
	propMaxW        = 6165 // 千分之一英寸
	propMaxH        = 6166

	capDuplex       = 0x004
	handleDuplex    = 0x004
	handleFrontOnly = 0x020
	tymedFile       = 2
	pageCustom      = 2
	scannerType     = 1 // StiDeviceTypeScanner

	attrRange = 0x10
	attrList  = 0x20
)

// WIA 错误码。
const (
	errBase       = 0x80210000
	errPaperJam   = errBase + 2
	errPaperEmpty = errBase + 3
	errPaperProb  = errBase + 4
	errOffline    = errBase + 5
	errBusy       = errBase + 6
	errWarming    = errBase + 7
	errIntervene  = errBase + 8
	errDeviceComm = errBase + 10
	errLocked     = errBase + 13
	errCoverOpen  = errBase + 16
	errMultiFeed  = errBase + 20
	errNoDevice   = errBase + 21
	hrAborted     = 0x80004004
	hrCancelled   = 0x800704C7
)

type hresult uint32

func (h hresult) Error() string {
	switch uint32(h) {
	case errPaperJam:
		return "卡纸了，请取出后重试"
	case errPaperEmpty:
		return ErrNoPaper.Error()
	case errPaperProb:
		return "纸张有问题，请整理后重试"
	case errOffline:
		return "扫描仪脱机，请检查电源和网络"
	case errBusy, errLocked:
		return "扫描仪正忙（可能有别的程序在用），请稍后再试"
	case errWarming:
		return "扫描仪正在预热，请稍后再试"
	case errIntervene:
		return "扫描仪需要人工处理，请看一下它的屏幕"
	case errDeviceComm:
		return "与扫描仪的通信中断，请检查网络或连接线"
	case errCoverOpen:
		return "扫描仪的盖子没有合上"
	case errMultiFeed:
		return "一次进了多张纸，请整理后重试"
	}
	return fmt.Sprintf("扫描仪返回错误 0x%08X", uint32(h))
}

func hr(r uintptr) error {
	if int32(r) < 0 {
		return hresult(uint32(r))
	}
	return nil
}

// obj 是一个 COM 接口指针。
type obj struct{ vtbl *[32]uintptr }

func (o *obj) call(i int, args ...uintptr) error {
	r, _, _ := syscall.SyscallN(o.vtbl[i], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return hr(r)
}

func (o *obj) release() {
	if o != nil {
		syscall.SyscallN(o.vtbl[2], uintptr(unsafe.Pointer(o)))
	}
}

func (o *obj) query(iid *ole.GUID) (*obj, error) {
	var out *obj
	err := o.call(0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	return out, err
}

var (
	ole32                = windows.NewLazySystemDLL("ole32.dll")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
	procPropVariantClear = ole32.NewProc("PropVariantClear")
)

// withCOM 在一个初始化好 COM 的专用线程上执行 fn。用多线程套间：扫描期间的回调
// 由系统线程直接送达，不依赖本线程的消息循环。
func withCOM(fn func() error) error {
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread() // 不解锁：协程结束时线程一并销毁，不影响别处的 COM 状态
		defer func() {
			if r := recover(); r != nil {
				done <- fmt.Errorf("扫描出错：%v", r)
			}
		}()
		if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err != nil && err != syscall.Errno(1) {
			done <- fmt.Errorf("初始化失败：%w", err)
			return
		}
		defer windows.CoUninitialize()
		done <- fn()
	}()
	return <-done
}

func newDevMgr() (*obj, error) {
	const localServer = 4
	var mgr *obj
	r, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(clsidDevMgr2)), 0, localServer,
		uintptr(unsafe.Pointer(iidDevMgr2)), uintptr(unsafe.Pointer(&mgr)))
	if err := hr(r); err != nil {
		return nil, fmt.Errorf("系统的扫描服务不可用：%w", err)
	}
	return mgr, nil
}

// propSpec / propVariant 对应 PROPSPEC、PROPVARIANT（64 位布局）。
type propSpec struct {
	kind uint32
	_    uint32
	id   uintptr
}

type propVariant struct {
	vt    uint16
	_     [6]byte
	val   uint64
	extra uint64
}

func (v *propVariant) clear() { procPropVariantClear.Call(uintptr(unsafe.Pointer(v))) }

const (
	vtI4     = 3
	vtBSTR   = 8
	vtCLSID  = 72
	vtVector = 0x1000
)

// props 是一个项目的属性读写。
type props struct{ *obj }

func propsOf(o *obj) (props, error) {
	p, err := o.query(iidPropertyStorage)
	return props{p}, err
}

func spec(id int) propSpec { return propSpec{kind: 1, id: uintptr(id)} }

func (p props) getInt(id int) (int, bool) {
	s := spec(id)
	var v propVariant
	if err := p.call(3, 1, uintptr(unsafe.Pointer(&s)), uintptr(unsafe.Pointer(&v))); err != nil {
		return 0, false
	}
	defer v.clear()
	if v.vt != vtI4 {
		return 0, false
	}
	return int(int32(v.val)), true
}

func (p props) getString(id int) string {
	s := spec(id)
	var v propVariant
	if err := p.call(3, 1, uintptr(unsafe.Pointer(&s)), uintptr(unsafe.Pointer(&v))); err != nil {
		return ""
	}
	defer v.clear()
	if v.vt != vtBSTR || v.val == 0 {
		return ""
	}
	return windows.UTF16PtrToString(*(**uint16)(unsafe.Pointer(&v.val)))
}

func (p props) setInt(id, value int) error {
	s := spec(id)
	v := propVariant{vt: vtI4, val: uint64(uint32(int32(value)))}
	return p.call(4, 1, uintptr(unsafe.Pointer(&s)), uintptr(unsafe.Pointer(&v)), 2)
}

func (p props) setGUID(id int, g *ole.GUID) error {
	s := spec(id)
	v := propVariant{vt: vtCLSID}
	*(**ole.GUID)(unsafe.Pointer(&v.val)) = g
	err := p.call(4, 1, uintptr(unsafe.Pointer(&s)), uintptr(unsafe.Pointer(&v)), 2)
	runtime.KeepAlive(g)
	return err
}

// allowed 返回属性可取的值：列表原样返回；范围返回 lo、hi。
func (p props) allowed(id int) (list []int, lo, hi int) {
	s := spec(id)
	var flags uint32
	var v propVariant
	if err := p.call(15, 1, uintptr(unsafe.Pointer(&s)), uintptr(unsafe.Pointer(&flags)), uintptr(unsafe.Pointer(&v))); err != nil {
		return nil, 0, 0
	}
	defer v.clear()
	if v.vt != vtVector|vtI4 {
		return nil, 0, 0
	}
	n := int(uint32(v.val))
	ptr := *(**int32)(unsafe.Pointer(&v.extra))
	if ptr == nil || n == 0 || n > 4096 {
		return nil, 0, 0
	}
	vals := unsafe.Slice(ptr, n)
	switch {
	case flags&attrRange != 0 && n >= 3: // 最小、默认、最大、步长
		return nil, int(vals[0]), int(vals[2])
	case flags&attrList != 0 && n > 2: // 个数、默认、各个值
		for _, x := range vals[2:] {
			list = append(list, int(x))
		}
		slices.Sort(list)
		return slices.Compact(list), 0, 0
	}
	return nil, 0, 0
}

// openDevice 打开扫描仪，返回根项。
func openDevice(id string) (*obj, error) {
	mgr, err := newDevMgr()
	if err != nil {
		return nil, err
	}
	defer mgr.release()
	bstr := ole.SysAllocString(id)
	defer ole.SysFreeString(bstr)
	var root *obj
	if err := mgr.call(4, 0, uintptr(unsafe.Pointer(bstr)), uintptr(unsafe.Pointer(&root))); err != nil {
		if h, ok := err.(hresult); ok && uint32(h) == errNoDevice {
			return nil, fmt.Errorf("找不到这台扫描仪，请刷新后重选")
		}
		return nil, err
	}
	return root, nil
}

// child 返回根项下某类子项；没有时为 nil。
func child(root *obj, category *ole.GUID) *obj {
	var enum *obj
	if err := root.call(5, 0, uintptr(unsafe.Pointer(&enum))); err != nil || enum == nil {
		return nil
	}
	defer enum.release()
	for {
		var it *obj
		var got uint32
		if err := enum.call(3, 1, uintptr(unsafe.Pointer(&it)), uintptr(unsafe.Pointer(&got))); err != nil || got == 0 || it == nil {
			return nil
		}
		var cat ole.GUID
		if err := it.call(7, uintptr(unsafe.Pointer(&cat))); err == nil && ole.IsEqualGUID(&cat, category) {
			return it
		}
		it.release()
	}
}

// Devices 列出扫描仪。
func Devices() (list []Device, err error) {
	err = withCOM(func() error {
		mgr, err := newDevMgr()
		if err != nil {
			return err
		}
		defer mgr.release()
		var enum *obj
		const local = 0x10
		if err := mgr.call(3, local, uintptr(unsafe.Pointer(&enum))); err != nil {
			return err
		}
		defer enum.release()
		for {
			var info *obj
			var got uint32
			if err := enum.call(3, 1, uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&got))); err != nil || got == 0 || info == nil {
				return nil
			}
			p := props{info}
			if t, ok := p.getInt(propDevType); ok && t>>16 == scannerType {
				list = append(list, Device{ID: p.getString(propDevID), Name: p.getString(propDevName)})
			}
			info.release()
		}
	})
	return list, err
}

// Query 读取扫描仪的能力。
func Query(id string) (c Capabilities, err error) {
	err = withCOM(func() error {
		root, err := openDevice(id)
		if err != nil {
			return err
		}
		defer root.release()
		duplex := false
		if p, err := propsOf(root); err == nil {
			v, _ := p.getInt(propHandlingCap)
			duplex = v&capDuplex != 0
			p.release()
		}
		c.Flatbed = capsOf(root, categoryFlatbed)
		if c.Feeder = capsOf(root, categoryFeeder); c.Feeder != nil {
			c.Feeder.Duplex = duplex
		}
		if c.Flatbed == nil && c.Feeder == nil {
			return fmt.Errorf("这台扫描仪没有可用的平板或进纸器")
		}
		return nil
	})
	return c, err
}

// 分辨率是范围时提供的常用档位。
var commonDPIs = []int{75, 100, 150, 200, 300, 400, 600, 1200}

func capsOf(root *obj, category *ole.GUID) *Caps {
	it := child(root, category)
	if it == nil {
		return nil
	}
	defer it.release()
	p, err := propsOf(it)
	if err != nil {
		return nil
	}
	defer p.release()
	c := &Caps{}
	list, lo, hi := p.allowed(propXRes)
	if len(list) == 0 {
		for _, d := range commonDPIs {
			if d >= lo && d <= hi {
				list = append(list, d)
			}
		}
	}
	c.DPIs = list
	types, _, _ := p.allowed(propDataType)
	for _, m := range []Color{Colorful, Gray, BlackWhite} {
		if len(types) == 0 || slices.Contains(types, dataTypes[m]) {
			c.Colors = append(c.Colors, m)
		}
	}
	if w, ok := p.getInt(propMaxW); ok {
		c.MaxW = float64(w) / 1000
	}
	if h, ok := p.getInt(propMaxH); ok {
		c.MaxH = float64(h) / 1000
	}
	return c
}

// WIA_IPA_DATATYPE 的取值。
var dataTypes = map[Color]int{Colorful: 3, Gray: 2, BlackWhite: 0}
