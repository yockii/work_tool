// Package scan 提供扫描工具（目前仅 Windows）：从扫描仪的平板或进纸器扫描，
// 可反复追加、调整顺序、旋转、删除，最后存成图片或合成一个 PDF。
//
// 本文件负责注册与命令行；管线在 core.go，PDF 写出在 pdf.go，未保存的页在
// session.go，界面在 gui.go，MCP 工具在 mcp.go。
package scan

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/registry"
	"github.com/yockii/work_tool/internal/scanner"
)

var (
	iconTool  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M3 7V5a2 2 0 0 1 2-2h2"/><path d="M17 3h2a2 2 0 0 1 2 2v2"/><path d="M21 17v2a2 2 0 0 1-2 2h-2"/><path d="M7 21H5a2 2 0 0 1-2-2v-2"/><path d="M7 12h10"/></svg>`))
	iconClose = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M18 6 6 18"/><path d="m6 6 12 12"/></svg>`))
	iconTurn  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M21 12a9 9 0 1 1-9-9c2.52 0 4.93 1 6.74 2.74L21 8"/><path d="M21 3v5h-5"/></svg>`))
)

//go:embed skill.md
var skillMarkdown string

func init() {
	if runtime.GOOS != "windows" {
		return // 其它系统还没有扫描接口
	}
	registry.Register(registry.Tool{
		Meta: registry.Meta{
			ID:     "scan",
			Name:   "扫描",
			Desc:   "从扫描仪扫描，可连续追加、排序、压白，存图片或合成 PDF",
			Accent: ui.Hex("#EC4899"),
			Order:  35,
			Icon:   iconTool,
		},
		NewPage: func() registry.Page { return newPage() },
		SkillMD: skillMarkdown,
		CLI: []registry.CLICommand{
			{Name: "scan-list", Usage: "scan-list    列出扫描仪与能力", Run: runListCLI},
			{Name: "scan", Usage: "scan -o 输出.pdf|.png|.jpg [--scanner 名称] [--source feeder|flatbed] [--duplex] " +
				"[--color color|gray|bw] [--dpi 300] [--paper A4] [--enhance]", Run: runScanCLI},
		},
	})
}

var (
	sourceNames = []string{"平板", "进纸器"}
	colorNames  = []string{"彩色", "灰度", "黑白"}
)

func parseSource(s string) (scanner.Source, error) {
	switch strings.ToLower(s) {
	case "", "flatbed", "平板":
		return scanner.Flatbed, nil
	case "feeder", "adf", "进纸器":
		return scanner.Feeder, nil
	}
	return 0, fmt.Errorf("来源「%s」看不懂（flatbed 平板 / feeder 进纸器）", s)
}

func parseColor(s string) (scanner.Color, error) {
	switch strings.ToLower(s) {
	case "", "color", "colour", "彩色":
		return scanner.Colorful, nil
	case "gray", "grey", "灰度":
		return scanner.Gray, nil
	case "bw", "mono", "黑白":
		return scanner.BlackWhite, nil
	}
	return 0, fmt.Errorf("色彩「%s」看不懂（color/gray/bw）", s)
}

// job 是命令行与 MCP 共用的一次扫描并保存。
type job struct {
	device  string // 名称（可只写一部分）；空=第一台
	opts    scanner.Options
	out     string
	enhance bool
}

// pickDevice 按名称找扫描仪。
func pickDevice(name string) (scanner.Device, error) {
	list, err := scanner.Devices()
	if err != nil {
		return scanner.Device{}, err
	}
	if len(list) == 0 {
		return scanner.Device{}, errors.New("没有找到扫描仪")
	}
	if name == "" {
		return list[0], nil
	}
	var names []string
	for _, d := range list {
		if strings.Contains(strings.ToLower(d.Name), strings.ToLower(name)) {
			return d, nil
		}
		names = append(names, d.Name)
	}
	return scanner.Device{}, fmt.Errorf("没有扫描仪「%s」（有：%s）", name, strings.Join(names, "、"))
}

// run 扫描并保存，返回所用扫描仪、页数与写出的文件。
func (j job) run(ctx context.Context, progress func(page, percent int)) (dev string, pages int, files []string, err error) {
	f, err := parseFormat(filepath.Ext(j.out))
	if err != nil {
		return "", 0, nil, err
	}
	d, err := pickDevice(j.device)
	if err != nil {
		return "", 0, nil, err
	}
	if j.opts.DPI == 0 {
		if j.opts.DPI, err = defaultDPI(d.ID, j.opts.Source); err != nil {
			return d.Name, 0, nil, err
		}
	}
	tmp, err := os.MkdirTemp("", "work-tool-scan-pages-")
	if err != nil {
		return d.Name, 0, nil, err
	}
	defer os.RemoveAll(tmp)
	var refs []Ref
	err = scanner.Scan(ctx, d.ID, j.opts, scanner.Events{Progress: progress, Page: func(p scanner.Page) error {
		path := filepath.Join(tmp, fmt.Sprintf("%04d.png", len(refs)+1))
		data, err := encodePNG(normalize(p.Image, j.opts.Color), p.DPI)
		if err != nil {
			return err
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return err
		}
		refs = append(refs, Ref{Path: path, DPI: p.DPI})
		return nil
	}})
	if err != nil {
		return d.Name, len(refs), nil, err
	}
	name := strings.TrimSuffix(filepath.Base(j.out), filepath.Ext(j.out))
	files, err = Save(ctx, refs, filepath.Dir(j.out), name, f, j.enhance, nil)
	return d.Name, len(refs), files, err
}

