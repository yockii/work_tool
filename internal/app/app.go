// Package app 负责应用结构：主窗口是工具启动器，
// 每个工具弹出独立的自绘标题栏窗口。
package app

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/appearance"
	"github.com/yockii/work_tool/internal/buildinfo"
	"github.com/yockii/work_tool/internal/chrome"
	"github.com/yockii/work_tool/internal/registry"
	"github.com/yockii/work_tool/internal/settings"
)

// 自绘标题栏的高度：主窗口，以及工具与设置窗口。
const (
	LauncherBarHeight = 44
	toolBarHeight     = 40
)

// 标题栏图标（SVG 随文本颜色渲染）。
var (
	iconPin   = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 17v5"/><path d="M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V6a1 1 0 0 1 1-1 2 2 0 0 0 0-4H8a2 2 0 0 0 0 4 1 1 0 0 1 1 1z"/></svg>`))
	iconPinOn = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="currentColor" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 17v5"/><path d="M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V6a1 1 0 0 1 1-1 2 2 0 0 0 0-4H8a2 2 0 0 0 0 4 1 1 0 0 1 1 1z"/></svg>`))
	iconMin   = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M5 12h14"/></svg>`))
	iconClose = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M18 6 6 18"/><path d="m6 6 12 12"/></svg>`))
	iconGear  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.24a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.24a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.24a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.24a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2z"/><circle cx="12" cy="12" r="3"/></svg>`))
)

// App 是整个应用：主窗口启动器 + 已打开的工具窗口。
type App struct {
	launcher    *mygo.Window
	icon        []byte                  // 任务栏图标 PNG
	brandBmp    *ui.Bitmap              // 标题栏品牌图标（首次构建时创建）
	brandImg    image.Image             // 解码后的图标位图源
	chips       map[ui.Color]*ui.Bitmap // 工具卡片图标渐变底座缓存（按点缀色）
	tools       map[string]*toolWindow
	tray        *mygo.Tray
	cfg         settings.Config
	quitting    bool            // 应用正在退出或重启；此时放行窗口关闭
	settingsWin *settingsWindow // 设置窗口；nil 未打开
	updateWin   *updateWindow   // 更新进度窗口；nil 未打开
	ball        *floatBall      // 桌面悬浮球；nil 未显示
	// hotkeyErrors 是没能登记的全局热键（多半被别的程序占了），设置里提示
	hotkeyErrors []string
	// agentCopiedAt 是上次复制 Agent 接入说明的时间（显示「已复制」提示）
	agentCopiedAt time.Time
	pending       []func() // 构建期攒下的操作（开窗等），下一帧 View 开头执行

	updating bool         // 正在检查或安装
	update   *mygo.Update // 发现的新版本；nil 表示没有
	progress string       // 更新状态文字
}

// toolWindow 是一个独立的工具窗口。
type toolWindow struct {
	win    *mygo.Window
	tool   registry.Tool
	page   registry.Page
	pinned bool
}

// New 创建应用状态（加载用户设置）。
func New() *App {
	a := &App{
		tools: map[string]*toolWindow{},
		cfg:   settings.Load(),
	}
	appearance.Set(a.appearanceOptions())
	return a
}

// appearanceOptions 是设置中的外观选项。
func (a *App) appearanceOptions() appearance.Options {
	return appearance.Options{Mode: a.cfg.Appearance, Material: a.cfg.Material, Accent: a.cfg.Accent,
		Transparency: a.cfg.Transparency}
}

// SetIcon 设置应用图标（PNG），创建窗口时设置任务栏图标。
func (a *App) SetIcon(icon []byte) {
	a.icon = icon
	if img, err := png.Decode(bytes.NewReader(icon)); err == nil {
		a.brandImg = img // 标题栏品牌图标源
	}
}

// later 把开窗等操作排到下一帧 View 开头执行（构建期直接开窗不安全）。
func (a *App) later(fn func()) { a.pending = append(a.pending, fn) }

