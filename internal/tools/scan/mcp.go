package scan

import (
	"context"
	"errors"
	"runtime"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yockii/work_tool/internal/scanner"
)

// RegisterMCP 注册扫描相关的 MCP 工具（目前仅 Windows）。
func RegisterMCP(s *mcp.Server) {
	if runtime.GOOS != "windows" {
		return
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "scanner_list",
		Description: "列出本机可用的扫描仪及能力（平板/进纸器、分辨率、色彩、最大幅面、是否双面）。",
	}, listHandler)
	mcp.AddTool(s, &mcp.Tool{
		Name: "scan_document",
		Description: "控制扫描仪实际扫描并保存为 PDF 或图片。会启动真实设备：只在用户明确要求扫描、并已放好纸时调用。" +
			"flatbed 扫玻璃板上的一页；feeder 扫完进纸器里的所有纸。同名文件不覆盖，会另取名字。",
	}, scanHandler)
}

type listInput struct{}

type deviceOut struct {
	Name         string   `json:"name"`
	Capabilities []string `json:"capabilities"`
	Error        string   `json:"error,omitempty"`
}

type listOutput struct {
	Scanners []deviceOut `json:"scanners"`
}

func listHandler(ctx context.Context, req *mcp.CallToolRequest, in listInput) (*mcp.CallToolResult, listOutput, error) {
	out := listOutput{Scanners: []deviceOut{}}
	list, err := scanner.Devices()
	if err != nil {
		return nil, out, err
	}
	for _, d := range list {
		o := deviceOut{Name: d.Name, Capabilities: []string{}}
		if c, err := scanner.Query(d.ID); err != nil {
			o.Error = err.Error()
		} else {
			o.Capabilities = describe(c)
		}
		out.Scanners = append(out.Scanners, o)
	}
	return nil, out, nil
}

type scanInput struct {
	Output  string `json:"output" jsonschema:"输出文件路径，按扩展名决定格式：.pdf 合成一个文件；.png/.jpg 每页一张"`
	Scanner string `json:"scanner,omitempty" jsonschema:"扫描仪名称（可只写一部分）；缺省用第一台"`
	Source  string `json:"source,omitempty" jsonschema:"flatbed（默认，平板）或 feeder（进纸器）"`
	Duplex  bool   `json:"duplex,omitempty" jsonschema:"双面，仅进纸器"`
	Color   string `json:"color,omitempty" jsonschema:"color（默认）/ gray / bw"`
	DPI     int    `json:"dpi,omitempty" jsonschema:"分辨率，缺省 300"`
	Paper   string `json:"paper,omitempty" jsonschema:"幅面：A4（默认）、A3、A5、B5、Letter，或 max（扫描仪最大幅面）"`
	Enhance bool   `json:"enhance,omitempty" jsonschema:"压白：去灰底与背面透字"`
}

type scanOutput struct {
	Scanner string   `json:"scanner"`
	Pages   int      `json:"pages"`
	Files   []string `json:"files"`
}

func scanHandler(ctx context.Context, req *mcp.CallToolRequest, in scanInput) (*mcp.CallToolResult, scanOutput, error) {
	out := scanOutput{Files: []string{}}
	if in.Output == "" {
		return nil, out, errors.New("请给出 output 输出文件路径")
	}
	j := job{device: in.Scanner, out: in.Output, enhance: in.Enhance}
	var err error
	if j.opts.Source, err = parseSource(in.Source); err != nil {
		return nil, out, err
	}
	if j.opts.Color, err = parseColor(in.Color); err != nil {
		return nil, out, err
	}
	if in.Duplex && j.opts.Source != scanner.Feeder {
		return nil, out, errors.New("双面扫描要用进纸器（source=feeder）")
	}
	j.opts.Duplex, j.opts.DPI = in.Duplex, in.DPI
	paper := in.Paper
	if paper == "" {
		paper = "A4"
	}
	if j.opts.W, j.opts.H, err = paperSize(paper); err != nil {
		return nil, out, err
	}
	dev, n, files, err := j.run(ctx, nil)
	if err != nil {
		return nil, out, err
	}
	return nil, scanOutput{Scanner: dev, Pages: n, Files: files}, nil
}
