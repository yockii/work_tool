// gui.go 是二维码工具的界面：Tabs 切换生成/读取，生成侧带样式定制。
package qrcode

import (
	"bytes"
	"fmt"
	"image/color"
	"image/png"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/clipimg"
)

// page 是二维码工具的界面状态。
type page struct {
	win      *mygo.Window
	tab      int    // 0=生成 1=读取
	text     string // 待生成内容
	size     string // 尺寸选择（边长像素）
	level    string // 容错选择
	dots     string // 模块风格：方块/圆点
	fg       ui.Color
	bg       ui.Color
	gradient bool
	logoPath string
	logoName string
	genPNG   *ui.Bitmap
	genErr   string
	genSaved string
	readRes  string
	readErr  string
	readName string // 最近读取的图片文件名

	pending []func() // 构建期间攒下的操作，下一帧构建前执行
}

func newPage() *page {
	def := ui.RGB(0, 0, 0)
	return &page{size: "512", level: "M", dots: "方块", fg: def, bg: ui.RGB(255, 255, 255)}
}

// SetWindow 实现 registry.Page。
func (p *page) SetWindow(w *mygo.Window) { p.win = w }

// OpenFiles 实现 registry.FileReceiver：把注入的图片按「读取二维码」处理。
func (p *page) OpenFiles(paths []string) {
	if len(paths) == 0 {
		return
	}
	p.tab = 1 // 切到读取页
	p.readFiles(paths)
	if p.win != nil {
		p.win.Invalidate()
	}
}

// readFiles 读取第一张图片里的二维码（发票码自动解析字段）。
// 选择图片、拖入读取页、悬浮球注入共用这一条路径。
func (p *page) readFiles(paths []string) {
	if len(paths) == 0 {
		return
	}
	p.readName = filepath.Base(paths[0])
	if len(paths) > 1 {
		p.readName += fmt.Sprintf("（共 %d 张，已读取第 1 张）", len(paths))
	}
	content, err := Read(paths[0])
	if err != nil {
		p.readErr = err.Error()
		p.readRes = ""
		return
	}
	p.readErr = ""
	p.readRes = content
	if q := ParseInvoiceQR(content); q.IsInvoice {
		p.readRes = fmt.Sprintf(
			"[数电发票] 号码 %s\n价税合计 ¥%s\n开票日期 %s\n票种 %s\n\n原始内容：\n%s",
			q.Number, q.Amount, q.DateFormatted(), q.KindName(), q.Raw)
	}
}

// later 把操作排到下一帧构建前执行（对话框会阻塞主线程）。
func (p *page) later(fn func()) {
	p.pending = append(p.pending, fn)
}

// View 构建工具界面。
func (p *page) View(c *ui.Context) {
	if len(p.pending) > 0 {
		ops := p.pending
		p.pending = nil
		for _, fn := range ops {
			fn()
		}
	}
	t := c.Theme()
	// Ctrl+V 粘贴图片即读取（任一页；焦点在输入框时留给输入框粘贴文字）
	if !c.FocusTakesText() && c.Shortcut(ui.Cmd, ui.KeyV) {
		p.later(p.pasteRead)
	}
	ui.Column(c).Fill().Children(func() {
		ui.Tabs(c, &p.tab, "生成", "读取")
		switch p.tab {
		case 0:
			p.genView(c, t)
		case 1:
			p.readView(c, t)
		}
	})
}

// genView 生成页：内容 + 样式定制 + 预览 + 保存。
func (p *page) genView(c *ui.Context, t *ui.Theme) {
	ui.Column(c).Grow(1).Fill().Padding(20).Gap(12).Children(func() {
		ui.Text(c, "二维码内容").FontSize(13).Bold()
		ui.TextInput(c.Key("text"), &p.text).Placeholder("输入文本或网址")
		ui.Row(c).Gap(10).Children(func() {
			ui.Text(c, "尺寸").TextColor(t.TextMuted)
			ui.Select(c.Key("size"), &p.size, []string{"256", "512", "1024"})
			ui.Text(c, "容错").TextColor(t.TextMuted)
			ui.Select(c.Key("level"), &p.level, []string{"L", "M", "Q", "H"})
			ui.Text(c, "模块").TextColor(t.TextMuted)
			ui.Select(c.Key("dots"), &p.dots, []string{"方块", "圆点"})
		})
		ui.Row(c).Gap(10).Children(func() {
			ui.Text(c, "前景").TextColor(t.TextMuted)
			ui.ColorPicker(c.Key("fg"), &p.fg)
			ui.Text(c, "背景").TextColor(t.TextMuted)
			ui.ColorPicker(c.Key("bg"), &p.bg)
			ui.Checkbox(c.Key("grad"), &p.gradient, "渐变")
		})
		ui.Row(c).Gap(10).Children(func() {
			if ui.Button(c.Key("logo"), p.logoLabel()).Clicked() {
				p.later(p.pickLogo)
			}
			if p.logoName != "" {
				if ui.Button(c.Key("logo-clear"), "清除 Logo").Clicked() {
					p.later(func() { p.logoPath, p.logoName = "", "" })
				}
			}
		})
		if ui.PrimaryButton(c.Key("gen"), "生成二维码").Clicked() {
			p.generate()
		}
		if p.genErr != "" {
			ui.Text(c, p.genErr).FontSize(12).TextColor(ui.Hex("#DC2626")).Wrap()
		}
		if p.genPNG != nil {
			ui.Image(c, p.genPNG).Fit(ui.Contain).Grow(1)
			ui.Row(c).Gap(10).Children(func() {
				if ui.Button(c.Key("save"), "保存 PNG").Clicked() {
					p.later(p.saveGen)
				}
				if p.genSaved != "" {
					ui.Text(c, "已保存："+p.genSaved).FontSize(12).TextColor(t.TextMuted)
				}
			})
		}
	})
}

