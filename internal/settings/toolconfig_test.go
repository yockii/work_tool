package settings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 应用用启动时读入的旧设置保存时，不能盖掉工具后来记住的选择。
func TestSaveAppKeepsToolConfig(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AppData", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	if p, err := Path(); err != nil || !strings.HasPrefix(p, dir) {
		t.Fatalf("测试没有隔离到临时目录: %s %v", p, err)
	}
	app := Load() // 应用启动
	if err := Update(func(c *Config) { c.BatchPrinter = "EPSON" }); err != nil {
		t.Fatal(err)
	}
	app.FloatBallX = 7 // 拖动悬浮球
	if err := SaveApp(app); err != nil {
		t.Fatal(err)
	}
	if c := Load(); c.BatchPrinter != "EPSON" || c.FloatBallX != 7 {
		t.Errorf("保存后 = %+v", c)
	}
	p, _ := Path()
	data, err := os.ReadFile(filepath.Clean(p))
	if err != nil || !strings.Contains(string(data), "\n  \"batch_printer\": \"EPSON\"") {
		t.Errorf("工具设置应平铺，与旧版文件兼容: %s %v", data, err)
	}
}
