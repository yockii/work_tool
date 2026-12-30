package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/appearance"
	"github.com/yockii/work_tool/internal/buildinfo"
	"github.com/yockii/work_tool/internal/chrome"
	"github.com/yockii/work_tool/internal/registry"
	"github.com/yockii/work_tool/internal/settings"
)

// settingsWindow 是设置窗口。
type settingsWindow struct {
	app        *App
	win        *mygo.Window
	interval   string   // 下拉当前选择
	closeTray  bool     // 勾选当前状态
	floatBall  bool     // 显示悬浮球
	breathe    bool     // 悬浮球呼吸灯
	hotkey     string   // 截图快捷键下拉的当前选择
	hotkeyOpts []string // 下拉的候选：关闭，加几个热键
	custom     ui.Color // 自定义强调色（取色器绑定）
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

// view 构建设置窗口：外观 / 悬浮球 / 通用 / 更新 四组卡片，内容可滚动。
func (sw *settingsWindow) view(c *ui.Context) {
	t := appearance.Apply(c)
	ui.Column(c).Fill().Children(func() {
		ui.Row(c).Height(toolBarHeight).Padding(0, 6, 0, chrome.PadLeft(c, 12)).Gap(6).Children(func() {
			ui.Text(c, "设置").FontSize(13).Bold().DragWindow()
			ui.Text(c, "").Grow(1).DragWindow()
			if !chrome.Mac() {
				iconBtn(c, "close", func() { ui.Icon(c, iconClose) }, func() { sw.win.Close() })
			}
		})
		ui.Row(c).Height(1).Background(t.Border)
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).Padding(16, 20, 20, 20).Gap(18).Children(func() {
				sw.appearanceSection(c, t)
				sw.ballSection(c, t)
				sw.generalSection(c, t)
				sw.updateSection(c, t)
			})
		})
	})
}

// section 是一组设置：小标题 + 卡片。
func section(c *ui.Context, t *ui.Theme, title string, body func()) {
	ui.Column(c).Gap(8).Children(func() {
		ui.Text(c, title).FontSize(12).Bold().TextColor(t.TextMuted)
		ui.Column(c).Padding(14).Gap(14).Radius(10).Border(1, t.Border).Background(t.Surface).Children(body)
	})
}

// field 是卡片里的一行设置：左侧名称（可带说明），右侧控件。
func field(c *ui.Context, t *ui.Theme, label, hint string, control func()) {
	ui.Column(c).Gap(6).Children(func() {
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, label).FontSize(13).Grow(1)
			control()
		})
		if hint != "" {
			ui.Text(c, hint).FontSize(11).TextColor(t.TextMuted).Wrap()
		}
	})
}

var (
	modeOptions     = []string{"跟随系统", "浅色", "深色"}
	modeValues      = []string{appearance.ModeSystem, appearance.ModeLight, appearance.ModeDark}
	materialOptions = []string{"不透明", "云母", "亚克力"}
	materialValues  = []string{appearance.MaterialNone, appearance.MaterialMica, appearance.MaterialAcrylic}
)

