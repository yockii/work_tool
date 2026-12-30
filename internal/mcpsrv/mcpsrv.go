// Package mcpsrv 装配工具箱的 MCP 服务端：
// 聚合全部工具注册的 MCP tools，以 stdio 传输供 AI Agent 宿主拉起。
package mcpsrv

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yockii/work_tool/internal/buildinfo"
	"github.com/yockii/work_tool/internal/tools/batchprint"
	"github.com/yockii/work_tool/internal/tools/docformat"
	"github.com/yockii/work_tool/internal/tools/img2pdf"
	"github.com/yockii/work_tool/internal/tools/invoiceprint"
	"github.com/yockii/work_tool/internal/tools/qrcode"
	"github.com/yockii/work_tool/internal/tools/scan"
	"github.com/yockii/work_tool/internal/tools/screenshot"
)

// New 创建装配好全部工具的 MCP server。
// 调用方以 server.Run(ctx, &mcp.StdioTransport{}) 启动（控制台子系统 exe）。
func New() *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{
		Name:    buildinfo.Slug,
		Version: buildinfo.Version,
	}, nil)

	// 各工具的 MCP 注册（新增工具在此追加一行）
	img2pdf.RegisterMCP(server)
	qrcode.RegisterMCP(server)
	invoiceprint.RegisterMCP(server)
	batchprint.RegisterMCP(server)
	scan.RegisterMCP(server)
	screenshot.RegisterMCP(server)
	docformat.RegisterMCP(server)

	return server
}
