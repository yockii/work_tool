// core.go 是批量打印的管线（GUI / CLI / MCP 共用）：把各类文件准备成 PDF
// （Word/Excel/PPT 交给本机办公软件在后台转换），再按每个文件的打印方案逐个交给打印机。
package batchprint

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"

	"github.com/yockii/work_tool/internal/officeconv"
	"github.com/yockii/work_tool/internal/printing"
	"github.com/yockii/work_tool/internal/tools/img2pdf"
)

// Sides 是单双面。
type Sides int

const (
	SidesOne   Sides = iota // 单面
	SidesLong               // 双面，长边翻转
	SidesShort              // 双面，短边翻转
)

var sidesNames = []string{"单面", "双面", "双面短边翻页"}

func (s Sides) String() string {
	if s < 0 || int(s) >= len(sidesNames) {
		return sidesNames[0]
	}
	return sidesNames[s]
}

func (s Sides) duplex() printing.Duplex {
	switch s {
	case SidesLong:
		return printing.DuplexLong
	case SidesShort:
		return printing.DuplexShort
	}
	return printing.DuplexNone
}

// Scheme 是一条打印方案：同一个文件可以有多条，如 3 份 A3 彩色 + 2 份 A4 黑白。
type Scheme struct {
	Copies  int    `json:"copies"`
	Paper   string `json:"paper"`             // 纸张名，见 printing.Papers；空=A4
	Mono    bool   `json:"mono"`              // 黑白
	Sides   Sides  `json:"sides"`             // 单双面
	Printer string `json:"printer,omitempty"` // 打印机；空=界面上方选的（或系统默认）打印机

	// Worksheets 是 Excel 里要打印的工作表名；空=全部
	Worksheets []string `json:"worksheets,omitempty"`
}

// DefaultScheme 是新文件的默认方案：1 份 A4 彩色单面。
func DefaultScheme() Scheme { return Scheme{Copies: 1, Paper: "A4"} }

func (s Scheme) paper() printing.Paper {
	if p, ok := printing.PaperByName(s.Paper); ok {
		return p
	}
	return printing.PaperA4
}

// String 是方案的简述，如「3 份 A3 彩色 双面」。
func (s Scheme) String() string {
	parts := []string{fmt.Sprintf("%d 份", max(s.Copies, 1)), s.paper().Name, map[bool]string{false: "彩色", true: "黑白"}[s.Mono]}
	if s.Sides != SidesOne {
		parts = append(parts, s.Sides.String())
	}
	if s.Printer != "" {
		parts = append(parts, "@"+s.Printer)
	}
	switch n := len(s.Worksheets); {
	case n > 2:
		parts = append(parts, fmt.Sprintf("「%s」等 %d 张表", s.Worksheets[0], n))
	case n > 0:
		parts = append(parts, "「"+strings.Join(s.Worksheets, "、")+"」")
	}
	return strings.Join(parts, " ")
}

// ParseScheme 解析命令行里的方案："份数:纸张:颜色[:单双面[:打印机]]"，
// 如 "3:A3:彩色"、"2:A4:黑白:长边"。颜色可写 彩色/color、黑白/mono；
// 单双面可写 单面/one、长边/long/双面、短边/short。
// 前面可加 "工作表1,工作表2=" 只打 Excel 里的这几张表，如 "报价,汇总=3:A3:彩色"。
func ParseScheme(s string) (Scheme, error) {
	var worksheets []string
	// 等号要在方案主体之前：打印机名里也可能有等号
	if m := worksheetPrefix.FindStringSubmatch(s); m != nil {
		for _, name := range strings.FieldsFunc(m[1], func(r rune) bool { return r == ',' || r == '，' }) {
			if name = strings.TrimSpace(name); name != "" {
				worksheets = append(worksheets, name)
			}
		}
		if len(worksheets) == 0 {
			return Scheme{}, fmt.Errorf("打印方案「%s」的等号前应为工作表名", s)
		}
		s = m[2]
	}
	sc, err := parseSchemeBody(s)
	sc.Worksheets = worksheets
	return sc, err
}

