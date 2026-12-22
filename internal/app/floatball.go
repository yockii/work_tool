package app

import (
	"math"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/appearance"
	"github.com/yockii/work_tool/internal/buildinfo"
	"github.com/yockii/work_tool/internal/registry"
	"github.com/yockii/work_tool/internal/settings"
)

// 桌面悬浮球：常驻置顶的小圆球，是工具的快捷入口。
//
//   - 单击：弹出工具面板（可聚焦，点外部 / Esc 收起），点工具打开工具窗口
//   - 按住拖动：移动悬浮球（位置记入设置），拖动不算点击
//   - 从资源管理器拖文件到球上：自动弹出面板（不抢焦点），继续拖到工具上
//     松手即打开该工具并带入文件；直接丢在球上则面板保持，点选工具后带入
//
// 交互要点（mygo v0.11 的行为，已用独立原型实测验证）：
//   - 不用 DragWindow：它按下即交给系统移动窗口，元素收不到点击。
//   - 不用 Pressed() 判断按住：它是 CSS :active 语义，指针一出元素就为 false，
//     快速拖动时指针先于窗口跑出球外会“脱手”。改用 Dragged() 的 ok
//     （主键仍按着即为 true，窗口按下时已 SetCapture）。
//   - 快速单击的按下/松开可能落在两帧之间，按住状态看不到，所以开关面板
//     走 Clicked()；而拖动松手时指针仍在球上也会触发 Clicked()，
//     拖动中及拖动结束 300ms 内的 Clicked() 忽略。
//   - 拖文件模式的面板不可聚焦：拖拽过程中焦点在资源管理器，可聚焦的
//     浮出窗口会因失焦立刻关闭。

const (
	ballWindowSize  = 64 // 球窗口边长（DIP）
	ballSize        = 52 // 球本体直径
	ballDragSlop    = 4  // 指针移动超过即视为拖动
	ballClickIgnore = 300 * time.Millisecond
	ballLeaveDelay  = 700 * time.Millisecond // 拖文件离开球和面板多久后收起面板
	panelWidth      = 232
	panelRowHeight  = 48
)

type ballPanelMode int

const (
	panelClick ballPanelMode = iota // 点击弹出：可聚焦，点外部收起
	panelDrag                       // 拖文件弹出：不抢焦点，文件离开后自动收起
)

// floatBall 是悬浮球及其工具面板的状态（只在主线程访问）。
type floatBall struct {
	app     *App
	win     *mygo.Window
	panel   *mygo.Window // 打开中的工具面板；nil 未打开
	mode    ballPanelMode
	icon    *ui.Bitmap
	accepts map[string]bool // 工具 ID → 页面是否实现 registry.FileReceiver
	pending []func()        // 构建期攒下的开窗操作，下一帧开头执行

	// 按住拖动
	pressing    bool
	moved       bool
	startCursor mygo.Point
	startX      int
	startY      int
	dragEndAt   time.Time

	// 拖入文件
	ballOver  bool
	hovered   bool // 鼠标在球上（上一帧）
	panelOver bool
	lastOver  time.Time
	carried   []string // 丢在球上、等待点选工具的文件
}

// showFloatBall 创建并显示悬浮球（已显示则忽略）。
func (a *App) showFloatBall() {
	if a.ball != nil {
		return
	}
	fb := &floatBall{app: a, accepts: map[string]bool{}}
	for _, t := range registry.All() {
		_, ok := t.NewPage().(registry.FileReceiver)
		fb.accepts[t.ID] = ok
	}
	x, y := a.ballPosition()
	fb.win = mygo.NewWindow(mygo.WindowOptions{
		Title:         buildinfo.Name + " 悬浮球",
		Width:         ballWindowSize,
		Height:        ballWindowSize,
		X:             x,
		Y:             y,
		Frameless:     true,
		Transparent:   true,
		AlwaysOnTop:   true,
		SkipTaskbar:   true,
		DisableResize: true,
		DisableShadow: true,
		Content:       ui.View(fb.ballView),
	})
	a.ball = fb
	fb.win.OnClosed(func() {
		if a.ball == fb {
			a.ball = nil
		}
	})
}

// hideFloatBall 关闭悬浮球（连同面板）。
func (a *App) hideFloatBall() {
	if a.ball != nil {
		a.ball.win.Close()
		a.ball = nil
	}
}

