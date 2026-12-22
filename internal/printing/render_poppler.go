//go:build !windows

package printing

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
	return renderPopplerRange(path, dpi, 1, maxPages)
}

// renderPopplerRange 渲染第 first 到 last 页（last≤0 到最后一页）。
func renderPopplerRange(path string, dpi float64, first, last int) ([]image.Image, error) {
	bin, err := exec.LookPath("pdftoppm")
	if err != nil {
		return nil, errNoRenderer
	}
	tmp, err := os.MkdirTemp("", "work-tool-render-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	args := []string{"-png", "-r", strconv.Itoa(int(dpi + 0.5)), "-f", strconv.Itoa(max(first, 1))}
	if last > 0 {
		args = append(args, "-l", strconv.Itoa(last))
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

// popplerPage 用 poppler 渲染单页（pdfinfo 不可用时总页数为 0）。
func popplerPage(path string, page int, dpi float64) (image.Image, int, error) {
	imgs, err := renderPopplerRange(path, dpi, page, page)
	if err != nil {
		return nil, 0, err
	}
	n, _ := PageCount(path)
	return imgs[0], n, nil
}
