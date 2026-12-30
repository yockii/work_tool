// Package screencap 截取屏幕与查询桌面：截屏、显示器、光标位置、光标下的窗口、
// 模拟滚轮。坐标与尺寸一律是物理像素（与逻辑单位的换算由调用方负责）。
//
// 目前只有 Windows 实现；其它系统的函数返回 ErrUnsupported 或零值。
package screencap

import (
	"errors"
	"image"
)

// ErrUnsupported 表示当前系统没有实现截屏。
var ErrUnsupported = errors.New("当前系统暂不支持截取屏幕")

// Monitor 是一台显示器：Bounds 是整个屏幕，Work 是去掉任务栏的工作区（物理像素）。
type Monitor struct {
	Bounds  image.Rectangle
	Work    image.Rectangle
	Primary bool
	Name    string  // 设备名，如 \\.\DISPLAY1
	Scale   float64 // 缩放：物理像素 / 逻辑单位（100% 为 1）
}

// Window 是光标下的一个顶层窗口：Bounds 是桌面合成器报告的可见边界
// （不含窗口四周看不见的拖拽边）。
type Window struct {
	Handle uintptr
	Bounds image.Rectangle
	Title  string
}
