// Package registry 维护工具集合：每个小工具在这里注册元信息和页面构造。
// 新增工具时构造 Tool 并调用 Register，主界面会自动出现它的入口卡片。
package registry

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Meta 是工具在主界面入口卡片上展示的信息。
type Meta struct {
	ID   string // 唯一标识，同时用作界面元素的 Key
	Name string // 名称
	Desc string // 一句话说明
	Icon *ui.SVG // 入口图标（SVG，随文本颜色渲染，避免字形缺失）
}

// Page 是一个工具的独立界面。
type Page interface {
	// View 构建工具页面，页面状态由各工具自行持有。
	View(c *ui.Context)
	// SetWindow 在工具窗口创建后注入窗口引用，供后台任务刷新界面。
	SetWindow(w *mygo.Window)
}

// Tool 是一个可注册的小工具。
type Tool struct {
	Meta
	// NewPage 在用户点击入口卡片时创建页面状态。
	NewPage func() Page
}

var registered []Tool

// Register 注册一个工具，在工具包的 init 中调用。
func Register(t Tool) {
	registered = append(registered, t)
}

// All 返回全部已注册工具。
func All() []Tool {
	return registered
}
