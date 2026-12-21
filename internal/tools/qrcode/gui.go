// gui.go 是二维码工具的界面：左生成、右读取，双栏布局。
// 帧安全模式：对话框/长操作经 pending 队列排到帧外。
package qrcode

import (
	"bytes"
	"fmt"
	"image/png"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

// page 是二维码工具的界面状态。
type page struct {
	win      *mygo.Window
	text     string // 待生成内容
	size     string // 尺寸选择（边长像素）
	level    string // 容错选择
	genPNG   *ui.Bitmap
	genErr   string
	genSaved string
	readRes  string
	readErr  string

	pending []func() // 构建期间攒下的操作，下一帧构建前执行
}

func newPage() *page { return &page{size: "512", level: "M"} }

// SetWindow 实现 registry.Page。
func (p *page) SetWindow(w *mygo.Window) { p.win = w }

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
	ui.Row(c).Fill().Children(func() {
		// 左栏：生成
		ui.Column(c).Grow(1).Fill().Padding(20).Gap(12).Children(func() {
			ui.Text(c, "生成二维码").FontSize(14).Bold()
			ui.TextInput(c.Key("text"), &p.text).Placeholder("输入文本或网址")
			ui.Row(c).Gap(10).Children(func() {
				ui.Text(c, "尺寸").TextColor(t.TextMuted)
				ui.Select(c.Key("size"), &p.size, []string{"256", "512", "1024"})
				ui.Text(c, "容错").TextColor(t.TextMuted)
				ui.Select(c.Key("level"), &p.level, []string{"L", "M", "Q", "H"})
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
		ui.Row(c).Width(1).Fill().Background(t.Border)
		// 右栏：读取
		ui.Column(c).Grow(1).Fill().Padding(20).Gap(12).Children(func() {
			ui.Text(c, "读取二维码").FontSize(14).Bold()
			if ui.Button(c.Key("pick"), "选择图片").Clicked() {
				p.later(p.pickAndRead)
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
			}
		})
	})
}

// generate 按当前输入生成二维码位图。
func (p *page) generate() {
	size := parseSize(p.size)
	data, err := Generate(p.text, size, levelNum(p.level), 4)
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
	if data, err := Generate(p.text, parseSize(p.size), levelNum(p.level), 4); err == nil {
		_ = os.WriteFile(out, data, 0o644)
		p.genSaved = out
	}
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
	content, err := Read(paths[0])
	if err != nil {
		p.readErr = err.Error()
		return
	}
	p.readRes = content
	if q := ParseInvoiceQR(content); q.IsInvoice {
		p.readRes = fmt.Sprintf(
			"[数电发票] 号码 %s\n价税合计 ¥%s\n开票日期 %s\n票种 %s\n\n原始内容：\n%s",
			q.Number, q.Amount, q.DateFormatted(), q.KindName(), q.Raw)
	}
}
