package app

import (
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/appearance"
)

func TestUpdateLabel(t *testing.T) {
	a := &App{}
	if got := a.updateLabel("检查更新"); got != "检查更新" {
		t.Errorf("无新版本: %q", got)
	}
	a.updating = true
	if got := a.updateLabel("检查更新"); got != "检查中…" {
		t.Errorf("检查中: %q", got)
	}
	a.update = &mygo.Update{Version: "9.9.9"}
	if got := a.updateLabel("检查更新"); got != "下载中…" {
		t.Errorf("下载中: %q", got)
	}
	a.updating = false
	if got := a.updateLabel("检查更新"); got != "安装 v9.9.9 并重启" {
		t.Errorf("有新版本: %q", got)
	}
}

// 设置窗口发现新版本后，按钮应变成「安装并重启」（以前只能检查、不能安装）。
func TestSettingsInstallButton(t *testing.T) {
	appearance.Headless()
	a := &App{}
	sw := &settingsWindow{app: a}
	sw.syncFromApp()
	tt := ui.NewTester(sw.view, 480, 2000)
	if _, ok := tt.Find("立即检查更新"); !ok {
		t.Fatal("无新版本时应显示「立即检查更新」")
	}
	a.update = &mygo.Update{Version: "9.9.9"}
	tt.Frame()
	if _, ok := tt.Find("安装 v9.9.9 并重启"); !ok {
		t.Fatal("有新版本时设置窗口应提供「安装并重启」")
	}
	if _, ok := tt.Find("立即检查更新"); ok {
		t.Error("有新版本时不应再显示「立即检查更新」")
	}
}

// 更新进度窗口各阶段的文字与进度：下载（已知/未知大小）→ 安装 → 重启；失败给出原因与重试。
func TestUpdateWindowStages(t *testing.T) {
	appearance.Headless()
	uw := &updateWindow{app: &App{}, version: "9.9.9"}
	tt := ui.NewTester(uw.view, updateWinWidth, updateWinHeight)
	check := func(want string, frac float64) {
		t.Helper()
		tt.Frame()
		if _, ok := tt.Find(want); !ok {
			t.Errorf("缺少「%s」（status=%q）", want, uw.status())
		}
		if got := uw.fraction(); got != frac {
			t.Errorf("「%s」进度 = %v，期望 %v", want, got, frac)
		}
	}
	check("正在连接…", -1)
	uw.done, uw.total = 5<<20, 20<<20
	check("正在下载 5.0 MB / 20.0 MB · 25%", 0.25)
	uw.total = 0
	check("正在下载 5.0 MB", -1)
	uw.stage = stageInstall
	check("正在安装…", -1)
	uw.stage = stageRestart
	check("安装完成，即将重启", 1)
	uw.stage, uw.err = stageFailed, "网络超时"
	check("更新失败：网络超时", 1)
	for _, s := range []string{"更新到 v9.9.9 未完成", "重试", "关闭"} {
		if _, ok := tt.Find(s); !ok {
			t.Errorf("失败时缺少「%s」", s)
		}
	}
}
