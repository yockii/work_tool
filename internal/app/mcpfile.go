package app

import (
	_ "embed"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

//go:embed assets/work-tool-mcp.exe
var mcpServerExe []byte

const mcpExeName = "work-tool-mcp.exe"

// MaterializeMCP 把内置的 MCP 服务端 exe 写到 dir（见 AgentDir）：
// 文件缺失或内容变化时写入（幂等）。嵌入的是 CI 打包时放置的
// 对应平台 MCP exe；本地开发构建嵌的是占位说明（非 PE 文件），跳过不写。
func MaterializeMCP(dir string) {
	if len(mcpServerExe) < 1<<20 {
		return
	}
	if err := installMCP(dir, mcpServerExe); err != nil {
		log.Println("MCP 服务端更新失败:", err)
	}
}

// installMCP 写入 MCP 程序。Agent 开着时旧程序正在运行，Windows 不许覆盖或删除它，
// 但允许改名：把旧文件改名让开再放新文件，正在用的 Agent 不受影响，重新连接后就是
// 新版。让开的旧文件在以后启动时清掉。
func installMCP(dir string, data []byte) error {
	removeOldMCP(dir)
	path := filepath.Join(dir, mcpExeName)
	if cur, err := os.ReadFile(path); err == nil && string(cur) == string(data) {
		return nil
	}
	tmp, err := writeTemp(dir, data) // 先写全再换上，中途失败不影响旧文件
	if err != nil {
		return err
	}
	defer os.Remove(tmp) // 换上后已不存在
	if os.Rename(tmp, path) == nil {
		return nil // 没有在用
	}
	aside := path + ".old-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := os.Rename(path, aside); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return errors.Join(err, os.Rename(aside, path)) // 放回旧文件，不能让程序缺失
	}
	return nil
}

func writeTemp(dir string, data []byte) (string, error) {
	f, err := os.CreateTemp(dir, mcpExeName+".new-*")
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Chmod(0o755), f.Close()); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// removeOldMCP 清掉以前让开的旧文件；还在运行的删不掉，留到下次。
func removeOldMCP(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), mcpExeName+".old-") {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}
