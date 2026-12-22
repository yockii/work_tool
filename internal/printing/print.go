// Package printing 是各工具共用的打印底层：列出打印机、把 PDF 交给打印机
// （纸张、份数、黑白/彩色、单双面、页码范围、缩放），以及把 PDF 页渲染成图片（预览）。
//
// Windows 用系统自带的 PDF 渲染（Windows.Data.Pdf）+ GDI 交驱动；macOS / Linux
// 交给系统的 CUPS（lp）。打印机的连接（USB/网络/WSD）由系统与驱动负责，这里只用打印机名。
package printing

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// Printer 是系统里已安装的一台打印机。
type Printer struct {
	Name    string
	Default bool   // 系统默认打印机
	Problem string // 非空表示当前有问题（脱机、缺纸、卡纸……），打印前提示用户
}

// Paper 是纸张规格。
type Paper struct {
	Name     string  // 界面显示名，如 "A4"
	WMM, HMM float64 // 纵向时的宽、高（毫米）
	dm       uint16  // Windows DEVMODE dmPaperSize
	cups     string  // CUPS media 名
}

// 常用纸张。零值 Paper 按 A4 处理。
var (
	PaperA4     = Paper{"A4", 210, 297, 9, "A4"}
	PaperA3     = Paper{"A3", 297, 420, 8, "A3"}
	PaperA5     = Paper{"A5", 148, 210, 11, "A5"}
	PaperB5     = Paper{"B5", 182, 257, 13, "B5"} // JIS B5（国内常用的 B5）
	PaperLetter = Paper{"Letter", 215.9, 279.4, 1, "Letter"}
	Papers      = []Paper{PaperA4, PaperA3, PaperA5, PaperB5, PaperLetter}
)

// PaperByName 按名字（不分大小写）找纸张；找不到返回 false。
func PaperByName(name string) (Paper, bool) {
	for _, p := range Papers {
		if strings.EqualFold(p.Name, strings.TrimSpace(name)) {
			return p, true
		}
	}
	return Paper{}, false
}

// Orientation 是纸张方向。
type Orientation int

const (
	OrientAuto      Orientation = iota // 每页按页面形状自动选纵向/横向
	OrientPortrait                     // 纵向
	OrientLandscape                    // 横向
)

// Scale 是页面放到纸上的方式。
type Scale int

const (
	ScaleFit    Scale = iota // 等比缩放到可打印区域（不被页边裁掉）
	ScaleShrink              // 实际大小；超出可打印区域时才缩小
	ScaleActual              // 实际大小（1:1），居中
	ScaleFill                // 等比铺满整张纸（已含留白的拼版结果用）
)

// ColorMode 是彩色/黑白；ColorDefault 沿用打印机自己的设置。
type ColorMode int

const (
	ColorDefault ColorMode = iota
	ColorColor
	ColorMono
)

// Duplex 是单双面；DuplexDefault 沿用打印机自己的设置。
type Duplex int

const (
	DuplexDefault Duplex = iota
	DuplexNone           // 单面
	DuplexLong           // 双面，长边翻转（常规书本式）
	DuplexShort          // 双面，短边翻转（便签本式）
)

// Job 是一次打印任务的参数。
type Job struct {
	Printer string // 打印机名；空=系统默认
	Copies  int    // 份数（≤0 按 1），逐份打印
	Paper   Paper  // 纸张；零值为 A4
	Orient  Orientation
	Scale   Scale
	Color   ColorMode
	Duplex  Duplex
	Pages   []int  // 要打印的页（从 1 开始，升序）；nil=全部
	Title   string // 打印队列里显示的文档名
	// Settings 是打印机首选项（Windows 为驱动的 DEVMODE；其它系统不用）；nil=打印机默认。
	// 上面明确给出的纸张、份数、方向、颜色、双面会覆盖其中对应项。
	Settings []byte
	// OutputFile 非空时打印到该文件（虚拟打印机与测试用），不弹保存对话框
	OutputFile string
}

func (j Job) paper() Paper {
	if j.Paper.Name == "" {
		return PaperA4
	}
	return j.Paper
}

func (j Job) copies() int { return max(j.Copies, 1) }

// ErrUnsupported 表示当前系统不支持该操作。
var ErrUnsupported = errors.New("当前系统不支持")

// PrintDPI 是 Windows 打印时把 PDF 渲染成位图的最高分辨率（纸面上的像素密度）：
// 300dpi 下小字清晰，A4 一页约 35MB 内存；打印机分辨率更低时按打印机的来。
const PrintDPI = 300

