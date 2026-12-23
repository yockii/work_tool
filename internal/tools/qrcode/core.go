// core.go 是二维码工具的纯逻辑：生成（文本→QR 矩阵→PNG）与读取（图片→内容）。
// 禁止 import ui/mygo；GUI/MCP/CLI 共用。
package qrcode

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/makiuchi-d/gozxing"

	"github.com/makiuchi-d/gozxing/qrcode"
	"github.com/makiuchi-d/gozxing/qrcode/decoder"
	"github.com/makiuchi-d/gozxing/qrcode/encoder"
	"golang.org/x/image/draw"
)

// QRStyle 是二维码的外观样式。
type QRStyle struct {
	FG         color.RGBA   // 前景色（模块颜色）
	BG         color.RGBA   // 背景色（A=0 时保存的 PNG 为透明底）
	Gradient   bool         // 前景渐变（FG → FG2）
	GradKind   GradientKind // 渐变类型：线性 / 从中心发散的径向
	GradDir    GradientDir  // 线性渐变方向
	FG2        color.RGBA   // 渐变终点色；A=0 时用 FG 自动加深的同色系
	EyeColor   color.RGBA   // 定位角单独配色；A=0 时跟随模块颜色
	Dots       bool         // 圆点模块（false=方块）
	RoundLogos bool         // 定位角画成圆环风格
	Logo       image.Image  // 中心 Logo 图（nil 不贴）；建议配合 level=H
}

// GradientKind 是渐变类型。
type GradientKind int

// 渐变类型。
const (
	GradLinear GradientKind = iota // 线性
	GradRadial                     // 径向：中心 FG，向四角过渡到 FG2
)

// GradientDir 是线性渐变的方向（从 FG 到 FG2）。
type GradientDir int

// 线性渐变方向。
const (
	GradDiagonal     GradientDir = iota // 左上 → 右下
	GradHorizontal                      // 左 → 右
	GradVertical                        // 上 → 下
	GradAntiDiagonal                    // 左下 → 右上
)

// Generate 生成经典黑白样式的二维码 PNG 字节。
// level: 0=L 1=M 2=Q 3=H（容错率，默认 M）；quietZone 为四周留白模块数（默认 4）。
func Generate(text string, size, level, quietZone int) ([]byte, error) {
	return GenerateStyled(text, size, level, quietZone, QRStyle{
		FG: color.RGBA{R: 0, G: 0, B: 0, A: 255},
		BG: color.RGBA{R: 255, G: 255, B: 255, A: 255},
	})
}

// GenerateStyled 按样式生成二维码 PNG 字节。
func GenerateStyled(text string, size, level, quietZone int, st QRStyle) ([]byte, error) {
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
	// 零值样式归一化：全透明前景/背景无法解码，回退经典黑白
	if st.FG.A == 0 {
		st.FG.A = 255
		st.FG.R, st.FG.G, st.FG.B = 0, 0, 0
	}
	if st.BG.A == 0 {
		st.BG.A = 255
		st.BG.R, st.BG.G, st.BG.B = 255, 255, 255
	}
	// 纯模块矩阵：Encoder_encode 直接给出 n×n 布尔矩阵（无缩放、无留白）。
	// 不能用 QRCodeWriter.Encode——它按 width 整体缩放矩阵，模块边界会全乱。
	ecl := []decoder.ErrorCorrectionLevel{
		decoder.ErrorCorrectionLevel_L,
		decoder.ErrorCorrectionLevel_M,
		decoder.ErrorCorrectionLevel_Q,
		decoder.ErrorCorrectionLevel_H,
	}[level]
	code, err := encoder.Encoder_encode(text, ecl, nil)
	if err != nil {
		return nil, err
	}
	bm := code.GetMatrix()
	full := renderQR(bm, st, renderScale(bm.GetWidth(), size, quietZone), quietZone)
	// 输出精确到请求边长
	if full.Bounds().Dx() != size {
		dst := image.NewRGBA(image.Rect(0, 0, size, size))
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), full, full.Bounds(), draw.Over, nil)
		full = dst
	}
	var b bytes.Buffer
	if err := png.Encode(&b, full); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// renderScale 依目标边长选每模块渲染像素：至少 8（圆点/渐变在低分辨率下
// 不可扫），目标更大时取 ceil(size/(n+2*quietZone))，渲染后再缩放到精确尺寸。
func renderScale(n, size, quietZone int) int {
	s := (size + n + 2*quietZone - 1) / (n + 2*quietZone)
	if s < 8 {
		s = 8
	}
	return s
}

