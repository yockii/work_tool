//go:build !windows

// screencap_other.go 是其它系统上的占位：都没有实现，截屏返回 ErrUnsupported。
package screencap

import "image"

func Monitors() []Monitor                          { return nil }
func MonitorOf(uintptr) (Monitor, bool)            { return Monitor{}, false }
func Capture(image.Rectangle) (*image.RGBA, error) { return nil, ErrUnsupported }
func Cursor() image.Point                          { return image.Point{} }
func SetCursor(image.Point)                        {}
func WindowAt(image.Point) (Window, bool)          { return Window{}, false }
func Windows() []Window                            { return nil }
func CaptureWindow(uintptr) (*image.RGBA, error)   { return nil, ErrUnsupported }
func WindowBounds(uintptr) (image.Rectangle, bool) { return image.Rectangle{}, false }
func Activate(uintptr) error                       { return ErrUnsupported }
func Wheel(image.Point, int) error                 { return ErrUnsupported }
func PolishOverlay(uintptr)                        {}
func Flush()                                       {}