// SetLauncher 由 main 在创建主窗口后调用。
func (a *App) SetLauncher(w *mygo.Window) {
	a.launcher = w
	_ = w.SetIcon(a.icon)

	// 整个应用要退出时（托盘退出、更新后重启、系统菜单退出）必须放行窗口关闭：
	// 任何一个窗口拦下关闭，退出与重启都会被取消，更新就会停在「安装完成」不重启。
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { a.quitting = true })
	mygo.App.OnQuitCanceled(func() { a.quitting = false })

	// 关闭主窗口：按设置决定缩到任务栏还是真的关闭
	w.OnClose(func(e *mygo.CloseEvent) {
		if a.cfg.CloseToTray && !a.quitting {
			e.PreventDefault()
			w.Hide()
		}
	})

	// 真正关闭主窗口（未缩托盘）时一并关掉悬浮球，免得它独自撑着应用不退出
	w.OnClosed(func() { a.hideFloatBall() })

	a.createTray()
	a.installHooks()
	a.registerHotkeys()
	a.handleDock()
	if !a.cfg.HideFloatBall {
		a.showFloatBall()
	}
	go a.updateLoop() // 启动即查，此后按间隔周期检查
}

// createTray 创建任务栏/通知区图标与菜单。
func (a *App) createTray() {
	tray, err := mygo.NewTray(mygo.TrayOptions{})
	if err != nil {
		return
	}
	a.tray = tray
	// 退出（含更新后重启）前主动移除图标：框架不会代劳，Windows 会把它留在
	// 任务栏上，鼠标移过去才消失，重启后就成了两个图标
	mygo.App.OnQuit(tray.Destroy)
	_ = tray.SetIcon(a.trayIcon())
	tray.SetToolTip(buildinfo.Name)
	_ = tray.OnClick(func() { a.showLauncher() })
	tray.SetMenu(mygo.NewMenu(a.menuItems()))
}

// menuItems 托盘共用的菜单项：主窗口、各工具、快捷动作、检查更新、设置、退出。
func (a *App) menuItems() []*mygo.MenuItem {
	items := []*mygo.MenuItem{
		{ID: "open", Label: "主窗口", Click: func(*mygo.MenuItem, *mygo.Window) { a.showLauncher() }},
		mygo.Separator(),
	}
	for _, t := range registry.All() {
		tool := t
		items = append(items, &mygo.MenuItem{
			ID:    "tool-" + tool.ID,
			Label: tool.Name,
			Click: func(*mygo.MenuItem, *mygo.Window) { a.Open(tool) },
		})
	}
	if quicks := registry.Quicks(); len(quicks) > 0 {
		items = append(items, mygo.Separator())
		for _, q := range quicks {
			q := q
			item := &mygo.MenuItem{ID: "quick-" + q.ID, Label: q.Label,
				Click: func(*mygo.MenuItem, *mygo.Window) { a.runQuick(q) }}
			if acc := hotkeyFor(a.cfg.Hotkeys, q); acc != "" && acc != hotkeyOff {
				item.Accelerator = acc
			}
			if q.Busy != nil && q.Busy() {
				item.Disabled = true // 截图选区还没结束：再触发也没用
			}
			items = append(items, item)
		}
	}
	return append(items,
		mygo.Separator(),
		&mygo.MenuItem{ID: "check", Label: "检查更新", Click: func(*mygo.MenuItem, *mygo.Window) {
			// 主窗口可能缩在托盘里：先显示出来，检查结果与安装按钮都在它底部
			a.showLauncher()
			a.onUpdateClicked()
		}},
		&mygo.MenuItem{ID: "settings", Label: "设置", Click: func(*mygo.MenuItem, *mygo.Window) { a.openSettings() }},
		mygo.Separator(),
		&mygo.MenuItem{ID: "quit", Label: "退出", Click: func(*mygo.MenuItem, *mygo.Window) { a.quit() }},
	)
}

// showLauncher 显示并聚焦主窗口。
func (a *App) showLauncher() {
	if a.launcher == nil {
		return
	}
	a.launcher.Show()
	a.launcher.Focus()
}

// quit 用户明确退出整个应用（“关闭缩托盘”由 OnBeforeQuit 放行）。
func (a *App) quit() {
	mygo.App.Quit()
}