// ballPosition 返回悬浮球的初始位置：上次拖到的位置仍在某个显示器
// 工作区内就沿用，否则放在主显示器右侧约 1/3 高处。
func (a *App) ballPosition() (int, int) {
	c := a.cfg
	if c.FloatBallPlaced {
		for _, d := range mygo.Screen.Displays() {
			wa := d.WorkArea
			if c.FloatBallX >= wa.X && c.FloatBallY >= wa.Y &&
				c.FloatBallX+ballWindowSize <= wa.X+wa.Width &&
				c.FloatBallY+ballWindowSize <= wa.Y+wa.Height {
				return c.FloatBallX, c.FloatBallY
			}
		}
	}
	wa := mygo.Screen.PrimaryDisplay().WorkArea
	if wa.Width == 0 {
		return 1200, 300
	}
	return wa.X + wa.Width - ballWindowSize - 24, wa.Y + wa.Height/3
}

// later 把开窗等操作排到下一帧开头执行。
func (fb *floatBall) later(fn func()) {
	fb.pending = append(fb.pending, fn)
	fb.win.Invalidate()
}

func (fb *floatBall) ballView(c *ui.Context) {
	appearance.ApplyLocal(c)
	if ops := fb.pending; len(ops) > 0 {
		fb.pending = nil
		for _, fn := range ops {
			fn()
		}
	}
	t := c.Theme()
	if fb.icon == nil && fb.app.brandImg != nil {
		fb.icon = ui.NewBitmap(fb.app.brandImg)
	}
	c.Root().Background(ui.Transparent)
	breathe := !fb.app.cfg.FloatBallStatic && !c.Preferences().ReduceMotion
	active := fb.hovered || fb.panel != nil || fb.ballOver
	ui.Column(c).Fill().Center().Children(func() {
		ball := ui.Column(c.Key("ball")).Width(ballSize).Height(ballSize).Radius(ballSize / 2).Center()
		fb.hovered = ball.Hovered()
		fb.handleFileDrag(ball)
		fb.handlePointer(ball)
		dropping := fb.ballOver
		ball.Draw(func(p *ui.Painter, r ui.Rect) {
			paintBall(p, r, t.Accent, breathe, active, dropping)
		})
		ball.Children(func() {
			if fb.icon != nil {
				ui.Image(c, fb.icon).Width(ballLogo).Height(ballLogo)
			}
		})
	})
}

// 呼吸灯参数。
const (
	ballLogo     = 34 // 球中 Logo 边长（圆角方形，对角线小于球直径）
	breathPeriod = 3200 * time.Millisecond
	breathFPS    = 30 // 缓慢的明暗变化 30 帧足够平滑，常驻也省电
)

// paintBall 画球：内部透明露出 Logo，边缘一圈强调色描边，描边内侧是向圆心
// 渐隐的光带。呼吸时光带随时间向内伸缩、明暗起伏（只重绘不重建视图）；
// active（悬停、面板打开、文件拖到球上）时光带最亮且不再起伏；
// dropping（文件拖到球上）时整球淡淡染上强调色。
func paintBall(p *ui.Painter, r ui.Rect, accent ui.Color, breathe, active, dropping bool) {
	k := float32(0.35) // 0..1 光带强度；关闭呼吸灯时保持柔和的静态光带
	switch {
	case active:
		k = 1
	case breathe:
		phase := float64(p.Now().UnixMilli()%breathPeriod.Milliseconds()) / float64(breathPeriod.Milliseconds())
		k = float32(0.5 - 0.5*math.Cos(2*math.Pi*phase))
		p.AnimationFrameRate(breathFPS)
	}
	rad := r.W / 2
	// 浅浅的投影，让透明的球在浅色桌面上也有轮廓
	p.Shadow(r, rad, 0, 1, 4, 0, ui.RGBA(0, 0, 0, 0.25))
	if dropping {
		p.Fill(r, accent.Alpha(0.35), rad)
	}
	depth := rad * (0.16 + 0.24*k) // 光带从边缘向内的深度
	p.FillRadialGradient(r, ui.RadialGradient{
		Radius: rad,
		Stops: []ui.GradientStop{
			{Color: accent.Alpha(0), At: 1 - depth/rad},
			{Color: accent.Alpha(0.2 + 0.55*k), At: 1},
		},
	}, rad)
	edge := ui.Rect{X: r.X + 0.75, Y: r.Y + 0.75, W: r.W - 1.5, H: r.H - 1.5}
	p.Stroke(edge, accent.Alpha(0.55+0.45*k), rad, 1.5)
}

