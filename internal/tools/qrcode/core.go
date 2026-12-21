// core.go 是二维码工具的纯逻辑：生成（文本→QR 矩阵→PNG）与读取（图片→内容）。
// 禁止 import ui/mygo；GUI/MCP/CLI 共用。
package qrcode

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"strconv"
	"strings"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
)

// Generate 生成二维码 PNG 字节。level: 0=L 1=M 2=Q 3=H（容错率，默认 M）；
// quietZone 为四周留白模块数（默认 4）。
func Generate(text string, size, level, quietZone int) ([]byte, error) {
	if text == "" {
		return nil, fmt.Errorf("内容不能为空")
	}
	if size < 64 || size > 4096 {
		size = 512
	}
	if level < 0 || level > 3 {
		level = 1
	}
	if quietZone < 1 {
		quietZone = 4
	}
	bm, err := qrcode.NewQRCodeWriter().Encode(
		text, gozxing.BarcodeFormat_QR_CODE, size, size,
		map[gozxing.EncodeHintType]any{})
	if err != nil {
		return nil, err
	}
	// BitMatrix → PNG（黑模块着色，白底）
	img := image.NewRGBA(image.Rect(0, 0, bm.GetWidth(), bm.GetHeight()))
	for y := 0; y < bm.GetHeight(); y++ {
		for x := 0; x < bm.GetWidth(); x++ {
			if bm.Get(x, y) {
				img.Set(x, y, color.RGBA{0, 0, 0, 255})
			} else {
				img.Set(x, y, color.RGBA{255, 255, 255, 255})
			}
		}
	}
	// 四周留白
	full := image.NewRGBA(image.Rect(0, 0,
		img.Bounds().Dx()+2*quietZone, img.Bounds().Dy()+2*quietZone))
	for y := 0; y < full.Bounds().Dy(); y++ {
		for x := 0; x < full.Bounds().Dx(); x++ {
			inside := x >= quietZone && x < quietZone+img.Bounds().Dx() &&
				y >= quietZone && y < quietZone+img.Bounds().Dy()
			if inside {
				full.Set(x, y, img.At(x-quietZone, y-quietZone))
			} else {
				full.Set(x, y, color.RGBA{255, 255, 255, 255})
			}
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, full); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Read 从图片文件解码二维码内容（QR 码）。
func Read(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	bmp, err := gozxing.NewBinaryBitmapFromImage(img)
	if err != nil {
		return "", err
	}
	res, err := qrcode.NewQRCodeReader().Decode(bmp, nil)
	if err != nil {
		return "", err
	}
	return res.GetText(), nil
}

// InvoiceQR 是发票二维码解析后的字段（按税务总局 QR 规范）。
// 数电票实测：第 2 段=蓝字标识 31，第 3 段（发票代码）与第 7 段（校验码）为空，
// 第 5 段金额在数电票里是价税合计（与 XML TotaltaxIncludedAmount 一致）。
type InvoiceQR struct {
	Raw         string // 原始内容
	Version     string // 第 1 段：版本号（01）
	Kind        string // 第 2 段：票种代码（老票 01 专票/04 普票/10 电子普票；数电票 31=蓝字）
	InvoiceCode string // 第 3 段：发票代码（老票有，数电票为空）
	Number      string // 第 4 段：发票号码（数电票 20 位）
	Amount      string // 第 5 段：金额（老票=不含税，数电票=价税合计）
	Date        string // 第 6 段：开票日期（YYYYMMDD）
	CheckCode   string // 第 7 段：校验码（数电票为空）
	Extra       string // 第 8 段：校验字符/机器编号
	IsInvoice   bool   // 是否符合发票 QR 格式（≥6 段且号码段为数字）
}

// KindName 票种代码的可读名称（未知代码原样返回）。
func (q InvoiceQR) KindName() string {
	switch q.Kind {
	case "01":
		return "增值税专用发票"
	case "04":
		return "增值税普通发票"
	case "10":
		return "增值税电子普通发票"
	case "31":
		return "数电发票（蓝字）"
	}
	return q.Kind
}

// DateFormatted 开票日期格式化（YYYYMMDD → YYYY-MM-DD）。
func (q InvoiceQR) DateFormatted() string {
	if len(q.Date) == 8 {
		return q.Date[:4] + "-" + q.Date[4:6] + "-" + q.Date[6:]
	}
	return q.Date
}

// ParseInvoiceQR 解析发票二维码内容。
func ParseInvoiceQR(content string) InvoiceQR {
	f := strings.Split(content, ",")
	q := InvoiceQR{Raw: content}
	get := func(i int) string {
		if i < len(f) {
			return f[i]
		}
		return ""
	}
	q.Version = get(0)
	q.Kind = get(1)
	q.InvoiceCode = get(2)
	q.Number = get(3)
	q.Amount = get(4)
	q.Date = get(5)
	q.CheckCode = get(6)
	q.Extra = get(7)
	if q.Number != "" && len(f) >= 6 {
		if _, err := strconv.ParseFloat(q.Number, 64); err == nil {
			q.IsInvoice = true
		}
	}
	return q
}