// 工作表名里不允许有冒号，所以第一个「=份数:」之前的就是工作表。
var worksheetPrefix = regexp.MustCompile(`^([^:]*)=(\s*\d+\s*份?\s*:.*)$`)

func parseSchemeBody(s string) (Scheme, error) {
	f := strings.SplitN(s, ":", 5)
	if len(f) < 2 {
		return Scheme{}, fmt.Errorf("打印方案「%s」格式不对，应为 份数:纸张[:颜色[:单双面[:打印机]]]，如 3:A3:彩色", s)
	}
	sc := DefaultScheme()
	n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSpace(f[0]), "份"))
	if err != nil || n < 1 || n > 999 {
		return sc, fmt.Errorf("打印方案「%s」的份数不对", s)
	}
	sc.Copies = n
	p, ok := printing.PaperByName(f[1])
	if !ok {
		return sc, fmt.Errorf("不支持的纸张「%s」（可用：%s）", f[1], paperNames())
	}
	sc.Paper = p.Name
	if len(f) > 2 {
		switch strings.ToLower(strings.TrimSpace(f[2])) {
		case "", "彩色", "彩", "color", "colour":
		case "黑白", "黑", "mono", "gray", "grey", "bw":
			sc.Mono = true
		default:
			return sc, fmt.Errorf("颜色「%s」看不懂（彩色/黑白）", f[2])
		}
	}
	if len(f) > 3 {
		switch strings.ToLower(strings.TrimSpace(f[3])) {
		case "", "单面", "one", "simplex", "none":
		case "长边", "双面", "long", "duplex":
			sc.Sides = SidesLong
		case "短边", "short":
			sc.Sides = SidesShort
		default:
			return sc, fmt.Errorf("单双面「%s」看不懂（单面/长边/短边）", f[3])
		}
	}
	if len(f) > 4 {
		sc.Printer = strings.TrimSpace(f[4])
	}
	return sc, nil
}

func paperNames() string {
	var names []string
	for _, p := range printing.Papers {
		names = append(names, p.Name)
	}
	return strings.Join(names, "、")
}

// Doc 是一个要打印的文件及其设置。
type Doc struct {
	Path    string
	Pages   string // 页码范围，如 "1-3,5"；空=全部
	Orient  printing.Orientation
	Scale   printing.Scale
	Schemes []Scheme
}

// 文件类别。
const (
	kindPDF   = "PDF"
	kindImage = "图片"
)

// KindLabel 返回文件类别的显示名：PDF、图片、Word、Excel、PPT；不支持返回空串。
func KindLabel(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	switch {
	case ext == ".pdf":
		return kindPDF
	case slices.Contains(img2pdf.SupportedImageExts(), ext):
		return kindImage
	}
	switch officeconv.KindOf(path) {
	case officeconv.KindWriter:
		return "Word"
	case officeconv.KindSheet:
		return "Excel"
	case officeconv.KindSlides:
		return "PPT"
	}
	return ""
}

// Supported 判断文件能否批量打印。
func Supported(path string) bool { return KindLabel(path) != "" }

// SupportedExts 返回支持的扩展名（带点）。
func SupportedExts() []string {
	exts := append([]string{".pdf"}, img2pdf.SupportedImageExts()...)
	return append(exts, officeconv.Exts()...)
}

// Prepared 是准备好、可以打印的文件。
type Prepared struct {
	PDF        string      // 缓存里的（或原文件），不要删除
	Count      int         // 总页数
	Worksheets []Worksheet // Excel 的各张可见工作表；其它文件或无法区分时为空
}

// Worksheet 是一张工作表在 PDF 里的位置。
type Worksheet struct {
	Name  string `json:"name"`
	First int    `json:"first_page"` // 起始页（从 1 起）
	Count int    `json:"pages"`      // 页数；0=没有内容
}

// PagesLabel 说明这张表对应哪些页。
func (w Worksheet) PagesLabel() string {
	switch w.Count {
	case 0:
		return "无内容"
	case 1:
		return fmt.Sprintf("第 %d 页", w.First)
	}
	return fmt.Sprintf("第 %d-%d 页", w.First, w.First+w.Count-1)
}

