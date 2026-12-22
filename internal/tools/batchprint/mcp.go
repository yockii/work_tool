// mcp.go 把批量打印能力暴露为 MCP tools（与 GUI/CLI 同一管线）。
package batchprint

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yockii/work_tool/internal/printing"
)

// RegisterMCP 把本工具的 MCP tools 注册到 server。
func RegisterMCP(s *mcp.Server) {
	mcp.AddTool(s, &mcp.Tool{
		Name: "batch_print",
		Description: "批量打印：PDF、图片、Word、Excel、PPT 可混合，按顺序发送到打印机。每个文件可设页码范围与多条打印方案" +
			"（如 3 份 A3 彩色 + 2 份 A4 黑白双面）。Word/Excel/PPT 由本机 Office/WPS/LibreOffice 在后台转成 PDF。" +
			"每条方案可用 worksheets 只打 Excel 的某几张工作表。dry_run=true 时只检查并返回每个文件的页数、工作表与预计用纸，不打印。打印机名可用 invoice_printers 查询。",
	}, batchPrintHandler)
	mcp.AddTool(s, &mcp.Tool{
		Name: "office_to_pdf",
		Description: "把 Word/Excel/PPT（含 WPS 的 wps/et/dps 与 OpenDocument 格式）转成 PDF：借用本机的 Office、WPS 或 " +
			"LibreOffice 在后台转换，Excel 按各表自己的页面设置与打印区域。返回输出路径与所用软件。",
	}, officeToPDFHandler)
}

type schemeIn struct {
	Copies  int    `json:"copies,omitempty" jsonschema:"份数（默认 1）"`
	Paper   string `json:"paper,omitempty" jsonschema:"纸张：A4（默认）、A3、A5、B5、Letter"`
	Color   string `json:"color,omitempty" jsonschema:"color（默认，彩色）或 mono（黑白）"`
	Sides   string `json:"sides,omitempty" jsonschema:"one（默认，单面）、long（双面长边翻转）、short（双面短边翻转）"`
	Printer string `json:"printer,omitempty" jsonschema:"这条方案用的打印机；缺省用顶层 printer"`

	Worksheets []string `json:"worksheets,omitempty" jsonschema:"只打 Excel 里的这几张工作表（表名）；缺省全部。表名可先用 dry_run 查看"`
}

type fileIn struct {
	Path    string     `json:"path" jsonschema:"文件路径：PDF、图片、Word、Excel、PPT"`
	Pages   string     `json:"pages,omitempty" jsonschema:"页码范围，如 1-3,5；缺省全部。Excel 的页码按整个文件编号，与 worksheets 同时给时取交集"`
	Schemes []schemeIn `json:"schemes,omitempty" jsonschema:"打印方案；缺省用顶层 schemes，再缺省为 1 份 A4 彩色单面"`
}

type batchPrintInput struct {
	Files   []fileIn   `json:"files" jsonschema:"要打印的文件，按顺序打印"`
	Schemes []schemeIn `json:"schemes,omitempty" jsonschema:"全部文件共用的打印方案（文件自己给了 schemes 时以文件的为准）"`
	Orient  string     `json:"orient,omitempty" jsonschema:"纸张方向：auto（默认，每页按形状）/ portrait / landscape"`
	Scale   string     `json:"scale,omitempty" jsonschema:"缩放：fit（默认，适合纸张）/ shrink（缩小过大页面）/ actual（实际大小）"`
	Printer string     `json:"printer,omitempty" jsonschema:"打印机名（缺省为系统默认打印机）"`
	DryRun  bool       `json:"dry_run,omitempty" jsonschema:"只检查，不打印"`
}

type fileResult struct {
	Path    string   `json:"path"`
	Pages   int      `json:"pages"`
	Sheets  int      `json:"paper_sheets"` // 预计用纸张数
	Schemes []string `json:"schemes"`
	Printed bool     `json:"printed"`
	Error   string   `json:"error,omitempty"`

	Worksheets []Worksheet `json:"worksheets,omitempty"` // Excel 的各张工作表及其页
}

type batchPrintOutput struct {
	Files []fileResult `json:"files"`
}

func (s schemeIn) build() (Scheme, error) {
	paper, color, sides := s.Paper, s.Color, s.Sides
	if paper == "" {
		paper = "A4"
	}
	sc, err := ParseScheme(fmt.Sprintf("%d:%s:%s:%s", max(s.Copies, 1), paper, color, sides))
	sc.Printer, sc.Worksheets = s.Printer, s.Worksheets
	return sc, err
}

func buildSchemes(in []schemeIn) ([]Scheme, error) {
	var out []Scheme
	for _, s := range in {
		sc, err := s.build()
		if err != nil {
			return nil, err
		}
		out = append(out, sc)
	}
	return out, nil
}

func batchPrintHandler(ctx context.Context, req *mcp.CallToolRequest, in batchPrintInput) (*mcp.CallToolResult, batchPrintOutput, error) {
	out := batchPrintOutput{Files: []fileResult{}}
	if len(in.Files) == 0 {
		return nil, out, errNoFiles
	}
	common, err := buildSchemes(in.Schemes)
	if err != nil {
		return nil, out, err
	}
	if len(common) == 0 {
		common = []Scheme{DefaultScheme()}
	}
	orient, err := parseOrient(in.Orient)
	if err != nil {
		return nil, out, err
	}
	scale, err := parseScale(in.Scale)
	if err != nil {
		return nil, out, err
	}
	for _, f := range in.Files {
		res := fileResult{Path: f.Path}
		d := Doc{Path: f.Path, Pages: f.Pages, Orient: orient, Scale: scale, Schemes: common}
		if own, err := buildSchemes(f.Schemes); err != nil {
			res.Error = err.Error()
			out.Files = append(out.Files, res)
			continue
		} else if len(own) > 0 {
			d.Schemes = own
		}
		for _, s := range d.Schemes {
			res.Schemes = append(res.Schemes, s.String())
		}
		prep, err := Prepare(ctx, f.Path)
		res.Pages, res.Worksheets = prep.Count, prep.Worksheets
		if err == nil {
			_, err = Jobs(d, prep, in.Printer)
		}
		if err == nil {
			res.Sheets = Sheets(d, prep)
			if !in.DryRun {
				err = printPrepared(ctx, d, prep, in.Printer, nil)
				res.Printed = err == nil
			}
		}
		if err != nil {
			res.Error = err.Error()
		}
		out.Files = append(out.Files, res)
	}
	return nil, out, nil
}

type officeToPDFInput struct {
	Path   string `json:"path" jsonschema:"Word/Excel/PPT 文件路径"`
	Output string `json:"output,omitempty" jsonschema:"输出 PDF 路径（缺省与原文件同目录同名 .pdf）"`
}

type officeToPDFOutput struct {
	Output string `json:"output"`
	Pages  int    `json:"pages"`
	Engine string `json:"engine"`
}

func officeToPDFHandler(ctx context.Context, req *mcp.CallToolRequest, in officeToPDFInput) (*mcp.CallToolResult, officeToPDFOutput, error) {
	if _, err := os.Stat(in.Path); err != nil {
		return nil, officeToPDFOutput{}, err
	}
	out := in.Output
	if out != "" && !strings.EqualFold(filepath.Ext(out), ".pdf") {
		out += ".pdf"
	}
	pdf, engine, err := officeToPDF(ctx, in.Path, out)
	if err != nil {
		return nil, officeToPDFOutput{}, err
	}
	n, _ := printing.PageCount(pdf)
	return nil, officeToPDFOutput{Output: pdf, Pages: n, Engine: engine}, nil
}
