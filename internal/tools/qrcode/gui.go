// gui.go 是二维码工具的界面：Tabs 切换生成/读取，生成侧带样式定制。
package qrcode

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/chrome"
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
	gradKind int      // 0=线性 1=径向
	gradDir  int      // 线性方向：0=对角 1=横向 2=纵向 3=反对角
	fg2      ui.Color // 渐变终点色
	eyeOn    bool     // 定位角单独配色
	eye      ui.Color // 定位角颜色
	roundEye bool     // 定位角画成圆形
	scanWarn bool     // 预览扫不出（配色对比不足等）
	logoPath string
	logoName string
	logoImg  image.Image // 已加载的 Logo（选择时加载一次）
	genPNG   *ui.Bitmap  // 实时预览
	genSig   string      // 预览对应的输入签名；输入变化时重新生成
	genErr   string
	genSaved string
	readRes  string     // 读取到的原始内容
	readInv  *InvoiceQR // 是发票码时的解析字段
	readErr  string
	readName string // 最近读取的图片文件名
	copied   string // 刚复制的内容说明（「已复制」提示）

	pending []func() // 构建期间攒下的操作，下一帧构建前执行
}

func newPage() *page {
	def := ui.RGB(0, 0, 0)
	return &page{size: "512", level: "M", dots: "方块", fg: def, bg: ui.RGB(255, 255, 255),
		fg2: ui.Hex("#2563EB"), eye: ui.Hex("#E0567E")}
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
	p.copied = ""
	content, err := Read(paths[0])
	if err != nil {
		p.readErr = err.Error()
		p.readRes, p.readInv = "", nil
		return
	}
	p.readErr = ""
	p.readRes, p.readInv = content, nil
	if q := ParseInvoiceQR(content); q.IsInvoice {
		p.readInv = &q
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

// genView 生成页：左侧内容与样式（可滚动），右侧实时预览与导出。
func (p *page) genView(c *ui.Context, t *ui.Theme) {
	p.refreshPreview()
	ui.Row(c).Grow(1).Fill().Padding(20).Gap(20).AlignItems(ui.Stretch).Children(func() {
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).Gap(16).Padding(0, 4, 4, 0).Children(func() {
				card(c, t, func() {
					ui.Text(c, "二维码内容").FontSize(13).Bold()
					ui.TextInput(c.Key("text"), &p.text).Placeholder("输入文本或网址")
				})
				card(c, t, func() {
					ui.Text(c, "样式").FontSize(13).Bold()
					optRow(c, t, "尺寸", func() {
						ui.Select(c.Key("size"), &p.size, []string{"256", "512", "1024"}).Width(120)
						ui.Text(c, "像素（导出用）").FontSize(12).TextColor(t.TextMuted)
					})
					optRow(c, t, "容错", func() {
						ui.Select(c.Key("level"), &p.level, []string{"L", "M", "Q", "H"}).Width(120)
						ui.Text(c, "越高越耐污损，加 Logo 时自动用 H").FontSize(12).TextColor(t.TextMuted)
					})
					optRow(c, t, "模块", func() {
						i := 0
						if p.dots == "圆点" {
							i = 1
						}
						if ui.Segmented(c.Key("dots"), &i, "方块", "圆点").Changed() {
							p.dots = []string{"方块", "圆点"}[i]
						}
					})
					optRow(c, t, "颜色", func() {
						ui.Text(c, "前景").FontSize(12).TextColor(t.TextMuted)
						ui.ColorWell(c.Key("fg"), &p.fg)
						ui.Text(c, "背景").FontSize(12).TextColor(t.TextMuted)
						ui.ColorWell(c.Key("bg"), &p.bg)
					})
					optRow(c, t, "渐变", func() {
						ui.Checkbox(c.Key("grad"), &p.gradient, "启用")
						if !p.gradient {
							return
						}
						ui.Segmented(c.Key("gradkind"), &p.gradKind, "线性", "径向")
						ui.Text(c, "到").FontSize(12).TextColor(t.TextMuted)
						ui.ColorWell(c.Key("fg2"), &p.fg2)
					})
					if p.gradient && p.gradKind == 0 {
						optRow(c, t, "", func() {
							ui.Segmented(c.Key("graddir"), &p.gradDir, "↘ 对角", "→ 横向", "↓ 纵向", "↗ 反对角")
						})
					}
					optRow(c, t, "定位角", func() {
						shape := 0
						if p.roundEye {
							shape = 1
						}
						if ui.Segmented(c.Key("eyeshape"), &shape, "方形", "圆形").Changed() {
							p.roundEye = shape == 1
						}
						ui.Checkbox(c.Key("eyeon"), &p.eyeOn, "单独配色")
						if p.eyeOn {
							ui.ColorWell(c.Key("eye"), &p.eye)
						}
					})
					optRow(c, t, "Logo", func() {
						if ui.Button(c.Key("logo"), p.logoLabel()).Clicked() {
							p.later(p.pickLogo)
						}
						if p.logoName != "" {
							if ui.Button(c.Key("logo-clear"), "清除").Clicked() {
								p.later(func() { p.logoPath, p.logoName, p.logoImg = "", "", nil })
							}
						}
					})
				})
			})
		})
		// 右侧：预览 + 导出
		ui.Column(c).Width(300).Shrink(0).Gap(12).Children(func() {
			box := ui.Column(c.Key("preview")).Width(300).Height(300).Radius(12).
				Border(1, t.Border).Background(t.Surface).Center().Padding(18)
			box.Children(func() {
				switch {
				case p.genPNG != nil:
					ui.Image(c, p.genPNG).Width(264).Height(264).Fit(ui.Contain)
				case p.genErr != "":
					ui.Text(c, p.genErr).FontSize(12).TextColor(t.Danger).Wrap()
				default:
					ui.Text(c, "输入内容后这里实时预览").FontSize(12).TextColor(t.TextMuted)
				}
			})
			if p.genPNG != nil && p.scanWarn {
				ui.Text(c, "⚠ 当前配色可能扫不出来，建议加深前景或拉开与背景的对比").
					FontSize(12).TextColor(t.Warning).Wrap()
			}
			ui.Row(c).Gap(10).Children(func() {
				if ui.PrimaryButton(c.Key("save"), "保存 PNG").Disabled(p.genPNG == nil).Grow(1).Clicked() {
					p.later(p.saveGen)
				}
				if ui.Button(c.Key("copyimg"), "复制图片").Disabled(p.genPNG == nil).Grow(1).Clicked() {
					p.copyImage()
				}
			})
			switch {
			case p.genSaved != "":
				ui.Text(c, "已保存："+p.genSaved).FontSize(12).TextColor(t.TextMuted).Wrap()
			case p.copied != "":
				ui.Text(c, p.copied).FontSize(12).TextColor(t.TextMuted).Wrap()
			}
		})
	})
}