// alignCenters 返回版本 version 的对齐图案中心坐标表（QR 规范，v1 无）。
func alignCenters(version int) []int {
	switch version {
	case 2:
		return []int{6, 18}
	case 3:
		return []int{6, 22}
	case 4:
		return []int{6, 26}
	case 5:
		return []int{6, 30}
	case 6:
		return []int{6, 34}
	case 7:
		return []int{6, 22, 38}
	case 8:
		return []int{6, 24, 42}
	case 9:
		return []int{6, 26, 46}
	case 10:
		return []int{6, 28, 50}
	case 11:
		return []int{6, 30, 54}
	case 12:
		return []int{6, 32, 58}
	case 13:
		return []int{6, 34, 62}
	case 14:
		return []int{6, 26, 46, 66}
	case 15:
		return []int{6, 26, 48, 70}
	case 16:
		return []int{6, 26, 50, 74}
	case 17:
		return []int{6, 30, 54, 78}
	case 18:
		return []int{6, 30, 56, 82}
	case 19:
		return []int{6, 30, 58, 86}
	case 20:
		return []int{6, 34, 62, 90}
	case 21:
		return []int{6, 28, 50, 72, 94}
	case 22:
		return []int{6, 26, 50, 74, 98}
	case 23:
		return []int{6, 30, 54, 78, 102}
	case 24:
		return []int{6, 28, 54, 80, 106}
	case 25:
		return []int{6, 32, 58, 84, 110}
	case 26:
		return []int{6, 30, 58, 86, 114}
	case 27:
		return []int{6, 34, 62, 90, 118}
	case 28:
		return []int{6, 26, 50, 74, 98, 122}
	case 29:
		return []int{6, 30, 54, 78, 102, 126}
	case 30:
		return []int{6, 26, 52, 78, 104, 130}
	case 31:
		return []int{6, 30, 56, 82, 108, 134}
	case 32:
		return []int{6, 34, 60, 86, 112, 138}
	case 33:
		return []int{6, 30, 58, 86, 114, 142}
	case 34:
		return []int{6, 34, 62, 90, 118, 146}
	case 35:
		return []int{6, 30, 54, 78, 102, 126, 150}
	case 36:
		return []int{6, 24, 50, 76, 102, 128, 154}
	case 37:
		return []int{6, 28, 54, 80, 106, 132, 158}
	case 38:
		return []int{6, 32, 58, 84, 110, 136, 162}
	case 39:
		return []int{6, 26, 54, 82, 110, 138, 166}
	case 40:
		return []int{6, 30, 58, 86, 114, 142, 170}
	}
	return nil
}

