// Package appearance 是全应用共用的外观（主题）：明暗、窗口材质、强调色。
//
// 每个窗口在 View 开头调用 Apply 取得并设置主题；创建窗口时用
// WindowVibrancy 作为 WindowOptions.Vibrancy，并在创建后调用 Track，
// 这样在设置里切换材质时，已打开的窗口能即时换上新材质。
//
// Windows 上窗口材质只能在创建窗口时启用（之后可以在云母、亚克力、无之间
// 切换），所以在支持的系统上窗口一律带材质创建，选「不透明」时再关掉。
// 材质是否真的显示由 c.Vibrancy() 决定：Windows 10、系统关闭透明效果、
// 窗口失去焦点时 Windows 会画成纯色，这时主题按不透明配色绘制。
package appearance

import (
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// 明暗模式。
const (
	ModeSystem = "system"
	ModeLight  = "light"
	ModeDark   = "dark"
)

// 窗口材质。
const (
	MaterialNone    = "none"
	MaterialMica    = "mica"
	MaterialAcrylic = "acrylic"
)

// AccentSystem 表示强调色跟随系统。
const AccentSystem = "system"

// Accent 是一种预设强调色。
type Accent struct {
	ID, Name string
	Color    ui.Color
}

// Accents 是预设强调色，第一个为默认。
var Accents = []Accent{
	{"blue", "海蓝", ui.Hex("#4C8DFF")},
	{"indigo", "靛紫", ui.Hex("#7C6CF2")},
	{"teal", "青绿", ui.Hex("#14B8A6")},
	{"green", "竹绿", ui.Hex("#22A55B")},
	{"pink", "樱粉", ui.Hex("#E0567E")},
	{"amber", "琥珀", ui.Hex("#F59E0B")},
}

// Options 是用户的外观设置（与 settings.Config 中的字段一一对应）。
type Options struct {
	Mode     string // ModeSystem / ModeLight / ModeDark；空为深色
	Material string // MaterialNone / MaterialMica / MaterialAcrylic；空为不透明
	Accent   string // 预设 ID、AccentSystem 或 "#RRGGBB"；空为默认
	// Transparency 是半透明材质下的透明度百分比（MinTransparency..MaxTransparency），
	// 越大透出的背景越多；0 为默认。
	Transparency int
}

// 透明度范围与默认值（百分比）。上限留一点遮罩，保证文字始终可读。
const (
	MinTransparency     = 10
	MaxTransparency     = 90
	DefaultTransparency = 50
)

// Normalized 返回补齐默认值后的设置。
func (o Options) Normalized() Options {
	switch o.Mode {
	case ModeSystem, ModeLight, ModeDark:
	default:
		o.Mode = ModeDark
	}
	switch o.Material {
	case MaterialNone, MaterialMica, MaterialAcrylic:
	default:
		o.Material = MaterialNone
	}
	if o.Accent == "" {
		o.Accent = Accents[0].ID
	}
	if o.Transparency == 0 {
		o.Transparency = DefaultTransparency
	}
	o.Transparency = min(max(o.Transparency, MinTransparency), MaxTransparency)
	return o
}

var (
	mu      sync.Mutex
	current = Options{}.Normalized()
	tracked = map[*mygo.Window]bool{}
	cache   = map[themeKey]*ui.Theme{}
)

// Current 返回当前外观设置。
func Current() Options {
	mu.Lock()
	defer mu.Unlock()
	return current
}

// Set 应用新的外观设置：切换明暗、更新已打开窗口的材质并重绘。
// 主线程调用（启动时在 App.Run 之前调用也可以）。
func Set(o Options) {
	o = o.Normalized()
	mu.Lock()
	current = o
	wins := make([]*mygo.Window, 0, len(tracked))
	for w := range tracked {
		wins = append(wins, w)
	}
	mu.Unlock()
	if !headless {
		mygo.Theme.SetSource(themeSource(o.Mode)) // 主线程同步执行；无头时没有主循环
	}
	for _, w := range wins {
		w.SetVibrancy(vibrancyFor(o.Material))
		w.Invalidate()
	}
}

// headless 为 true 时不切换系统外观（无头渲染与测试中没有主循环，
// mygo.Theme.SetSource 会一直等待主线程）。
var headless bool

// Headless 用于测试与离屏渲染：此后 Set 只更新配色，不切换系统外观。
func Headless() { headless = true }

// WindowVibrancy 是创建窗口时的材质：一律带材质创建，以便之后能切换。
func WindowVibrancy() mygo.Vibrancy { return mygo.VibrancyMica }

// Track 让窗口跟随材质设置（立即应用当前材质），窗口关闭后自动移除。
func Track(w *mygo.Window) {
	mu.Lock()
	tracked[w] = true
	m := current.Material
	mu.Unlock()
	w.SetVibrancy(vibrancyFor(m))
	w.OnClosed(func() {
		mu.Lock()
		delete(tracked, w)
		mu.Unlock()
	})
}

// FlyoutVibrancy 是浮出面板（悬浮球工具面板）当前应使用的材质。
func FlyoutVibrancy() mygo.Vibrancy {
	if Current().Material == MaterialNone {
		return mygo.VibrancyNone
	}
	return mygo.VibrancyAcrylic // 浮出面板用亚克力最自然
}

func vibrancyFor(m string) mygo.Vibrancy {
	switch m {
	case MaterialMica:
		return mygo.VibrancyMica
	case MaterialAcrylic:
		return mygo.VibrancyAcrylic
	}
	return mygo.VibrancyNone
}

func themeSource(mode string) mygo.ThemeSource {
	switch mode {
	case ModeLight:
		return mygo.ThemeLight
	case ModeSystem:
		return mygo.ThemeSystem
	}
	return mygo.ThemeDark
}

// Apply 按当前外观为窗口设置主题并返回它。每个窗口的 View 开头调用。
func Apply(c *ui.Context) *ui.Theme {
	o := Current()
	prefs := c.Preferences()
	k := themeKey{
		dark:        isDark(o.Mode),
		translucent: c.Vibrancy() && !prefs.ReduceTransparency,
		material:    o.Material,
		tr:          o.Transparency,
		accent:      ResolveAccent(o.Accent, prefs.Accent),
		contrast:    prefs.HighContrast,
	}
	mu.Lock()
	t := cache[k]
	if t == nil {
		t = BuildWith(k.dark, k.translucent, k.material, k.tr, k.accent)
		if k.contrast {
			t.Border = t.TextMuted
		}
		cache[k] = t
	}
	mu.Unlock()
	c.SetTheme(t)
	return t
}

// ApplyLocal 与 Apply 相同，但用于没有窗口材质的界面（悬浮球）：始终不透明配色。
func ApplyLocal(c *ui.Context) *ui.Theme {
	o := Current()
	t := Build(isDark(o.Mode), false, MaterialNone, ResolveAccent(o.Accent, c.Preferences().Accent))
	c.SetTheme(t)
	return t
}

type themeKey struct {
	dark, translucent bool
	material          string
	tr                int
	accent            ui.Color
	contrast          bool
}

func isDark(mode string) bool {
	switch mode {
	case ModeLight:
		return false
	case ModeSystem:
		return !headless && mygo.Theme.IsDark()
	}
	return true
}

// ResolveAccent 把强调色设置解析成颜色：预设 ID、"#RRGGBB"，
// 或跟随系统（系统没有强调色时用默认）。
func ResolveAccent(id string, system ui.Color) ui.Color {
	if id == AccentSystem {
		if system.A > 0 {
			return system
		}
		return Accents[0].Color
	}
	for _, a := range Accents {
		if a.ID == id {
			return a.Color
		}
	}
	if strings.HasPrefix(id, "#") && (len(id) == 7 || len(id) == 4) {
		return ui.Hex(id)
	}
	return Accents[0].Color
}

// palette 是一套表面配色。
type palette struct {
	bg, surface, hover, pressed, border, text, muted ui.Color
}

var (
	darkSolid = palette{ui.Hex("#17181C"), ui.Hex("#1F2228"), ui.Hex("#272B33"), ui.Hex("#2E333D"),
		ui.Hex("#2E333D"), ui.Hex("#EAEDF2"), ui.Hex("#969EAB")}
	lightSolid = palette{ui.Hex("#F4F5F8"), ui.Hex("#FFFFFF"), ui.Hex("#EEF1F6"), ui.Hex("#E4E8EF"),
		ui.Hex("#E1E5EB"), ui.Hex("#1D2330"), ui.Hex("#636B78")}
)

// glass 返回半透明配色：底色压一层遮罩让文字可读，表面用白色薄层区分层级。
// tr 是透明度（0..1）：越大遮罩越薄、透出的背景越多。亚克力透出后面窗口的
// 内容，比只按壁纸着色的云母多压一些遮罩。
func glass(dark bool, material string, tr float32) palette {
	white, black := ui.Hex("#FFFFFF"), ui.Hex("#000000")
	extra := float32(0)
	if material == MaterialAcrylic {
		extra = 0.1
	}
	if dark {
		bgA := min(0.95, 0.88-0.9*tr+extra) // 默认 50%：云母 0.43，亚克力 0.53
		return palette{ui.Hex("#121419").Alpha(bgA), white.Alpha(0.06), white.Alpha(0.10), white.Alpha(0.14),
			white.Alpha(0.11), ui.Hex("#F2F4F8"), ui.Hex("#AEB4C0")}
	}
	bgA := min(0.95, 0.8-0.9*tr+extra) // 默认 50%：云母 0.35，亚克力 0.45
	surfA := 0.9 - 0.55*tr             // 卡片也随之变透
	return palette{ui.Hex("#F7F8FA").Alpha(max(bgA, 0.02)), white.Alpha(surfA), white.Alpha(min(1, surfA+0.2)), black.Alpha(0.05),
		black.Alpha(0.09), ui.Hex("#161B26"), ui.Hex("#545D6B")}
}

// Build 生成默认透明度的主题（导出供测试与效果图渲染使用）。
func Build(dark, translucent bool, material string, accent ui.Color) *ui.Theme {
	return BuildWith(dark, translucent, material, DefaultTransparency, accent)
}

// BuildWith 按透明度百分比生成主题。
func BuildWith(dark, translucent bool, material string, transparency int, accent ui.Color) *ui.Theme {
	var t *ui.Theme
	var p palette
	if dark {
		t, p = ui.DarkTheme(), darkSolid
	} else {
		t, p = ui.LightTheme(), lightSolid
	}
	if translucent {
		p = glass(dark, material, float32(transparency)/100)
	}
	t = t.WithAccent(accent)
	t.Background = p.bg
	t.Surface = p.surface
	t.SurfaceHover = p.hover
	t.SurfacePressed = p.pressed
	t.Border = p.border
	t.Text = p.text
	t.TextMuted = p.muted
	t.InactiveAccent = t.Accent // 工具窗口失焦时仍保留强调色
	t.Radius = 8
	return t
}
