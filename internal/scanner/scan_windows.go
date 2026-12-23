package scanner

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/go-ole/go-ole"
	"golang.org/x/image/bmp"
	"golang.org/x/sys/windows"

	"bytes"
)

var (
	shlwapi                  = windows.NewLazySystemDLL("shlwapi.dll")
	procSHCreateStreamOnFile = shlwapi.NewProc("SHCreateStreamOnFileEx")
)

// Scan 扫描，每得到一页回调一次。进纸器一次扫完所有纸；ctx 取消时停止，
// 已经得到的页不受影响。
func Scan(ctx context.Context, id string, o Options, ev Events) error {
	dir, err := os.MkdirTemp("", "work-tool-scan-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	return withCOM(func() error {
		root, err := openDevice(id)
		if err != nil {
			return err
		}
		defer root.release()
		cat := categoryFlatbed
		if o.Source == Feeder {
			cat = categoryFeeder
		}
		it := child(root, cat)
		if it == nil {
			return errors.New("这台扫描仪不支持所选的来源")
		}
		defer it.release()
		dpi, err := configure(it, o)
		if err != nil {
			return err
		}
		tr, err := it.query(iidTransfer)
		if err != nil {
			return err
		}
		defer tr.release()

		cb := newCallback(ctx, dir, dpi, ev)
		stop := context.AfterFunc(ctx, func() {
			_ = withCOM(func() error { return tr.call(5) }) // IWiaTransfer.Cancel
		})
		err = tr.call(3, 0, uintptr(unsafe.Pointer(cb)))
		stop()
		return cb.finish(err)
	})
}

// configure 写入扫描设置，返回实际生效的分辨率。
func configure(it *obj, o Options) (dpi int, err error) {
	p, err := propsOf(it)
	if err != nil {
		return 0, err
	}
	defer p.release()
	if o.Source == Feeder {
		mode := handleFrontOnly
		if o.Duplex {
			mode = handleDuplex
		}
		if err := p.setInt(propHandling, mode); err != nil && o.Duplex {
			return 0, errors.New("这台扫描仪不支持双面扫描")
		}
		_ = p.setInt(propPages, 0) // 全部
	}
	if err := p.setInt(propDataType, dataTypes[o.Color]); err != nil {
		return 0, errors.New("这台扫描仪不支持所选的色彩模式")
	}
	if o.DPI > 0 {
		if err := p.setInt(propXRes, o.DPI); err != nil {
			return 0, fmt.Errorf("这台扫描仪不支持 %d DPI", o.DPI)
		}
		_ = p.setInt(propYRes, o.DPI)
	}
	dpi, ok := p.getInt(propXRes)
	if !ok || dpi <= 0 {
		dpi = max(o.DPI, 100)
	}
	// 幅面：先归零起点，再设宽高；超出设备最大值时取最大值
	_ = p.setInt(propPageSize, pageCustom)
	_ = p.setInt(propXPos, 0)
	_ = p.setInt(propYPos, 0)
	for _, e := range []struct {
		prop, max int
		inch      float64
	}{{propXExtent, propMaxW, o.W}, {propYExtent, propMaxH, o.H}} {
		want := int(e.inch*float64(dpi) + 0.5)
		if m, ok := p.getInt(e.max); ok && m > 0 {
			if limit := m * dpi / 1000; want <= 0 || want > limit {
				want = limit
			}
		}
		if _, _, hi := p.allowed(e.prop); hi > 0 && want > hi {
			want = hi
		}
		if want > 0 {
			_ = p.setInt(e.prop, want)
		}
	}
	if err := p.setGUID(propFormat, formatBMP); err != nil {
		return 0, fmt.Errorf("设置图片格式失败：%w", err)
	}
	_ = p.setInt(propTymed, tymedFile)
	return dpi, nil
}

// transferParams 对应 WiaTransferParams。
type transferParams struct {
	message, percent int32
	bytes            uint64
	status           int32
}

const (
	msgStatus      = 1
	msgEndOfStream = 2
)

// callback 实现 IWiaTransferCallback：为每一页提供写入的文件，并接收进度。
type callback struct {
	vtbl *callbackVtbl // 必须是第一个字段：对 COM 来说这就是接口指针
	refs atomic.Int32

	ctx context.Context
	dir string
	dpi int
	ev  Events

	mu    sync.Mutex
	files []string // 已分配的各页文件
	done  int      // 已交出的页数
	err   error    // 处理页面时的错误
}

type callbackVtbl struct {
	queryInterface, addRef, release, transfer, nextStream uintptr
}

// 传给 COM 的指针只以整数形式存在于对方手里，这里登记以防被回收。
var live sync.Map

