// core.go 是图片转 PDF 的纯逻辑管线：不含任何 UI 依赖，
// 供 GUI（gui.go）、MCP 工具（mcp.go）与 CLI 共用。
package img2pdf

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"golang.org/x/image/draw"

	"github.com/yockii/work_tool/internal/docscan"

	// 图片解码注册（预览与矫正用；导出兜底走 pdfcpu 自己的解码）
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
	_ "image/gif"
	_ "image/jpeg"
)

// pdfcpu 支持导入的图片扩展名（小写、含点）。
var supportedExts = []string{".jpg", ".jpeg", ".jpe", ".png", ".webp", ".tif", ".tiff", ".avif"}

// ImageReport 是单张图片的处理结果（Inspect 与 Convert 共用）。
type ImageReport struct {
	Path          string
	Name          string
	Width, Height int
	Quad          *[4]image.Point // 生效四角（手动锚定或自动检测）；nil 表示没有
	Err           string          // 非空表示该张处理失败，已回退原图
}

// ImageOptions 是单张图片的处理选项。
// 管线顺序：旋转 → 矫正（四角在旋转后坐标）→ 增强 → 裁剪（最终图上的归一化矩形）。
type ImageOptions struct {
	Rectify  bool            // 拍照矫正（透视拉正 + 裁背景）
	Enhance  bool            // 扫描增强（背景压白）
	Rotation int             // 顺时针旋转 90°×Rotation（0-3）
	Corners  *[4]image.Point // 手动四角（旋转后坐标）；nil=自动检测
	Crop     *[4]float64     // 框选裁剪（最终图归一化矩形 x0,y0,x1,y1 ∈ 0-1）；nil=不裁
}

// ConvertOptions 是 Convert 的行为选项。
type ConvertOptions struct {
	// Images 按下标给出每张图的处理选项；未给出的下标按原图直出。
	// 矫正/增强只发生在显式要求的图片上——自动检测不再隐式发生，
	// 扫描件等"非常正"的图不会被误矫正（2026-12-21 用户决策）。
	Images   map[int]ImageOptions
	Append   bool                  // true=追加到已存在的 PDF；false=覆盖/新建
	Progress func(done, total int) // 进度回调（GUI 用它刷新状态栏；可为 nil）
}

// Convert 把图片按顺序合并导出为一个 PDF（每张图片独占一页）。
// 输出路径缺 .pdf 后缀会自动补上；覆盖导出前会先移除旧文件
// （pdfcpu 对已存在的输出文件是追加语义），文件被占用时返回错误。
func Convert(ctx context.Context, paths []string, out string, opts ConvertOptions) ([]ImageReport, string, error) {
	if len(paths) == 0 {
		return nil, "", fmt.Errorf("没有可导出的图片")
	}
	if strings.ToLower(filepath.Ext(out)) != ".pdf" {
		out += ".pdf"
	}

	// pdfcpu ImportImagesFile 对已存在的输出文件是“追加页面”语义：
	// 覆盖导出前先移除旧文件（被占用时明确报错）
	if !opts.Append {
		if _, err := os.Stat(out); err == nil {
			if err := os.Remove(out); err != nil {
				return nil, "", fmt.Errorf("无法覆盖 %s（文件可能正被打开）：%w", out, err)
			}
		}
	}

	reports := make([]ImageReport, len(paths))
	tmp, err := os.MkdirTemp("", "work-tool-export-")
	if err != nil {
		return nil, "", err
	}
	defer os.RemoveAll(tmp)

	usePDF := make([]string, len(paths))
	for i, path := range paths {
		if opts.Progress != nil {
			opts.Progress(i, len(paths))
		}
		rep := ImageReport{Path: path, Name: filepath.Base(path)}
		reports[i] = rep
		usePDF[i] = path

		src, err := decodeImageFile(path)
		if err == nil {
			b := src.Bounds()
			reports[i].Width, reports[i].Height = b.Dx(), b.Dy()
		}

		// 单图选项：未给出的下标按原图直出（不检测、不矫正、不增强、不旋转）
		o, has := opts.Images[i]
		if !has || (!o.Rectify && !o.Enhance && o.Rotation == 0 && o.Crop == nil) {
			continue
		}
		if src == nil {
			continue // 解码失败：回退原图，导出交给 pdfcpu
		}
		img, quad := ProcessImage(src, o)
		if o.Rotation != 0 {
			reports[i].Width, reports[i].Height = rotDims(reports[i].Width, reports[i].Height, o.Rotation)
		}
		reports[i].Quad = quad

		f := filepath.Join(tmp, fmt.Sprintf("%04d-%s.png",
			i+1, strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))))
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			continue // 单张失败回退原图
		}
		if err := os.WriteFile(f, b.Bytes(), 0o644); err != nil {
			continue
		}
		usePDF[i] = f
	}
	if opts.Progress != nil {
		opts.Progress(len(paths), len(paths))
	}

	if err := api.ImportImagesFile(ctx, usePDF, out, api.DefaultImportConfig(), nil); err != nil {
		return reports, out, err
	}
	return reports, out, nil
}

// ProcessImage 按单图选项处理一张已解码的图片：旋转 → 矫正 → 增强 → 裁剪。
// 返回处理后的图与生效的四角（旋转后坐标；nil 表示没有矫正）。
// 图片转 PDF 与发票打印共用这条管线。
func ProcessImage(src image.Image, o ImageOptions) (image.Image, *[4]image.Point) {
	if o.Rotation != 0 {
		src = rotImage(src, o.Rotation)
	}
	var quad *[4]image.Point
	if o.Corners != nil {
		quad = o.Corners // 旋转后坐标
	} else if o.Rectify {
		if q, ok := detectQuadFull(src); ok { // 在旋转后的图上检测
			quad = &q
		}
	}
	img := src
	if o.Rectify && quad != nil {
		outW, outH := docscan.OutputSize(*quad)
		img = docscan.Rectify(img, *quad, outW, outH)
	}
	if o.Enhance {
		img = docscan.Enhance(img)
	}
	if o.Crop != nil {
		img = cropFrac(img, *o.Crop)
	}
	return img, quad
}