// updateLoop 检查更新的调度：启动时查一次；之后每小时醒一次，到期（间隔已配置且
// 距上次检查超过间隔）才真正发起检查——常驻不关的应用也能收到更新。
func (a *App) updateLoop() {
	if a.cfg.UpdateIntervalHours > 0 { // 启动时总是查一次，不受间隔限制
		a.launcher.Update(a.checkNow)
	}
	tk := time.NewTicker(time.Hour)
	defer tk.Stop()
	for range tk.C {
		a.launcher.Update(func() {
			if a.update == nil && a.shouldCheck() {
				a.checkNow()
			}
		})
	}
}

// shouldCheck 判断是否到了检查更新的时间（间隔 0 = 关闭自动检测）。
func (a *App) shouldCheck() bool {
	h := a.cfg.UpdateIntervalHours
	if h <= 0 {
		return false
	}
	return time.Since(a.cfg.LastUpdateCheck) >= time.Duration(h)*time.Hour
}

// checkNow 检查更新（启动时、定时与手动共用，在界面线程调用）：过程与结果都反映在主界面与设置窗口的状态文字里，
// 发现新版本后两处的更新按钮都变成「安装并重启」。
func (a *App) checkNow() {
	if a.updating || !mygo.Updater.Enabled() { // 开发构建（go run）没有更新信息
		return
	}
	a.updating = true
	a.progress = "正在检查更新…"
	a.invalidate()
	go func() {
		up, err := mygo.Updater.Check(context.Background())
		a.launcher.Update(func() {
			a.updating = false
			if err == nil { // 失败不算查过，下个小时再试
				a.cfg.LastUpdateCheck = time.Now()
				_ = settings.SaveApp(a.cfg)
			}
			switch {
			case err != nil:
				a.progress = "检查失败：" + err.Error()
			case up == nil:
				a.progress = "已是最新版本"
			default:
				a.update = up
				a.progress = "发现新版本 v" + up.Version
			}
			a.invalidate()
		})
	}()
}

// onUpdateClicked 处理更新按钮（主界面与设置窗口共用）：
// 没有已知新版本就先检查，有就下载安装并重启。
func (a *App) onUpdateClicked() {
	if a.updating {
		return
	}
	if a.update != nil {
		a.install()
		return
	}
	a.checkNow()
}

// updateLabel 是更新按钮的文字；idle 是没有已知新版本时的文字。
func (a *App) updateLabel(idle string) string {
	switch {
	case a.updating && a.update != nil:
		return "下载中…"
	case a.updating:
		return "检查中…"
	case a.update != nil:
		return fmt.Sprintf("安装 v%s 并重启", a.update.Version)
	}
	return idle
}

// install 下载新版本（优先增量包，失败回退完整包），完成后重启应用。
// 进度在单独的小窗口里显示（见 updatewin.go），主界面与设置窗口只同步一行状态。
func (a *App) install() {
	up := a.update
	if up == nil || a.updating {
		return
	}
	a.updating = true
	a.progress = "正在更新到 v" + up.Version + "…"
	a.invalidate()
	uw := a.showUpdateWindow(up.Version)
	go func() {
		err := up.Install(context.Background(), func(done, total int64) {
			a.launcher.Update(func() {
				uw.done, uw.total = done, total
				if total > 0 && done >= total {
					uw.stage = stageInstall
				}
				uw.win.Invalidate()
			})
		})
		a.launcher.Update(func() {
			if err != nil {
				a.updating = false
				a.progress = "更新失败：" + err.Error()
				uw.stage, uw.err = stageFailed, err.Error()
				uw.win.Invalidate()
				a.invalidate()
				return
			}
			uw.stage = stageRestart
			uw.win.Invalidate()
			// 留一眼「安装完成」再重启
			time.AfterFunc(restartDelay, func() { a.launcher.Update(func() { mygo.App.Relaunch() }) })
		})
	}()
}

// restartDelay 是安装完成到自动重启之间的停顿。
const restartDelay = 800 * time.Millisecond

// invalidate 刷新显示更新状态的窗口（主界面与设置窗口）。
func (a *App) invalidate() {
	if a.launcher != nil {
		a.launcher.Invalidate()
	}
	if a.settingsWin != nil && a.settingsWin.win != nil {
		a.settingsWin.win.Invalidate()
	}
}

