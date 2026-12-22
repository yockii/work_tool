// Package batchprint 提供批量打印工具：PDF、图片、Word、Excel、PPT 混在一起，
// 每个文件可设页码范围与多条打印方案（份数 × 纸张 × 彩色/黑白 × 单双面 × 打印机），一次打完。
// Word/Excel/PPT 借用本机的 Office、WPS 或 LibreOffice 在后台转成 PDF（见 internal/officeconv）。
//
// 本文件只负责注册（GUI 入口卡片 / SKILL / CLI 子命令）；管线在 core.go，
// 界面在 gui.go，MCP 工具在 mcp.go。
package batchprint

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/officeconv"
	"github.com/yockii/work_tool/internal/printing"
	"github.com/yockii/work_tool/internal/registry"
)

var (
	iconClose = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M18 6 6 18"/><path d="m6 6 12 12"/></svg>`))
	iconTool  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M14 2H7a2 2 0 0 0-2 2v4"/><path d="M14 2v5h5"/><path d="M19 7v1"/><path d="M6 13V9h12v4"/><path d="M6 19H4a2 2 0 0 1-2-2v-2a2 2 0 0 1 2-2h16a2 2 0 0 1 2 2v2a2 2 0 0 1-2 2h-2"/><rect x="6" y="16" width="12" height="6" rx="1"/></svg>`))
)

//go:embed skill.md
var skillMarkdown string

func init() {
	registry.Register(registry.Tool{
		Meta: registry.Meta{
			ID:     "batchprint",
			Name:   "批量打印",
			Desc:   "PDF、图片、Word、Excel 混在一起一次打完，可设页码与多种打印方案",
			Accent: ui.Hex("#0EA5E9"),
			Order:  30,
			Icon:   iconTool,
		},
		NewPage: func() registry.Page { return newPage() },
		SkillMD: skillMarkdown,
		CLI: []registry.CLICommand{
			{
				Name: "batch-print",
				Usage: "batch-print 文件... [--scheme 份数:纸张:彩色|黑白[:单面|长边|短边[:打印机]]]... [--pages 1-3,5] " +
					"[--orient auto|portrait|landscape] [--scale fit|shrink|actual] [--printer 名称] [--dry-run]",
				Run: runBatchPrintCLI,
			},
			{
				Name:  "office-to-pdf",
				Usage: "office-to-pdf 文档.docx|.xlsx|.pptx [-o 输出.pdf]",
				Run:   runOfficeToPDFCLI,
			},
		},
	})
}

// cliOptions 是 batch-print 子命令解析后的参数。
type cliOptions struct {
	docs    []Doc
	printer string
	dryRun  bool
}

// parseBatchArgs 手写解析：文件与开关可任意穿插；--scheme 可重复，作用于全部文件。
func parseBatchArgs(args []string) (cliOptions, error) {
	var o cliOptions
	var paths []string
	var schemes []Scheme
	pages := ""
	orient, scale := printing.OrientAuto, printing.ScaleFit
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
		case "--scheme":
			if v, err = next(&i, a); err == nil {
				var s Scheme
				if s, err = ParseScheme(v); err == nil {
					schemes = append(schemes, s)
				}
			}
		case "--pages":
			pages, err = next(&i, a)
		case "--printer":
			o.printer, err = next(&i, a)
		case "--orient":
			if v, err = next(&i, a); err == nil {
				orient, err = parseOrient(v)
			}
		case "--scale":
			if v, err = next(&i, a); err == nil {
				scale, err = parseScale(v)
			}
		case "--dry-run":
			o.dryRun = true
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
		return o, errNoFiles
	}
	if len(schemes) == 0 {
		schemes = []Scheme{DefaultScheme()}
	}
	for _, p := range paths {
		if !Supported(p) {
			return o, fmt.Errorf("不支持的文件：%s", p)
		}
		o.docs = append(o.docs, Doc{Path: p, Pages: pages, Orient: orient, Scale: scale, Schemes: schemes})
	}
	return o, nil
}