// card 是一张内容卡片。
func card(c *ui.Context, t *ui.Theme, body func()) ui.Element {
	return ui.Column(c).Padding(16).Gap(12).Radius(10).Border(1, t.Border).Background(t.Surface).Children(body)
}

// optRow 是样式卡片中的一行：左侧固定宽度的名称 + 右侧控件。
func optRow(c *ui.Context, t *ui.Theme, label string, control func()) {
	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(13).TextColor(t.TextMuted).Width(44).Shrink(0)
		control()
	})
}

func (p *page) logoLabel() string {
	if p.logoName != "" {
		return p.logoName
	}
	return "添加中心 Logo"
}

// readView 读取页：整页都接收拖入的图片（拖动时高亮提示区）；有结果后提示区
// 收成一条，结果以卡片展示（发票码按字段列出）。
func (p *page) readView(c *ui.Context, t *ui.Theme) {
	area := ui.Column(c.Key("readarea")).Grow(1).Fill().Padding(20).Gap(14)
	over := area.FileDragOver()
	if paths := area.DroppedFiles(); len(paths) > 0 {
		p.later(func() { p.readFiles(paths) })
	}
	hasResult := p.readRes != "" || p.readErr != ""
	area.Children(func() {
		var zone ui.Element
		if hasResult {
			zone = ui.Row(c.Key("readzone")).Padding(10, 14).Gap(10).AlignItems(ui.Center)
		} else {
			zone = ui.Column(c.Key("readzone")).MinHeight(140).Padding(16).Gap(10).Center()
		}
		zone.Radius(10).Border(2, t.Border)
		if over {
			zone.Border(2, t.Accent).Background(t.Surface)
		}
		zone.Children(func() {
			title := ui.Text(c, "把含二维码的图片拖到这里，或按 "+chrome.PasteHint()+" 粘贴").FontSize(14).Bold()
			if hasResult {
				title.FontSize(13).Grow(1)
			}
			ui.Row(c).Gap(10).Children(func() {
				if ui.PrimaryButton(c.Key("pick"), "选择图片").Clicked() {
					p.later(p.pickAndRead)
				}
				if ui.Button(c.Key("paste"), "粘贴图片").Clicked() {
					p.later(p.pasteRead)
				}
			})
			if !hasResult {
				ui.Text(c, "截图、照片、网页上「复制图片」都可以").FontSize(12).TextColor(t.TextMuted)
			}
		})
		if !hasResult {
			return
		}
		ui.Scroll(c).Grow(1).Children(func() {
			card(c, t, func() { p.resultCard(c, t) })
		})
	})
}

