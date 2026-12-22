package app

import (
	_ "fmt"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/buildinfo"
	"github.com/yockii/work_tool/internal/settings"
)

// settingsWindow 是设置窗口。
type settingsWindow struct {
	app       *App
	win       *mygo.Window
	interval  string // 下拉当前选择
	closeTray bool   // 勾选当前状态
	floatBall bool   // 显示悬浮球
}

var intervalOptions = []string{"关闭", "每 24 小时", "每 72 小时（默认）", "每 7 天"}
var intervalHours = []int{0, 24, 72, 168}

func intervalToIndex(h int) int {
	for i, v := range intervalHours {
		if v == h {
			return i
		}
	}
	return 2 // 默认 72
}

// openSettings 打开设置窗口；已打开则聚焦。

// view 构建设置窗口（自绘标题栏 + 更新间隔 + 缩托盘 + 立即检查 + 版本号）。
func (sw *settingsWindow) view(c *ui.Context) {
	c.SetTheme(theme)
	t := c.Theme()
	ui.Column(c).Fill().Children(func() {
		ui.Row(c).Height(40).Padding(0, 6, 0, 12).Gap(6).Children(func() {
			ui.Text(c, "设置").FontSize(13).Bold().DragWindow()
			ui.Text(c, "").Grow(1).DragWindow()
			btnClose := ui.Column(c.Key("close")).Width(36).Height(28).Radius(6).Center()
			if btnClose.Hovered() {
				btnClose.Background(t.Surface)
			}
			btnClose.Children(func() { ui.Icon(c, iconClose) })
			if btnClose.Clicked() {
				sw.win.Close()
			}
		})
		ui.Row(c).Height(1).Background(t.Border)
		ui.Column(c).Fill().Padding(20).Gap(16).Children(func() {
			// 自动更新检测间隔（变更即保存并即时生效：调度循环按当前间隔门控）
			prevInterval := sw.interval
			// 关闭缩托盘（变更即保存并即时生效：OnClose 按当前设置判断）
			prevTray := sw.closeTray
			ui.Column(c).Gap(6).Children(func() {
				ui.Text(c, "自动更新检测间隔").FontSize(13).Bold()
				ui.Select(c.Key("interval"), &sw.interval, intervalOptions)
				ui.Text(c, "常驻不关的应用也会按此间隔周期检查；「关闭」后仍可在托盘或此处手动检查").
					FontSize(11).TextColor(t.TextMuted).Wrap()
			})
			ui.Checkbox(c.Key("closetray"), &sw.closeTray, "关闭主窗口时最小化到任务栏")
			// 悬浮球（变更即保存并立即显示/隐藏）
			prevBall := sw.floatBall
			ui.Column(c).Gap(6).Children(func() {
				ui.Checkbox(c.Key("floatball"), &sw.floatBall, "显示桌面悬浮球")
				ui.Text(c, "单击弹出工具，按住可拖动；把文件拖到球上，再拖到工具上即可打开").
					FontSize(11).TextColor(t.TextMuted).Wrap()
			})
			if sw.interval != prevInterval || sw.closeTray != prevTray || sw.floatBall != prevBall {
				sw.saveSettings()
			}
			if sw.floatBall != prevBall {
				if sw.floatBall {
					// 投递到构建之外执行（主窗口可能隐藏不渲染，不能用 app.later）
					sw.win.Update(sw.app.showFloatBall)
				} else {
					sw.app.hideFloatBall()
				}
			}
			// 立即检查 + 状态
			ui.Row(c).Gap(10).Children(func() {
				if ui.Button(c.Key("check"), sw.checkLabel()).Disabled(sw.app.updating).Clicked() {
					sw.app.checkNow()
				}
				ui.Text(c, sw.app.progress).FontSize(12).TextColor(t.TextMuted).Wrap().Grow(1)
			})
			ui.Textf(c, "当前版本 v%s", buildinfo.Version).FontSize(12).TextColor(t.TextMuted)
		})
	})
}

// checkLabel 手动检查按钮的文字。
func (sw *settingsWindow) checkLabel() string {
	if sw.app.updating {
		return "检查中…"
	}
	return "立即检查更新"
}

// openSettings 打开设置窗口；已打开则聚焦。
func (a *App) openSettings() {
	if a.settingsWin != nil {
		a.settingsWin.win.Focus()
		return
	}
	sw := &settingsWindow{app: a}
	sw.syncFromApp()
	sw.win = mygo.NewWindow(mygo.WindowOptions{
		Title:     "设置 — " + buildinfo.Name,
		Width:     480,
		Height:    490,
		MinWidth:  420,
		MinHeight: 360,
		StateKey:  "settings",
		Frameless: true,
		Content:   ui.View(sw.view),
	})
	a.settingsWin = sw
	sw.win.OnClosed(func() { a.settingsWin = nil })
}

// syncFromApp 打开窗口时把应用当前设置同步进窗口状态。
func (sw *settingsWindow) syncFromApp() {
	sw.interval = intervalOptions[intervalToIndex(sw.app.cfg.UpdateIntervalHours)]
	sw.closeTray = sw.app.cfg.CloseToTray
	sw.floatBall = !sw.app.cfg.HideFloatBall
}

// saveSettings 把窗口状态写回应用设置并落盘（勾选/下拉变更时调用）。
func (sw *settingsWindow) saveSettings() {
	h := intervalHours[intervalToIndex(sw.intervalIndex())]
	sw.app.cfg.UpdateIntervalHours = h
	sw.app.cfg.CloseToTray = sw.closeTray
	sw.app.cfg.HideFloatBall = !sw.floatBall
	_ = settings.Save(sw.app.cfg)
}

// intervalIndex 当前下拉选择对应的间隔小时数下标。
func (sw *settingsWindow) intervalIndex() int {
	for i, opt := range intervalOptions {
		if opt == sw.interval {
			return i
		}
	}
	return intervalToIndex(sw.app.cfg.UpdateIntervalHours)
}
