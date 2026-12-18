// core.go 是图片转 PDF 的纯逻辑管线：不含任何 UI 依赖，
// 供 GUI（gui.go）、MCP 工具（mcp.go）与 CLI 共用。
package img2pdf

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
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

// ConvertOptions 是 Convert 的行为选项。
type ConvertOptions struct {
	Rectify  bool                   // 拍照矫正（透视拉正 + 裁背景）
	Enhance  bool                   // 扫描增强（背景压白）
	Append   bool                   // true=追加到已存在的 PDF；false=覆盖/新建
	Corners  map[int][4]image.Point // 按下标的手动四角（原图坐标）；缺省走自动检测
	Progress func(done, total int)  // 进度回调（GUI 用它刷新状态栏；可为 nil）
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

		// 四角解析：手动锚定优先，其次自动检测；矫正/增强按开关
		if !opts.Rectify && !opts.Enhance {
			continue // 原图直接交给 pdfcpu
		}
		if src == nil {
			continue // 解码失败：回退原图，导出交给 pdfcpu
		}
		var quad *([4]image.Point)
		if q, ok := opts.Corners[i]; ok {
			quad = &q
		} else if q, ok := detectQuadFull(src); ok {
			quad = &q
		}
		reports[i].Quad = quad

		img := src
		if opts.Rectify && quad != nil {
			outW, outH := docscan.OutputSize(*quad)
			img = docscan.Rectify(img, *quad, outW, outH)
		}
		if opts.Enhance {
			img = docscan.Enhance(img)
		}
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
	draw.ApproxBiLinear.Scale(out, out.Bounds(), src, b, draw.Over, nil)
	return out
}