// resultCard 读取结果：文件名、发票字段（若是发票码）、原始内容与复制按钮。
func (p *page) resultCard(c *ui.Context, t *ui.Theme) {
	if p.readName != "" {
		ui.Text(c, p.readName).FontSize(12).TextColor(t.TextMuted).Wrap()
	}
	if p.readErr != "" {
		ui.Text(c, "没有读出二维码："+p.readErr).FontSize(13).TextColor(t.Danger).Wrap()
		return
	}
	if q := p.readInv; q != nil {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Badge(c, "发票")
			ui.Text(c, q.KindName()).FontSize(13).Bold()
		})
		amountLabel := "价税合计"
		if q.InvoiceCode != "" {
			amountLabel = "金额（不含税）"
		}
		ui.Row(c).Gap(4).AlignItems(ui.Baseline).Children(func() {
			ui.Text(c, "¥").FontSize(16).Bold().TextColor(t.Accent)
			ui.Text(c, q.Amount).FontSize(28).Bold().TextColor(t.Accent).Selectable()
			ui.Text(c, amountLabel).FontSize(12).TextColor(t.TextMuted).Margin(0, 0, 0, 8)
		})
		kv(c, t, "发票号码", q.Number, func() { p.copyText(q.Number, "已复制发票号码") })
		if q.InvoiceCode != "" {
			kv(c, t, "发票代码", q.InvoiceCode, nil)
		}
		kv(c, t, "开票日期", q.DateFormatted(), nil)
		if q.CheckCode != "" {
			kv(c, t, "校验码", q.CheckCode, nil)
		}
		ui.Divider(c)
		ui.Text(c, "原始内容").FontSize(12).TextColor(t.TextMuted)
		ui.Text(c, p.readRes).FontSize(12).Font("Consolas").Wrap().Selectable()
	} else {
		ui.Text(c, "内容").FontSize(12).TextColor(t.TextMuted)
		ui.Text(c, p.readRes).FontSize(15).Wrap().Selectable()
	}
	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		if ui.Button(c.Key("copy"), "复制内容").Clicked() {
			p.copyText(p.readRes, "已复制内容")
		}
		if p.copied != "" {
			ui.Text(c, p.copied).FontSize(12).TextColor(t.TextMuted)
		}
	})
}