// renderQR 把 BitMatrix 光栅化为带样式的 RGBA。
// 每模块渲染 scale 像素（含四周 quietZone×scale 留白）。
// 圆点风格只作用于数据区；定位角/时序图案/对齐图案等功能图形保持方块
// （圆点化的时序图案会破坏解码采样），数据区圆点半径 0.45 保证相邻相切。
func renderQR(bm *encoder.ByteMatrix, st QRStyle, scale, quietZone int) *image.RGBA {
	n := bm.GetWidth()
	version := (n - 17) / 4
	ms := float64(scale) // 每模块像素数
	total := (n + 2*quietZone) * scale
	img := image.NewRGBA(image.Rect(0, 0, total, total))
	if st.BG.A != 0 {
		for i := 0; i < len(bufPix(img)); i += 4 {
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = st.BG.R, st.BG.G, st.BG.B, 255
		}
	}

	inFinder := func(x, y int) bool { return inFinder(x, y, n) }
	inAlign := func(x, y int) bool {
		for _, c1 := range alignCenters(version) {
			for _, c2 := range alignCenters(version) {
				if math.Abs(float64(x-c1)) <= 2 && math.Abs(float64(y-c2)) <= 2 &&
					!(c1 == alignCenters(version)[0] && c2 == alignCenters(version)[0]) {
					return true
				}
			}
		}
		return false
	}
	functional := func(x, y int) bool {
		return inFinder(x, y) || x == 6 || y == 6 || inAlign(x, y)
	}

	// 模块 → 像素：模块 (x,y) 的左上角在 (x+qz)*ms
	px := func(v int) float64 { return (float64(v) + float64(quietZone)) * ms }

	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			if bm.Get(x, y) != 1 {
				continue
			}
			if st.RoundLogos && inFinder(x, y) {
				continue // 圆形定位角整体在下面另画，不先画方块
			}
			c := moduleColor(st, x, y, n)
			if st.EyeColor.A != 0 && inFinder(x, y) {
				c = st.EyeColor
			}
			if st.Dots && !functional(x, y) {
				fillDisc(img, px(x)+ms/2, px(y)+ms/2, ms*0.45, c)
			} else {
				fillRect(img, int(px(x)), int(px(y)), int(ms)+1, int(ms)+1, c)
			}
		}
	}

	// 定位角美化：三个 7×7 定位块画成圆环风格
	if st.RoundLogos {
		for _, fp := range [3][2]int{{0, 0}, {n - 7, 0}, {0, n - 7}} {
			cx := px(fp[0]+3) + ms/2
			cy := px(fp[1]+3) + ms/2
			ring := gradientAt(st, fp[0]+3, fp[1]+3, n)
			if st.EyeColor.A != 0 {
				ring = st.EyeColor
			}
			// 按标准定位图案 1:1:3:1:1 的比例画：外环直径 7 模块、环宽 1、
			// 中心圆点直径 3，扫码器据此估算模块大小，比例不对会读错网格。
			fillDisc(img, cx, cy, ms*3.5, ring) // 外环区域
			hole := st.BG                       // 挖孔
			if hole.A == 0 {
				hole = color.RGBA{255, 255, 255, 255}
			}
			fillDisc(img, cx, cy, ms*2.5, hole)
			fillDisc(img, cx, cy, ms*1.5, ring) // 中心圆点
		}
	}

	// 中心 Logo
	if st.Logo != nil {
		logoSide := int(float64(n) * 0.22 * ms)
		pad := int(float64(n) * 0.03 * ms)
		ox := (total - logoSide) / 2
		oy := ox
		// 白底衬垫
		fillRect(img, ox-pad, oy-pad, logoSide+2*pad, logoSide+2*pad, color.RGBA{255, 255, 255, 255})
		draw.ApproxBiLinear.Scale(img,
			image.Rect(ox, oy, ox+logoSide, oy+logoSide),
			st.Logo, st.Logo.Bounds(), draw.Over, nil)
	}
	return img
}

// inFinder 判断坐标是否位于三个定位块 7×7 区域内。
func inFinder(x, y, n int) bool {
	return (x < 7 && y < 7) || (x >= n-7 && y < 7) || (x < 7 && y >= n-7)
}

// moduleColor 第 (x,y) 模块的颜色（支持线性/径向渐变）。
func moduleColor(st QRStyle, x, y, n int) color.RGBA {
	if !st.Gradient {
		return st.FG
	}
	end := st.FG2
	if end.A == 0 {
		end = darker(st.FG, 0.55)
	}
	return lerpColor(st.FG, end, gradientT(st, x, y, n))
}

// gradientT 是模块 (x,y) 在渐变上的位置（0=FG，1=FG2）。
func gradientT(st QRStyle, x, y, n int) float64 {
	m := float64(max(n-1, 1))
	fx, fy := float64(x), float64(y)
	if st.GradKind == GradRadial {
		c := m / 2
		return math.Min(1, math.Hypot(fx-c, fy-c)/(c*math.Sqrt2))
	}
	switch st.GradDir {
	case GradHorizontal:
		return fx / m
	case GradVertical:
		return fy / m
	case GradAntiDiagonal:
		return (fx + (m - fy)) / (2 * m)
	}
	return (fx + fy) / (2 * m)
}

// darker 同色系加深。
func darker(c color.RGBA, f float64) color.RGBA {
	return color.RGBA{
		R: uint8(float64(c.R) * f),
		G: uint8(float64(c.G) * f),
		B: uint8(float64(c.B) * f),
		A: c.A,
	}
}

func lerpColor(a, b color.RGBA, t float64) color.RGBA {
	return color.RGBA{
		R: uint8(float64(a.R) + (float64(b.R)-float64(a.R))*t),
		G: uint8(float64(a.G) + (float64(b.G)-float64(a.G))*t),
		B: uint8(float64(a.B) + (float64(b.B)-float64(a.B))*t),
		A: 255,
	}
}

// bufPix 取 RGBA 的 Pix（辅助，避免到处写 .Pix）。
func bufPix(img *image.RGBA) []uint8 { return img.Pix }

