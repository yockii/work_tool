package app

import (
	"runtime"

	"github.com/egoist/mygo"

	"github.com/yockii/work_tool/internal/registry"
	"github.com/yockii/work_tool/internal/settings"
	"github.com/yockii/work_tool/internal/tools/screenshot"
)

// 快捷动作（如热键触发截图）的接线：全局热键、托盘菜单项，以及工具包要用到的几个钩子。
// 工具包不能 import app，开别的工具窗口、隐藏本程序窗口都经 registry.Hooks 转手。

const hotkeyOff = "off"

func init() {
	if runtime.GOOS != "windows" {
		return // 截图工具只在 Windows 注册
	}
	// 快捷动作在这里登记而不在工具包里：Run 直接引用截图的界面代码，放进工具包会把
	// 整套界面栈链进不需要界面的 MCP 服务端（exe 大三兆多）。
	registry.RegisterQuick(registry.QuickAction{
		ID:      screenshot.QuickID,
		Label:   "截图",
		Hotkey:  screenshot.DefaultHotkey,
		Presets: screenshot.HotkeyPresets,
		Run:     func() { screenshot.StartCapture(false) },
		Busy:    screenshot.Busy,
	})
}

// installHooks 装上工具包要用的钩子。
func (a *App) installHooks() {
	registry.Hooks.OpenTool = a.openTool
	registry.Hooks.OpenToolWithFiles = func(id string, files []string) {
		if t, ok := toolByID(id); ok {
			a.openWithFiles(t, files)
		}
	}
	registry.Hooks.HideAppWindows = a.hideAppWindows
	registry.Hooks.SetBusy = func(string, bool) { a.refreshTray() }
}

// registerHotkeys 按设置给每个快捷动作登记全局热键；被占用的记下来，设置里提示。
func (a *App) registerHotkeys() {
	mygo.GlobalShortcut.UnregisterAll()
	a.hotkeyErrors = nil
	for _, q := range registry.Quicks() {
		acc := hotkeyFor(a.cfg.Hotkeys, q)
		if acc == "" || acc == hotkeyOff {
			continue
		}
		q := q
		if err := mygo.GlobalShortcut.Register(acc, func() { a.runQuick(q) }); err != nil {
			a.hotkeyErrors = append(a.hotkeyErrors, q.Label+"的热键 "+acc+" 没能登记（多半被别的程序占了）")
		}
	}
	a.refreshTray()
}

// runQuick 执行一个快捷动作；动作还在进行中（如截图选区没结束）就忽略。
func (a *App) runQuick(q registry.QuickAction) {
	if q.Run != nil && (q.Busy == nil || !q.Busy()) {
		q.Run()
	}
}

// hotkeyFor 是动作实际用的热键：设置里记了用记的（"off" 为关闭），没记用默认。
func hotkeyFor(cfg settings.Hotkeys, q registry.QuickAction) string {
	if v, ok := cfg[q.ID]; ok {
		return v
	}
	return q.Hotkey
}

// hotkeyOptions 是设置里可选的热键：第一项「关闭」，然后是动作给的几个候选。
func hotkeyOptions(q registry.QuickAction) []string {
	return append([]string{"关闭"}, q.Presets...)
}

// hotkeyLabel 把设置里选的那一项换成存起来的值。
func hotkeyValue(option string) string {
	if option == "关闭" {
		return hotkeyOff
	}
	return option
}

func toolByID(id string) (registry.Tool, bool) {
	for _, t := range registry.All() {
		if t.ID == id {
			return t, true
		}
	}
	return registry.Tool{}, false
}

func (a *App) openTool(id string) {
	if t, ok := toolByID(id); ok {
		a.Open(t)
	}
}

// refreshTray 重建托盘菜单（快捷动作进行中要置灰）。
func (a *App) refreshTray() {
	if a.tray != nil {
		a.tray.SetMenu(mygo.NewMenu(a.menuItems()))
	}
}

// hideAppWindows 临时藏起本程序所有看得见的窗口（截图时不被截进去），返回恢复显示的函数。
// 原本就藏在托盘里的主窗口不在其列，恢复时也不会被多显示出来。
func (a *App) hideAppWindows() func() {
	var hidden []*mygo.Window
	hide := func(w *mygo.Window) {
		if w != nil && w.IsVisible() {
			w.Hide()
			hidden = append(hidden, w)
		}
	}
	hide(a.launcher)
	for _, tw := range a.tools {
		hide(tw.win)
	}
	if a.settingsWin != nil {
		hide(a.settingsWin.win)
	}
	if a.updateWin != nil {
		hide(a.updateWin.win)
	}
	if a.ball != nil {
		hide(a.ball.win)
	}
	return func() {
		for _, w := range hidden {
			w.Show()
		}
	}
}
