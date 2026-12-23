package qrcode

import (
	"image/color"
	"os"
	"path/filepath"
	"testing"
)

// 用户真实样例：数电票 QR 内容（01,31,,号码,价税合计,日期,,校验字符）。
const sampleQR = "01,31,,26527000000156074907,6158.13,20261125,,a60c"

func TestParseInvoiceQR(t *testing.T) {
	q := ParseInvoiceQR(sampleQR)
	if !q.IsInvoice {
		t.Fatal("样例应识别为发票 QR")
	}
	if q.Number != "26527000000156074907" {
		t.Fatalf("号码: %s", q.Number)
	}
	if q.Amount != "6158.13" {
		t.Fatalf("金额: %s", q.Amount)
	}
	if q.DateFormatted() != "2026-11-25" {
		t.Fatalf("日期格式化: %s", q.DateFormatted())
	}
	if q.InvoiceCode != "" {
		t.Fatalf("数电票发票代码应为空: %q", q.InvoiceCode)
	}
	if q.Extra != "a60c" {
		t.Fatalf("校验字符: %s", q.Extra)
	}
	// 票种名称
	if q.KindName() != "数电发票（增值税专用发票）" {
		t.Fatalf("票种名: %s", q.KindName())
	}
}

// 票种名称：不认识或说法不一的代码不猜，也不能只显示一个数字。
func TestKindName(t *testing.T) {
	const digital = "26527000000156074907"
	for _, c := range []struct{ kind, number, want string }{
		{"32", digital, "数电发票（普通发票）"},
		{"61", digital, "数电发票（航空运输电子客票行程单）"},
		{"08", "01963246", "增值税电子专用发票"},
		{"83", digital, "数电发票（票种代码 83）"},
		{"99", "01963246", "未知票种（代码 99）"},
		{"", "01963246", "未知票种"},
	} {
		q := ParseInvoiceQR("01," + c.kind + ",," + c.number + ",112,20260215,,74AE")
		if !q.IsInvoice || q.KindName() != c.want {
			t.Errorf("%q: %v %s，应为 %s", c.kind, q.IsInvoice, q.KindName(), c.want)
		}
	}
}

// 老式票 QR（有发票代码与校验码）。
func TestParseLegacyQR(t *testing.T) {
	q := ParseInvoiceQR("01,10,037002300113,01963246,199.27,20240531,145672,Cxx0")
	if q.KindName() != "增值税电子普通发票" {
		t.Fatalf("票种名: %s", q.KindName())
	}
	if q.InvoiceCode != "037002300113" || q.Number != "01963246" {
		t.Fatalf("代码/号码: %s / %s", q.InvoiceCode, q.Number)
	}
	if q.CheckCode != "145672" {
		t.Fatalf("校验码: %s", q.CheckCode)
	}
}

// 非 QR 内容（网址）不应误判为发票。
func TestParseNonInvoice(t *testing.T) {
	q := ParseInvoiceQR("https://example.com")
	if q.IsInvoice {
		t.Fatal("网址不应识别为发票")
	}
}

// 生成→读取 往返。
func TestGenerateReadRoundtrip(t *testing.T) {
	dir := t.TempDir()
	data, err := Generate("https://work-tool.example/join", 256, 1, 4)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "qr.png")
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	content, err := Read(p)
	if err != nil {
		t.Fatal(err)
	}
	if content != "https://work-tool.example/join" {
		t.Fatalf("往返内容不一致: %s", content)
	}
}

// 大文本（含中文）生成往返。
func TestGenerateChinese(t *testing.T) {
	dir := t.TempDir()
	text := "办公小工具箱：图片转 PDF / 二维码 / 发票打印"
	data, err := Generate(text, 512, 2, 4)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "qr.png")
	os.WriteFile(p, data, 0o644)
	content, err := Read(p)
	if err != nil {
		t.Fatal(err)
	}
	if content != text {
		t.Fatalf("中文往返不一致: %q", content)
	}
}

// 圆点模块样式：生成→读取 往返（美化必须保持可扫）。
func TestStyledDotsRoundtrip(t *testing.T) {
	dir := t.TempDir()
	data, err := GenerateStyled("styled-dots-test", 512, 2, 4, QRStyle{
		FG:   color.RGBA{R: 20, G: 60, B: 160, A: 255},
		BG:   color.RGBA{R: 255, G: 255, B: 255, A: 255},
		Dots: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "dots.png")
	os.WriteFile(p, data, 0o644)
	content, err := Read(p)
	if err != nil {
		t.Fatalf("圆点样式不可扫: %v", err)
	}
	if content != "styled-dots-test" {
		t.Fatalf("内容不一致: %s", content)
	}
}

// 渐变前景：生成→读取 往返。
func TestStyledGradientRoundtrip(t *testing.T) {
	data, err := GenerateStyled("styled-gradient-test", 512, 2, 4, QRStyle{
		FG:       color.RGBA{R: 20, G: 60, B: 160, A: 255},
		BG:       color.RGBA{R: 255, G: 255, B: 255, A: 255},
		Gradient: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "grad.png")
	os.WriteFile(p, data, 0o644)
	content, err := Read(p)
	if err != nil {
		t.Fatalf("渐变样式不可扫: %v", err)
	}
	if content != "styled-gradient-test" {
		t.Fatalf("内容不一致: %s", content)
	}
}

// 零值样式归一化：全透明 FG/BG 应回退经典黑白且可扫。
func TestStyledZeroValue(t *testing.T) {
	data, err := GenerateStyled("zero-style", 512, 1, 4, QRStyle{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "z.png")
	os.WriteFile(p, data, 0o644)
	content, err := Read(p)
	if err != nil {
		t.Fatalf("零值样式不可扫: %v", err)
	}
	if content != "zero-style" {
		t.Fatalf("内容不一致: %s", content)
	}
}