// loadImageFile 读取图片文件（中心 Logo 用）。
func loadImageFile(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	return img, err
}

// parseHex 解析 #RRGGBB 十六进制颜色。
func parseHex(s string) (color.RGBA, bool) {
	s = strings.TrimPrefix(s, "#")
	if len(s) != 6 {
		return color.RGBA{}, false
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return color.RGBA{}, false
	}
	return color.RGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255}, true
}

// fillDisc 画实心圆。
func fillDisc(img *image.RGBA, cx, cy, r float64, c color.RGBA) {
	for y := int(cy - r); y <= int(cy+r); y++ {
		for x := int(cx - r); x <= int(cx+r); x++ {
			if x < 0 || y < 0 || x >= img.Bounds().Dx() || y >= img.Bounds().Dy() {
				continue
			}
			dx, dy := float64(x)-cx, float64(y)-cy
			if dx*dx+dy*dy <= r*r {
				i := y*img.Stride + x*4
				img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
			}
		}
	}
}

// fillRect 画实心矩形。
func fillRect(img *image.RGBA, x, y, w, h int, c color.RGBA) {
	for yy := y; yy < y+h; yy++ {
		for xx := x; xx < x+w; xx++ {
			if xx < 0 || yy < 0 || xx >= img.Bounds().Dx() || yy >= img.Bounds().Dy() {
				continue
			}
			i := yy*img.Stride + xx*4
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
		}
	}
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
	return ReadImage(img)
}

// ReadImage 读取图片中的二维码内容（也用于检查生成的二维码能否扫出）。
func ReadImage(img image.Image) (string, error) {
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
// 数电票实测：第 2 段=31（专票）或 32（普票），第 3 段（发票代码）与第 7 段（校验码）为空，
// 第 5 段金额在数电票里是价税合计（与 XML TotaltaxIncludedAmount 一致）。
type InvoiceQR struct {
	Raw         string // 原始内容
	Version     string // 第 1 段：版本号（01）
	Kind        string // 第 2 段：票种代码，见 kindNames
	InvoiceCode string // 第 3 段：发票代码（老票有，数电票为空）
	Number      string // 第 4 段：发票号码（数电票 20 位）
	Amount      string // 第 5 段：金额（老票=不含税，数电票=价税合计）
	Date        string // 第 6 段：开票日期（YYYYMMDD）
	CheckCode   string // 第 7 段：校验码（数电票为空）
	Extra       string // 第 8 段：校验字符/机器编号
	IsInvoice   bool   // 是否符合发票 QR 格式（≥6 段且号码段为数字）
}

// kindNames 是票种代码对照。31、32、61 有真票二维码印证，其余取自多家发票查验
// 接口的文档（税务总局没有公开的代码表）。83 各家说法不一（机动车销售统一发票或
// 铁路电子客票），不收录，按未知代码显示。
var kindNames = map[string]string{
	"01": "增值税专用发票",
	"02": "货物运输业增值税专用发票",
	"03": "机动车销售统一发票",
	"04": "增值税普通发票",
	"08": "增值税电子专用发票",
	"10": "增值税电子普通发票",
	"11": "增值税普通发票（卷票）",
	"14": "增值税普通发票（通行费）",
	"15": "二手车销售统一发票",
	"20": "增值税电子专用发票",
	"31": "数电发票（增值税专用发票）",
	"32": "数电发票（普通发票）",
	"51": "数电发票（铁路电子客票）",
	"61": "数电发票（航空运输电子客票行程单）",
	"72": "数电发票（通行费发票）",
	"84": "数电发票（二手车销售统一发票）",
	"85": "数电纸质发票（增值税专用发票）",
	"86": "数电纸质发票（普通发票）",
	"87": "数电发票（通行费发票）",
}

// KindName 票种代码的可读名称；不认识的代码说明是代码，不猜票种。
func (q InvoiceQR) KindName() string {
	if name, ok := kindNames[q.Kind]; ok {
		return name
	}
	switch {
	case q.Kind == "":
		return "未知票种"
	case len(q.Number) == 20: // 只有数电票的号码是 20 位
		return "数电发票（票种代码 " + q.Kind + "）"
	}
	return "未知票种（代码 " + q.Kind + "）"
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

// gradientAt 渐变模式下定位环取对应位置的颜色。
func gradientAt(st QRStyle, x, y, n int) color.RGBA {
	return moduleColor(st, x, y, n)
}
