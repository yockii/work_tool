//go:build !windows

package printing

import (
	"slices"
	"strings"
	"testing"
)

func TestLpArgs(t *testing.T) {
	args := strings.Join(lpArgs(Job{Printer: "EPSON", Copies: 3, Paper: PaperA3, Color: ColorMono,
		Duplex: DuplexLong, Pages: []int{1, 2, 3, 5}, Title: "报价"}), " ")
	for _, want := range []string{"-d EPSON", "-n 3", "media=A3", "page-ranges=1-3,5", "print-color-mode=monochrome",
		"sides=two-sided-long-edge", "-t 报价", "collate=true", "fit-to-page"} {
		if !strings.Contains(args, want) {
			t.Errorf("缺少 %q：%s", want, args)
		}
	}
	def := lpArgs(Job{})
	if slices.Contains(def, "-d") || !slices.Contains(def, "media=A4") {
		t.Errorf("默认任务参数: %v", def)
	}
}