// handleFileDrag 处理从其他应用拖到球上的文件。
func (fb *floatBall) handleFileDrag(ball ui.Element) {
	over := ball.FileDragOver()
	if over != fb.ballOver {
		fb.ballOver = over
		fb.lastOver = time.Now()
		if over && fb.panel == nil {
			fb.openPanel(ball.Bounds(), panelDrag)
		}
		if !over {
			fb.scheduleLeaveCheck()
		}
	}
	if files := ball.DroppedFiles(); files != nil {
		// 丢在球上：换成可聚焦面板（点外部可收起），等用户点选工具
		fb.carried = files
		anchor := ball.Bounds()
		if fb.panel != nil {
			fb.panel.Close()
		}
		fb.later(func() { fb.openPanel(anchor, panelClick) })
	}
}

// handlePointer 区分单击（开关面板）与按住拖动（移动悬浮球）。
func (fb *floatBall) handlePointer(ball ui.Element) {
	_, _, holding := ball.Dragged()
	if ball.Clicked() && !fb.moved && time.Since(fb.dragEndAt) > ballClickIgnore {
		if fb.panel != nil {
			fb.panel.Close()
		} else {
			fb.carried = nil
			fb.openPanel(ball.Bounds(), panelClick)
		}
	}
	if holding {
		cur := mygo.Screen.CursorScreenPoint()
		if !fb.pressing {
			fb.pressing, fb.moved = true, false
			fb.startCursor = cur
			fb.startX, fb.startY = fb.win.Position()
		}
		dx, dy := cur.X-fb.startCursor.X, cur.Y-fb.startCursor.Y
		if !fb.moved && (absInt(dx) > ballDragSlop || absInt(dy) > ballDragSlop) {
			fb.moved = true
			if fb.panel != nil {
				fb.panel.Close()
			}
		}
		if fb.moved {
			fb.win.SetPosition(fb.startX+dx, fb.startY+dy)
		}
		return
	}
	if fb.pressing {
		fb.pressing = false
		if fb.moved {
			fb.moved = false
			fb.dragEndAt = time.Now()
			fb.savePosition()
		}
	}
}

func (fb *floatBall) savePosition() {
	a := fb.app
	a.cfg.FloatBallX, a.cfg.FloatBallY = fb.win.Position()
	a.cfg.FloatBallPlaced = true
	_ = settings.SaveApp(a.cfg)
}

// openPanel 在球旁弹出工具面板（空间不够时 mygo 自动翻到另一侧）。
func (fb *floatBall) openPanel(anchor ui.Rect, mode ballPanelMode) {
	fb.mode = mode
	fb.panelOver = false
	h := len(registry.All())*(panelRowHeight+4) + 16 + 36
	anchorRect := mygo.Rectangle{X: int(anchor.X), Y: int(anchor.Y), Width: int(anchor.W), Height: int(anchor.H)}
	panel := mygo.NewFlyout(mygo.FlyoutOptions{
		Parent:    fb.win,
		Anchor:    anchorRect,
		Placement: mygo.PlacementLeftStart,
		Gap:       2, // 紧贴球：拖文件从球移到面板的路径不断
		Width:     panelWidth,
		Height:    h,
		Focusable: mode == panelClick,
		Shadow:    true,
		Vibrancy:  appearance.FlyoutVibrancy(),
		Content:   ui.View(fb.panelView),
	})
	fb.panel = panel
	// 球和面板在缩放比例不同的副屏上时：面板先建在主屏、移到副屏时 Windows 按
	// 新缩放把它等比缩小（mygo 放置浮出窗口时没拦这次缩放），面板变窄、离球远、
	// 底部被截。此时它已在目标屏上，按同一锚点再放置一次即恢复原尺寸。
	go panel.SetAnchor(anchorRect)
	panel.OnClosed(func() {
		if fb.panel == panel { // 换面板（拖入→点选）时旧面板晚到的关闭不影响新面板
			fb.panel = nil
			fb.panelOver = false
			fb.carried = nil
		}
		fb.win.Invalidate()
	})
	fb.win.Invalidate()
}

