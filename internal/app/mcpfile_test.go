package app

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// 作为被占用的 MCP 程序运行：与真实的一样，stdin 断开才退出。
func TestMCPHelper(t *testing.T) {
	if os.Getenv("WORK_TOOL_MCP_HELPER") == "" {
		t.Skip("仅供 TestInstallMCPInUse 启动")
	}
	os.Stdout.WriteString("ready")
	io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

func listMCP(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func wantMCP(t *testing.T, dir, want string) {
	t.Helper()
	if got, err := os.ReadFile(filepath.Join(dir, mcpExeName)); err != nil || string(got) != want {
		t.Fatalf("MCP 程序内容不对：%d 字节 %v", len(got), err)
	}
}

func TestInstallMCP(t *testing.T) {
	dir := t.TempDir()
	for _, v := range []string{"v1", "v1", "v2"} { // 新装、无变化、更新
		if err := installMCP(dir, []byte(v)); err != nil {
			t.Fatal(err)
		}
		wantMCP(t, dir, v)
		if n := listMCP(t, dir); len(n) != 1 {
			t.Fatalf("不应留下多余文件: %v", n)
		}
	}
}

// Agent 正在使用旧程序时也能换上新版，旧进程不断；Agent 退出后旧文件被清掉。
func TestInstallMCPInUse(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	old, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := installMCP(dir, old); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(dir, mcpExeName), "-test.run=^TestMCPHelper$")
	cmd.Env = append(os.Environ(), "WORK_TOOL_MCP_HELPER=1")
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	if _, err := io.ReadFull(out, make([]byte, len("ready"))); err != nil {
		t.Fatal(err)
	}

	for _, v := range []string{"v2", "v3"} { // Agent 一直开着，连更两版
		if err := installMCP(dir, []byte(v)); err != nil {
			t.Fatal(err)
		}
		wantMCP(t, dir, v)
	}
	in.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatalf("旧进程应不受影响、正常退出: %v", err)
	}
	if err := installMCP(dir, []byte("v3")); err != nil {
		t.Fatal(err)
	}
	if n := listMCP(t, dir); len(n) != 1 {
		t.Errorf("旧文件应已清掉: %v", n)
	}
}
