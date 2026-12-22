package app

import (
	"fmt"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/appearance"
	"github.com/yockii/work_tool/internal/buildinfo"
)

// updateStage 是更新进度窗口所处的阶段。
type updateStage int

const (
	stageDownload updateStage = iota // 下载中（有总大小时显示百分比）
	stageInstall                     // 下载完成，正在替换文件
	stageRestart                     // 安装完成，即将重启
	stageFailed                      // 失败：显示原因与重试/关闭
)

// 更新进度窗口尺寸：小到只放一行标题、进度条、一行状态。
const (
	updateWinWidth  = 340
	updateWinHeight = 120
)

// updateWindow 是安装更新时弹出的小进度窗口：无标题栏、置顶、半透明，
// 无论从主界面、设置窗口还是托盘发起更新，都在这里看进度，最后自动重启。
type updateWindow struct {
	app     *App
	win     *mygo.Window
	version string
	stage   updateStage
	done    int64 // 已下载字节
	total   int64 // 总字节；≤0 表示未知
	err     string
	icon    *ui.Bitmap
}

// showUpdateWindow 打开（或复用）更新进度窗口。
func (a *App) showUpdateWindow(version string) *updateWindow {
	if uw := a.updateWin; uw != nil {
		uw.version, uw.stage, uw.done, uw.total, uw.err = version, stageDownload, 0, 0, ""
		uw.win.Show()
		uw.win.Focus()
		uw.win.Invalidate()
		return uw
	}
	uw := &updateWindow{app: a, version: version}
	uw.win = mygo.NewWindow(mygo.WindowOptions{
		Title:         "正在更新 — " + buildinfo.Name,
		Width:         updateWinWidth,
		Height:        updateWinHeight,
		Frameless:     true,
		AlwaysOnTop:   true,
		DisableResize: true,
		Vibrancy:      appearance.FlyoutVibrancy(),
		Content:       ui.View(uw.view),
	})
	appearance.Track(uw.win)
	a.updateWin = uw
	uw.win.OnClosed(func() {
		if a.updateWin == uw {
			a.updateWin = nil
		}
	})
	return uw
}

// fraction 是进度条的值：下载按字节；大小未知或安装中为 -1（不确定进度）。
func (uw *updateWindow) fraction() float64 {
	switch uw.stage {
	case stageDownload:
		if uw.total > 0 {
			return min(1, float64(uw.done)/float64(uw.total))
		}
		return -1
	case stageInstall:
		return -1
	}
	return 1
}

// status 是进度条下方的一行说明。
func (uw *updateWindow) status() string {
	switch uw.stage {
	case stageDownload:
		if uw.total > 0 {
			return fmt.Sprintf("正在下载 %s / %s · %d%%", mb(uw.done), mb(uw.total), int(uw.fraction()*100))
		}
		if uw.done > 0 {
			return "正在下载 " + mb(uw.done)
		}
		return "正在连接…"
	case stageInstall:
		return "正在安装…"
	case stageRestart:
		return "安装完成，即将重启"
	}
	return "更新失败：" + uw.err
}

func mb(n int64) string { return fmt.Sprintf("%.1f MB", float64(n)/(1<<20)) }

func (uw *updateWindow) view(c *ui.Context) {
	t := appearance.Apply(c)
	c.Root().Background(ui.Transparent)
	bg := t.Surface
	if c.Vibrancy() {
		bg = t.Background // 半透明材质：用带遮罩的底色保证文字可读
	}
	title := "正在更新到 v" + uw.version
	if uw.stage == stageFailed {
		title = "更新到 v" + uw.version + " 未完成"
	}
	ui.Column(c).Fill().Background(bg).Border(1, t.Border).Radius(12).Padding(16).Gap(10).
		DragWindow().Children(func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			if uw.icon == nil && uw.app.brandImg != nil {
				uw.icon = ui.NewBitmap(uw.app.brandImg)
			}
			if uw.icon != nil {
				ui.Image(c, uw.icon).Width(24).Height(24)
			}
			ui.Text(c, title).FontSize(14).Bold().Grow(1).SingleLine()
		})
		ui.Box(c).Grow(1) // 标题在上，进度/按钮贴底
		if uw.stage != stageFailed {
			ui.Progress(c, uw.fraction()).FillWidth().Label("更新进度")
			ui.Text(c, uw.status()).FontSize(12).TextColor(t.TextMuted).SingleLine()
			return
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, uw.status()).FontSize(12).TextColor(t.Danger).MaxLines(2).Grow(1)
			if ui.Button(c.Key("close"), "关闭").Clicked() {
				uw.win.Close()
			}
			if ui.PrimaryButton(c.Key("retry"), "重试").Clicked() && uw.app.update != nil {
				uw.app.install()
			}
		})
	})
}
