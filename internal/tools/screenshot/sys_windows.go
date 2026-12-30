//go:build windows

package screenshot

import (
	"os/exec"
	"syscall"
)

// revealFile 在资源管理器里定位到这个文件。
func revealFile(path string) {
	cmd := exec.Command("explorer.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + path + `"`}
	if cmd.Start() == nil {
		go cmd.Wait()
	}
}