func (fb *floatBall) panelView(c *ui.Context) {
	appearance.Apply(c)
	t := c.Theme()
	c.Root().Background(ui.Transparent)

	// 拖文件模式：文件离开球和面板一段时间后收起
	if fb.mode == panelDrag && !fb.ballOver && !fb.panelOver && time.Since(fb.lastOver) > ballLeaveDelay {
		fb.panel.Close()
	}

	withFiles := fb.mode == panelDrag || fb.carried != nil
	anyOver := false
	bg := t.Surface
	if c.Vibrancy() {
		bg = t.Background // 亚克力面板：用带遮罩的底色保证文字可读
	}
	ui.Column(c).Fill().Background(bg).Border(1, t.Border).Radius(10).Padding(8).Gap(4).Children(func() {
		for _, tool := range registry.All() {
			tool := tool
			ok := !withFiles || fb.accepts[tool.ID]
			row := ui.Row(c.Key(tool.ID)).Height(panelRowHeight).Gap(10).Padding(0, 8).
				AlignItems(ui.Center).Radius(8)
			if !ok {
				row.Opacity(0.4) // 该工具不接收文件
			}
			if ok && fb.accepts[tool.ID] {
				if row.FileDragOver() {
					anyOver = true
					row.Background(t.SurfaceHover).Border(1, tool.Accent)
				}
				if files := row.DroppedFiles(); files != nil {
					fb.openTool(tool, files)
				}
			}
			if ok && row.Hovered() {
				row.Background(t.SurfaceHover)
			}
			if ok && row.Clicked() {
				fb.openTool(tool, fb.carried)
			}
			row.Children(func() {
				ui.Column(c.Key(tool.ID + "-chip")).Width(32).Height(32).Shrink(0).Children(func() {
					ui.Image(c, fb.app.chipBmp(tool.Accent)).Width(32).Height(32)
					ui.Box(c).Absolute().Left(7).Top(7).Size(18, 18).Shrink(0).
						TextColor(ui.Hex("#FFFFFF")).Children(func() {
						ui.Icon(c, tool.Icon).Width(18).Height(18)
					})
				})
				ui.Text(c, tool.Name).FontSize(13)
			})
		}
		// 底部：提示 / 打开主窗口
		ui.Row(c).Height(28).Padding(0, 8).AlignItems(ui.Center).Children(func() {
			switch {
			case fb.mode == panelDrag:
				ui.Text(c, "拖到工具上松手").FontSize(11).TextColor(t.TextMuted)
			case fb.carried != nil:
				ui.Textf(c, "已带入 %d 个文件，点选工具", len(fb.carried)).FontSize(11).TextColor(t.TextMuted)
			default:
				link := ui.Text(c.Key("main"), "打开主窗口").FontSize(11).TextColor(t.TextMuted)
				if link.Hovered() {
					link.TextColor(t.Accent)
				}
				if link.Clicked() {
					fb.panel.Close()
					fb.app.showLauncher()
				}
			}
		})
	})

	if anyOver != fb.panelOver {
		fb.panelOver = anyOver
		fb.lastOver = time.Now()
		if !anyOver {
			fb.scheduleLeaveCheck()
		}
	}
}

// scheduleLeaveCheck 在收起延时过后重建面板，由 panelView 判断是否收起。
func (fb *floatBall) scheduleLeaveCheck() {
	if p := fb.panel; p != nil {
		time.AfterFunc(ballLeaveDelay+50*time.Millisecond, p.Invalidate)
	}
}

// openTool 收起面板并打开工具（带入文件时交给工具页）。
func (fb *floatBall) openTool(t registry.Tool, files []string) {
	if fb.panel != nil {
		fb.panel.Close()
	}
	fb.later(func() { fb.app.openWithFiles(t, files) })
}

// openWithFiles 打开（或前置）工具窗口，并把文件交给实现了
// registry.FileReceiver 的工具页。
func (a *App) openWithFiles(t registry.Tool, files []string) {
	tw, ok := a.tools[t.ID]
	if ok {
		if tw.win.IsMinimized() {
			tw.win.Restore()
		}
		tw.win.Focus()
	} else {
		tw = a.createTool(t)
	}
	if r, ok := tw.page.(registry.FileReceiver); ok && len(files) > 0 {
		tw.win.Update(func() { r.OpenFiles(files) })
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
