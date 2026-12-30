package screenshot

import (
	"context"
	"errors"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yockii/work_tool/internal/screencap"
)

// RegisterMCP 注册截图相关的 MCP 工具（目前仅 Windows）。
// 屏幕内容敏感：说明里写明只在用户明确要求时调用。
func RegisterMCP(s *mcp.Server) {
	if runtime.GOOS != "windows" {
		return
	}
	mcp.AddTool(s, &mcp.Tool{
		Name: "screenshot_monitors",
		Description: "列出本机的显示器（物理像素边界、哪台是主屏、缩放）与当前可见的窗口标题，" +
			"给 screenshot / screenshot_scroll 的 region、window 参数定区域用。",
	}, monitorsHandler)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "screenshot",
		Description: "截取屏幕上的一块区域存成图片文件。屏幕上可能有敏感内容：只在用户明确要求截图时调用。",
	}, shotHandler)
	mcp.AddTool(s, &mcp.Tool{
		Name: "screenshot_scroll",
		Description: "长截图：截一块会滚动的区域，自动发滚轮、逐帧拼成一张长图。会真的滚动那个窗口，" +
			"并把鼠标挪到区域中央；只在用户明确要求长截图时调用。",
	}, scrollHandler)
}

type monitorsInput struct{}

type monitorOut struct {
	Index   int     `json:"index"`
	X       int     `json:"x"`
	Y       int     `json:"y"`
	W       int     `json:"w"`
	H       int     `json:"h"`
	Primary bool    `json:"primary"`
	Scale   float64 `json:"scale"`
}

type windowOut struct {
	Title string `json:"title"`
	X     int    `json:"x"`
	Y     int    `json:"y"`
	W     int    `json:"w"`
	H     int    `json:"h"`
}

type monitorsOutput struct {
	Monitors []monitorOut `json:"monitors"`
	Windows  []windowOut  `json:"windows"`
}

func monitorsHandler(ctx context.Context, req *mcp.CallToolRequest, in monitorsInput) (*mcp.CallToolResult, monitorsOutput, error) {
	out := monitorsOutput{Monitors: []monitorOut{}, Windows: []windowOut{}}
	for i, m := range screencap.Monitors() {
		out.Monitors = append(out.Monitors, monitorOut{Index: i, X: m.Bounds.Min.X, Y: m.Bounds.Min.Y,
			W: m.Bounds.Dx(), H: m.Bounds.Dy(), Primary: m.Primary, Scale: m.Scale})
	}
	for _, w := range screencap.Windows() {
		if w.Title == "" {
			continue
		}
		out.Windows = append(out.Windows, windowOut{Title: w.Title, X: w.Bounds.Min.X, Y: w.Bounds.Min.Y,
			W: w.Bounds.Dx(), H: w.Bounds.Dy()})
	}
	return nil, out, nil
}

type shotInput struct {
	Output  string `json:"output" jsonschema:"输出文件路径，按扩展名决定格式（.png 或 .jpg）"`
	Region  string `json:"region,omitempty" jsonschema:"区域 x,y,w,h（物理像素）；不给则按 window 或 monitor"`
	Window  string `json:"window,omitempty" jsonschema:"截标题包含这段文字的窗口：取窗口自己的画面，被别的窗口挡住也截得到、不用提到前台；取不到才退回屏幕上可见的部分（见返回的 note）"`
	Monitor *int   `json:"monitor,omitempty" jsonschema:"截第几台显示器（0 起，0 是主屏）；都不给就是主屏"`
	DelayMS int    `json:"delay_ms,omitempty" jsonschema:"延迟多少毫秒再截，缺省 0"`
	// ReturnImage 为 true 时在结果里附带 base64 图片；大图很占上下文，能读文件就不要开。
	ReturnImage bool `json:"return_image,omitempty" jsonschema:"结果里附带 base64 图片（大图很占上下文，能读文件就别开）"`
}

