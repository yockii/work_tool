//go:build !windows

package docformat

// missingFonts 返回本机没有安装的字体；其它系统上不检查。
func missingFonts([]string) []string { return nil }
