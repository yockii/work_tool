// Package invoiceprint 提供发票打印工具：PDF 电子发票与发票照片/扫描件混合，
// 按每张纸 1/2/4 张拼到 A4 上，直接打印或导出拼版 PDF。
//
// 本文件只负责注册（GUI 入口卡片 / SKILL / CLI 子命令）；
// 拼版在 core.go，打印与渲染在 print_*.go / render_*.go（按系统），
// 界面在 gui.go，MCP 工具在 mcp.go。
package invoiceprint

import (
	"context"
	_ "embed"
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/printing"
	"github.com/yockii/work_tool/internal/registry"
)

var (
	iconClose  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M18 6 6 18"/><path d="m6 6 12 12"/></svg>`))
	iconRotate = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M21 12a9 9 0 1 1-3-6.7L21 8"/><path d="M21 3v5h-5"/></svg>`))
)

var iconPrinter = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M6 9V3h12v6"/><path d="M6 18H4a2 2 0 0 1-2-2v-5a2 2 0 0 1 2-2h16a2 2 0 0 1 2 2v5a2 2 0 0 1-2 2h-2"/><rect x="6" y="14" width="12" height="7" rx="1"/></svg>`))

//go:embed skill.md
var skillMarkdown string

func init() {
	registry.Register(registry.Tool{
		Meta: registry.Meta{
			ID:     "invoiceprint",
			Name:   "发票打印",
			Desc:   "PDF 电子发票与发票照片混合，一张 A4 拼 1/2/4 张，直接打印或导出",
			Accent: ui.Hex("#F97316"),
			Order:  20,
			Icon:   iconPrinter,
		},
		NewPage: func() registry.Page { return newPage() },
		SkillMD: skillMarkdown,
		CLI: []registry.CLICommand{
			{
				Name:  "invoice-print",
				Usage: "invoice-print 发票... [-o 拼版.pdf] [--per-page 1|2|4] [--orient auto|portrait|landscape] [--margin 5] [--no-border] [--rectify] [--enhance] [--printer 名称] [--copies N]",
				Run:   runPrintCLI,
			},
			{
				Name:  "invoice-printers",
				Usage: "invoice-printers",
				Run:   runPrintersCLI,
			},
		},
	})
}

// cliOptions 是 invoice-print 子命令解析后的参数。
type cliOptions struct {
	inputs  []Input
	layout  Layout
	out     string
	printer string
	copies  int
}

// parsePrintArgs 手写解析：发票路径与开关可任意穿插。
// --rectify/--enhance 作用于全部图片发票（PDF 不受影响）。
func parsePrintArgs(args []string) (cliOptions, error) {
	o := cliOptions{layout: DefaultLayout(), copies: 1}
	var paths []string
	rectify, enhance := false, false
	next := func(i *int, name string) (string, error) {
		*i++
		if *i >= len(args) {
			return "", fmt.Errorf("%s 缺少参数", name)
		}
		return args[*i], nil
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		var v string
		var err error
		switch a {
		case "-o", "--output":
			o.out, err = next(&i, a)
		case "--printer":
			o.printer, err = next(&i, a)
		case "--per-page":
			if v, err = next(&i, a); err == nil {
				o.layout.PerPage, err = strconv.Atoi(v)
				if err == nil && o.layout.PerPage != 1 && o.layout.PerPage != 2 && o.layout.PerPage != 4 {
					err = fmt.Errorf("--per-page 只能是 1、2、4")
				}
			}
		case "--orient":
			if v, err = next(&i, a); err == nil {
				o.layout.Orient, err = parseOrient(v)
			}
		case "--margin":
			if v, err = next(&i, a); err == nil {
				o.layout.MarginMM, err = strconv.ParseFloat(v, 64)
			}
		case "--copies":
			if v, err = next(&i, a); err == nil {
				o.copies, err = strconv.Atoi(v)
			}
		case "--no-border":
			o.layout.Border = false
		case "--rectify":
			rectify = true
		case "--enhance":
			enhance = true
		default:
			if strings.HasPrefix(a, "-") {
				return o, fmt.Errorf("未知参数 %s", a)
			}
			paths = append(paths, a)
		}
		if err != nil {
			return o, err
		}
	}
	if len(paths) == 0 {
		return o, fmt.Errorf("缺少发票文件")
	}
	for _, p := range paths {
		if !Supported(p) {
			return o, fmt.Errorf("不支持的文件：%s（只支持 PDF 与图片）", p)
		}
		in := Input{Path: p}
		if !IsPDF(p) {
			in.Rectify, in.Enhance = rectify, enhance
		}
		o.inputs = append(o.inputs, in)
	}
	return o, nil
}

func parseOrient(s string) (Orientation, error) {
	switch s {
	case "", "auto":
		return OrientAuto, nil
	case "portrait":
		return OrientPortrait, nil
	case "landscape":
		return OrientLandscape, nil
	}
	return OrientAuto, fmt.Errorf("无效的纸张方向 %q（auto/portrait/landscape）", s)
}

// runPrintCLI：给了 -o 就导出拼版 PDF，否则直接打印（--printer 缺省为系统默认打印机）。
func runPrintCLI(args []string) error {
	o, err := parsePrintArgs(args)
	if err != nil {
		return err
	}
	ctx := context.Background()
	if o.out != "" {
		res, err := Compose(ctx, o.inputs, o.layout, o.out)
		if err != nil {
			return err
		}
		fmt.Printf("已导出 %s：%d 页发票 → %d 张 A4\n", o.out, res.Pages, res.Sheets)
		return nil
	}
	res, err := ComposeAndPrint(ctx, o.inputs, o.layout, printing.Job{Printer: o.printer, Copies: o.copies})
	if err != nil {
		return err
	}
	fmt.Printf("已发送到打印机：%d 页发票 → %d 张 A4 × %d 份\n", res.Pages, res.Sheets, max(o.copies, 1))
	return nil
}

// runPrintersCLI 列出已安装的打印机。
func runPrintersCLI([]string) error {
	ps, err := printing.Printers()
	if err != nil {
		return err
	}
	if len(ps) == 0 {
		fmt.Println("没有找到打印机")
	}
	for _, p := range ps {
		line := p.Name
		if p.Default {
			line += "  [默认]"
		}
		if p.Problem != "" {
			line += "  (" + p.Problem + ")"
		}
		fmt.Println(line)
	}
	return nil
}

// 编译期保证页面实现文件注入接口（浮球拖放联动用）。
var _ registry.FileReceiver = (*page)(nil)
