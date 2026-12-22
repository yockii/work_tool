// mcp.go 把图片转 PDF 的核心能力暴露为 MCP tools（与 GUI/CLI 同一 core 管线）。
package img2pdf

import (
	"context"
	"fmt"

	"image"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// RegisterMCP 把本工具的 MCP tools 注册到 server。
// 由 main 的 `mcp` 子命令调用；MCP 宿主注册本 exe 后即可发现这些 tools。
func RegisterMCP(s *mcp.Server) {
	mcp.AddTool(s, &mcp.Tool{
		Name: "img2pdf_inspect",
		Description: "检查图片文件：尺寸、自动检测的纸张四角（拍照矫正用）。" +
			"四角不准时，可以把用户提供的四角（原图像素坐标，左上/右上/右下/左下）" +
			"通过 img2pdf_convert 的 corners 参数传入。",
	}, inspectHandler)

	mcp.AddTool(s, &mcp.Tool{
		Name: "img2pdf_convert",
		Description: "把多张图片按 paths 顺序合并导出为一个 PDF（每张图片一页，页面尺寸随图片）。" +
			"默认原图直出（不检测、不矫正）；手机拍的歪斜文档建议 rectify=true + enhance=true" +
			"（自动检测纸张并拉正、裁背景、背景压白），扫描件等本身端正的图不要开。" +
			"output 缺 .pdf 后缀自动补。on_exists: fail（默认，防误覆盖）/overwrite（替换）/append（接尾）。",
	}, convertHandler)
}

// inspectHandler 的入参。
type inspectInput struct {
	Paths []string `json:"paths" jsonschema:"图片文件的绝对路径列表"`
}

// convertHandler 的入参。Rectify/Enhance 默认 false：不处理，原图直出——
// 自动检测只应在用户/agent 显式要求时发生（扫描件误矫正，2026-12-21 用户决策）。
type convertInput struct {
	Paths    []string                 `json:"paths" jsonschema:"图片文件的绝对路径列表（顺序即页序）"`
	Output   string                   `json:"output" jsonschema:"输出 PDF 路径，缺 .pdf 后缀自动补"`
	Rectify  bool                     `json:"rectify,omitempty" jsonschema:"拍照矫正（默认不处理）：自动检测纸张并透视拉正、裁背景，适合手机拍的歪斜文档"`
	Enhance  bool                     `json:"enhance,omitempty" jsonschema:"扫描增强（默认不处理）：背景压白"`
	Rotation int                      `json:"rotation,omitempty" jsonschema:"顺时针旋转 90°×rotation（0/90/180/270），默认不旋转"`
	OnExists string                   `json:"on_exists,omitempty" jsonschema:"输出文件已存在时的行为：fail（默认）/overwrite（替换）/append（接尾）"`
	Corners  map[string][4][2]float64 `json:"corners,omitempty" jsonschema:"可选：按图片路径手动指定纸张四角（原图像素坐标，左上/右上/右下/左下）；指定即对该图启用矫正"`
}

// inspectHandler 检查每张图片：尺寸与检测四角，供 agent 先探后转。
func inspectHandler(ctx context.Context, req *mcp.CallToolRequest, input inspectInput) (*mcp.CallToolResult, any, error) {
	reports, err := Inspect(input.Paths)
	if err != nil {
		return nil, nil, err
	}
	type outImage struct {
		Path     string        `json:"path"`
		Width    int           `json:"width,omitempty"`
		Height   int           `json:"height,omitempty"`
		Quad     [4][2]float64 `json:"quad,omitempty"`
		Detected bool          `json:"detected"`
		Err      string        `json:"error,omitempty"`
	}
	out := struct {
		Images []outImage `json:"images"`
	}{}
	for _, r := range reports {
		oi := outImage{Path: r.Path, Width: r.Width, Height: r.Height, Err: r.Err}
		if r.Quad != nil {
			oi.Detected = true
			for i, p := range *r.Quad {
				oi.Quad[i] = [2]float64{float64(p.X), float64(p.Y)}
			}
		}
		out.Images = append(out.Images, oi)
	}
	return nil, out, nil
}

// convertHandler 转换导出（调 core.Convert）。
func convertHandler(ctx context.Context, req *mcp.CallToolRequest, input convertInput) (*mcp.CallToolResult, any, error) {
	opts := ConvertOptions{}
	switch input.OnExists {
	case "", "fail":
		// 默认：输出存在时报错（防 agent 误覆盖）
	case "overwrite":
	case "append":
		opts.Append = true
	default:
		return nil, nil, fmt.Errorf("on_exists 只支持 fail/overwrite/append，得到 %q", input.OnExists)
	}
	if input.Rectify || input.Enhance || input.Rotation != 0 || len(input.Corners) > 0 {
		// 按图选项：全局开关套用到每张图；手动四角只覆盖指定路径并隐式启用矫正
		rot := ((input.Rotation/90)%4 + 4) % 4
		if input.Rotation%90 != 0 {
			return nil, nil, fmt.Errorf("rotation 只支持 90 的倍数，得到 %d", input.Rotation)
		}
		opts.Images = map[int]ImageOptions{}
		for i, p := range input.Paths {
			o := ImageOptions{Rectify: input.Rectify, Enhance: input.Enhance, Rotation: rot}
			if q, ok := input.Corners[p]; ok {
				var qp [4]image.Point
				for j, xy := range q {
					qp[j] = image.Point{X: int(xy[0]), Y: int(xy[1])}
				}
				o.Corners = &qp
				o.Rectify = true
			}
			opts.Images[i] = o
		}
	}

	reports, finalOut, err := Convert(ctx, input.Paths, input.Output, opts)
	type perImage struct {
		Path      string `json:"path"`
		Width     int    `json:"width,omitempty"`
		Height    int    `json:"height,omitempty"`
		Rectified bool   `json:"rectified"`
		Err       string `json:"error,omitempty"`
	}
	out := struct {
		Output   string     `json:"output"`
		Pages    int        `json:"pages"`
		PerImage []perImage `json:"per_image,omitempty"`
	}{Output: finalOut}
	for _, r := range reports {
		pi := perImage{Path: r.Path, Width: r.Width, Height: r.Height, Err: r.Err}
		pi.Rectified = r.Quad != nil
		out.PerImage = append(out.PerImage, pi)
	}
	return nil, out, err
}
