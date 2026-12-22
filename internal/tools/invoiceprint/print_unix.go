//go:build !windows

// print_unix.go 是 macOS / Linux 打印：都走系统自带的 CUPS 打印服务
// （lpstat 列打印机、lp 提交任务），拼版好的 PDF 直接交给它，保持矢量清晰。
// 打印机的连接（USB/网络）由 CUPS 与驱动负责，这里只用打印机名。
package invoiceprint

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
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

// Print 用 lp 把 PDF 交给 CUPS（A4、逐份）；OutputFile 非空时只把 PDF 复制过去。
func Print(ctx context.Context, pdfPath string, job PrintJob) error {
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
	copies := job.Copies
	if copies < 1 {
		copies = 1
	}
	title := job.Title
	if title == "" {
		title = "发票"
	}
	args := []string{"-n", strconv.Itoa(copies), "-t", title, "-o", "media=A4", "-o", "collate=true"}
	if job.Printer != "" {
		args = append([]string{"-d", job.Printer}, args...)
	}
	args = append(args, pdfPath)
	if out, err := cupsCmd(ctx, "lp", args...).CombinedOutput(); err != nil {
		return fmt.Errorf("提交打印失败：%s", strings.TrimSpace(string(out)))
	}
	return nil
}