// kv 是一行「名称：值」，可带一个复制按钮。
func kv(c *ui.Context, t *ui.Theme, key, value string, onCopy func()) {
	ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, key).FontSize(13).TextColor(t.TextMuted).Width(64).Shrink(0)
		ui.Text(c, value).FontSize(14).Selectable().Grow(1)
		if onCopy != nil && ui.Button(c.Key("copy-"+key), "复制").Clicked() {
			onCopy()
		}
	})
}

// copyText 复制文本并显示提示。
func (p *page) copyText(text, note string) {
	mygo.Clipboard.Write(transfer.TextData(text))
	p.copied = note
}

// copyImage 把按所选尺寸生成的二维码复制到剪贴板。
func (p *page) copyImage() {
	data, err := GenerateStyled(p.text, parseSize(p.size), levelNum(p.level), 4, p.currentStyle())
	if err != nil {
		p.genErr = err.Error()
		return
	}
	if err := mygo.Clipboard.WriteImage(data); err != nil {
		p.copied = "复制失败：" + err.Error()
		return
	}
	p.genSaved, p.copied = "", "已复制二维码图片，可直接粘贴到聊天或文档"
}

// refreshPreview 输入或样式变化时重新生成预览（预览固定 512 像素，导出按所选尺寸）。
func (p *page) refreshPreview() {
	if p.logoPath != "" && p.level != "H" { // 有 Logo 时用最高容错，保证可读
		p.level = "H"
	}
	sig := fmt.Sprint(p.text, "|", p.level, "|", p.dots, "|", p.fg.R, p.fg.G, p.fg.B, "|",
		p.bg.R, p.bg.G, p.bg.B, "|", p.gradient, p.gradKind, p.gradDir, p.fg2.R, p.fg2.G, p.fg2.B, "|",
		p.eyeOn, p.eye.R, p.eye.G, p.eye.B, p.roundEye, "|", p.logoPath)
	if sig == p.genSig {
		return
	}
	p.genSig = sig
	p.genSaved, p.copied = "", ""
	if p.text == "" {
		p.genPNG, p.genErr = nil, ""
		return
	}
	p.generate()
}

// generate 按当前输入与样式生成二维码位图。
func (p *page) generate() {
	data, err := GenerateStyled(p.text, 512, levelNum(p.level), 4, p.currentStyle())
	if err != nil {
		p.genPNG, p.genErr = nil, err.Error()
		return
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		p.genErr = err.Error()
		return
	}
	p.genPNG = ui.NewBitmap(img)
	p.genErr = ""
	// 扫一遍自己的预览：读不出或读出的不一致，就提示配色有问题
	got, err := ReadImage(img)
	p.scanWarn = err != nil || got != p.text
}

// currentStyle 从界面状态取出样式。
func (p *page) currentStyle() QRStyle {
	st := QRStyle{
		FG:         toRGBA(p.fg),
		BG:         toRGBA(p.bg),
		Gradient:   p.gradient,
		GradKind:   GradientKind(p.gradKind),
		GradDir:    []GradientDir{GradDiagonal, GradHorizontal, GradVertical, GradAntiDiagonal}[p.gradDir],
		FG2:        toRGBA(p.fg2),
		Dots:       p.dots == "圆点",
		RoundLogos: p.roundEye,
	}
	if p.eyeOn {
		st.EyeColor = toRGBA(p.eye)
	}
	st.Logo = p.logoImg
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
		p.genSaved, p.copied = out, ""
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
	img, err := loadImageFile(paths[0])
	if err != nil {
		p.genErr = "Logo 图片无法读取：" + err.Error()
		return
	}
	p.logoPath, p.logoName, p.logoImg = paths[0], filepath.Base(paths[0]), img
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