func (p *page) logoLabel() string {
	if p.logoName != "" {
		return "Logo: " + p.logoName
	}
	return "添加中心 Logo"
}

// readView 读取页：整页都接收拖入的图片（拖动时高亮提示区）。
func (p *page) readView(c *ui.Context, t *ui.Theme) {
	area := ui.Column(c.Key("readarea")).Grow(1).Fill().Padding(20).Gap(12)
	over := area.FileDragOver()
	if paths := area.DroppedFiles(); len(paths) > 0 {
		p.later(func() { p.readFiles(paths) })
	}
	area.Children(func() {
		zone := ui.Column(c.Key("readzone")).MinHeight(110).Padding(16).Gap(10).
			Radius(10).Border(2, t.Border).Center()
		if over {
			zone.Border(2, t.Accent).Background(t.Surface)
		}
		zone.Children(func() {
			ui.Text(c, "把含二维码的图片拖到这里，或按 Ctrl+V 粘贴").FontSize(14).Bold()
			ui.Row(c).Gap(10).Children(func() {
				if ui.PrimaryButton(c.Key("pick"), "选择图片").Clicked() {
					p.later(p.pickAndRead)
				}
				if ui.Button(c.Key("paste"), "粘贴图片").Clicked() {
					p.later(p.pasteRead)
				}
			})
		})
		if p.readName != "" {
			ui.Text(c, p.readName).FontSize(12).TextColor(t.TextMuted).Wrap()
		}
		if p.readErr != "" {
			ui.Text(c, p.readErr).FontSize(12).TextColor(ui.Hex("#DC2626")).Wrap()
		}
		if p.readRes != "" {
			ui.Text(c, "内容：").FontSize(13).Bold()
			ui.Text(c, p.readRes).Wrap()
			if ui.Button(c.Key("copy"), "复制内容").Clicked() {
				mygo.Clipboard.Write(transfer.TextData(p.readRes))
			}
		} else {
			ui.Text(c, "选择含二维码的图片（截图、照片均可）").
				FontSize(12).TextColor(t.TextMuted)
		}
	})
}

// generate 按当前输入与样式生成二维码位图。
func (p *page) generate() {
	st := p.currentStyle()
	if p.logoPath != "" { // 有 Logo 时建议最高容错
		p.level = "H"
	}
	size := parseSize(p.size)
	data, err := GenerateStyled(p.text, size, levelNum(p.level), 4, st)
	if err != nil {
		p.genErr = err.Error()
		return
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		p.genErr = err.Error()
		return
	}
	p.genPNG = ui.NewBitmap(img)
	p.genErr = ""
}

// currentStyle 从界面状态取出样式。
func (p *page) currentStyle() QRStyle {
	st := QRStyle{
		FG:       toRGBA(p.fg),
		BG:       toRGBA(p.bg),
		Gradient: p.gradient,
		Dots:     p.dots == "圆点",
	}
	if p.logoPath != "" {
		if img, err := loadImageFile(p.logoPath); err == nil {
			st.Logo = img
		}
	}
	return st
}

// saveGen 保存生成的二维码 PNG 到用户选择的位置。
func (p *page) saveGen() {
	out, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Title:       "保存二维码",
		DefaultPath: "qrcode.png",
		Filters:     []mygo.FileFilter{{Name: "PNG 图片", Extensions: []string{"png"}}},
	})
	if err != nil || out == "" {
		return
	}
	if filepath.Ext(out) == "" {
		out += ".png"
	}
	if data, err := GenerateStyled(p.text, parseSize(p.size), levelNum(p.level), 4, p.currentStyle()); err == nil {
		_ = os.WriteFile(out, data, 0o644)
		p.genSaved = out
	}
}

// pickLogo 选择中心 Logo 图片。
func (p *page) pickLogo() {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title: "选择中心 Logo 图片",
		Filters: []mygo.FileFilter{{Name: "图片文件",
			Extensions: []string{"png", "jpg", "jpeg"}}},
	})
	if err != nil || len(paths) == 0 {
		return
	}
	p.logoPath = paths[0]
	p.logoName = filepath.Base(paths[0])
}

// pasteSource 取剪贴板里的图片路径（测试替换为假数据源）。
var pasteSource = clipimg.Paste

// pasteRead 读取剪贴板里的图片（截图、网页「复制图片」、复制的图片文件），
// 并切到读取页显示结果。剪贴板里没有图片时：在读取页提示原因；
// 在生成页则不打扰（用户可能只是想粘贴文字）。
func (p *page) pasteRead() {
	paths, err := pasteSource()
	if err != nil {
		if p.tab == 1 {
			p.readName, p.readRes, p.readErr = "", "", err.Error()
		}
		return
	}
	p.tab = 1
	p.readFiles(paths)
}

// pickAndRead 选择图片并读取二维码内容（发票码自动解析字段）。
func (p *page) pickAndRead() {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title: "选择二维码图片",
		Filters: []mygo.FileFilter{{Name: "图片文件",
			Extensions: []string{"png", "jpg", "jpeg", "bmp", "gif", "webp"}}},
	})
	if err != nil || len(paths) == 0 {
		return
	}
	p.readFiles(paths)
}

// toRGBA ui.Color 转光栅化用 color.RGBA。
func toRGBA(c ui.Color) color.RGBA {
	return color.RGBA{R: c.R, G: c.G, B: c.B, A: 255}
}
