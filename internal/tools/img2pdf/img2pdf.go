// Package img2pdf 提供图片转 PDF 工具：拖入或选择图片，调整顺序后
// 按顺序合并导出为一个 PDF，每张图片独占一页（页面尺寸随图片）。
// 支持拍照矫正（纸张检测 + 透视拉正）与扫描增强（背景压白）。
//
// 本文件只负责注册（GUI 入口卡片 / SKILL / CLI 子命令）；
// 纯逻辑在 core.go，界面在 gui.go，MCP 工具在 mcp.go。
package img2pdf

import (
	"context"
	_ "embed"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/registry"
)

// pdfcpu 支持导入的图片扩展名（小写、含点）。
// 实际定义在 core.go，这里仅引用。

// 图标用 SVG 随文本颜色渲染；↑↓ 这类字形内置字体可能缺失，不直接用文本。
var (
	iconImage = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><rect x="3.5" y="3.5" width="17" height="17" rx="3" fill="none" stroke="currentColor" stroke-width="1.6"/><circle cx="9" cy="9.5" r="1.7" fill="currentColor"/><path d="M6 17.5l4-4.5 3 3.5 2.5-3 3 4" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/></svg>`))
	iconClose = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M18 6 6 18"/><path d="m6 6 12 12"/></svg>`))
	iconPlus  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M12 5v14"/><path d="M5 12h14"/></svg>`))
	iconMinus = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M5 12h14"/></svg>`))
)

//go:embed skill.md
var skillMarkdown string

func init() {
	registry.Register(registry.Tool{
		Meta: registry.Meta{
			ID:   "img2pdf",
			Name: "图片转 PDF",
			Desc: "拖入图片，调整顺序，合并导出为一个 PDF 文件",
			Icon: iconImage,
		},
		NewPage: func() registry.Page { return newPage() },
		SkillMD: skillMarkdown,
		CLI: []registry.CLICommand{{
			Name:  "convert",
			Usage: "convert 图片... -o 输出.pdf [--no-rectify] [--no-enhance] [--append]",
			Run:   runConvertCLI,
		}},
	})
}

// runConvertCLI 是 `work_tool.exe convert` 子命令的实现（与 GUI 同一管线）。
// 手写参数解析：图片路径与开关可任意穿插（Go 的 flag 包遇到首个
// 位置参数就会停止解析，而“图片在前、-o 在后”是更自然的用法）。
func runConvertCLI(args []string) error {
	var paths []string
	out := ""
	rectify, enhance, appendMode := true, true, false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "-o", "--output":
			if i+1 >= len(args) {
				return fmt.Errorf("%s 需要一个参数", a)
			}
			i++
			out = args[i]
		case "--no-rectify":
			rectify = false
		case "--no-enhance":
			enhance = false
		case "--append", "-a":
			appendMode = true
		case "-h", "--help":
			fmt.Println("用法: work_tool.exe convert 图片... -o 输出.pdf [--no-rectify] [--no-enhance] [--append]")
			return nil
		default:
			if strings.HasPrefix(a, "-") {
				return fmt.Errorf("未知参数 %s", a)
			}
			paths = append(paths, a)
		}
	}
	if len(paths) == 0 {
		return fmt.Errorf("至少需要一张图片")
	}
	if out == "" {
		return fmt.Errorf("缺少 -o 输出路径")
	}

	reports, finalOut, err := Convert(context.Background(), paths, out, ConvertOptions{
		Rectify: rectify,
		Enhance: enhance,
		Append:  appendMode,
	})
	for _, rep := range reports {
		switch {
		case rep.Err != "":
			fmt.Printf("跳过 %s: %s\n", rep.Name, rep.Err)
		case rep.Quad != nil:
			fmt.Printf("已矫正 %s (%dx%d)\n", rep.Name, rep.Width, rep.Height)
		default:
			fmt.Printf("已纳入 %s (%dx%d)\n", rep.Name, rep.Width, rep.Height)
		}
	}
	if err != nil {
		return err
	}
	fmt.Println("已导出:", finalOut)
	return nil
}
