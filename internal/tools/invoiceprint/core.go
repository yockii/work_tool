// core.go 是发票打印的纯逻辑：把 PDF 发票与图片发票按版式拼到 A4 纸上，
// 生成一份拼版 PDF。不含 UI 依赖，供 GUI、MCP 与 CLI 共用。
//
// 拼版在 PDF 层完成（pdfcpu n-up）：电子发票是矢量的，不经过转图片，
// 文字始终清晰；且纯 Go，三个系统通用。打印再按系统分别实现（print_*.go）。
package invoiceprint

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"

	"github.com/yockii/work_tool/internal/printing"
	"github.com/yockii/work_tool/internal/tools/img2pdf"
)

// Input 是一份待打印的发票：PDF（全部页）或图片（一页）。
type Input struct {
	Path     string
	Rectify  bool // 图片：拍照矫正（透视拉正 + 裁背景）
	Enhance  bool // 图片：扫描增强（背景压白）
	Rotation int  // 图片：顺时针旋转 90°×Rotation
}

// Orientation 是纸张方向。
type Orientation int

const (
	OrientAuto      Orientation = iota // 按发票形状自动：让每格与发票同向，发票不被转向
	OrientPortrait                     // 纵向
	OrientLandscape                    // 横向
)

// Layout 是拼版选项。
type Layout struct {
	PerPage  int         // 每张纸放几页发票：1、2、4
	Orient   Orientation // 纸张方向
	MarginMM float64     // 每格留白（毫米），也是裁切余量
	Border   bool        // 每格画框线，便于裁切
}

// DefaultLayout 是默认版式：一张 A4 上下两张发票（数电发票的常见打法）。
func DefaultLayout() Layout {
	return Layout{PerPage: 2, MarginMM: 5, Border: true}
}

// landscapeFor 决定纸张是否横向。自动时让格子与多数发票同向：
// 横版发票（数电发票即是）1 张/4 张用横向纸、2 张上下排用纵向纸；竖版反之。
func (l Layout) landscapeFor(wideInvoices bool) bool {
	switch l.Orient {
	case OrientPortrait:
		return false
	case OrientLandscape:
		return true
	}
	if l.PerPage == 2 {
		return !wideInvoices
	}
	return wideInvoices
}

// Normalized 把非法值归一化。
func (l Layout) Normalized() Layout {
	if l.PerPage != 1 && l.PerPage != 2 && l.PerPage != 4 {
		l.PerPage = 2
	}
	if l.MarginMM < 0 {
		l.MarginMM = 0
	}
	if l.MarginMM > 30 {
		l.MarginMM = 30
	}
	return l
}

// grid 返回版面的列数×行数：纵向纸 2 张上下排，横向纸 2 张左右排。
func (l Layout) grid(landscape bool) (cols, rows int) {
	switch l.PerPage {
	case 1:
		return 1, 1
	case 4:
		return 2, 2
	}
	if landscape {
		return 2, 1
	}
	return 1, 2
}

// IsPDF 报告路径是否是 PDF。
func IsPDF(path string) bool { return strings.EqualFold(filepath.Ext(path), ".pdf") }

// Supported 报告文件能否作为发票输入（PDF 或支持的图片）。
func Supported(path string) bool {
	return IsPDF(path) || slices.Contains(img2pdf.SupportedImageExts(), strings.ToLower(filepath.Ext(path)))
}

// Result 是拼版结果。
type Result struct {
	Pages  int // 发票页数（PDF 的每页都算）
	Sheets int // 拼版后的纸张数
	// Landscape 是实际使用的纸张方向（自动时由发票形状决定；打印时按它设置纸张方向）
	Landscape bool
}

// Compose 把输入按版式拼到 A4 上，写出到 out（覆盖）。
func Compose(ctx context.Context, inputs []Input, layout Layout, out string) (Result, error) {
	if len(inputs) == 0 {
		return Result{}, fmt.Errorf("没有要打印的发票")
	}
	layout = layout.Normalized()
	tmp, err := os.MkdirTemp("", "work-tool-invoice-")
	if err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(tmp)

	// 1. 每份输入统一成 PDF：图片先按选项处理，再转成与图片同尺寸的单页 PDF
	pdfs := make([]string, 0, len(inputs))
	for i, in := range inputs {
		if IsPDF(in.Path) {
			pdfs = append(pdfs, in.Path)
			continue
		}
		f, err := imageToPDF(ctx, in, filepath.Join(tmp, fmt.Sprintf("%03d", i)))
		if err != nil {
			return Result{}, fmt.Errorf("%s：%w", filepath.Base(in.Path), err)
		}
		pdfs = append(pdfs, f)
	}

	// 2. 合并成一份（每页一张发票）
	conf := model.NewDefaultConfiguration()
	conf.ValidationMode = model.ValidationRelaxed // 开票平台生成的 PDF 常有小瑕疵
	merged := filepath.Join(tmp, "merged.pdf")
	if len(pdfs) == 1 {
		merged = pdfs[0]
	} else if err := api.MergeCreateFile(ctx, pdfs, merged, false, conf); err != nil {
		return Result{}, fmt.Errorf("合并发票失败：%w", err)
	}
	// 规整页面框：不少开票平台生成的 PDF 把 CropBox 写反（如 [0 396 595 0]），
	// 阅读器能容忍，但 n-up 会把它当成负高度，拼出来颠倒、溢出格子
	normalized, pages, wide, err := normalizeBoxes(ctx, merged)
	if err != nil {
		return Result{}, fmt.Errorf("读取 PDF 失败：%w", err)
	}

	// 3. n-up 拼到 A4
	landscape := layout.landscapeFor(wide)
	cols, rows := layout.grid(landscape)
	size := "A4P"
	if landscape {
		size = "A4L"
	}
	nup := model.DefaultNUpConfig()
	nup.PageSize = size
	nup.PageDim = nil
	nup.UserDim = true
	nup.Grid = &types.Dim{Width: float64(cols), Height: float64(rows)}
	nup.Margin = layout.MarginMM * 72 / 25.4
	nup.Border = layout.Border
	nup.Enforce = true // 发票方向与格子不一致时自动转 90° 以最大化
	dim := types.PaperSize["A4"]
	if landscape {
		nup.PageDim = &types.Dim{Width: dim.Height, Height: dim.Width}
	} else {
		nup.PageDim = &types.Dim{Width: dim.Width, Height: dim.Height}
	}

	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return Result{}, err
	}
	var buf bytes.Buffer
	if err := api.NUp(ctx, bytes.NewReader(normalized), &buf, nil, nil, nup, conf); err != nil {
		return Result{}, fmt.Errorf("拼版失败：%w", err)
	}
	if err := os.WriteFile(out, buf.Bytes(), 0o644); err != nil {
		return Result{}, fmt.Errorf("无法写入 %s（文件可能正被打开）：%w", out, err)
	}
	return Result{Pages: pages, Sheets: (pages + layout.PerPage - 1) / layout.PerPage, Landscape: landscape}, nil
}

