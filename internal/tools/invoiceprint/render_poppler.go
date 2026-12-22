//go:build !windows

package invoiceprint

import (
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
)

// renderPoppler 用 poppler 的 pdftoppm 渲染（Linux 桌面多数自带；macOS 可经 Homebrew 安装）。
// 没有它时返回 errNoRenderer：界面只是没有预览，打印与导出不受影响。
func renderPoppler(path string, dpi float64, maxPages int) ([]image.Image, error) {
	bin, err := exec.LookPath("pdftoppm")
	if err != nil {
		return nil, errNoRenderer
	}
	tmp, err := os.MkdirTemp("", "work-tool-render-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	args := []string{"-png", "-r", strconv.Itoa(int(dpi + 0.5))}
	if maxPages > 0 {
		args = append(args, "-l", strconv.Itoa(maxPages))
	}
	args = append(args, path, filepath.Join(tmp, "p"))
	if out, err := exec.Command(bin, args...).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("渲染 PDF 失败：%s", out)
	}
	files, _ := filepath.Glob(filepath.Join(tmp, "p-*.png"))
	sort.Strings(files) // pdftoppm 按页数位宽补零，字典序即页序
	var imgs []image.Image
	for _, f := range files {
		fh, err := os.Open(f)
		if err != nil {
			return nil, err
		}
		img, err := png.Decode(fh)
		fh.Close()
		if err != nil {
			return nil, err
		}
		imgs = append(imgs, img)
	}
	if len(imgs) == 0 {
		return nil, errors.New("渲染 PDF 失败：没有输出")
	}
	return imgs, nil
}

var errNoRenderer = errors.New("此系统无法渲染 PDF 预览（可安装 poppler）")
