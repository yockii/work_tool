// mcp.go 把二维码能力暴露为 MCP tools（与 GUI/CLI 同一 core 管线）。
package qrcode

import (
	"context"
	"fmt"
	"image/color"
	"os"
	"path/filepath"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// RegisterMCP 把本工具的 MCP tools 注册到 server。
// 由 main 的 `mcp` 子命令（经 mcpsrv）调用。
func RegisterMCP(s *mcp.Server) {
	mcp.AddTool(s, &mcp.Tool{
		Name: "qrcode_generate",
		Description: "生成二维码 PNG 文件：text 为内容（文本/网址/连接串）。" +
			"可定制样式：size 边长像素（64–4096，默认 512），level 容错 L/M/Q/H（默认 M），" +
			"fg/bg 颜色（#RRGGBB），dots 圆点模块，gradient 前景渐变（fg2/gradient_type/gradient_dir），eye 定位角配色，round_eye 圆形定位角，logo 中心图片路径" +
			"（自动提升 H 级容错）。返回生成的 PNG 文件路径。",
	}, genHandler)

	mcp.AddTool(s, &mcp.Tool{
		Name: "qrcode_read",
		Description: "读取图片中的二维码内容。" +
			"若为数电发票二维码，自动解析出发票号码、金额、开票日期等字段。",
	}, readHandler)
}

// genHandler 的入参。
type genInput struct {
	Text     string `json:"text" jsonschema:"二维码内容（文本/网址/连接串）"`
	Size     int    `json:"size,omitempty" jsonschema:"输出边长像素（64–4096，默认 512）"`
	Level    string `json:"level,omitempty" jsonschema:"容错等级 L/M/Q/H（默认 M）"`
	Fg       string `json:"fg,omitempty" jsonschema:"前景色 #RRGGBB（默认黑色）"`
	Bg       string `json:"bg,omitempty" jsonschema:"背景色 #RRGGBB（默认白色）"`
	Dots     bool   `json:"dots,omitempty" jsonschema:"圆点模块风格（默认方块）"`
	Gradient bool   `json:"gradient,omitempty" jsonschema:"前景渐变（默认左上到右下，fg 渐变到 fg2）"`
	Fg2      string `json:"fg2,omitempty" jsonschema:"渐变终点色 #RRGGBB（缺省为 fg 自动加深）"`
	GradType string `json:"gradient_type,omitempty" jsonschema:"渐变类型：linear（默认）/ radial（中心向四角）"`
	GradDir  string `json:"gradient_dir,omitempty" jsonschema:"线性渐变方向：diagonal（默认）/ horizontal / vertical / anti-diagonal"`
	Eye      string `json:"eye,omitempty" jsonschema:"定位角单独配色 #RRGGBB（缺省跟随模块颜色）"`
	RoundEye bool   `json:"round_eye,omitempty" jsonschema:"定位角画成圆形"`
	Logo     string `json:"logo,omitempty" jsonschema:"中心 Logo 图片路径（png/jpg，自动用 H 级容错）"`
	Output   string `json:"output,omitempty" jsonschema:"输出 PNG 文件路径（缺省写到临时目录）"`
}

func genHandler(ctx context.Context, req *mcp.CallToolRequest, input genInput) (*mcp.CallToolResult, any, error) {
	st := QRStyle{Dots: input.Dots, Gradient: input.Gradient, RoundLogos: input.RoundEye}
	switch input.GradType {
	case "", "linear":
	case "radial":
		st.GradKind = GradRadial
	default:
		return nil, nil, fmt.Errorf("无效的渐变类型 %q（linear/radial）", input.GradType)
	}
	dirs := map[string]GradientDir{"": GradDiagonal, "diagonal": GradDiagonal, "horizontal": GradHorizontal,
		"vertical": GradVertical, "anti-diagonal": GradAntiDiagonal}
	d, ok := dirs[input.GradDir]
	if !ok {
		return nil, nil, fmt.Errorf("无效的渐变方向 %q", input.GradDir)
	}
	st.GradDir = d
	for _, f := range []struct {
		val  string
		name string
		dst  *color.RGBA
	}{{input.Fg2, "渐变终点色", &st.FG2}, {input.Eye, "定位角颜色", &st.EyeColor}} {
		if f.val == "" {
			continue
		}
		c, ok := parseHex(f.val)
		if !ok {
			return nil, nil, fmt.Errorf("无效的%s %q（需 #RRGGBB）", f.name, f.val)
		}
		*f.dst = c
	}
	if input.Fg != "" {
		c, ok := parseHex(input.Fg)
		if !ok {
			return nil, nil, fmt.Errorf("无效的前景色 %q（需 #RRGGBB）", input.Fg)
		}
		st.FG = c
	}
	if input.Bg != "" {
		c, ok := parseHex(input.Bg)
		if !ok {
			return nil, nil, fmt.Errorf("无效的背景色 %q（需 #RRGGBB）", input.Bg)
		}
		st.BG = c
	}
	if input.Logo != "" {
		img, err := loadImageFile(input.Logo)
		if err != nil {
			return nil, nil, fmt.Errorf("读取 Logo 失败: %w", err)
		}
		st.Logo = img
		input.Level = "H" // Logo 遮盖需要最高容错
	}
	level := input.Level
	if level == "" {
		level = "M"
	}
	data, err := GenerateStyled(input.Text, parseSize(fmt.Sprint(input.Size)), levelNum(level), 4, st)
	if err != nil {
		return nil, nil, err
	}
	out := input.Output
	if out == "" {
		dir := os.TempDir()
		out = filepath.Join(dir, fmt.Sprintf("qrcode-%x.png", hashOf(input.Text)))
	}
	if err := os.WriteFile(out, data, 0o644); err != nil {
		return nil, nil, err
	}
	return nil, struct {
		Path string `json:"path"`
		Size int    `json:"size"`
	}{Path: out, Size: len(data)}, nil
}

// readHandler 的入参。
type readInput struct {
	Path string `json:"path" jsonschema:"二维码图片文件的路径（png/jpg 等）"`
}

// readHandler 读取二维码；发票码自动解析结构化字段。
func readHandler(ctx context.Context, req *mcp.CallToolRequest, input readInput) (*mcp.CallToolResult, any, error) {
	content, err := Read(input.Path)
	if err != nil {
		return nil, nil, err
	}
	q := ParseInvoiceQR(content)
	if !q.IsInvoice {
		return nil, struct {
			Content string `json:"content"`
		}{Content: content}, nil
	}
	return nil, struct {
		IsInvoice bool   `json:"is_invoice"`
		Number    string `json:"number"`
		Kind      string `json:"kind"`
		Amount    string `json:"amount"`
		Date      string `json:"date"`
		Content   string `json:"content"`
	}{
		IsInvoice: true,
		Number:    q.Number,
		Kind:      q.KindName(),
		Amount:    q.Amount,
		Date:      q.DateFormatted(),
		Content:   content,
	}, nil
}

// hashOf 生成短哈希（临时文件命名用）。
func hashOf(s string) string {
	var h uint64 = 14695981039346656037
	for _, c := range s {
		h ^= uint64(c)
		h *= 1099511628211
	}
	return fmt.Sprintf("%x", h>>16)
}
