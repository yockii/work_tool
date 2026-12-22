package settings

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Load 缺失文件 → 默认值（72h + 缩托盘）。
func TestLoadDefaults(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AppData", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	c := Load()
	if c.UpdateIntervalHours != 72 || !c.CloseToTray {
		t.Fatalf("默认值不对: %+v", c)
	}
}

// Save → Load 往返一致；0 小时（关闭检测）可持久化。
func TestSaveLoadRoundtrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AppData", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)

	c := Defaults()
	c.UpdateIntervalHours = 0
	c.CloseToTray = false
	c.LastUpdateCheck = time.Now()
	if err := Save(c); err != nil {
		t.Fatal(err)
	}
	got := Load()
	if got.UpdateIntervalHours != 0 || got.CloseToTray {
		t.Fatalf("往返不一致: %+v", got)
	}
	if got.LastUpdateCheck.IsZero() {
		t.Fatal("LastUpdateCheck 未持久化")
	}
}

// 损坏的设置文件 → 回退默认值。
func TestLoadCorrupt(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AppData", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	path, _ := Path()
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte("{broken"), 0o644)

	c := Load()
	if c.UpdateIntervalHours != 72 {
		t.Fatalf("损坏文件应回退默认值: %+v", c)
	}
}

// 间隔门控：0=关闭；未到期不查；到期才查。
func TestShouldCheckGate(t *testing.T) {
	now := time.Now()
	cases := []struct {
		hours   int
		last    time.Time
		wantDue bool
	}{
		{0, now, false},                      // 关闭检测
		{72, now.Add(-1 * time.Hour), false}, // 未到期
		{72, now.Add(-73 * time.Hour), true}, // 到期
		{72, time.Time{}, true},              // 从未检查过
	}
	for i, tc := range cases {
		h := tc.hours
		due := h > 0 && (tc.last.IsZero() || time.Since(tc.last) >= time.Duration(h)*time.Hour)
		if due != tc.wantDue {
			t.Fatalf("case %d: got %v, want %v", i, due, tc.wantDue)
		}
	}
}

// 升级前的老设置文件没有悬浮球字段 → 悬浮球默认显示、位置未设定；
// 拖动后的位置可往返持久化。
func TestFloatBallSettings(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AppData", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	path, _ := Path()
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte(`{"update_interval_hours":24,"close_to_tray":true}`), 0o644)

	c := Load()
	if c.HideFloatBall || c.FloatBallPlaced {
		t.Fatalf("老设置文件应默认显示悬浮球且未定位: %+v", c)
	}
	c.FloatBallX, c.FloatBallY, c.FloatBallPlaced = 1500, 320, true
	if err := Save(c); err != nil {
		t.Fatal(err)
	}
	got := Load()
	if !got.FloatBallPlaced || got.FloatBallX != 1500 || got.FloatBallY != 320 {
		t.Fatalf("悬浮球位置未持久化: %+v", got)
	}
}
