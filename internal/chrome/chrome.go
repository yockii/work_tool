// Package chrome 处理窗口外框与文案在各系统上的差异。
//
// Windows 与 Linux：无边框窗口，标题栏连同最小化/关闭按钮都由界面自绘。
// macOS：隐藏标题栏但保留系统的红黄绿按钮（在左上角），自绘标题栏给它们让出位置，
// 不再画自己的最小化/关闭按钮。
package chrome

import (
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

var mac = runtime.GOOS == "darwin"

// Mac 报告是否按 macOS 的习惯显示。
func Mac() bool { return mac }

// SetMac 供测试在其它系统上按 macOS 渲染，返回还原函数。
func SetMac(on bool) (restore func()) {
	old := mac
	mac = on
	return func() { mac = old }
}

// lightSize 是红黄绿按钮的高度（各版本 macOS 略有出入），用来在标题栏里垂直居中。
const lightSize = 14

// Frame 设置窗口外框；barHeight 是自绘标题栏的高度。
func Frame(o mygo.WindowOptions, barHeight int) mygo.WindowOptions {
	if !mac {
		o.Frameless = true
		return o
	}
	o.TitleBarStyle = mygo.TitleBarHidden
	o.TrafficLightPosition = &mygo.Point{X: 14, Y: (barHeight - lightSize) / 2}
	return o
}

// PadLeft 是标题栏的左内边距：macOS 上避开红黄绿按钮（全屏时按钮隐藏，恢复 normal）。
func PadLeft(c *ui.Context, normal float32) float32 {
	if left := c.TitleBar().Left; left > 0 {
		return left + 10
	}
	return normal
}

// PasteHint 是粘贴快捷键的写法。
func PasteHint() string {
	if mac {
		return "⌘V"
	}
	return "Ctrl+V"
}
