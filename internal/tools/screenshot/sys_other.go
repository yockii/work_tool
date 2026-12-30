//go:build !windows

package screenshot

// revealFile 在其它系统上什么也不做：截图工具本身只在 Windows 注册。
func revealFile(string) {}
