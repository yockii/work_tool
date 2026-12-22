package qrcode

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestMCPStyledGenerate in-memory 冒烟：qrcode_generate 带样式参数，
// 产出的图片须能被 Read 读回（美化不可破坏可扫性）。
func TestMCPStyledGenerate(t *testing.T) {
	ctx := context.Background()
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	RegisterMCP(server)
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "0"}, nil).
		Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	out := filepath.Join(t.TempDir(), "styled.png")
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name: "qrcode_generate",
		Arguments: map[string]any{
			"text": "mcp-styled", "size": 512,
			"fg": "#143CA0", "dots": true, "output": out,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("qrcode_generate 失败: %v", res.Content)
	}
	if _, err := os.Stat(out); err != nil {
		t.Fatalf("未产出 PNG: %v", err)
	}
	content, err := Read(out)
	if err != nil {
		t.Fatalf("样式化二维码不可读: %v", err)
	}
	if content != "mcp-styled" {
		t.Fatalf("内容不一致: %s", content)
	}

	// 非法颜色须报错
	res, err = cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "qrcode_generate",
		Arguments: map[string]any{"text": "x", "fg": "not-a-color"},
	})
	if err != nil {
		return // 客户端层报错也算通过
	}
	if !res.IsError {
		t.Fatal("非法颜色应返回错误")
	}
}
