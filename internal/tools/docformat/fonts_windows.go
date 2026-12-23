package docformat

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// missingFonts 返回本机没有安装的字体。
func missingFonts(names []string) (missing []string) {
	gdi, user := windows.NewLazySystemDLL("gdi32.dll"), windows.NewLazySystemDLL("user32.dll")
	hdc, _, _ := user.NewProc("GetDC").Call(0)
	if hdc == 0 {
		return nil
	}
	defer user.NewProc("ReleaseDC").Call(0, hdc)
	found := false
	cb := syscall.NewCallback(func(_, _, _, _ uintptr) uintptr {
		found = true
		return 0 // 找到一个就够了
	})
	enum := gdi.NewProc("EnumFontFamiliesExW")
	for _, name := range names {
		// LOGFONTW：14 个字节之后是 32 个字符的字体名；字符集 DEFAULT_CHARSET=1
		var lf struct {
			height, width, esc, orient, weight                                int32
			italic, underline, strike, charset, outPrec, clip, quality, pitch byte
			face                                                              [32]uint16
		}
		lf.charset = 1
		u, err := windows.UTF16FromString(name)
		if err != nil || len(u) > 32 {
			continue
		}
		copy(lf.face[:], u)
		found = false
		enum.Call(hdc, uintptr(unsafe.Pointer(&lf)), cb, 0, 0)
		if !found {
			missing = append(missing, name)
		}
	}
	return missing
}
