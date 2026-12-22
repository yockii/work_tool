package app

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/yockii/work_tool/internal/registry"
)

// 接入说明带本机真实目录；给其它宿主的 JSON 片段必须是合法 JSON（Windows 路径的反斜杠要转义）。
func TestAgentPrompt(t *testing.T) {
	dir := `C:\Program Files\办公小工具箱`
	tools := []registry.Tool{{ID: "img2pdf", Name: "图片转 PDF"}, {ID: "qrcode", Name: "二维码"}}
	s := agentPrompt(dir, tools)
	mcpExe := filepath.Join(dir, "work-tool-mcp.exe")
	for _, want := range []string{dir, mcpExe, `claude mcp add work-tool -- "` + mcpExe + `"`,
		filepath.Join(dir, "skills"), "图片转 PDF、二维码", "img2pdf、qrcode"} {
		if !strings.Contains(s, want) {
			t.Errorf("缺少 %q\n%s", want, s)
		}
	}
	js := regexp.MustCompile(`\{ "mcpServers".*\}`).FindString(s)
	var cfg struct {
		MCPServers map[string]struct{ Command string } `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(js), &cfg); err != nil {
		t.Fatalf("JSON 片段不合法: %v\n%s", err, js)
	}
	if got := cfg.MCPServers["work-tool"].Command; got != mcpExe {
		t.Errorf("command = %q", got)
	}
}