// imageToPDF 把一张图片发票（按选项处理后）转成单页 PDF，返回其路径。
func imageToPDF(ctx context.Context, in Input, base string) (string, error) {
	src := in.Path
	if in.Rectify || in.Enhance || in.Rotation != 0 {
		img, err := img2pdf.DecodeImageFile(in.Path)
		if err != nil {
			return "", fmt.Errorf("无法读取图片：%w", err)
		}
		img, _ = img2pdf.ProcessImage(img, img2pdf.ImageOptions{
			Rectify: in.Rectify, Enhance: in.Enhance, Rotation: in.Rotation,
		})
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			return "", err
		}
		src = base + ".png"
		if err := os.WriteFile(src, b.Bytes(), 0o644); err != nil {
			return "", err
		}
	}
	out := base + ".pdf"
	imp := api.DefaultImportConfig() // Pos=Full：页面即图片尺寸
	if err := api.ImportImagesFile(ctx, []string{src}, out, imp, nil); err != nil {
		return "", fmt.Errorf("图片转 PDF 失败：%w", err)
	}
	return out, nil
}

// normalizeBoxes 读取 PDF，把每页的 MediaBox/CropBox/TrimBox/BleedBox/ArtBox
// 规整为左下→右上的正向矩形，返回规整后的 PDF、页数，以及多数页是否横版。
func normalizeBoxes(c context.Context, path string) ([]byte, int, bool, error) {
	pctx, err := api.ReadContextFile(c, path)
	if err != nil {
		return nil, 0, false, err
	}
	for i := 1; i <= pctx.PageCount; i++ {
		d, _, _, err := pctx.PageDict(c, i, false)
		if err != nil || d == nil {
			continue
		}
		for _, key := range []string{"MediaBox", "CropBox", "TrimBox", "BleedBox", "ArtBox"} {
			obj, err := pctx.Dereference(d[key])
			if err != nil || obj == nil {
				continue
			}
			arr, ok := obj.(types.Array)
			if !ok || len(arr) != 4 {
				continue
			}
			var v [4]float64
			valid := true
			for j, o := range arr {
				switch n := o.(type) {
				case types.Float:
					v[j] = float64(n)
				case types.Integer:
					v[j] = float64(n)
				default:
					valid = false
				}
			}
			if !valid || (v[0] <= v[2] && v[1] <= v[3]) {
				continue
			}
			d[key] = types.NewNumberArray(min(v[0], v[2]), min(v[1], v[3]), max(v[0], v[2]), max(v[1], v[3]))
		}
	}
	wide := 0
	if dims, err := pctx.PageDims(c); err == nil {
		for _, d := range dims {
			if d.Width > d.Height {
				wide++
			}
		}
	}
	var buf bytes.Buffer
	if err := api.WriteContext(c, pctx, &buf); err != nil {
		return nil, 0, false, err
	}
	return buf.Bytes(), pctx.PageCount, wide*2 > pctx.PageCount, nil
}

// ComposeAndPrint 拼版到临时 PDF 并交给打印机（CLI 与 MCP 用；纸张方向跟随拼版结果）。
func ComposeAndPrint(ctx context.Context, inputs []Input, layout Layout, job printing.Job) (Result, error) {
	tmp, err := os.MkdirTemp("", "work-tool-invoice-print-")
	if err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(tmp)
	out := filepath.Join(tmp, "发票.pdf")
	res, err := Compose(ctx, inputs, layout, out)
	if err != nil {
		return res, err
	}
	job.Orient, job.Scale = printing.OrientPortrait, printing.ScaleFill // 拼版已按 A4 与留白排好，铺满整张纸
	if res.Landscape {
		job.Orient = printing.OrientLandscape
	}
	if job.Title == "" {
		job.Title = fmt.Sprintf("发票 %d 页", res.Pages)
	}
	return res, printing.Print(ctx, out, job)
}
