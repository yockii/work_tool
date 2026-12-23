//go:build !windows

package scanner

import "context"

// Devices 列出扫描仪。
func Devices() ([]Device, error) { return nil, ErrUnsupported }

// Query 读取扫描仪的能力。
func Query(id string) (Capabilities, error) { return Capabilities{}, ErrUnsupported }

// Scan 扫描，每得到一页回调一次。
func Scan(ctx context.Context, id string, o Options, ev Events) error { return ErrUnsupported }