// Prepare 把文件准备成可打印的 PDF：PDF 原样；图片转成单页 PDF；办公文档交给
// 本机办公软件转换，其中 Excel 逐张工作表转换，以便按表选择。
func Prepare(ctx context.Context, path string) (Prepared, error) {
	var pdf string
	var err error
	switch KindLabel(path) {
	case kindPDF:
		pdf = path
	case kindImage:
		pdf, err = imagePDF(ctx, path)
	case "":
		return Prepared{}, fmt.Errorf("不支持的文件：%s", filepath.Base(path))
	default:
		if officeconv.KindOf(path) == officeconv.KindSheet {
			sheets, _, serr := officeconv.SheetsToPDF(ctx, path)
			if serr == nil {
				return joinWorksheets(ctx, sheets)
			}
			if ctx.Err() != nil {
				return Prepared{}, ctx.Err()
			}
			// 不能逐表导出（如只有 LibreOffice）时退回整本，只是不能按表选
		}
		pdf, _, err = officeconv.ToPDF(ctx, path)
	}
	if err != nil {
		return Prepared{}, err
	}
	n, err := printing.PageCount(pdf)
	if err != nil {
		return Prepared{}, err
	}
	return Prepared{PDF: pdf, Count: n}, nil
}

// joinWorksheets 把各工作表的 PDF 按顺序合成一个，并记下每张表的页。
func joinWorksheets(ctx context.Context, sheets []officeconv.Sheet) (Prepared, error) {
	var out Prepared
	var pdfs []string
	for _, s := range sheets {
		w := Worksheet{Name: s.Name}
		if s.PDF != "" {
			n, err := printing.PageCount(s.PDF)
			if err != nil {
				return Prepared{}, fmt.Errorf("读取工作表「%s」失败：%w", s.Name, err)
			}
			w.First, w.Count = out.Count+1, n
			out.Count += n
			pdfs = append(pdfs, s.PDF)
		}
		out.Worksheets = append(out.Worksheets, w)
	}
	switch len(pdfs) {
	case 0:
		return Prepared{}, errors.New("表格里没有可打印的内容")
	case 1:
		out.PDF = pdfs[0]
		return out, nil
	}
	out.PDF = filepath.Join(filepath.Dir(pdfs[0]), "all.pdf")
	if fi, err := os.Stat(out.PDF); err == nil && fi.Size() > 0 {
		return out, nil
	}
	conf := model.NewDefaultConfiguration()
	conf.ValidationMode = model.ValidationRelaxed
	conf.CreateBookmarks = false
	tmp := out.PDF + ".tmp"
	if err := api.MergeCreateFile(ctx, pdfs, tmp, false, conf); err != nil {
		os.Remove(tmp)
		return Prepared{}, fmt.Errorf("合并工作表失败：%w", err)
	}
	if err := os.Rename(tmp, out.PDF); err != nil {
		return Prepared{}, err
	}
	return out, nil
}