// appearanceSection 明暗、窗口材质、强调色：变更即保存并让所有窗口立即换装。
func (sw *settingsWindow) appearanceSection(c *ui.Context, t *ui.Theme) {
	o := appearance.Current()
	next := o
	section(c, t, "外观", func() {
		field(c, t, "明暗", "", func() {
			i := slices.Index(modeValues, o.Mode)
			if ui.Segmented(c.Key("mode"), &i, modeOptions...).Changed() {
				next.Mode = modeValues[i]
			}
		})
		label, hint, options, values := "窗口材质", "云母随桌面壁纸着色，亚克力透出背后窗口的模糊轮廓。需要 Windows 11 22H2 及以上；"+
			"系统关闭了透明效果或窗口不在前台时显示为不透明。", materialOptions, materialValues
		if chrome.Mac() { // macOS 没有云母与亚克力之分，只提供一种半透明
			label, hint = "窗口背景", "半透明会透出背后窗口的模糊轮廓；系统设置里开启了「减弱透明度」时显示为不透明。"
			options, values = []string{"不透明", "半透明"}, []string{appearance.MaterialNone, appearance.MaterialMica}
		}
		field(c, t, label, hint, func() {
			i := slices.Index(values, o.Material)
			if i < 0 { // 设置来自别的系统（如亚克力）：都算半透明
				i = len(values) - 1
			}
			if ui.Segmented(c.Key("material"), &i, options...).Changed() {
				next.Material = values[i]
			}
		})
		field(c, t, "透明度", "", func() {
			v := float64(o.Transparency)
			sl := ui.Slider(c.Key("transparency"), &v, appearance.MinTransparency, appearance.MaxTransparency).
				Width(180).Disabled(o.Material == appearance.MaterialNone)
			ui.Textf(c, "%d%%", int(v+0.5)).FontSize(12).TextColor(t.TextMuted).Width(34)
			if sl.Changed() {
				next.Transparency = int(v + 0.5)
			}
		})
		field(c, t, "强调色", "", func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				for _, a := range appearance.Accents {
					if swatch(c, t, "accent-"+a.ID, a.Color, o.Accent == a.ID, a.Name) {
						next.Accent = a.ID
					}
				}
				sys := appearance.ResolveAccent(appearance.AccentSystem, c.Preferences().Accent)
				if swatch(c, t, "accent-system", sys, o.Accent == appearance.AccentSystem, "跟随系统强调色") {
					next.Accent = appearance.AccentSystem
				}
				// 自定义：色块弹出取色器
				if strings.HasPrefix(o.Accent, "#") {
					sw.custom = appearance.ResolveAccent(o.Accent, ui.Color{})
				}
				well := ui.ColorWell(c.Key("accent-custom"), &sw.custom).Tooltip("自定义颜色")
				if strings.HasPrefix(o.Accent, "#") {
					well.Border(2, t.Text)
				}
				if well.Changed() {
					next.Accent = fmt.Sprintf("#%02X%02X%02X", sw.custom.R, sw.custom.G, sw.custom.B)
				}
			})
		})
	})
	if next != o {
		sw.app.cfg.Appearance, sw.app.cfg.Material, sw.app.cfg.Accent = next.Mode, next.Material, next.Accent
		sw.app.cfg.Transparency = next.Transparency
		_ = settings.SaveApp(sw.app.cfg)
		appearance.Set(next)
		if b := sw.app.ball; b != nil {
			b.win.Invalidate()
		}
	}
}

// swatch 是一个圆形色块，选中时外圈描边；返回是否被点击。
func swatch(c *ui.Context, t *ui.Theme, key string, col ui.Color, selected bool, tip string) bool {
	ring := ui.Box(c.Key(key)).Size(26, 26).Radius(13).Center().Tooltip(tip)
	if selected {
		ring.Border(2, t.Text)
	} else if ring.Hovered() {
		ring.Border(2, t.Border)
	}
	ring.Children(func() {
		dot := ui.Box(c).Size(18, 18).Radius(9).Background(col)
		if key == "accent-system" { // 跟随系统：色块中间加一个小白点区分
			dot.Center().Children(func() {
				ui.Box(c).Size(6, 6).Radius(3).Background(ui.Hex("#FFFFFF"))
			})
		}
	})
	return ring.Clicked()
}

// ballSection 悬浮球开关与呼吸灯（变更即保存并立即生效）。
func (sw *settingsWindow) ballSection(c *ui.Context, t *ui.Theme) {
	prevBall, prevBreathe := sw.floatBall, sw.breathe
	section(c, t, "悬浮球", func() {
		ui.Column(c).Gap(6).Children(func() {
			ui.Checkbox(c.Key("floatball"), &sw.floatBall, "显示桌面悬浮球")
			ui.Text(c, "单击弹出工具，按住可拖动；把文件拖到球上，再拖到工具上即可打开").
				FontSize(11).TextColor(t.TextMuted).Wrap()
		})
		ui.Checkbox(c.Key("breathe"), &sw.breathe, "呼吸灯（悬浮球外圈随强调色缓慢明暗）").Disabled(!sw.floatBall)
	})
	if sw.floatBall == prevBall && sw.breathe == prevBreathe {
		return
	}
	sw.saveSettings()
	if sw.floatBall != prevBall {
		if sw.floatBall {
			// 投递到构建之外执行（主窗口可能隐藏不渲染，不能用 app.later）
			sw.win.Update(sw.app.showFloatBall)
		} else {
			sw.app.hideFloatBall()
		}
	} else if b := sw.app.ball; b != nil {
		b.win.Invalidate()
	}
}

// generalSection 关闭行为与快捷键。
func (sw *settingsWindow) generalSection(c *ui.Context, t *ui.Theme) {
	prevTray, prevHotkey := sw.closeTray, sw.hotkey
	section(c, t, "通用", func() {
		label := "关闭主窗口时最小化到任务栏"
		if chrome.Mac() {
			label = "关闭主窗口后继续在后台运行（点程序坞图标可再打开）"
		}
		ui.Checkbox(c.Key("closetray"), &sw.closeTray, label)
		if len(sw.hotkeyOpts) > 1 {
			field(c, t, "截图快捷键", "在任何程序里按下都能开始截图；截图进行中再按不会有反应", func() {
				ui.Select(c.Key("hotkey"), &sw.hotkey, sw.hotkeyOpts).Width(190)
			})
			for _, e := range sw.app.hotkeyErrors {
				ui.Textf(c, "%s；可在这里换一个", e).FontSize(12).TextColor(t.Warning).Wrap()
			}
		}
	})
	if sw.closeTray != prevTray || sw.hotkey != prevHotkey {
		sw.saveSettings()
	}
}