type shotOutput struct {
	Path   string `json:"path"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Region string `json:"region"`
	Note   string `json:"note,omitempty"` // 按窗口截时说明取的是窗口自己的画面还是屏幕上可见的部分
}

func shotHandler(ctx context.Context, req *mcp.CallToolRequest, in shotInput) (*mcp.CallToolResult, shotOutput, error) {
	out := shotOutput{}
	if in.Output == "" {
		return nil, out, errors.New("请给出 output 输出文件路径")
	}
	format := "png"
	switch strings.ToLower(strings.TrimPrefix(extOf(in.Output), ".")) {
	case "jpg", "jpeg":
		format = "jpg"
	case "png", "":
	default:
		return nil, out, errors.New("输出文件只支持 .png 或 .jpg")
	}
	monitor := 0
	if in.Monitor != nil {
		monitor = *in.Monitor
	}
	r, win, err := cliTarget(in.Region, in.Window, monitor)
	if err != nil {
		return nil, out, err
	}
	if in.DelayMS > 0 {
		time.Sleep(time.Duration(in.DelayMS) * time.Millisecond)
	}
	img, note, err := captureTarget(r, win)
	if err != nil {
		return nil, out, err
	}
	if err := writeImage(in.Output, img, format); err != nil {
		return nil, out, err
	}
	out = shotOutput{Path: in.Output, Width: img.Rect.Dx(), Height: img.Rect.Dy(), Note: note,
		Region: strconv.Itoa(r.Min.X) + "," + strconv.Itoa(r.Min.Y) + "," + strconv.Itoa(r.Dx()) + "," + strconv.Itoa(r.Dy())}
	if !in.ReturnImage {
		return nil, out, nil
	}
	data, err := pngBytes(img)
	if err != nil {
		return nil, out, err
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.ImageContent{MIMEType: "image/png", Data: data}}}, out, nil
}

type scrollInput struct {
	Output    string `json:"output" jsonschema:"输出 PNG 路径"`
	Region    string `json:"region" jsonschema:"要截的滚动区域 x,y,w,h（物理像素）"`
	Step      int    `json:"step,omitempty" jsonschema:"每步滚几格滚轮（约 120 像素一格），缺省 3"`
	MaxHeight int    `json:"max_height,omitempty" jsonschema:"成图最多多高（像素），缺省 30000"`
}

type scrollOutput struct {
	Path   string `json:"path"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Frames int    `json:"frames"`
	Note   string `json:"note,omitempty"`
}

func scrollHandler(ctx context.Context, req *mcp.CallToolRequest, in scrollInput) (*mcp.CallToolResult, scrollOutput, error) {
	out := scrollOutput{}
	if in.Output == "" {
		return nil, out, errors.New("请给出 output 输出文件路径")
	}
	r, err := parseRect(in.Region)
	if err != nil {
		return nil, out, errors.New("region 要写成 x,y,w,h（物理像素），可用 screenshot_monitors 查边界")
	}
	if in.Step < 0 || in.MaxHeight < 0 {
		return nil, out, errors.New("step 与 max_height 不能为负")
	}
	target := uintptr(0)
	if w, ok := screencap.WindowAt(centerOf(r)); ok {
		target = w.Handle
	}
	run := newScrollRun(r, target, scrollOptions{Notches: in.Step, MaxHeight: in.MaxHeight}, newScrollControl(), nil)
	img, stats, why := run.run()
	switch why {
	case endNoRespond:
		return nil, out, errors.New("区域里的窗口没有响应滚轮：请先把那个窗口放到前台再试")
	case endCancelled, endFailed:
		return nil, out, errors.New("截不到屏幕画面")
	}
	if err := writeImage(in.Output, img, "png"); err != nil {
		return nil, out, err
	}
	out = scrollOutput{Path: in.Output, Width: img.Rect.Dx(), Height: img.Rect.Dy(), Frames: stats.Frames}
	if why == endLimit {
		out.Note = "到达长度上限，只截到这么多；要更长可调大 max_height"
	}
	return nil, out, nil
}

func extOf(path string) string {
	if i := strings.LastIndexByte(path, '.'); i >= 0 && !strings.ContainsAny(path[i:], `/\`) {
		return path[i:]
	}
	return ""
}
