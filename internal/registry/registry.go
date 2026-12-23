// Package registry 维护工具集合：每个小工具在这里注册元信息、
// 界面构造、SKILL 文档与 CLI 子命令。
// 新增工具时构造 Tool 并调用 Register：
// 主界面入口卡片、安装目录的 skills/ 物化、exe 子命令分发都会自动带上它。
package registry

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/buildinfo"
)

// Meta 是工具在主界面入口卡片上展示的信息。
type Meta struct {
	ID     string   // 唯一标识，同时用作界面元素 Key、skills 子目录名
	Name   string   // 名称
	Desc   string   // 一句话说明
	Icon   *ui.SVG  // 入口图标（SVG，随文本颜色渲染，避免字形缺失）
	Accent ui.Color // 卡片点缀色（图标底座/悬停描边）
	// Order 是在主界面、悬浮球面板里的排列顺序（小的在前）。不设时按注册顺序，
	// 而注册顺序取决于 Go 的包初始化顺序（按导入路径字母序），不可控。
	Order int
}

// Page 是一个工具的独立界面。
type Page interface {
	// View 构建工具页面，页面状态由各工具自行持有。
	View(c *ui.Context)
	// SetWindow 在工具窗口创建后注入窗口引用，供后台任务刷新界面。
	SetWindow(w *mygo.Window)
}

// FileReceiver 是工具页面可选实现的能力：接收外部注入的文件路径。
// 浮球拖放联动（拖图片落到工具卡片上直接打开并导入）等入口走它。
type FileReceiver interface {
	// OpenFiles 把文件路径交给工具页处理（等价于用户在界面里添加这些文件）。
	// 在窗口创建后调用；工具自行决定如何解释这些文件。
	OpenFiles(paths []string)
}

// CLICommand 是工具暴露给 exe 子命令分发的命令（与 GUI/MCP 同一管线）。
type CLICommand struct {
	Name  string // 子命令名，如 "convert"
	Usage string // 一行用法说明
	Run   func(args []string) error
}

// Tool 是一个可注册的小工具。
type Tool struct {
	Meta
	// NewPage 在用户点击入口卡片时创建页面状态。
	NewPage func() Page
	// SkillMD 是该工具的 SKILL.md 内容（工具包 go:embed 自己的 skill.md）。
	SkillMD string
	// CLI 是该工具的子命令（main 分发；空则无 CLI 入口）。
	CLI []CLICommand
}

var registered []Tool

// Register 注册一个工具，在工具包的 init 中调用。
func Register(t Tool) {
	registered = append(registered, t)
	slices.SortStableFunc(registered, func(a, b Tool) int { return a.Meta.Order - b.Meta.Order })
}

// All 返回全部已注册工具。
func All() []Tool {
	return registered
}

// docCLIName 是各 skill.md 里命令行程序的通称，物化时换成实际的文件名。
const docCLIName = "work_tool.exe"

// CLIName 返回 dir 里命令行程序的实际文件名：Windows 安装版用应用名，Linux 用
// slug，macOS 是指向应用的 work_tool.exe 链接。按目录里实际有的文件判断，这样
// 图形程序与 MCP 服务端（两者都会物化说明）得到的结果一致。都没有时返回通称。
func CLIName(dir string) string {
	for _, name := range []string{buildinfo.Name + ".exe", buildinfo.Slug} {
		if fi, err := os.Stat(filepath.Join(dir, name)); err == nil && !fi.IsDir() {
			return name
		}
	}
	return docCLIName
}

// SyncSkills 把全部工具的 SKILL.md 物化到 dir/<工具ID>/SKILL.md，
// 并生成汇总的 README.md。内容与磁盘一致时跳过（幂等）。
// 应用每次启动调用它：自更新后新版本的 SKILL 内容会自动刷新到磁盘，
// agent 扫描该目录即可发现最新能力。appName/version 用于汇总头。
// 说明里的命令行程序名按上级目录里实际的程序替换（见 CLIName）。
func SyncSkills(dir, appName, version string) error {
	readme := "# " + appName + " — Agent Skills\n\n" +
		"本目录由应用在启动时自动同步（当前版本 " + version + "）。\n" +
		"应用自带自更新：更新后重启应用，本目录内容会随之刷新，\n" +
		"新增的 MCP tools 与 CLI 子命令也会随之出现。\n" +
		"建议每次任务开始时重新读取本目录，不要长期缓存副本。\n\n" +
		"## 工具清单\n"
	cli := CLIName(filepath.Dir(dir))
	for _, t := range registered {
		if t.SkillMD == "" {
			continue
		}
		sub := filepath.Join(dir, t.ID)
		if err := os.MkdirAll(sub, 0o755); err != nil {
			return err
		}
		path := filepath.Join(sub, "SKILL.md")
		md := strings.ReplaceAll(t.SkillMD, docCLIName, cli)
		if cur, err := os.ReadFile(path); err != nil || string(cur) != md {
			if err := os.WriteFile(path, []byte(md), 0o644); err != nil {
				return err
			}
		}
		readme += "- [" + t.Name + "](" + t.ID + "/SKILL.md)：" + t.Desc + "\n"
	}
	rp := filepath.Join(dir, "README.md")
	if cur, err := os.ReadFile(rp); err != nil || string(cur) != readme {
		return os.WriteFile(rp, []byte(readme), 0o644)
	}
	return nil
}
