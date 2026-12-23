// core.go 是扫描工具的管线（GUI / CLI / MCP 共用）：把扫描出的页存成图片或合成 PDF，
// 可旋转、压白，并识别空白页。扫描仪的控制在 internal/scanner。
package scan

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/image/draw"

	"github.com/yockii/work_tool/internal/printing"
	"github.com/yockii/work_tool/internal/scanner"
	"github.com/yockii/work_tool/internal/tools/img2pdf"
)

// Ref 是一页扫描结果：原始图片与要做的处理。
type Ref struct {
	Path string // 扫描得到的 PNG
	DPI  int
	Rot  int // 顺时针旋转 90°×Rot
}

// Format 是保存格式。
type Format int

const (
	PDF Format = iota // 合成一个 PDF
	PNG               // 每页一张 PNG
	JPG               // 每页一张 JPG
)

var formatNames = []string{"PDF", "PNG", "JPG"}

func parseFormat(s string) (Format, error) {
	i := slices.IndexFunc(formatNames, func(n string) bool { return strings.EqualFold(n, strings.TrimPrefix(s, ".")) })
	if strings.EqualFold(strings.TrimPrefix(s, "."), "jpeg") {
		i = int(JPG)
	}
	if i < 0 {
		return PDF, fmt.Errorf("不支持的格式「%s」（pdf/png/jpg）", s)
	}
	return Format(i), nil
}

// papers 是可选的扫描幅面；最后一项为扫描仪的最大幅面。
const paperMax = "最大幅面"

func paperNames() []string {
	var names []string
	for _, p := range printing.Papers {
		names = append(names, p.Name)
	}
	return append(names, paperMax)
}

// paperSize 返回幅面的宽高（英寸）；最大幅面为 0,0。
func paperSize(name string) (w, h float64, err error) {
	if name == paperMax || strings.EqualFold(name, "max") {
		return 0, 0, nil
	}
	p, ok := printing.PaperByName(name)
	if !ok {
		return 0, 0, fmt.Errorf("不支持的幅面「%s」（可用：%s）", name, strings.Join(paperNames(), "、"))
	}
	return p.WMM / 25.4, p.HMM / 25.4, nil
}

const jpegQuality = 88

// render 读出一页并按设置处理。
func render(r Ref, enhance bool) (image.Image, error) {
	src, err := img2pdf.DecodeImageFile(r.Path)
	if err != nil {
		return nil, err
	}
	kind := kindOf(src)
	if kind == kindBW {
		enhance = false // 黑白图已经没有灰底
	}
	if r.Rot%4 == 0 && !enhance {
		return src, nil
	}
	out, _ := img2pdf.ProcessImage(src, img2pdf.ImageOptions{Rotation: r.Rot, Enhance: enhance})
	return toKind(out, kind), nil
}

type imageKind int

const (
	kindColor imageKind = iota
	kindGray
	kindBW
)

var bwPalette = color.Palette{color.Gray{0}, color.Gray{255}}

// kindOf 判断图片是彩色、灰度还是纯黑白（决定存成什么样，差几倍大小）。
func kindOf(img image.Image) imageKind {
	switch m := img.(type) {
	case *image.Gray:
		return kindGray
	case *image.Paletted:
		if len(m.Palette) <= 2 {
			return kindBW
		}
		for _, c := range m.Palette {
			if r, g, b, _ := c.RGBA(); r != g || g != b {
				return kindColor
			}
		}
		return kindGray
	}
	return kindColor
}

func toKind(img image.Image, k imageKind) image.Image {
	b := img.Bounds()
	switch k {
	case kindGray:
		if g, ok := img.(*image.Gray); ok {
			return g
		}
		out := image.NewGray(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(out, out.Bounds(), img, b.Min, draw.Src)
		return out
	case kindBW:
		out := image.NewPaletted(image.Rect(0, 0, b.Dx(), b.Dy()), bwPalette)
		draw.Draw(out, out.Bounds(), img, b.Min, draw.Src)
		return out
	}
	return img
}

// normalize 把扫描仪给的图片整理成最省的形式：灰度与黑白常以调色板图给出。
func normalize(img image.Image, c scanner.Color) image.Image {
	switch c {
	case scanner.Gray:
		return toKind(img, kindGray)
	case scanner.BlackWhite:
		return toKind(img, kindBW)
	}
	return img
}

// Save 把各页存到 dir：PDF 合成一个文件 name.pdf，图片为 name_01.png 等（单页不带序号）。
// 同名文件已存在时另取名字，不覆盖。返回写出的文件；中途失败或取消时已写出的会删掉。
func Save(ctx context.Context, pages []Ref, dir, name string, f Format, enhance bool, progress func(done, total int)) (files []string, err error) {
	if len(pages) == 0 {
		return nil, errors.New("没有可保存的页")
	}
	name = cleanName(name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("无法使用保存位置：%w", err)
	}
	defer func() {
		if err != nil {
			for _, p := range files {
				os.Remove(p)
			}
			files = nil
		}
	}()
	ext := "." + strings.ToLower(formatNames[f])
	base := uniqueBase(dir, name, ext, f, len(pages))
	var doc *pdfWriter
	if f == PDF {
		out := filepath.Join(dir, base+ext)
		w, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			return nil, err
		}
		files = append(files, out)
		defer w.Close()
		doc = newPDF(w)
	}
	for i, r := range pages {
		if err := ctx.Err(); err != nil {
			return files, err
		}
		if progress != nil {
			progress(i, len(pages))
		}
		img, err := render(r, enhance)
		if err != nil {
			return files, fmt.Errorf("第 %d 页：%w", i+1, err)
		}
		if doc != nil {
			if err := doc.addPage(img, r.DPI); err != nil {
				return files, err
			}
			continue
		}
		var data []byte
		if f == JPG {
			data, err = encodeJPEG(img, r.DPI)
		} else {
			data, err = encodePNG(img, r.DPI)
		}
		if err != nil {
			return files, err
		}
		out := filepath.Join(dir, pageName(base, i, len(pages))+ext)
		if err := os.WriteFile(out, data, 0o644); err != nil {
			return files, err
		}
		files = append(files, out)
	}
	if doc != nil {
		if err := doc.close(); err != nil {
			return files, err
		}
	}
	return files, nil
}

