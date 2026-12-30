// Package settings 持久化用户设置（用户配置目录下的 JSON）。
// 文件不存在时返回默认值；用户在设置界面保存后才开始落盘。
package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Config 是应用的用户设置。
type Config struct {
	// UpdateIntervalHours 是自动更新检测间隔（小时）。
	// 默认 72；0 表示关闭自动检测。
	UpdateIntervalHours int `json:"update_interval_hours"`
	// CloseToTray 为 true 时，关闭主窗口是最小化到任务栏托盘。
	CloseToTray bool `json:"close_to_tray"`
	// LastUpdateCheck 是上次（自动或手动）检查更新的时间。
	LastUpdateCheck time.Time `json:"last_update_check"`
	// HideFloatBall 为 true 时不显示桌面悬浮球（默认显示；
	// 用“隐藏”而不是“显示”，老设置文件缺这个字段时也是显示）。
	HideFloatBall bool `json:"hide_float_ball"`
	// FloatBallX/Y 是悬浮球上次被拖到的位置；FloatBallPlaced 为 false 时用默认位置。
	FloatBallX      int  `json:"float_ball_x"`
	FloatBallY      int  `json:"float_ball_y"`
	FloatBallPlaced bool `json:"float_ball_placed"`
	// FloatBallStatic 为 true 时关闭悬浮球的呼吸灯（默认开启）。
	FloatBallStatic bool `json:"float_ball_static"`
	// Appearance/Material/Accent 是外观设置（见 internal/appearance）；
	// 空值为默认：深色、不透明、海蓝。
	Appearance string `json:"appearance"`
	Material   string `json:"material"`
	Accent     string `json:"accent"`
	// Transparency 是半透明材质的透明度百分比；0 为默认（50）。
	Transparency int `json:"transparency"`
	// Hotkeys 是各快捷动作的全局热键（见 Hotkeys）；空为全用默认。
	Hotkeys Hotkeys `json:"hotkeys,omitempty"`

	ToolConfig // 各工具自己记住的选择（JSON 里与上面的字段平铺）
}

// ToolConfig 是各工具记住的选择，由工具用 Update 保存；应用本身的设置用 SaveApp 保存，
// 不会覆盖这一部分。
type ToolConfig struct {
	// 发票打印：上次用的打印机、每张纸张数（0=默认 2）、纸张方向（0 自动 1 纵向 2 横向）、
	// 是否不画裁切框线
	InvoicePrinter  string `json:"invoice_printer"`
	InvoicePerPage  int    `json:"invoice_per_page"`
	InvoiceOrient   int    `json:"invoice_orient"`
	InvoiceNoBorder bool   `json:"invoice_no_border"`
	// 批量打印：上次用的打印机、新文件的默认打印方案（JSON，由批量打印工具解释）、
	// 页面方向（0 自动 1 纵向 2 横向）与缩放（0 适合纸张 1 缩小过大页面 2 实际大小）
	BatchPrinter string          `json:"batch_printer"`
	BatchSchemes json.RawMessage `json:"batch_schemes,omitempty"`
	BatchOrient  int             `json:"batch_orient"`
	BatchScale   int             `json:"batch_scale"`
	// 扫描：上次的选择（JSON，由扫描工具解释）
	Scan json.RawMessage `json:"scan,omitempty"`
	// 公文排版：上次的模板、发文机关等与自定义模板（JSON，由公文排版工具解释）
	DocFormat json.RawMessage `json:"doc_format,omitempty"`
	// 截图：面板记住的选择（JSON，由截图工具解释）
	Screenshot json.RawMessage `json:"screenshot,omitempty"`
}

// Hotkeys 是快捷动作的全局热键，键是动作标识（如 screenshot.capture）。
// 值为热键字符串；"off" 为关闭；没有记的用动作的默认热键。
type Hotkeys map[string]string

// Defaults 返回默认设置。
func Defaults() Config {
	return Config{UpdateIntervalHours: 72, CloseToTray: true}
}

// Path 返回设置文件路径（用户配置目录/work_tool/settings.json）。
func Path() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "work_tool", "settings.json"), nil
}

var mu sync.Mutex // 读写设置文件

// Load 读取设置：文件缺失或损坏时返回默认值。
func Load() Config {
	mu.Lock()
	defer mu.Unlock()
	return load()
}

// Update 读出最新设置、修改后保存：只改自己关心的字段，不影响别处保存的内容。
func Update(change func(c *Config)) error {
	mu.Lock()
	defer mu.Unlock()
	c := load()
	change(&c)
	return save(c)
}

// SaveApp 保存应用本身的设置，各工具记住的选择以文件里的为准
// （应用启动时读入的那份可能已经旧了）。
func SaveApp(app Config) error {
	return Update(func(c *Config) {
		app.ToolConfig = c.ToolConfig
		*c = app
	})
}

func load() Config {
	def := Defaults()
	path, err := Path()
	if err != nil {
		return def
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return def
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return def
	}
	if c.UpdateIntervalHours < 0 {
		c.UpdateIntervalHours = def.UpdateIntervalHours
	}
	return c
}

// Save 保存设置到用户配置目录。
func Save(c Config) error {
	mu.Lock()
	defer mu.Unlock()
	return save(c)
}

func save(c Config) error {
	path, err := Path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}
