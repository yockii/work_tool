package scan

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"fmt"
	"image"
	"io"
)

// pdfWriter 写出「每页一张图」的 PDF。页面大小按分辨率换算成纸张的真实尺寸
// （300 DPI 扫的 A4 就是 A4）；彩色与灰度用 JPEG，黑白用 1 位无损，文件小。
type pdfWriter struct {
	w       *bufio.Writer
	n       int64
	offsets []int64 // 对象 i+1 的位置
	pages   []int
	err     error
}

// 对象 1 为目录、2 为页面树，最后写。
func newPDF(w io.Writer) *pdfWriter {
	p := &pdfWriter{w: bufio.NewWriter(w), offsets: make([]int64, 2)}
	p.printf("%%PDF-1.4\n%%\xE2\xE3\xCF\xD3\n")
	return p
}

func (p *pdfWriter) write(b []byte) {
	if p.err == nil {
		var n int
		n, p.err = p.w.Write(b)
		p.n += int64(n)
	}
}

func (p *pdfWriter) printf(f string, a ...any) { p.write(fmt.Appendf(nil, f, a...)) }

// object 写一个新对象，返回编号。
func (p *pdfWriter) object(dict string, stream []byte) int {
	p.offsets = append(p.offsets, p.n)
	id := len(p.offsets)
	if stream == nil {
		p.printf("%d 0 obj\n<<%s>>\nendobj\n", id, dict)
		return id
	}
	p.printf("%d 0 obj\n<<%s/Length %d>>\nstream\n", id, dict, len(stream))
	p.write(stream)
	p.printf("\nendstream\nendobj\n")
	return id
}

func (p *pdfWriter) addPage(img image.Image, dpi int) error {
	b := img.Bounds()
	if dpi <= 0 {
		dpi = 300
	}
	w, h := float64(b.Dx())*72/float64(dpi), float64(b.Dy())*72/float64(dpi)
	space, bits, filter := "/DeviceRGB", 8, "/DCTDecode"
	var data []byte
	var err error
	switch kindOf(img) {
	case kindBW:
		bits, space, filter = 1, "/DeviceGray", "/FlateDecode"
		data, err = packBits(img)
	case kindGray:
		space = "/DeviceGray"
		data, err = encodeJPEG(img, dpi)
	default:
		data, err = encodeJPEG(img, dpi)
	}
	if err != nil {
		return err
	}
	x := p.object(fmt.Sprintf("/Type/XObject/Subtype/Image/Width %d/Height %d/ColorSpace%s/BitsPerComponent %d/Filter%s",
		b.Dx(), b.Dy(), space, bits, filter), data)
	c := p.object("", fmt.Appendf(nil, "q %.2f 0 0 %.2f 0 0 cm /I Do Q", w, h))
	p.pages = append(p.pages, p.object(fmt.Sprintf(
		"/Type/Page/Parent 2 0 R/MediaBox[0 0 %.2f %.2f]/Resources<</XObject<</I %d 0 R>>>>/Contents %d 0 R", w, h, x, c), nil))
	return p.err
}

func (p *pdfWriter) close() error {
	var kids bytes.Buffer
	for _, id := range p.pages {
		fmt.Fprintf(&kids, "%d 0 R ", id)
	}
	p.offsets[0] = p.n
	p.printf("1 0 obj\n<</Type/Catalog/Pages 2 0 R>>\nendobj\n")
	p.offsets[1] = p.n
	p.printf("2 0 obj\n<</Type/Pages/Count %d/Kids[%s]>>\nendobj\n", len(p.pages), kids.String())
	xref := p.n
	p.printf("xref\n0 %d\n0000000000 65535 f \n", len(p.offsets)+1)
	for _, off := range p.offsets {
		p.printf("%010d 00000 n \n", off)
	}
	p.printf("trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(p.offsets)+1, xref)
	if p.err != nil {
		return p.err
	}
	return p.w.Flush()
}

// packBits 把黑白图压成每像素 1 位（1=白）。
func packBits(img image.Image) ([]byte, error) {
	b := img.Bounds()
	var out bytes.Buffer
	z := zlib.NewWriter(&out)
	row := make([]byte, (b.Dx()+7)/8)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		clear(row)
		for x := range b.Dx() {
			if r, _, _, _ := img.At(b.Min.X+x, y).RGBA(); r >= 0x8000 {
				row[x/8] |= 0x80 >> (x % 8)
			}
		}
		if _, err := z.Write(row); err != nil {
			return nil, err
		}
	}
	err := z.Close()
	return out.Bytes(), err
}
