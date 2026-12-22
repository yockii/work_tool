// mcp.go 把发票打印能力暴露为 MCP tools（与 GUI/CLI 同一管线）。
package invoiceprint

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yockii/work_tool/internal/printing"
)

// RegisterMCP 把本工具的 MCP tools 注册到 server。
func RegisterMCP(s *mcp.Server) {
	mcp.AddTool(s, &mcp.Tool{
		Name: "invoice_compose",
		Description: "把发票（PDF 电子发票与发票照片/扫描件，可混合）按版式拼到 A4 上，导出拼版 PDF。" +
			"per_page 每张纸 1/2/4 张（默认 2，上下两张），orient 纸张方向 auto/portrait/landscape（默认 auto：跟随发票形状），" +
			"rectify/enhance 对图片发票做拍照矫正/背景压白。返回输出路径与页数、纸张数。",
	}, composeHandler)
	mcp.AddTool(s, &mcp.Tool{
		Name: "invoice_print",
		Description: "把发票拼版后直接发送到打印机（参数同 invoice_compose，另有 printer 打印机名，缺省为系统默认；copies 份数）。" +
			"打印机名可先用 invoice_printers 查询。",
	}, printHandler)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "invoice_printers",
		Description: "列出本机已安装的打印机：名称、是否系统默认、当前问题（脱机/缺纸等）。",
	}, printersHandler)
}

type layoutInput struct {
	Files    []string `json:"files" jsonschema:"发票文件路径（PDF 或图片），按顺序拼版"`
	PerPage  int      `json:"per_page,omitempty" jsonschema:"每张纸放几页发票：1、2、4（默认 2）"`
	Orient   string   `json:"orient,omitempty" jsonschema:"纸张方向：auto（默认，跟随发票形状）/ portrait / landscape"`
	MarginMM float64  `json:"margin_mm,omitempty" jsonschema:"每格留白毫米（默认 5）"`
	NoBorder bool     `json:"no_border,omitempty" jsonschema:"不画裁切框线"`
	Rectify  bool     `json:"rectify,omitempty" jsonschema:"对图片发票做拍照矫正（透视拉正、裁掉背景）"`
	Enhance  bool     `json:"enhance,omitempty" jsonschema:"对图片发票做背景压白"`
}

func (in layoutInput) build() ([]Input, Layout, error) {
	if len(in.Files) == 0 {
		return nil, Layout{}, fmt.Errorf("files 不能为空")
	}
	l := DefaultLayout()
	if in.PerPage != 0 {
		l.PerPage = in.PerPage
	}
	if in.MarginMM != 0 {
		l.MarginMM = in.MarginMM
	}
	l.Border = !in.NoBorder
	o, err := parseOrient(in.Orient)
	if err != nil {
		return nil, l, err
	}
	l.Orient = o
	var inputs []Input
	for _, f := range in.Files {
		if !Supported(f) {
			return nil, l, fmt.Errorf("不支持的文件：%s（只支持 PDF 与图片）", f)
		}
		if _, err := os.Stat(f); err != nil {
			return nil, l, err
		}
		it := Input{Path: f}
		if !IsPDF(f) {
			it.Rectify, it.Enhance = in.Rectify, in.Enhance
		}
		inputs = append(inputs, it)
	}
	return inputs, l, nil
}

type composeInput struct {
	layoutInput
	Output string `json:"output,omitempty" jsonschema:"输出 PDF 路径（缺省写到临时目录）"`
}

type composeOutput struct {
	Output string `json:"output"`
	Pages  int    `json:"pages"`
	Sheets int    `json:"sheets"`
}

func composeHandler(ctx context.Context, req *mcp.CallToolRequest, in composeInput) (*mcp.CallToolResult, composeOutput, error) {
	inputs, l, err := in.build()
	if err != nil {
		return nil, composeOutput{}, err
	}
	out := in.Output
	if out == "" {
		out = filepath.Join(os.TempDir(), fmt.Sprintf("发票拼版-%s.pdf", time.Now().Format("20060102-150405")))
	}
	if !strings.EqualFold(filepath.Ext(out), ".pdf") {
		out += ".pdf"
	}
	res, err := Compose(ctx, inputs, l, out)
	if err != nil {
		return nil, composeOutput{}, err
	}
	return nil, composeOutput{Output: out, Pages: res.Pages, Sheets: res.Sheets}, nil
}

type printInput struct {
	layoutInput
	Printer string `json:"printer,omitempty" jsonschema:"打印机名（缺省为系统默认打印机）"`
	Copies  int    `json:"copies,omitempty" jsonschema:"份数（默认 1）"`
}

type printOutput struct {
	Pages  int `json:"pages"`
	Sheets int `json:"sheets"`
	Copies int `json:"copies"`
}

func printHandler(ctx context.Context, req *mcp.CallToolRequest, in printInput) (*mcp.CallToolResult, printOutput, error) {
	inputs, l, err := in.build()
	if err != nil {
		return nil, printOutput{}, err
	}
	copies := max(in.Copies, 1)
	res, err := ComposeAndPrint(ctx, inputs, l, printing.Job{Printer: in.Printer, Copies: copies})
	if err != nil {
		return nil, printOutput{}, err
	}
	return nil, printOutput{Pages: res.Pages, Sheets: res.Sheets, Copies: copies}, nil
}

type printersOutput struct {
	Printers []printerOut `json:"printers"`
}

type printerOut struct {
	Name    string `json:"name"`
	Default bool   `json:"default"`
	Problem string `json:"problem,omitempty"`
}

func printersHandler(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, printersOutput, error) {
	ps, err := printing.Printers()
	if err != nil {
		return nil, printersOutput{}, err
	}
	out := printersOutput{Printers: []printerOut{}}
	for _, p := range ps {
		out.Printers = append(out.Printers, printerOut{Name: p.Name, Default: p.Default, Problem: p.Problem})
	}
	return nil, out, nil
}
