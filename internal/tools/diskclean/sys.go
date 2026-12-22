//go:build windows

package diskclean

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32              = windows.NewLazySystemDLL("shell32.dll")
	procQueryRecycleBin  = shell32.NewProc("SHQueryRecycleBinW")
	procEmptyRecycleBin  = shell32.NewProc("SHEmptyRecycleBinW")
	procSHFileOperationW = shell32.NewProc("SHFileOperationW")
)

// systemDrive 返回系统盘，如 "C:"。
func systemDrive() string {
	if dir, err := windows.GetWindowsDirectory(); err == nil && len(dir) >= 2 {
		return strings.ToUpper(dir[:2])
	}
	return "C:"
}

func diskSpace(drive string) (total, free int64, err error) {
	p, err := windows.UTF16PtrFromString(drive + `\`)
	if err != nil {
		return 0, 0, err
	}
	var avail, tot, fr uint64
	if err := windows.GetDiskFreeSpaceEx(p, &avail, &tot, &fr); err != nil {
		return 0, 0, err
	}
	return int64(tot), int64(fr), nil
}

// otherDrive 返回除系统盘外可用空间最大的本地硬盘；没有时 drive 为空。
func otherDrive(system string) (drive string, free int64) {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return "", 0
	}
	for i := 0; i < 26; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		d := string(rune('A'+i)) + ":"
		if strings.EqualFold(d, system) {
			continue
		}
		p, _ := windows.UTF16PtrFromString(d + `\`)
		if windows.GetDriveType(p) != windows.DRIVE_FIXED {
			continue
		}
		if _, f, err := diskSpace(d); err == nil && f > free {
			drive, free = d, f
		}
	}
	return drive, free
}

func knownFolder(id *windows.KNOWNFOLDERID) string {
	p, err := windows.KnownFolderPath(id, windows.KF_FLAG_DONT_VERIFY)
	if err != nil {
		return ""
	}
	return filepath.Clean(p)
}

// recycleBin 返回某个盘回收站的大小与项目数。
func recycleBin(drive string) (size, items int64) {
	// SHQUERYRBINFO：64 位下按 8 字节对齐
	info := struct {
		cb    uint32
		_     uint32
		size  int64
		items int64
	}{}
	info.cb = uint32(unsafe.Sizeof(info))
	p, _ := windows.UTF16PtrFromString(drive + `\`)
	if r, _, _ := procQueryRecycleBin.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&info))); r != 0 {
		return 0, 0
	}
	return info.size, info.items
}

// emptyRecycleBin 清空某个盘的回收站（界面已确认过，不再弹系统提示）。
func emptyRecycleBin(drive string) error {
	p, _ := windows.UTF16PtrFromString(drive + `\`)
	const noConfirm, noProgress, noSound = 1, 2, 4
	if r, _, _ := procEmptyRecycleBin.Call(0, uintptr(unsafe.Pointer(p)), noConfirm|noProgress|noSound); r != 0 {
		return fmt.Errorf("清空回收站失败（0x%X）", uint32(r))
	}
	return nil
}

// moveToTrash 把一个文件移到回收站。放不进回收站时系统会询问是否永久删除，不会悄悄删掉。
func moveToTrash(path string) error {
	from, err := windows.UTF16FromString(path)
	if err != nil {
		return err
	}
	from = append(from, 0) // 以两个 0 结尾
	op := struct {
		hwnd    uintptr
		fn      uint32
		from    *uint16
		to      *uint16
		flags   uint16
		aborted int32
		names   uintptr
		title   *uint16
	}{fn: 3 /* FO_DELETE */, from: &from[0]}
	const silent, noConfirm, allowUndo, noErrorUI, wantNukeWarning = 0x4, 0x10, 0x40, 0x400, 0x4000
	op.flags = silent | noConfirm | allowUndo | noErrorUI | wantNukeWarning
	if r, _, _ := procSHFileOperationW.Call(uintptr(unsafe.Pointer(&op))); r != 0 {
		return fmt.Errorf("移到回收站失败（0x%X）", uint32(r))
	}
	if op.aborted != 0 {
		return fmt.Errorf("已取消")
	}
	return nil
}

// runningAny 返回正在运行的第一个程序名；都没有运行时为空。
func runningAny(exes []string) string {
	if len(exes) == 0 {
		return ""
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		name := windows.UTF16ToString(e.ExeFile[:])
		for _, x := range exes {
			if strings.EqualFold(name, x) {
				return x
			}
		}
	}
	return ""
}

// openTarget 打开文件夹或系统设置页。
func openTarget(target string) {
	p, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return
	}
	verb, _ := windows.UTF16PtrFromString("open")
	_ = windows.ShellExecute(0, verb, p, nil, nil, windows.SW_SHOWNORMAL)
}

// revealFile 在资源管理器里定位到文件或文件夹。
func revealFile(path string) {
	cmd := exec.Command("explorer.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + path + `"`}
	if cmd.Start() == nil {
		go cmd.Wait()
	}
}