func pageName(base string, i, total int) string {
	if total == 1 {
		return base
	}
	return fmt.Sprintf("%s_%02d", base, i+1)
}

// uniqueBase 找一个不与已有文件冲突的名字：name、name (2)…
func uniqueBase(dir, name, ext string, f Format, total int) string {
	taken := func(base string) bool {
		if f == PDF {
			total = 1
		}
		for i := range total {
			if _, err := os.Lstat(filepath.Join(dir, pageName(base, i, total)+ext)); err == nil {
				return true
			}
		}
		return false
	}
	base := name
	for n := 2; taken(base); n++ {
		base = fmt.Sprintf("%s (%d)", name, n)
	}
	return base
}

// cleanName 去掉文件名里不允许的字符。
func cleanName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, s)
	if s = strings.Trim(s, " ."); s == "" {
		return "扫描"
	}
	return s
}

// encodePNG 编码 PNG 并写入分辨率（pHYs），这样打印与排版软件知道实际大小。
func encodePNG(img image.Image, dpi int) ([]byte, error) {
	var b bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&b, img); err != nil {
		return nil, err
	}
	data := b.Bytes()
	const afterIHDR = 8 + 25
	if dpi <= 0 || len(data) < afterIHDR {
		return data, nil
	}
	chunk := make([]byte, 21)
	binary.BigEndian.PutUint32(chunk, 9)
	copy(chunk[4:], "pHYs")
	perMeter := uint32(float64(dpi)/0.0254 + 0.5)
	binary.BigEndian.PutUint32(chunk[8:], perMeter)
	binary.BigEndian.PutUint32(chunk[12:], perMeter)
	chunk[16] = 1
	binary.BigEndian.PutUint32(chunk[17:], crc32.ChecksumIEEE(chunk[4:17]))
	return slices.Concat(data[:afterIHDR], chunk, data[afterIHDR:]), nil
}

// encodeJPEG 编码 JPEG 并写入分辨率（JFIF 头）。
func encodeJPEG(img image.Image, dpi int) ([]byte, error) {
	if kindOf(img) != kindColor {
		img = toKind(img, kindGray)
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: jpegQuality}); err != nil {
		return nil, err
	}
	data := b.Bytes()
	if dpi <= 0 {
		return data, nil
	}
	d := uint16(dpi)
	app0 := []byte{0xFF, 0xE0, 0, 16, 'J', 'F', 'I', 'F', 0, 1, 1, 1, byte(d >> 8), byte(d), byte(d >> 8), byte(d), 0, 0}
	return slices.Concat(data[:2], app0, data[2:]), nil
}

// isBlank 判断一页是不是空白：缩小后（灰尘点被平均掉）数明显比纸色深的点。
// 四周留出 5% 不看，那里常有阴影与装订孔。只用来提示，不会自动删除。
func isBlank(img image.Image) bool {
	const cells = 300 // 长边的格数，A4 约 1 毫米一格
	small := toKind(shrink(img, cells), kindGray).(*image.Gray)
	b := small.Bounds()
	mx, my := b.Dx()/20, b.Dy()/20
	var hist [256]int
	total := 0
	for y := my; y < b.Dy()-my; y++ {
		for x := mx; x < b.Dx()-mx; x++ {
			hist[small.GrayAt(x, y).Y]++
			total++
		}
	}
	if total == 0 {
		return false
	}
	paper, seen := 255, 0 // 中位亮度作为纸色
	for v := 255; v >= 0; v-- {
		if seen += hist[v]; seen*2 >= total {
			paper = v
			break
		}
	}
	if paper < 128 {
		return false
	}
	ink := 0
	for v := 0; v < paper-40; v++ {
		ink += hist[v]
	}
	return ink < 8
}

// shrink 等比缩到最长边 ≤side（不放大）。
func shrink(src image.Image, side int) *image.RGBA {
	b := src.Bounds()
	s := min(1, float64(side)/float64(max(b.Dx(), b.Dy(), 1)))
	w, h := max(int(float64(b.Dx())*s), 1), max(int(float64(b.Dy())*s), 1)
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.BiLinear.Scale(out, out.Bounds(), src, b, draw.Src, nil)
	return out
}
