// Package scanner 控制扫描仪：列出设备、读取能力、扫描出图片。
//
// Windows 上用系统的 WIA 2.0 接口（不需要厂商软件，网络与 USB 扫描仪都走它）；
// 其它系统暂不支持。
package scanner

import (
	"errors"
	"image"
)

// Device 是一台扫描仪。
type Device struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Source 是纸张来源。
type Source int

const (
	Flatbed Source = iota // 平板玻璃，一次一页
	Feeder                // 进纸器，一次扫完所有纸
)

// Color 是色彩模式。
type Color int

const (
	Colorful   Color = iota // 彩色
	Gray                    // 灰度
	BlackWhite              // 黑白
)

// Caps 是一种来源的能力。
type Caps struct {
	DPIs       []int   `json:"dpis"`   // 可选分辨率（升序）
	Colors     []Color `json:"colors"` // 可选色彩模式
	MaxW, MaxH float64 // 最大幅面（英寸）；0=未知
	Duplex     bool    `json:"duplex"`
}

// Capabilities 是一台扫描仪的能力；没有某种来源时对应项为 nil。
type Capabilities struct {
	Flatbed, Feeder *Caps
}

// Of 返回某种来源的能力。
func (c Capabilities) Of(s Source) *Caps {
	if s == Feeder {
		return c.Feeder
	}
	return c.Flatbed
}

// Options 是一次扫描的设置。
type Options struct {
	Source Source
	Color  Color
	DPI    int
	Duplex bool    // 仅进纸器
	W, H   float64 // 扫描区域（英寸）；0=最大幅面
}

// Page 是扫描出的一页。
type Page struct {
	Image image.Image
	DPI   int
}

// Events 是扫描过程中的回调（在扫描协程里依次调用，可为 nil）。
type Events struct {
	Progress func(page, percent int) // 正在扫描第几页（从 1 起）、本页百分比
	Page     func(Page) error        // 得到一页；返回错误则停止扫描
}

var (
	// ErrUnsupported 表示当前系统不支持扫描。
	ErrUnsupported = errors.New("目前只支持在 Windows 上扫描")
	// ErrNoPaper 表示进纸器里没有纸。
	ErrNoPaper = errors.New("进纸器里没有纸，请放好后再试")
)
