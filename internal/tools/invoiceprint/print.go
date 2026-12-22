package invoiceprint

import (
	"bufio"
	"bytes"
	"errors"
	"strings"
)

// Printer 是系统里已安装的一台打印机。
type Printer struct {
	Name    string
	Default bool   // 系统默认打印机
	Problem string // 非空表示当前有问题（脱机、缺纸、卡纸……），打印前提示用户
}

// PrintJob 是一次打印任务的参数。
type PrintJob struct {
	Printer   string // 打印机名；空=系统默认
	Copies    int    // 份数（≤0 按 1）
	Landscape bool   // 纸张横向（与拼版结果一致）
	Title     string // 打印队列里显示的文档名
	// Settings 是打印机首选项（Windows 为驱动的 DEVMODE；其它系统不用）；nil=打印机默认
	Settings []byte
	// OutputFile 非空时打印到该文件（虚拟打印机与测试用），不弹保存对话框
	OutputFile string
}

// ErrUnsupported 表示当前系统不支持该操作。
var ErrUnsupported = errors.New("当前系统不支持")

// PrintDPI 是 Windows 打印时把 PDF 渲染成位图的最高分辨率：
// 300dpi 下发票小字清晰，A4 一页约 35MB 内存；打印机分辨率更低时按打印机的来。
const PrintDPI = 300

// parseLpstat 解析 `lpstat -p` 的输出：
//
//	printer HP_LaserJet is idle.  enabled since ...
//	printer Office disabled since ... -
func parseLpstat(out []byte, def string) []Printer {
	var ps []Printer
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 3 || f[0] != "printer" {
			continue
		}
		p := Printer{Name: f[1], Default: f[1] == def}
		if strings.Contains(sc.Text(), "disabled") {
			p.Problem = "已停用"
		}
		if p.Default {
			ps = append([]Printer{p}, ps...)
		} else {
			ps = append(ps, p)
		}
	}
	return ps
}
