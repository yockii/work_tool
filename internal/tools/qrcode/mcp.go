// mcp.go 把二维码能力暴露为 MCP tools（与 GUI/CLI 同一 core 管线）。
package qrcode

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// RegisterMCP 把本工具的 MCP tools 注册到 server。
// 由 main 的 `mcp` 子命令（经 mcpsrv）调用。
func RegisterMCP(s *mcp.Server) {
	mcp.AddTool(s, &mcp.Tool{
		Name: "qrcode_generate",
		Description: "生成二维码 PNG 文件：text 为内容（文本/网址/连接串），" +
			"size 为输出边长像素（64–4096，默认 512），level 为容错 L/M/Q/H（默认 M）。" +
			"返回生成的 PNG 文件路径。",
	}, genHandler)

	mcp.AddTool(s, &mcp.Tool{
		Name: "qrcode_read",
		Description: "读取图片中的二维码内容。" +
			"若为数电发票二维码，自动解析出发票号码、金额、开票日期等字段。",
	}, readHandler)
}

// genHandler 的入参。
type genInput struct {
	Text   string `json:"text" jsonschema:"二维码内容（文本/网址/连接串）"`
	Size   int    `json:"size,omitempty" jsonschema:"输出边长像素（64–4096，默认 512）"`
	Level  string `json:"level,omitempty" jsonschema:"容错等级 L/M/Q/H（默认 M）"`
	Output string `json:"output,omitempty" jsonschema:"输出 PNG 文件路径（缺省写到临时目录）"`
}

func genHandler(ctx context.Context, req *mcp.CallToolRequest, input genInput) (*mcp.CallToolResult, any, error) {
	data, err := Generate(input.Text, parseSize(fmt.Sprint(input.Size)), levelNum(input.Level), 4)
	if err != nil {
		return nil, nil, err
	}
	out := input.Output
	if out == "" {
		dir := os.TempDir()
		out = filepath.Join(dir, fmt.Sprintf("qrcode-%x.png", hashOf(input.Text)))
	}
	if err := os.WriteFile(out, data, 0o644); err != nil {
		return nil, nil, err
	}
	return nil, struct {
		Path string `json:"path"`
		Size int    `json:"size"`
	}{Path: out, Size: len(data)}, nil
}

// readHandler 的入参。
type readInput struct {
	Path string `json:"path" jsonschema:"二维码图片文件的路径（png/jpg 等）"`
}

// readHandler 读取二维码；发票码自动解析结构化字段。
func readHandler(ctx context.Context, req *mcp.CallToolRequest, input readInput) (*mcp.CallToolResult, any, error) {
	content, err := Read(input.Path)
	if err != nil {
		return nil, nil, err
	}
	q := ParseInvoiceQR(content)
	if !q.IsInvoice {
		return nil, struct {
			Content string `json:"content"`
		}{Content: content}, nil
	}
	return nil, struct {
		IsInvoice bool   `json:"is_invoice"`
		Number    string `json:"number"`
		Kind      string `json:"kind"`
		Amount    string `json:"amount"`
		Date      string `json:"date"`
		Content   string `json:"content"`
	}{
		IsInvoice: true,
		Number:    q.Number,
		Kind:      q.KindName(),
		Amount:    q.Amount,
		Date:      q.DateFormatted(),
		Content:   content,
	}, nil
}

// hashOf 生成短哈希（临时文件命名用）。
func hashOf(s string) string {
	var h uint64 = 14695981039346656037
	for _, c := range s {
		h ^= uint64(c)
		h *= 1099511628211
	}
	return fmt.Sprintf("%x", h>>16)
}
