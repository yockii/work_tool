package screenshot

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/png"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/registry"
	"github.com/yockii/work_tool/internal/screencap"
)

// 截图工具：框选截屏、自动滚动的长截图，以及截完后留着截图、可以圈重点加文字的面板。
// 只做了 Windows：其它系统没有截屏接口，整个工具不注册。

const (
	toolID  = "screenshot"
	QuickID = "screenshot.capture" // 快捷动作的标识，设置里记热键也用它
	// DefaultHotkey 是开始截图的默认全局热键；用户可在设置里改或关掉。
	DefaultHotkey = "Ctrl+Alt+P"
)

// HotkeyPresets 是设置里可选的几个热键。
var HotkeyPresets = []string{"Ctrl+Alt+P", "Ctrl+Alt+X", "Ctrl+Shift+Space", "Alt+Q", "F8"}

var (
	iconPlus  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M12 5v14"/><path d="M5 12h14"/></svg>`))
	iconMinus = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M5 12h14"/></svg>`))
)

var iconShot = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M6 2v14a2 2 0 0 0 2 2h14"/><path d="M18 22V8a2 2 0 0 0-2-2H2"/></svg>`))

//go:embed skill.md
var skillMarkdown string

func init() {
	if runtime.GOOS != "windows" {
		return // 其它系统还没有截屏接口
	}
	// 快捷动作（热键、托盘的「截图」）不在这里登记，由应用那边登记：它的 Run 直接引用
	// 截图的界面代码，放在工具包里会把整套界面栈链进不需要界面的 MCP 服务端。
	registry.Register(registry.Tool{
		Meta: registry.Meta{
			ID:        toolID,
			Name:      "截图",
			Desc:      "框选截屏、自动滚动长截图；截完留在面板里圈重点、加文字",
			Accent:    ui.Hex("#F59E0B"),
			Order:     36,
			Icon:      iconShot,
			WinWidth:  1120,
			WinHeight: 760,
		},
		NewPage: func() registry.Page { return newPage() },
		SkillMD: skillMarkdown,
		CLI: []registry.CLICommand{
			{
				Name:  "screenshot",
				Usage: "screenshot [-o 输出.png] [--region x,y,w,h] [--window 标题片段] [--monitor N] [--delay 毫秒] [--format png|jpg]",
				Run:   runShotCLI,
			},
			{
				Name:  "screenshot-scroll",
				Usage: "screenshot-scroll -o 长图.png --region x,y,w,h [--step 格数] [--max-height 像素]",
				Run:   runScrollCLI,
			},
		},
	})
}

// StartCapture 由应用的热键、托盘菜单调用：开始一次截图。long 为真时是为长截图选区。
func StartCapture(long bool) { startCapture(long) }

// Busy 报告有没有截图正在进行（选区还没结束）；进行中再触发会被忽略。
func Busy() bool { return current != nil }

// 包级状态：进行中的截图、历史目录、打开着的面板。面板打开前截完的图先记在 pending。
var (
	current *session
	shots   *history
	live    *page
	pending *entry
)

func shotStore() *history {
	if shots == nil {
		shots = openHistory("")
	}
	return shots
}

// endSession 在覆盖层全部收起后调用：解锁截图入口，刷新托盘。
func endSession() {
	current = nil
	if h := registry.Hooks.SetBusy; h != nil {
		h(QuickID, false)
	}
}

// startCapture 开始一次截图：先藏起本程序窗口，截下整个桌面，在每台显示器上盖一层选区覆盖层。
// long 为真时是为长截图选区。
func startCapture(long bool) {
	if current != nil {
		return // 进行中再触发直接忽略
	}
	var restore func()
	if h := registry.Hooks.HideAppWindows; h != nil {
		restore = h()
	}
	screencap.Flush()
	screencap.Flush()
	time.Sleep(60 * time.Millisecond) // 等隐藏生效、桌面合成完
	s := &session{long: long, restore: restore}
	for _, d := range mygo.Screen.Displays() {
		if o := newOverlay(s, d); o != nil {
			s.overlays = append(s.overlays, o)
		}
	}
	if len(s.overlays) == 0 {
		if restore != nil {
			restore()
		}
		mygo.Dialog.Error("截图", "没能建出截图窗口。")
		return
	}
	current = s
	if h := registry.Hooks.SetBusy; h != nil {
		h(QuickID, true)
	}
	for _, o := range s.overlays {
		o.win.Show()
	}
	if o := s.cursorLayer(); o != nil {
		o.win.Focus() // 光标在哪层，键就从哪层收
	}
}

// finish 结束这次截图：收起覆盖层、恢复本程序窗口，把结果存进历史、复制并显示在面板里。
func (s *session) finish(img *image.RGBA, kind, note string) {
	disp := s.activeDisplay()
	s.close()
	go func() {
		e, err := shotStore().add(img, kind)
		if err != nil {
			mygo.RunOnMain(func() { mygo.Dialog.Error("截图", "截图没能保存下来："+err.Error()) })
			return
		}
		msg := note
		if loadChoices().AutoCopy {
			if data, err := pngBytes(img); err == nil && mygo.Clipboard.WriteImage(data) == nil {
				msg = strings.TrimSpace(fmt.Sprintf("已复制到剪贴板 %d × %d", e.W, e.H) + " " + note)
			}
		}
		mygo.RunOnMain(func() {
			if msg != "" {
				showToast(msg, disp)
			}
			showInPanel(&e)
		})
	}()
}

// activeDisplay 是选区所在的显示器；提示条显示在那里。
func (s *session) activeDisplay() mygo.Display {
	if o := s.active; o != nil {
		return o.disp
	}
	for _, o := range s.overlays {
		if o.disp.Primary {
			return o.disp
		}
	}
	if len(s.overlays) > 0 {
		return s.overlays[0].disp
	}
	return mygo.Screen.PrimaryDisplay()
}

// showInPanel 把一张截图显示在面板里；面板没开就先打开。
func showInPanel(e *entry) {
	if live != nil {
		live.show(e)
		if live.win != nil {
			live.win.Show()
			live.win.Focus()
		}
		return
	}
	pending = e
	if h := registry.Hooks.OpenTool; h != nil {
		h(toolID)
	}
}

// pngBytes 把图编成 PNG（快速压缩：剪贴板、临时文件用）。
func pngBytes(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