var vtbl = sync.OnceValue(func() *callbackVtbl {
	return &callbackVtbl{
		queryInterface: syscall.NewCallback(func(c *callback, iid *ole.GUID, out *uintptr) uintptr {
			if ole.IsEqualGUID(iid, ole.IID_IUnknown) || ole.IsEqualGUID(iid, iidCallback) {
				c.refs.Add(1)
				*out = uintptr(unsafe.Pointer(c))
				return 0
			}
			*out = 0
			return 0x80004002 // E_NOINTERFACE
		}),
		addRef:  syscall.NewCallback(func(c *callback) uintptr { return uintptr(c.refs.Add(1)) }),
		release: syscall.NewCallback(func(c *callback) uintptr { return uintptr(c.refs.Add(-1)) }),
		transfer: syscall.NewCallback(func(c *callback, flags uintptr, p *transferParams) uintptr {
			return c.onTransfer(p)
		}),
		nextStream: syscall.NewCallback(func(c *callback, flags uintptr, item, full *uint16, out **obj) uintptr {
			return c.onNextStream(out)
		}),
	}
})

func newCallback(ctx context.Context, dir string, dpi int, ev Events) *callback {
	c := &callback{vtbl: vtbl(), ctx: ctx, dir: dir, dpi: dpi, ev: ev}
	c.refs.Store(1)
	live.Store(c, true)
	return c
}

// stopResult 让扫描停下来（S_FALSE）。
const stopResult = 1

func (c *callback) onTransfer(p *transferParams) uintptr {
	c.mu.Lock()
	defer c.mu.Unlock()
	if p != nil {
		switch p.message {
		case msgStatus:
			if c.ev.Progress != nil && len(c.files) > 0 {
				c.ev.Progress(len(c.files), int(p.percent))
			}
		case msgEndOfStream:
			c.deliver(len(c.files))
		}
	}
	if c.err != nil || c.ctx.Err() != nil {
		return stopResult
	}
	return 0
}

func (c *callback) onNextStream(out **obj) uintptr {
	c.mu.Lock()
	defer c.mu.Unlock()
	*out = nil
	if c.err != nil || c.ctx.Err() != nil {
		return stopResult
	}
	c.deliver(len(c.files)) // 有的驱动不发「本页结束」，下一页开始时上一页必然已写完
	path := filepath.Join(c.dir, fmt.Sprintf("%04d.bmp", len(c.files)+1))
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0x80004005
	}
	const create, readWrite, shareDenyNone = 0x1000, 0x2, 0x40
	r, _, _ := procSHCreateStreamOnFile.Call(uintptr(unsafe.Pointer(name)), create|readWrite|shareDenyNone,
		windows.FILE_ATTRIBUTE_NORMAL, 1, 0, uintptr(unsafe.Pointer(out)))
	if int32(r) < 0 {
		return r
	}
	c.files = append(c.files, path)
	return 0
}

// deliver 把前 n 页里还没交出的交给调用方。读不出来的先留着，结束时再试一次。
func (c *callback) deliver(n int) {
	for c.done < n && c.err == nil {
		img, err := readBMP(c.files[c.done])
		if err != nil {
			return
		}
		c.done++
		if c.ev.Page != nil {
			c.err = c.ev.Page(Page{Image: img, DPI: c.dpi})
		}
	}
}

// finish 在传输结束后交出剩余的页，并把结果换算成错误。
func (c *callback) finish(err error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer live.Delete(c)
	cancelled := c.ctx.Err()
	if cancelled == nil {
		c.deliver(len(c.files))
	}
	var h hresult
	switch {
	case c.err != nil:
		return c.err
	case cancelled != nil:
		return cancelled
	case errors.As(err, &h) && uint32(h) == errPaperEmpty:
		if c.done > 0 {
			return nil // 扫完最后一张后报「没纸了」是正常结束
		}
		return ErrNoPaper
	case errors.As(err, &h) && (uint32(h) == hrAborted || uint32(h) == hrCancelled):
		return errors.New("扫描被中断（可能在扫描仪上取消了）")
	case err != nil:
		return err
	case c.done == 0:
		if len(c.files) > 0 {
			_, err := readBMP(c.files[0])
			return fmt.Errorf("扫描仪返回的图片无法识别：%w", err)
		}
		return errors.New("扫描仪没有返回图片")
	}
	return nil
}

// readBMP 读取一页。进纸器扫描时驱动事先不知道纸有多长，文件头里的高度可能是 0，
// 按实际数据量补上。
func readBMP(path string) (image.Image, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return decodeBMP(data)
}

func decodeBMP(data []byte) (image.Image, error) {
	if len(data) < 54 || data[0] != 'B' || data[1] != 'M' {
		return nil, errors.New("不是 BMP 图片")
	}
	le := binary.LittleEndian
	if le.Uint32(data[22:]) == 0 {
		offset, width, bpp := int(le.Uint32(data[10:])), int(int32(le.Uint32(data[18:]))), int(le.Uint16(data[28:]))
		stride := (width*bpp + 31) / 32 * 4
		if stride <= 0 || offset <= 0 || offset >= len(data) {
			return nil, errors.New("BMP 文件头有误")
		}
		le.PutUint32(data[22:], uint32((len(data)-offset)/stride))
	}
	return bmp.Decode(bytes.NewReader(data))
}
