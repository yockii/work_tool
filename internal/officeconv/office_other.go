//go:build !windows

package officeconv

import "os/exec"

// macOS / Linux 只用 LibreOffice（无 COM 自动化）。
func comEngines() []engine { return nil }

func hideWindow(*exec.Cmd) {}