// schemePages 是一条方案实际要打的页（nil=全部）：选中的工作表与页码范围的交集。
// 页码始终按整个文件编号，不随所选工作表变化。
func schemePages(d Doc, s Scheme, pr Prepared) ([]int, error) {
	pages, err := printing.ParsePages(d.Pages, pr.Count)
	if err != nil || len(s.Worksheets) == 0 {
		return pages, err
	}
	if len(pr.Worksheets) == 0 {
		return nil, errors.New("这个文件不能按工作表选择（不是表格，或本机的办公软件不支持）")
	}
	picked := make([]bool, pr.Count+1)
	for _, name := range s.Worksheets {
		i := slices.IndexFunc(pr.Worksheets, func(w Worksheet) bool { return strings.EqualFold(w.Name, name) })
		if i < 0 {
			var names []string
			for _, w := range pr.Worksheets {
				names = append(names, w.Name)
			}
			return nil, fmt.Errorf("没有工作表「%s」（有：%s）", name, strings.Join(names, "、"))
		}
		w := pr.Worksheets[i]
		for n := w.First; n < w.First+w.Count; n++ {
			picked[n] = true
		}
	}
	var out []int
	for n := 1; n <= pr.Count; n++ {
		if picked[n] && (pages == nil || slices.Contains(pages, n)) {
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("所选工作表在页码范围内没有可打印的页")
	}
	return out, nil
}

// imagePDF 把图片转成单页 PDF（页面即图片大小），按路径与修改时间缓存。
func imagePDF(ctx context.Context, path string) (string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(os.TempDir(), "work-tool-batch-print")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	sum := sha1.Sum([]byte(fmt.Sprintf("%s|%d|%d", path, st.Size(), st.ModTime().UnixNano())))
	out := filepath.Join(dir, hex.EncodeToString(sum[:10])+".pdf")
	if fi, err := os.Stat(out); err == nil && fi.Size() > 0 {
		return out, nil
	}
	if _, _, err := img2pdf.Convert(ctx, []string{path}, out, img2pdf.ConvertOptions{}); err != nil {
		return "", fmt.Errorf("图片转 PDF 失败：%w", err)
	}
	return out, nil
}

// Jobs 把一个文件的设置展开成打印任务（每条方案一个），并校验页码范围与工作表。
func Jobs(d Doc, prep Prepared, printer string) ([]printing.Job, error) {
	schemes := d.Schemes
	if len(schemes) == 0 {
		schemes = []Scheme{DefaultScheme()}
	}
	title := strings.TrimSuffix(filepath.Base(d.Path), filepath.Ext(d.Path))
	jobs := make([]printing.Job, 0, len(schemes))
	for _, s := range schemes {
		pages, err := schemePages(d, s, prep)
		if err != nil {
			return nil, err
		}
		pr := printer
		if s.Printer != "" {
			pr = s.Printer
		}
		color := printing.ColorColor
		if s.Mono {
			color = printing.ColorMono
		}
		jobs = append(jobs, printing.Job{Printer: pr, Copies: max(s.Copies, 1), Paper: s.paper(), Orient: d.Orient,
			Scale: d.Scale, Color: color, Duplex: s.Sides.duplex(), Pages: pages, Title: title})
	}
	return jobs, nil
}

// Sheets 估算一个文件用纸张数：选中页数 × 份数（双面减半）。
func Sheets(d Doc, prep Prepared) int {
	total := 0
	for _, s := range d.Schemes {
		pages, err := schemePages(d, s, prep)
		if err != nil {
			continue
		}
		n := prep.Count
		if pages != nil {
			n = len(pages)
		}
		per := n
		if s.Sides != SidesOne {
			per = (n + 1) / 2
		}
		total += per * max(s.Copies, 1)
	}
	return total
}

// Copies 是一个文件所有方案的总份数。
func Copies(d Doc) int {
	n := 0
	for _, s := range d.Schemes {
		n += max(s.Copies, 1)
	}
	return n
}

// PrintDoc 准备并打印一个文件的全部方案；step 在每条方案交给打印机前回调（可为 nil）。
func PrintDoc(ctx context.Context, d Doc, printer string, step func(i, n int)) error {
	prep, err := Prepare(ctx, d.Path)
	if err != nil {
		return err
	}
	return printPrepared(ctx, d, prep, printer, step)
}

func printPrepared(ctx context.Context, d Doc, prep Prepared, printer string, step func(i, n int)) error {
	jobs, err := Jobs(d, prep, printer)
	if err != nil {
		return err
	}
	for i, job := range jobs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if step != nil {
			step(i, len(jobs))
		}
		if err := printing.Print(ctx, prep.PDF, job); err != nil {
			if len(jobs) > 1 {
				return fmt.Errorf("第 %d 条方案（%s）：%w", i+1, d.Schemes[i], err)
			}
			return err
		}
	}
	return nil
}

// errNoFiles 表示没有要打印的文件。
var errNoFiles = errors.New("没有要打印的文件")
