// Package uiutil 是各工具界面共用的小件。
package uiutil

import "math"

// wheelZoomStep 是滚轮每单位 DY 的缩放指数系数。MyGo 在 Windows 上把一格滚轮换成
// 约 99 单位的 DY（系统默认每格 3 行、每行 33），所以一格放大到约 1.22 倍；
// 触控板发来的零碎 DY 按比例连续缩放。
const wheelZoomStep = 0.002

// WheelZoom 把滚轮事件的 DY 换成缩放倍率：向前滚放大、向后滚缩小，与常见看图软件一致。
// MyGo 的约定是「向下滚为正」（Windows 上 DY = -Δ·行数·33），向前滚 DY 是负数，
// 照直觉写成 DY 为正时放大就反了。各工具的看图缩放一律用它，手感才一致。
func WheelZoom(dy float32) float64 {
	return math.Exp(-float64(dy) * wheelZoomStep)
}