// defaultDPI 取 300；不支持时取最接近的。
func defaultDPI(id string, s scanner.Source) (int, error) {
	c, err := scanner.Query(id)
	if err != nil {
		return 0, err
	}
	caps := c.Of(s)
	if caps == nil {
		return 0, fmt.Errorf("这台扫描仪没有%s", sourceNames[s])
	}
	return nearestDPI(caps.DPIs, 300), nil
}

func nearestDPI(list []int, want int) int {
	if len(list) == 0 {
		return want
	}
	return slices.MinFunc(list, func(a, b int) int { return max(a-want, want-a) - max(b-want, want-b) })
}

func runListCLI(args []string) error {
	list, err := scanner.Devices()
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Println("没有找到扫描仪")
	}
	for _, d := range list {
		fmt.Println("-", d.Name)
		c, err := scanner.Query(d.ID)
		if err != nil {
			fmt.Println("   ", err)
			continue
		}
		for _, line := range describe(c) {
			fmt.Println("   ", line)
		}
	}
	return nil
}

// describe 用文字说明扫描仪的能力。
func describe(c scanner.Capabilities) (lines []string) {
	for _, s := range []scanner.Source{scanner.Flatbed, scanner.Feeder} {
		caps := c.Of(s)
		if caps == nil {
			continue
		}
		var colors, dpis []string
		for _, m := range caps.Colors {
			colors = append(colors, colorNames[m])
		}
		for _, d := range caps.DPIs {
			dpis = append(dpis, strconv.Itoa(d))
		}
		line := fmt.Sprintf("%s：%s；%s DPI", sourceNames[s], strings.Join(colors, "/"), strings.Join(dpis, "/"))
		if caps.MaxW > 0 && caps.MaxH > 0 {
			line += fmt.Sprintf("；最大 %.0f×%.0f 毫米", caps.MaxW*25.4, caps.MaxH*25.4)
		}
		if caps.Duplex {
			line += "；可双面"
		}
		lines = append(lines, line)
	}
	return lines
}

func parseScanArgs(args []string) (job, error) {
	var j job
	paper := "A4"
	next := func(i *int) (string, error) {
		*i++
		if *i >= len(args) {
			return "", fmt.Errorf("%s 缺少参数", args[*i-1])
		}
		return args[*i], nil
	}
	for i := 0; i < len(args); i++ {
		var v string
		var err error
		switch a := args[i]; a {
		case "--duplex":
			j.opts.Duplex = true
		case "--enhance":
			j.enhance = true
		case "-o", "--output", "--scanner", "--source", "--color", "--dpi", "--paper":
			if v, err = next(&i); err != nil {
				return j, err
			}
			switch a {
			case "-o", "--output":
				j.out = v
			case "--scanner":
				j.device = v
			case "--source":
				j.opts.Source, err = parseSource(v)
			case "--color":
				j.opts.Color, err = parseColor(v)
			case "--dpi":
				if j.opts.DPI, err = strconv.Atoi(v); err != nil || j.opts.DPI < 50 || j.opts.DPI > 2400 {
					err = fmt.Errorf("分辨率「%s」不对", v)
				}
			case "--paper":
				paper = v
			}
		default:
			err = fmt.Errorf("未知参数 %s", a)
		}
		if err != nil {
			return j, err
		}
	}
	if j.out == "" {
		return j, errors.New("请用 -o 指定输出文件（.pdf / .png / .jpg）")
	}
	if _, err := parseFormat(filepath.Ext(j.out)); err != nil {
		return j, err
	}
	if j.opts.Duplex && j.opts.Source != scanner.Feeder {
		return j, errors.New("双面扫描要用进纸器（--source feeder）")
	}
	var err error
	j.opts.W, j.opts.H, err = paperSize(paper)
	return j, err
}

func runScanCLI(args []string) error {
	j, err := parseScanArgs(args)
	if err != nil {
		return err
	}
	last := time.Time{}
	dev, n, files, err := j.run(context.Background(), func(page, percent int) {
		if time.Since(last) > 2*time.Second {
			last = time.Now()
			fmt.Fprintf(os.Stderr, "正在扫描第 %d 页 %d%%\n", page, percent)
		}
	})
	if err != nil {
		return err
	}
	fmt.Printf("%s：扫描 %d 页，已保存：\n", dev, n)
	for _, f := range files {
		fmt.Println(" ", f)
	}
	return nil
}