// Open 打开一个工具的独立窗口；已打开则聚焦已有窗口。
func (a *App) Open(t registry.Tool) {
	if tw, ok := a.tools[t.ID]; ok {
		tw.win.Focus()
		return
	}
	a.createTool(t)
}

// createTool 创建工具窗口（页面注入窗口引用，关闭时清理）。
// 窗口首次打开用工具给的首选尺寸（没给用默认），之后按记住的位置大小来。
func (a *App) createTool(t registry.Tool) *toolWindow {
	tw := &toolWindow{tool: t, page: t.NewPage()}
	w, h := t.WinWidth, t.WinHeight
	if w <= 0 {
		w = 880
	}
	if h <= 0 {
		h = 620
	}
	tw.win = mygo.NewWindow(chrome.Frame(mygo.WindowOptions{
		Title:     t.Name, // 任务栏标题
		Width:     w,
		Height:    h,
		MinWidth:  720,
		MinHeight: 480,
		StateKey:  "tool-" + t.ID, // 记住窗口位置与大小
		Vibrancy:  appearance.WindowVibrancy(),
		Content:   ui.View(tw.view),
	}, toolBarHeight))
	appearance.Track(tw.win)
	_ = tw.win.SetIcon(a.icon)
	tw.page.SetWindow(tw.win)
	a.tools[t.ID] = tw
	tw.win.OnClosed(func() { delete(a.tools, t.ID) })
	return tw
}

// View 构建主窗口（启动器）：自绘标题栏（品牌 + 设置/最小化/关闭）
// + 工具入口卡片网格，全局暗色主题。
func (a *App) View(c *ui.Context) {
	appearance.Apply(c)
	// 排队的操作（如从设置按钮打开设置窗口）
	if ops := a.pending; len(ops) > 0 {
		a.pending = nil
		for _, fn := range ops {
			fn()
		}
	}
	t := c.Theme()
	if a.brandBmp == nil && a.brandImg != nil {
		a.brandBmp = ui.NewBitmap(a.brandImg)
	}
	ui.Column(c).Fill().Children(func() {
		// 标题栏：品牌 + 拖动区 + 窗口按钮
		ui.Row(c).Height(LauncherBarHeight).Padding(0, 8, 0, chrome.PadLeft(c, 14)).Gap(8).Children(func() {
			if a.brandBmp != nil {
				ui.Image(c, a.brandBmp).Width(18).Height(18)
			}
			ui.Text(c, buildinfo.Name).FontSize(13).Bold().DragWindow()
			ui.Text(c, "").Grow(1).DragWindow()
			iconBtn(c, "settings", func() { ui.Icon(c, iconGear) },
				func() { a.later(a.openSettings) })
			if chrome.Mac() {
				return // 用系统的红黄绿按钮
			}
			iconBtn(c, "min", func() { ui.Icon(c, iconMin) },
				func() { a.launcher.Minimize() })
			iconBtn(c, "close", func() { ui.Icon(c, iconClose) },
				func() { a.launcher.Close() })
		})
		ui.Row(c).Height(1).Background(t.Border)

		ui.Column(c).Grow(1).Padding(26, 28, 18, 28).Gap(14).Children(func() {
			ui.Column(c).Gap(2).Children(func() {
				ui.Text(c, "工具箱").FontSize(22).Bold()
				ui.Text(c, "点击卡片打开独立工具窗口").FontSize(12).TextColor(t.TextMuted)
			})
			ui.Grid(c).Grow(1).Columns(4).Gap(14).Children(func() {
				for _, tool := range registry.All() {
					tool := tool
					card := ui.Column(c.Key(tool.ID)).Height(150).Padding(16).Gap(12).
						Radius(12).Border(1, t.Border).Background(t.Surface)
					if card.Hovered() {
						card.Border(1, tool.Accent).Background(t.SurfaceHover)
					}
					if card.Clicked() {
						a.Open(tool)
					}
					card.Children(func() {
						chip := ui.Column(c.Key(tool.ID + "-chip")).Width(44).Height(44).Shrink(0)
						chip.Children(func() {
							ui.Image(c, a.chipBmp(tool.Accent)).Width(44).Height(44)
							ui.Box(c).Absolute().Left(10).Top(10).Size(24, 24).Shrink(0).
								TextColor(ui.Hex("#FFFFFF")).Children(func() {
								ui.Icon(c, tool.Icon).Width(24).Height(24)
							})
						})
						ui.Text(c, tool.Name).FontSize(14).Bold()
						ui.Text(c, tool.Desc).FontSize(11).TextColor(t.TextMuted).
							Wrap().Grow(1)
					})
				}
			})
			a.updateRow(c)
		})
	})
}

