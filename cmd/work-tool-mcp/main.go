// work-tool-mcp 是工具箱的 MCP 服务端（控制台子系统，stdio 传输）。
// AI Agent 宿主以子进程拉起本程序：command = work-tool-mcp.exe（无参数）。
// 启动时同时把全部工具的 SKILL.md 物化到 exe 旁的 skills/ 目录。
package main

import (
	"context"
	"log"
	"os"
	"path/filepath"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yockii/work_tool/internal/buildinfo"
	"github.com/yockii/work_tool/internal/mcpsrv"
	"github.com/yockii/work_tool/internal/registry"
)

func main() {
	// 物化 skills 到 exe 旁：Agent 扫描安装目录即可发现
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Join(filepath.Dir(exe), "skills")
		if err := registry.SyncSkills(dir, buildinfo.Name, buildinfo.Version); err != nil {
			log.Println("skills 同步失败:", err)
		}
	}

	if err := mcpsrv.New().Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Fatal(err)
	}
}