// updateSection 自动更新间隔、立即检查、当前版本。
func (sw *settingsWindow) updateSection(c *ui.Context, t *ui.Theme) {
	prev := sw.interval
	section(c, t, "更新", func() {
		field(c, t, "自动检测间隔", "每次启动都会检查，一直开着时按此间隔再查；「关闭」后只能手动检查", func() {
			ui.Select(c.Key("interval"), &sw.interval, intervalOptions).Width(190)
		})
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Textf(c, "当前版本 v%s", buildinfo.Version).FontSize(12).TextColor(t.TextMuted)
			ui.Text(c, sw.app.progress).FontSize(12).TextColor(t.TextMuted).Wrap().Grow(1)
			label := sw.app.updateLabel("立即检查更新")
			var btn ui.Element
			if sw.app.update != nil && !sw.app.updating {
				btn = ui.PrimaryButton(c.Key("install"), label) // 有新版本时突出显示
			} else {
				btn = ui.Button(c.Key("check"), label).Disabled(sw.app.updating)
			}
			if btn.Clicked() {
				sw.app.onUpdateClicked()
			}
		})
	})
	if sw.interval != prev {
		sw.saveSettings()
	}
}

// openSettings 打开设置窗口；已打开则聚焦。
func (a *App) openSettings() {
	if a.settingsWin != nil {
		a.settingsWin.win.Focus()
		return
	}
	sw := &settingsWindow{app: a}
	sw.syncFromApp()
	sw.win = mygo.NewWindow(chrome.Frame(mygo.WindowOptions{
		Title:     "设置 — " + buildinfo.Name,
		Width:     480,
		Height:    640,
		MinWidth:  420,
		MinHeight: 360,
		StateKey:  "settings",
		Vibrancy:  appearance.WindowVibrancy(),
		Content:   ui.View(sw.view),
	}, toolBarHeight))
	appearance.Track(sw.win)
	a.settingsWin = sw
	sw.win.OnClosed(func() { a.settingsWin = nil })
}

// syncFromApp 打开窗口时把应用当前设置同步进窗口状态。
func (sw *settingsWindow) syncFromApp() {
	sw.interval = intervalOptions[intervalToIndex(sw.app.cfg.UpdateIntervalHours)]
	sw.closeTray = sw.app.cfg.CloseToTray
	sw.floatBall = !sw.app.cfg.HideFloatBall
	sw.breathe = !sw.app.cfg.FloatBallStatic
	sw.custom = appearance.Accents[0].Color
	// 快捷键下拉只管第一个快捷动作（目前只有截图）
	sw.hotkeyOpts = nil
	if quicks := registry.Quicks(); len(quicks) > 0 && len(quicks[0].Presets) > 0 {
		sw.hotkeyOpts = hotkeyOptions(quicks[0])
		cur := hotkeyFor(sw.app.cfg.Hotkeys, quicks[0])
		sw.hotkey = "关闭"
		if cur != hotkeyOff {
			if !slices.Contains(sw.hotkeyOpts, cur) {
				sw.hotkeyOpts = append(sw.hotkeyOpts, cur) // 设置文件里手改过的值也显示出来
			}
			sw.hotkey = cur
		}
	}
}

// saveSettings 把窗口状态写回应用设置并落盘（勾选/下拉变更时调用）。
func (sw *settingsWindow) saveSettings() {
	h := intervalHours[intervalToIndex(sw.intervalIndex())]
	sw.app.cfg.UpdateIntervalHours = h
	sw.app.cfg.CloseToTray = sw.closeTray
	sw.app.cfg.HideFloatBall = !sw.floatBall
	sw.app.cfg.FloatBallStatic = !sw.breathe
	hotkeyChanged := false
	if len(sw.hotkeyOpts) > 0 {
		if quicks := registry.Quicks(); len(quicks) > 0 {
			if sw.app.cfg.Hotkeys == nil {
				sw.app.cfg.Hotkeys = settings.Hotkeys{}
			}
			v := hotkeyValue(sw.hotkey)
			hotkeyChanged = sw.app.cfg.Hotkeys[quicks[0].ID] != v
			sw.app.cfg.Hotkeys[quicks[0].ID] = v
		}
	}
	_ = settings.SaveApp(sw.app.cfg)
	if hotkeyChanged {
		// 重新登记要等这一帧构建完，排到主线程下一轮
		go mygo.RunOnMain(sw.app.registerHotkeys)
	}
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