func parseOrient(s string) (printing.Orientation, error) {
	switch strings.ToLower(s) {
	case "", "auto", "自动":
		return printing.OrientAuto, nil
	case "portrait", "纵向":
		return printing.OrientPortrait, nil
	case "landscape", "横向":
		return printing.OrientLandscape, nil
	}
	return printing.OrientAuto, fmt.Errorf("无效的纸张方向 %q（auto/portrait/landscape）", s)
}

func parseScale(s string) (printing.Scale, error) {
	switch strings.ToLower(s) {
	case "", "fit", "适合纸张":
		return printing.ScaleFit, nil
	case "shrink", "缩小过大页面":
		return printing.ScaleShrink, nil
	case "actual", "实际大小":
		return printing.ScaleActual, nil
	}
	return printing.ScaleFit, fmt.Errorf("无效的缩放 %q（fit/shrink/actual）", s)
}

// runBatchPrintCLI 依次准备并打印每个文件；--dry-run 只准备并列出将要打印的内容。
func runBatchPrintCLI(args []string) error {
	o, err := parseBatchArgs(args)
	if err != nil {
		return err
	}
	ctx := context.Background()
	failed := 0
	for _, d := range o.docs {
		prep, err := Prepare(ctx, d.Path)
		if err == nil {
			_, err = Jobs(d, prep, o.printer) // 先校验页码范围与工作表
		}
		if err != nil {
			fmt.Printf("✗ %s：%v\n", filepath.Base(d.Path), err)
			failed++
			continue
		}
		plan := make([]string, len(d.Schemes))
		for i, s := range d.Schemes {
			plan[i] = s.String()
		}
		if o.dryRun {
			fmt.Printf("· %s：%d 页，%s，约 %d 张纸\n", filepath.Base(d.Path), prep.Count, strings.Join(plan, " + "), Sheets(d, prep))
			if len(prep.Worksheets) > 1 {
				for _, w := range prep.Worksheets {
					fmt.Printf("    工作表「%s」：%s\n", w.Name, w.PagesLabel())
				}
			}
			continue
		}
		if err := printPrepared(ctx, d, prep, o.printer, nil); err != nil {
			fmt.Printf("✗ %s：%v\n", filepath.Base(d.Path), err)
			failed++
			continue
		}
		fmt.Printf("✓ %s：%s\n", filepath.Base(d.Path), strings.Join(plan, " + "))
	}
	if failed > 0 {
		return fmt.Errorf("%d 个文件没有打印", failed)
	}
	return nil
}

// runOfficeToPDFCLI 把一个办公文档转成 PDF。
func runOfficeToPDFCLI(args []string) error {
	var src, out string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-o" || a == "--output":
			if i+1 >= len(args) {
				return fmt.Errorf("%s 缺少参数", a)
			}
			i++
			out = args[i]
		case strings.HasPrefix(a, "-"):
			return fmt.Errorf("未知参数 %s", a)
		case src != "":
			return fmt.Errorf("一次只转换一个文件")
		default:
			src = a
		}
	}
	if src == "" {
		return fmt.Errorf("缺少要转换的文档")
	}
	pdf, engine, err := officeToPDF(context.Background(), src, out)
	if err != nil {
		return err
	}
	fmt.Printf("已转换（%s）：%s\n", engine, pdf)
	return nil
}

// officeToPDF 转换办公文档并写到 out（空=与原文件同目录同名 .pdf）。
func officeToPDF(ctx context.Context, src, out string) (string, string, error) {
	cached, engine, err := officeconv.ToPDF(ctx, src)
	if err != nil {
		return "", "", err
	}
	if out == "" {
		out = strings.TrimSuffix(src, filepath.Ext(src)) + ".pdf"
	}
	if !strings.EqualFold(filepath.Ext(out), ".pdf") {
		out += ".pdf"
	}
	data, err := os.ReadFile(cached)
	if err != nil {
		return "", "", err
	}
	if err := os.WriteFile(out, data, 0o644); err != nil {
		return "", "", err
	}
	return out, engine, nil
}

// 编译期保证页面实现文件注入接口（浮球拖放联动用）。
var _ registry.FileReceiver = (*page)(nil)
