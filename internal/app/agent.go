package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"

	"github.com/yockii/work_tool/internal/buildinfo"
)

// agentPrompt 生成给 AI Agent 的接入说明：带本机真实的安装目录，
// 用户复制后直接粘贴给 Claude Code 等 Agent 即可完成接入。
// 不列具体工具：Agent 经 MCP 的工具列表与 skills 目录自行发现，工具增减时说明也不会过时。
func agentPrompt(dir string) string {
	mcpExe := filepath.Join(dir, "work-tool-mcp.exe")
	cmdJSON, _ := json.Marshal(mcpExe) // JSON 里的路径需要转义反斜杠
	var b strings.Builder
	fmt.Fprintf(&b, "我在本机装了「%s」，安装目录：%s\n", buildinfo.Name, dir)
	b.WriteString("请帮我把它接入为你可以调用的工具（具体有哪些工具，接入后从 MCP 与工具说明里发现）：\n\n")
	fmt.Fprintf(&b, "1. MCP 服务端（stdio）：%s\n", mcpExe)
	fmt.Fprintf(&b, "   - Claude Code：claude mcp add work-tool -- \"%s\"\n", mcpExe)
	fmt.Fprintf(&b, "   - 其它 MCP 宿主：{ \"mcpServers\": { \"work-tool\": { \"command\": %s } } }\n", cmdJSON)
	fmt.Fprintf(&b, "2. 工具说明（Agent Skills）：%s\n", filepath.Join(dir, "skills"))
	b.WriteString("   每个工具一个子目录、内含 SKILL.md，README.md 是总览；使用前请先读这些说明。\n")
	fmt.Fprintf(&b, "3. 命令行（可选）：%s，子命令见各 SKILL.md。\n", filepath.Join(dir, "work_tool.exe"))
	b.WriteString("\n应用会自动更新，更新后上述目录里的 exe 与说明也会随之刷新，无需重新配置。")
	return b.String()
}

// installDir 是应用所在目录（MCP 服务端与 skills 都物化在这里）。
func installDir() string {
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	return filepath.Dir(exe)
}

// agentCopiedFor 是「已复制」提示的显示时长。
const agentCopiedFor = 3 * time.Second

// copyAgentPrompt 把接入说明复制到剪贴板，并短暂显示提示。
func (a *App) copyAgentPrompt() {
	mygo.Clipboard.Write(transfer.TextData(agentPrompt(installDir())))
	a.agentCopiedAt = time.Now()
	time.AfterFunc(agentCopiedFor+50*time.Millisecond, a.launcher.Invalidate)
}

// agentCopied 报告是否仍在显示「已复制」提示。
func (a *App) agentCopied() bool {
	return !a.agentCopiedAt.IsZero() && time.Since(a.agentCopiedAt) < agentCopiedFor
}