// ParsePages 解析页码范围（从 1 开始）："" 或「全部」为全部页（返回 nil）；
// 支持 "1-3,5"、"2-"（到最后一页）、中文逗号与顿号、空格。结果升序去重。
func ParsePages(spec string, count int) ([]int, error) {
	s := strings.TrimSpace(spec)
	if s == "" || s == "全部" || strings.EqualFold(s, "all") {
		return nil, nil
	}
	s = strings.NewReplacer("，", ",", "、", ",", "；", ",", ";", ",", "－", "-", "—", "-", "–", "-", "~", "-", "～", "-", " ", "").Replace(s)
	var pages []int
	for _, part := range strings.Split(s, ",") {
		if part == "" {
			continue
		}
		lo, hi, isRange := strings.Cut(part, "-")
		a, err := strconv.Atoi(lo)
		if err != nil {
			return nil, fmt.Errorf("页码「%s」看不懂，请写成 1-3,5 这样", part)
		}
		b := a
		if isRange {
			if hi == "" {
				b = count
			} else if b, err = strconv.Atoi(hi); err != nil {
				return nil, fmt.Errorf("页码「%s」看不懂，请写成 1-3,5 这样", part)
			}
		}
		if a < 1 || b < a {
			return nil, fmt.Errorf("页码「%s」不对", part)
		}
		if count > 0 && b > count {
			return nil, fmt.Errorf("页码「%s」超出了文档的 %d 页", part, count)
		}
		for p := a; p <= b; p++ {
			pages = append(pages, p)
		}
	}
	if len(pages) == 0 {
		return nil, errors.New("没有要打印的页")
	}
	slices.Sort(pages)
	return slices.Compact(pages), nil
}

// FormatPages 把升序页码写成 "1-3,5" 的紧凑形式（nil 为空串，即全部）。
func FormatPages(pages []int) string {
	var b strings.Builder
	for i := 0; i < len(pages); {
		j := i
		for j+1 < len(pages) && pages[j+1] == pages[j]+1 {
			j++
		}
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Itoa(pages[i]))
		if j > i {
			b.WriteString("-" + strconv.Itoa(pages[j]))
		}
		i = j + 1
	}
	return b.String()
}

// sheetGeom 是一张纸在打印设备上的几何信息（设备像素）。
// 坐标原点在可打印区域左上角；物理纸面从 (-OffX, -OffY) 开始。
type sheetGeom struct {
	DPIX, DPIY     float64 // 设备分辨率
	PhysW, PhysH   float64 // 整张纸
	OffX, OffY     float64 // 可打印区域相对纸面左上角的偏移
	PrintW, PrintH float64 // 可打印区域
}

// place 计算一页（宽高为英寸）放到纸上的目标矩形（设备像素），以及相对实际大小的缩放比。
func place(pageW, pageH float64, g sheetGeom, s Scale) (x, y, w, h, scale float64) {
	actualW, actualH := pageW*g.DPIX, pageH*g.DPIY
	fit := func(bw, bh float64) float64 { return math.Min(bw/actualW, bh/actualH) }
	switch s {
	case ScaleFill:
		scale = fit(g.PhysW, g.PhysH)
	case ScaleActual:
		scale = 1
	case ScaleShrink:
		scale = math.Min(1, fit(g.PrintW, g.PrintH))
	default:
		scale = fit(g.PrintW, g.PrintH)
	}
	w, h = actualW*scale, actualH*scale
	if s == ScaleFit || (s == ScaleShrink && scale < 1) {
		// 居中在可打印区域内
		return (g.PrintW - w) / 2, (g.PrintH - h) / 2, w, h, scale
	}
	// 居中在整张纸上
	return (g.PhysW-w)/2 - g.OffX, (g.PhysH-h)/2 - g.OffY, w, h, scale
}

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

// parseLpoptionsPapers 从 `lpoptions -p X -l` 的 PageSize 行取出支持的纸张：
//
//	PageSize/Media Size: Letter *A4 A3 Env10
func parseLpoptionsPapers(out []byte) []Paper {
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		line := sc.Text()
		key, vals, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if k, _, _ := strings.Cut(key, "/"); k != "PageSize" && k != "media" {
			continue
		}
		var ps []Paper
		for _, p := range Papers { // 按 Papers 的顺序（常用的在前）
			for _, v := range strings.Fields(vals) {
				if strings.EqualFold(strings.TrimPrefix(v, "*"), p.cups) {
					ps = append(ps, p)
					break
				}
			}
		}
		return ps
	}
	return nil
}

// PageCount 读 PDF 的页数（宽松校验，兼容各家软件导出的 PDF）。
func PageCount(path string) (int, error) {
	conf := model.NewDefaultConfiguration()
	conf.ValidationMode = model.ValidationRelaxed
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	n, err := api.PageCount(context.Background(), f, conf)
	if err != nil {
		return 0, fmt.Errorf("读取 PDF 页数失败：%w", err)
	}
	return n, nil
}
