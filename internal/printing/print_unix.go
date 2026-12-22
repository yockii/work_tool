//go:build !windows

// print_unix.go 是 macOS / Linux 打印：都走系统自带的 CUPS 打印服务
// （lpstat 列打印机、lp 提交任务），PDF 直接交给它，保持矢量清晰。
package printing

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
)

// lpstat 以英文输出运行，便于解析（中文系统下输出会被本地化）。
func cupsCmd(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
	return cmd
}

// Printers 列出 CUPS 里的打印机，默认打印机排在最前。
func Printers() ([]Printer, error) {
	ctx := context.Background()
	if _, err := exec.LookPath("lpstat"); err != nil {
		return nil, errors.New("没有找到系统打印服务（CUPS），请先安装并添加打印机")
	}
	out, err := cupsCmd(ctx, "lpstat", "-p").Output()
	if err != nil && len(out) == 0 {
		return nil, nil // 没有任何打印机时 lpstat 以非零退出
	}
	def := ""
	if d, err := cupsCmd(ctx, "lpstat", "-d").Output(); err == nil {
		if _, after, ok := strings.Cut(string(d), "destination:"); ok {
			def = strings.TrimSpace(after)
		}
	}
	return parseLpstat(out, def), nil
}

// PrinterSettingsDialog 在 CUPS 下没有驱动首选项窗口。
func PrinterSettingsDialog(hwnd uintptr, printer string, current []byte) ([]byte, error) {
	return nil, ErrUnsupported
}

// PaperSizes 返回打印机支持的常用纸张（lpoptions）；读不到时返回 nil（视为不限制）。
func PaperSizes(printer string) []Paper {
	args := []string{"-l"}
	if printer != "" {
		args = []string{"-p", printer, "-l"}
	}
	out, err := cupsCmd(context.Background(), "lpoptions", args...).Output()
	if err != nil {
		return nil
	}
	return parseLpoptionsPapers(out)
}

// lpArgs 把打印任务翻译成 lp 的参数（不含文件名）。
func lpArgs(job Job) []string {
	title := job.Title
	if title == "" {
		title = "文档"
	}
	args := []string{"-n", strconv.Itoa(job.copies()), "-t", title,
		"-o", "media=" + job.paper().cups, "-o", "collate=true"}
	if job.Printer != "" {
		args = append([]string{"-d", job.Printer}, args...)
	}
	if job.Pages != nil {
		args = append(args, "-o", "page-ranges="+FormatPages(job.Pages))
	}
	switch job.Orient {
	case OrientPortrait:
		args = append(args, "-o", "orientation-requested=3")
	case OrientLandscape:
		args = append(args, "-o", "orientation-requested=4")
	}
	switch job.Scale {
	case ScaleFit:
		args = append(args, "-o", "print-scaling=fit", "-o", "fit-to-page")
	case ScaleFill:
		args = append(args, "-o", "print-scaling=fill")
	case ScaleActual:
		args = append(args, "-o", "print-scaling=none")
	case ScaleShrink:
		args = append(args, "-o", "print-scaling=auto-fit")
	}
	switch job.Color {
	case ColorMono:
		args = append(args, "-o", "print-color-mode=monochrome", "-o", "ColorModel=Gray")
	case ColorColor:
		args = append(args, "-o", "print-color-mode=color")
	}
	switch job.Duplex {
	case DuplexNone:
		args = append(args, "-o", "sides=one-sided")
	case DuplexLong:
		args = append(args, "-o", "sides=two-sided-long-edge")
	case DuplexShort:
		args = append(args, "-o", "sides=two-sided-short-edge")
	}
	return args
}

// Print 用 lp 把 PDF 交给 CUPS；OutputFile 非空时只把 PDF 复制过去。
func Print(ctx context.Context, pdfPath string, job Job) error {
	if job.OutputFile != "" {
		data, err := os.ReadFile(pdfPath)
		if err != nil {
			return err
		}
		return os.WriteFile(job.OutputFile, data, 0o644)
	}
	if _, err := exec.LookPath("lp"); err != nil {
		return errors.New("没有找到系统打印服务（CUPS），请先安装并添加打印机")
	}
	if ps := PaperSizes(job.Printer); ps != nil && !slices.Contains(ps, job.paper()) {
		return fmt.Errorf("打印机「%s」不支持 %s 纸", job.Printer, job.paper().Name)
	}
	args := append(lpArgs(job), pdfPath)
	if out, err := cupsCmd(ctx, "lp", args...).CombinedOutput(); err != nil {
		return fmt.Errorf("提交打印失败：%s", strings.TrimSpace(string(out)))
	}
	return nil
}