// updateRow 是主界面底部：更新入口（检查/安装、状态）、复制 Agent 接入说明、当前版本号。
func (a *App) updateRow(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		if mygo.Updater.Enabled() {
			label := a.updateLabel("检查更新")
			var btn ui.Element
			if a.update != nil && !a.updating {
				btn = ui.PrimaryButton(c.Key("install"), label) // 有新版本时突出显示
			} else {
				btn = ui.Button(c.Key("update"), label).Disabled(a.updating)
			}
			if btn.Clicked() {
				a.onUpdateClicked()
			}
			ui.Text(c, a.progress).FontSize(12).TextColor(t.TextMuted).Wrap().Grow(1)
		} else {
			ui.Box(c).Grow(1)
		}
		if a.agentCopied() {
			ui.Text(c, "已复制，粘贴给 Claude Code 等 AI Agent 即可接入").FontSize(12).TextColor(t.Accent)
		}
		label := "复制给 Agent"
		if a.agentCopied() {
			label = "已复制 ✓"
		}
		if ui.Button(c.Key("agent"), label).
			Tooltip("复制带本机安装目录的接入说明（MCP 服务端、工具说明、命令行），粘贴给 AI Agent 即可接入").
			Clicked() {
			a.copyAgentPrompt()
		}
		ui.Textf(c, "v%s", mygo.App.Version()).FontSize(12).TextColor(t.TextMuted)
	})
}

// iconBtn 是标题栏用的扁平图标按钮：无底色，悬停时浮现；
// 关闭键悬停红底白字，与系统标题栏一致。
func iconBtn(c *ui.Context, key string, icon func(), onClick func()) {
	btn := ui.Column(c.Key(key)).Width(36).Height(28).Radius(6).Center()
	if btn.Hovered() {
		if key == "close" {
			btn.Background(ui.Hex("#C42B1C")).TextColor(ui.Hex("#FFFFFF"))
		} else {
			btn.Background(c.Theme().SurfaceHover)
		}
	}
	btn.Children(icon)
	if btn.Clicked() {
		onClick()
	}
}

// view 构建工具窗口：自绘标题栏（工具名 + 置顶/最小化/关闭）+ 工具界面。
func (tw *toolWindow) view(c *ui.Context) {
	appearance.Apply(c)
	t := c.Theme()
	ui.Column(c).Fill().Children(func() {
		// 注意：这里不能用 Fill()（那是占满父容器整个 content box，双轴），
		// Row 在 Column 里会自动拉伸到整行宽度；固定高度让内容垂直居中
		ui.Row(c).Height(toolBarHeight).Padding(0, 6, 0, chrome.PadLeft(c, 12)).Gap(6).Children(func() {
			// 工具名和空白区都可拖动窗口（双击最大化由框架处理）
			ui.Text(c, tw.tool.Name).FontSize(13).Bold().DragWindow()
			ui.Text(c, "").Grow(1).DragWindow()
			iconBtn(c, "pin", func() {
				if tw.pinned {
					ui.Icon(c, iconPinOn)
				} else {
					ui.Icon(c, iconPin)
				}
			}, func() {
				tw.pinned = !tw.pinned
				tw.win.SetAlwaysOnTop(tw.pinned)
			})
			if chrome.Mac() {
				return // 用系统的红黄绿按钮
			}
			iconBtn(c, "min", func() { ui.Icon(c, iconMin) }, func() { tw.win.Minimize() })
			iconBtn(c, "close", func() { ui.Icon(c, iconClose) }, func() { tw.win.Close() })
		})
		ui.Row(c).Height(1).Background(t.Border) // 标题栏底部分隔线
		// Grow(1) 让页面占标题栏以下的剩余高度；页面根部用 Fill() 填满它
		ui.Column(c).Grow(1).Children(func() {
			tw.page.View(c)
		})
	})
}