// rotDims 返回旋转 90°×steps 后的宽高。
func rotDims(w, h, steps int) (int, int) {
	if ((steps%4)+4)%2 == 1 {
		return h, w
	}
	return w, h
}

// DecodeImageFile 读取并解码图片文件。
func DecodeImageFile(path string) (image.Image, error) { return decodeImageFile(path) }

// SupportedImageExts 返回支持的图片扩展名（小写、含点）。
func SupportedImageExts() []string { return slices.Clone(supportedExts) }

// Inspect 检查每张图片：尺寸与自动检测的纸张四角（不产生任何文件）。
func Inspect(paths []string) ([]ImageReport, error) {
	reports := make([]ImageReport, len(paths))
	for i, path := range paths {
		rep := ImageReport{Path: path, Name: filepath.Base(path)}
		reports[i] = rep
		src, err := decodeImageFile(path)
		if err != nil {
			reports[i].Err = err.Error()
			continue
		}
		b := src.Bounds()
		reports[i].Width, reports[i].Height = b.Dx(), b.Dy()
		if q, ok := detectQuadFull(src); ok {
			reports[i].Quad = &q
		}
	}
	return reports, nil
}

// detectQuadFull 在原图上做纸张检测（内部降采样），返回原图坐标的四角。
func detectQuadFull(src image.Image) ([4]image.Point, bool) {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	small := downscale(src, 800)
	q, ok := docscan.Detect(small)
	if !ok {
		return q, false
	}
	sx := float64(w) / float64(small.Bounds().Dx())
	sy := float64(h) / float64(small.Bounds().Dy())
	for i := range q {
		q[i].X = int(float64(q[i].X) * sx)
		q[i].Y = int(float64(q[i].Y) * sy)
	}
	return q, true
}

// rotImage 顺时针旋转 90°×steps（steps 取 0-3，其余归一化）。
func rotImage(src image.Image, steps int) image.Image {
	steps = ((steps % 4) + 4) % 4
	if steps == 0 {
		return src
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	var dw, dh int
	if steps%2 == 1 {
		dw, dh = h, w
	} else {
		dw, dh = w, h
	}
	out := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		for x := 0; x < dw; x++ {
			var sx, sy int
			switch steps {
			case 1: // 顺时针 90°
				sx, sy = y, h-1-x
			case 2: // 180°
				sx, sy = w-1-x, h-1-y
			case 3: // 顺时针 270°（=逆时针 90°）
				sx, sy = w-1-y, x
			}
			out.SetRGBA(x, y, color.RGBAModel.Convert(src.At(b.Min.X+sx, b.Min.Y+sy)).(color.RGBA))
		}
	}
	return out
}

// cropFrac 按归一化矩形（x0,y0,x1,y1 ∈ 0-1）裁剪；矩形无效时返回原图。
func cropFrac(src image.Image, c [4]float64) image.Image {
	b := src.Bounds()
	clamp := func(v, lo, hi float64) float64 { return math.Min(math.Max(v, lo), hi) }
	x0 := int(clamp(c[0], 0, 1) * float64(b.Dx()))
	y0 := int(clamp(c[1], 0, 1) * float64(b.Dy()))
	x1 := int(clamp(c[2], 0, 1) * float64(b.Dx()))
	y1 := int(clamp(c[3], 0, 1) * float64(b.Dy()))
	if x1-x0 < 8 || y1-y0 < 8 {
		return src // 裁剪区过小：放弃裁剪
	}
	r := image.Rect(b.Min.X+x0, b.Min.Y+y0, b.Min.X+x1, b.Min.Y+y1)
	out := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.ApproxBiLinear.Scale(out, out.Bounds(), src, r, draw.Over, nil)
	return out
}

// decodeImageFile 读取并解码图片文件。
func decodeImageFile(path string) (image.Image, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	return img, err
}

// downscale 等比缩到最长边 ≤maxSide（不放大）。
//
// 缩小用 BiLinear 内核（支撑域随缩小比例放大，等效区域平均）：
// ApproxBiLinear 每个输出像素只采样 2×2 源像素，大幅缩小时会跳过
// 大部分像素，扫描件的表格细线（1–3px）时有时无、文字糊成一团。
func downscale(src image.Image, maxSide int) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	scale := 1.0
	if m := max(w, h); m > maxSide {
		scale = float64(maxSide) / float64(m)
	}
	dw, dh := int(float64(w)*scale), int(float64(h)*scale)
	if dw < 1 {
		dw = 1
	}
	if dh < 1 {
		dh = 1
	}
	out := image.NewRGBA(image.Rect(0, 0, dw, dh))
	scaleInto(out, out.Bounds(), src, b)
	return out
}

// scaleInto 把 src 的 sr 区域缩放画进 dst 的 dr：缩小用抗混叠的 BiLinear
// 内核，放大（或等大）用更快的 ApproxBiLinear（放大不会丢像素）。
func scaleInto(dst *image.RGBA, dr image.Rectangle, src image.Image, sr image.Rectangle) {
	if dr.Dx() < sr.Dx() || dr.Dy() < sr.Dy() {
		draw.BiLinear.Scale(dst, dr, src, sr, draw.Over, nil)
		return
	}
	draw.ApproxBiLinear.Scale(dst, dr, src, sr, draw.Over, nil)
}
