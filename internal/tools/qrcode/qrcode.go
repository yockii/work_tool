// Package qrcode 提供二维码工具：文本生成二维码图片、从图片读取二维码内容
// （含数电发票二维码的结构化解析）。
// 本文件只负责注册（GUI 入口卡片 / SKILL / CLI 子命令）；
// 纯逻辑在 core.go，界面在 gui.go，MCP 工具在 mcp.go。
package qrcode

import (
	_ "embed"
	"fmt"
	"os"
	"strconv"

	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/registry"
)

var iconQR = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="3" width="7" height="7"/><rect x="14" y="3" width="7" height="7"/><rect x="3" y="14" width="7" height="7"/><path d="M14 14h3v3h-3z"/><path d="M21 14v3M14 21h3M21 21v3M17 17h4M17 21h4M21 17v4"/></svg>`))

//go:embed skill.md
var skillMarkdown string

func init() {
	registry.Register(registry.Tool{
		Meta: registry.Meta{
			ID:     "qrcode",
			Name:   "二维码",
			Desc:   "文本生成二维码；从图片读取二维码内容（含发票码解析）",
			Accent: ui.Hex("#14B8A6"),
			Order:  40,
			Icon:   iconQR,
		},
		NewPage: func() registry.Page { return newPage() },
		SkillMD: skillMarkdown,
		CLI: []registry.CLICommand{
			{
				Name:  "qrcode-gen",
				Usage: "qrcode-gen 文本 -o qrcode.png [--size 512] [--level M]",
				Run:   runGenCLI,
			},
			{
				Name:  "qrcode-read",
				Usage: "qrcode-read 图片.png",
				Run:   runReadCLI,
			},
		},
	})
}

// runGenCLI 是 `work_tool.exe qrcode-gen` 子命令的实现。
func runGenCLI(args []string) error {
	var text, out string
	sizeStr, level := "512", "M"
	i := 0
	for i < len(args) {
		a := args[i]
		switch a {
		case "-o":
			i++
			if i < len(args) {
				out = args[i]
			}
		case "--size":
			i++
			if i < len(args) {
				sizeStr = args[i]
			}
		case "--level":
			i++
			if i < len(args) {
				level = args[i]
			}
		default:
			text = a // 首个非开关参数为内容
		}
		i++
	}
	if text == "" {
		return fmt.Errorf("缺少二维码内容")
	}
	if out == "" {
		out = "qrcode.png"
	}
	data, err := Generate(text, parseSize(sizeStr), levelNum(level), 4)
	if err != nil {
		return err
	}
	return os.WriteFile(out, data, 0o644)
}

// runReadCLI 是 `work_tool.exe qrcode-read` 子命令的实现。
func runReadCLI(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("缺少图片路径")
	}
	content, err := Read(args[0])
	if err != nil {
		return err
	}
	fmt.Println(content)
	q := ParseInvoiceQR(content)
	if q.IsInvoice {
		fmt.Printf("[发票] 号码 %s · 价税合计 ¥%s · 开票日期 %s\n",
			q.Number, q.Amount, q.Date)
	}
	return nil
}

func parseSize(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil || n < 64 || n > 4096 {
		return 512
	}
	return n
}

func levelNum(s string) int {
	switch s {
	case "L":
		return 0
	case "M":
		return 1
	case "Q":
		return 2
	case "H":
		return 3
	}
	return 1
}

// 编译期保证页面实现文件注入接口（浮球拖放联动用）。
var _ registry.FileReceiver = (*page)(nil)
