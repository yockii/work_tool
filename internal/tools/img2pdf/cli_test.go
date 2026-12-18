package img2pdf

import (
	"context"
	"image/color"
	"os"
	"path/filepath"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
)

// CLI convert 子命令冒烟：走与 GUI/MCP 同一管线。
func TestCLIconvert(t *testing.T) {
	dir := t.TempDir()
	p1 := solidPNG(t, dir, "a.png", 800, 600, color.RGBA{230, 230, 226, 255})
	out := filepath.Join(dir, "cli.pdf")

	if err := runConvertCLI([]string{p1, "-o", out}); err != nil {
		t.Fatal(err)
	}
	if cnt, err := api.PageCountFile(context.Background(), out); err != nil || cnt != 1 {
		t.Fatalf("页数=%d err=%v, want 1", cnt, err)
	}
	// 不写后缀也应补上
	out2 := filepath.Join(dir, "noext")
	if err := runConvertCLI([]string{p1, "-o", out2}); err != nil {
		t.Fatal(err)
	}
	if _, serr := os.Stat(out2 + ".pdf"); serr != nil {
		t.Fatalf("应生成 noext.pdf: %v", serr)
	}
}
