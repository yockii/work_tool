package docformat

import (
	"context"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/officeconv"
	"github.com/yockii/work_tool/internal/printing"
)

type itemState int

const (
	stLoading itemState = iota
	stReady
	stBad
	stSaved
	stFailed
)

// item 是列表里的一个文档。
type item struct {
	id    int
	path  string
	name  string
	state itemState
	msg   string
	data  []byte // 内容（旧格式为转换后的）
	doc   *Doc   // 只用来识别与显示；排版时重新读入
	page  int    // 段落列表翻到第几屏
	cur   int    // 正在改的段落；-1 无
}

func (it *item) roles() []Role {
	list := make([]Role, len(it.doc.Paras))
	for i, p := range it.doc.Paras {
		list[i] = p.Role
	}
	return list
}

type mode int

const (
	modeParas   mode = iota // 看识别结果
	modeEdit                // 改模板
	modePreview             // 预览
)

// rowsPerScreen 是段落列表一屏的行数：长文档分屏显示，保持流畅。
const rowsPerScreen = 80

// page 是公文排版的界面状态。
type page struct {
	win     *mygo.Window
	mu      sync.Mutex
	pending []func()

	nextID int
	items  []*item
	sel    int
	cfg    config
	tplSel string
	fields Fields
	seal   bool
	more   bool // 展开份号、密级等
	busy   bool
	status string
	failed bool
	last   string // 最近保存的文件

	missing []string // 模板里本机没装的字体
	checked string   // missing 对应的字体

	mode mode
	edit Template // 正在改的模板
	name string   // 模板名输入
	line string
	marg [4]string

	pages    []*ui.Bitmap // 预览的各页
	pageNo   int
	pageNote string

	previewFn func(context.Context, []byte) ([]image.Image, error) // 测试时替换
}

func newPage() *page {
	p := &page{sel: -1, cfg: loadConfig(), previewFn: renderPreview}
	t, err := p.cfg.find(p.cfg.Template)
	if err != nil {
		t = Builtin()[0]
	}
	p.tplSel, p.seal, p.fields = t.Name, t.Seal, p.cfg.Fields
	return p
}

// SetWindow 在工具窗口创建后注入窗口引用。
func (p *page) SetWindow(w *mygo.Window) { p.win = w }

// OpenFiles 实现 registry.FileReceiver：悬浮球等入口注入文件。
func (p *page) OpenFiles(paths []string) { p.later(func() { p.addFiles(paths) }) }

func (p *page) later(fn func()) {
	p.mu.Lock()
	p.pending = append(p.pending, fn)
	p.mu.Unlock()
	if p.win != nil {
		p.win.Invalidate()
	}
}

func (p *page) setStatus(s string, failed bool) { p.status, p.failed, p.last = s, failed, "" }

func (p *page) selected() *item {
	if p.sel >= 0 && p.sel < len(p.items) {
		return p.items[p.sel]
	}
	return nil
}

// template 是当前模板，已合入「盖章」选项。
func (p *page) template() Template {
	t, err := p.cfg.find(p.tplSel)
	if err != nil {
		t = Builtin()[0]
	}
	t.Seal = p.seal
	return t
}

func (p *page) addFiles(paths []string) {
	skipped := 0
	for _, path := range paths {
		if !Supported(path) || strings.HasPrefix(filepath.Base(path), "~$") {
			skipped++
			continue
		}
		if slices.ContainsFunc(p.items, func(it *item) bool { return strings.EqualFold(it.path, path) }) {
			continue
		}
		p.nextID++
		it := &item{id: p.nextID, path: path, name: filepath.Base(path), cur: -1}
		p.items = append(p.items, it)
		go p.load(it)
	}
	if p.sel < 0 && len(p.items) > 0 {
		p.sel = 0
	}
	p.mode = modeParas
	p.setStatus("", false)
	if skipped > 0 {
		p.setStatus(fmt.Sprintf("已跳过 %d 个不是 Word 文档的文件", skipped), false)
	}
}

func (p *page) load(it *item) {
	data, err := readSource(context.Background(), it.path)
	var d *Doc
	if err == nil {
		d, err = Load(data)
	}
	p.later(func() {
		if err != nil {
			it.state, it.msg = stBad, err.Error()
			return
		}
		it.state, it.data, it.doc = stReady, data, d
		if len(p.items) == 1 { // 单个文件时，用它原有的版头预填
			p.fields = fillFields(p.fields, d)
		}
	})
}

func (p *page) remove(i int) {
	p.items = slices.Delete(p.items, i, i+1)
	if p.sel >= len(p.items) {
		p.sel = len(p.items) - 1
	}
	p.mode = modeParas
}

func (p *page) clear() {
	p.items, p.sel, p.mode, p.fields = nil, -1, modeParas, p.fields.reusable()
	p.setStatus("", false)
}

func (p *page) savedCount() (n int) {
	for _, it := range p.items {
		if it.state == stSaved {
			n++
		}
	}
	return n
}

// removeSaved 移除已排版的文件，留下失败的与新加的。
func (p *page) removeSaved() {
	rest := slices.DeleteFunc(p.items, func(it *item) bool { return it.state == stSaved })
	p.clear()
	if len(rest) == 0 {
		return
	}
	p.items, p.sel = rest, 0
	if len(rest) == 1 && rest[0].doc != nil {
		p.fields = fillFields(p.fields, rest[0].doc)
	}
}

func (p *page) pick() {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: "选择 Word 文档", Multiple: true,
		Filters: []mygo.FileFilter{{Name: "Word 文档", Extensions: []string{"docx", "doc", "wps", "rtf", "odt", "docm", "dotx", "dot", "wpt"}}}})
	if err != nil {
		p.setStatus(err.Error(), true)
		return
	}
	p.addFiles(paths)
}

func (p *page) ready() (n int) {
	for _, it := range p.items {
		if it.doc != nil {
			n++
		}
	}
	return n
}

// fieldsFor 是某个文件的版头内容；多个文件一起排时，字号取各自原有的。
func (p *page) fieldsFor(it *item) Fields {
	f := p.fields
	if p.ready() > 1 {
		f.Number = ""
	}
	return fillFields(f, it.doc)
}

func (p *page) saveAll() {
	t := p.template()
	type task struct {
		it    *item
		roles []Role
		f     Fields
	}
	var tasks []task
	for _, it := range p.items {
		if it.doc == nil {
			continue
		}
		f := p.fieldsFor(it)
		if err := checkFields(t, f); err != nil {
			p.setStatus(err.Error(), true)
			return
		}
		tasks = append(tasks, task{it, it.roles(), f})
	}
	if len(tasks) == 0 || p.busy {
		return
	}
	p.cfg.Template, p.cfg.Fields = p.tplSel, p.fields
	p.cfg.save()
	p.busy = true
	p.setStatus("正在排版…", false)
	go func() {
		ok, bad, last := 0, 0, ""
		for _, k := range tasks {
			data, err := build(k.it.data, k.roles, t, k.f)
			out := ""
			if err == nil {
				out, err = writeResult(k.it.path, "", data)
			}
			if err != nil {
				bad++
			} else {
				ok++
				last = out
			}
			p.later(func() {
				if err != nil {
					k.it.state, k.it.msg = stFailed, err.Error()
				} else {
					k.it.state, k.it.msg = stSaved, filepath.Base(out)
				}
			})
		}
		p.later(func() {
			p.busy = false
			switch {
			case bad > 0:
				p.setStatus(fmt.Sprintf("%d 个已排版，%d 个失败（点选查看原因）", ok, bad), true)
			case ok == 1:
				p.setStatus("已保存 "+filepath.Base(last), false)
			default:
				p.setStatus(fmt.Sprintf("%d 个文件已排版，保存在各自的文件夹", ok), false)
			}
			p.last = last
		})
	}()
}

// ---- 预览 ----

const previewPages = 30

// renderPreview 借用本机办公软件把排好的文档画出来，看到的就是打开后的样子。
func renderPreview(ctx context.Context, data []byte) ([]image.Image, error) {
	f, err := os.CreateTemp("", "work-tool-doc-*.docx")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}
	pdf, _, err := officeconv.ToPDF(ctx, f.Name())
	if err != nil {
		return nil, err
	}
	n, err := printing.PageCount(pdf)
	if err != nil {
		return nil, err
	}
	var pages []image.Image
	for i := 1; i <= min(n, previewPages); i++ {
		img, _, err := printing.RenderPage(pdf, i, 110)
		if err != nil {
			return nil, err
		}
		pages = append(pages, img)
	}
	return pages, nil
}

func (p *page) preview(it *item) {
	t, f := p.template(), p.fieldsFor(it)
	if err := checkFields(t, f); err != nil {
		p.setStatus(err.Error(), true)
		return
	}
	p.mode, p.pages, p.pageNo, p.pageNote = modePreview, nil, 0, "正在用本机的办公软件生成预览…"
	data, roles := it.data, it.roles()
	go func() {
		var pages []image.Image
		out, err := build(data, roles, t, f)
		if err == nil {
			pages, err = p.previewFn(context.Background(), out)
		}
		p.later(func() {
			if err != nil {
				p.pageNote = "预览失败：" + err.Error()
				return
			}
			p.pageNote = ""
			for _, img := range pages {
				p.pages = append(p.pages, ui.NewBitmap(img))
			}
		})
	}()
}

// ---- 模板 ----

func (p *page) openEditor() {
	t := p.template()
	p.edit, p.mode = t, modeEdit
	p.name = t.Name
	if !p.isCustom(t.Name) {
		p.name = "我的" + t.Name
	}
	p.line = trimNum(t.Line)
	p.marg = [4]string{trimNum(t.Top), trimNum(t.Bottom), trimNum(t.Left), trimNum(t.Right)}
}

func trimNum(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func (p *page) isCustom(name string) bool {
	return slices.ContainsFunc(p.cfg.Custom, func(t Template) bool { return t.Name == name })
}

func (p *page) saveTemplate() {
	name := strings.TrimSpace(p.name)
	if name == "" || slices.ContainsFunc(Builtin(), func(t Template) bool { return t.Name == name }) {
		p.setStatus("请换一个名字：不能为空，也不能和内置模板同名", true)
		return
	}
	t := p.edit
	for _, f := range []struct {
		text   string
		v      *float64
		label  string
		lo, hi float64
	}{{p.line, &t.Line, "行距", 8, 100}, {p.marg[0], &t.Top, "上边距", 5, 80}, {p.marg[1], &t.Bottom, "下边距", 5, 80},
		{p.marg[2], &t.Left, "左边距", 5, 80}, {p.marg[3], &t.Right, "右边距", 5, 80}} {
		v, err := strconv.ParseFloat(strings.TrimSpace(f.text), 64)
		if err != nil || v < f.lo || v > f.hi {
			p.setStatus(fmt.Sprintf("%s应为 %g 到 %g 之间的数字", f.label, f.lo, f.hi), true)
			return
		}
		*f.v = v
	}
	t.ID, t.Name = "custom:"+name, name
	if i := slices.IndexFunc(p.cfg.Custom, func(x Template) bool { return x.Name == name }); i >= 0 {
		p.cfg.Custom[i] = t
	} else {
		p.cfg.Custom = append(p.cfg.Custom, t)
	}
	p.tplSel, p.seal, p.cfg.Template = name, t.Seal, name
	p.cfg.save()
	p.mode = modeParas
	p.setStatus("已保存模板「"+name+"」", false)
}

func (p *page) deleteTemplate() {
	p.cfg.Custom = slices.DeleteFunc(p.cfg.Custom, func(t Template) bool { return t.Name == p.tplSel })
	t := Builtin()[0]
	p.setStatus("已删除模板「"+p.tplSel+"」", false)
	p.tplSel, p.seal, p.cfg.Template, p.mode = t.Name, t.Seal, t.Name, modeParas
	p.cfg.save()
}

// ---- 界面 ----

// View 构建工具界面。
func (p *page) View(c *ui.Context) {
	p.mu.Lock()
	ops := p.pending
	p.pending = nil
	p.mu.Unlock()
	for _, fn := range ops {
		fn()
	}
	t := c.Theme()
	root := ui.Row(c.Key("root")).Fill().Padding(16, 20, 16, 20).Gap(14).AlignItems(ui.Stretch)
	if paths := root.DroppedFiles(); len(paths) > 0 && !p.busy {
		p.later(func() { p.addFiles(paths) })
	}
	over := root.FileDragOver()
	root.Children(func() {
		p.leftColumn(c, t)
		ui.Column(c.Key("right")).Grow(1).Basis(0).Gap(10).Children(func() {
			it := p.selected()
			switch {
			case p.mode == modeEdit:
				p.editor(c, t)
			case it == nil:
				p.emptyZone(c, t, over)
			case p.mode == modePreview:
				p.previewer(c, t)
			default:
				p.paraList(c, t, it)
			}
			p.bottomBar(c, t)
		})
	})
}

func (p *page) emptyZone(c *ui.Context, t *ui.Theme, over bool) {
	zone := ui.Column(c.Key("zone")).Grow(1).Padding(20).Gap(8).Radius(10).Border(2, t.Border).Center()
	if over {
		zone.Border(2, t.Accent).Background(t.Surface)
	}
	zone.Children(func() {
		ui.Text(c, "把 Word 文档拖到这里").FontSize(14).Bold()
		ui.Text(c, "先看每段识别得对不对，再一键排版。只改格式，不改文字，\n结果另存为新文件，原文件不动。").
			FontSize(12).TextColor(t.TextMuted).Wrap().TextAlign(ui.Center)
	})
}

func (p *page) leftColumn(c *ui.Context, t *ui.Theme) {
	ui.Column(c.Key("left")).Width(270).Shrink(0).Gap(12).Children(func() {
		ui.Row(c).Gap(8).Children(func() {
			if ui.PrimaryButton(c.Key("add"), "添加文档").Disabled(p.busy).Clicked() {
				p.later(p.pick)
			}
			if ui.Button(c.Key("clear"), "清空").Disabled(p.busy || len(p.items) == 0).Clicked() {
				p.later(p.clear)
			}
		})
		ui.Scroll(c.Key("opts")).Grow(1).Children(func() {
			ui.Column(c).FillWidth().Gap(12).Children(func() {
				if len(p.items) > 0 {
					ui.Column(c.Key("files")).FillWidth().Gap(4).Children(func() {
						for i, it := range p.items {
							p.fileRow(c, t, i, it)
						}
					})
				}
				p.templateCard(c, t)
			})
		})
	})
}

func (p *page) fileRow(c *ui.Context, t *ui.Theme, i int, it *item) {
	row := ui.Row(c.Key(it.id)).FillWidth().Padding(6, 6, 6, 10).Gap(6).AlignItems(ui.Center).Radius(8).
		Border(1, t.Border).Background(t.Surface).Tooltip(it.path)
	if i == p.sel {
		row.Border(2, t.Accent)
	}
	if row.Clicked() {
		p.later(func() { p.sel, p.mode = i, modeParas })
	}
	row.Children(func() {
		ui.Text(c, it.name).FontSize(12).Grow(1).Basis(0).SingleLine().TruncateMiddle()
		text, color := "", t.TextMuted
		switch it.state {
		case stLoading:
			text = "读取中"
		case stBad, stFailed:
			text, color = "失败", t.Danger
		case stSaved:
			text, color = "已排版", t.Success
		default:
			if n := it.doc.Warnings(); n > 0 {
				text, color = fmt.Sprintf("%d 处提醒", n), t.Warning
			}
		}
		if text != "" {
			ui.Text(c, text).FontSize(11).TextColor(color).Shrink(0)
		}
		del := ui.Column(c.Key("del")).Width(22).Height(22).Shrink(0).Radius(5).Center().Tooltip("移除")
		if del.Hovered() {
			del.Background(t.SurfaceHover)
		}
		del.Children(func() { ui.Icon(c, iconClose) })
		if del.Clicked() && !p.busy {
			p.later(func() { p.remove(i) })
		}
	})
}

func (p *page) templateCard(c *ui.Context, t *ui.Theme) {
	var names []string
	for _, x := range p.cfg.templates() {
		names = append(names, x.Name)
	}
	ui.Column(c.Key("tpl")).FillWidth().Gap(8).Children(func() {
		ui.Text(c, "模板").FontSize(12).TextColor(t.TextMuted)
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			prev := p.tplSel
			ui.Select(c.Key("tplsel"), &p.tplSel, names).Grow(1).Basis(0).Disabled(p.busy)
			if p.tplSel != prev {
				if x, err := p.cfg.find(p.tplSel); err == nil {
					p.seal = x.Seal
				}
				p.mode = modeParas
			}
			if ui.Button(c.Key("edit"), "修改").Disabled(p.busy).Tooltip("调整字体、字号、行距与页边距，另存成自己的模板").Clicked() {
				p.later(p.openEditor)
			}
		})
		tpl := p.template()
		p.fontNote(c, t, tpl)
		ui.Checkbox(c.Key("seal"), &p.seal, "落款留出盖章位置")
		if !tpl.Red {
			return
		}
		input := func(key, label, hint string, v *string) {
			ui.Row(c.Key("f-" + key)).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, label).FontSize(12).TextColor(t.TextMuted).Width(56).Shrink(0)
				ui.TextInput(c.Key("in"), v).Placeholder(hint).Grow(1).Basis(0).Disabled(p.busy)
			})
		}
		ui.Text(c, "红头").FontSize(12).Bold()
		input("org", "发文机关", "某某公司文件", &p.fields.Org)
		if p.ready() > 1 {
			ui.Text(c, "多个文件一起排时，发文字号取各文件原有的").FontSize(11).TextColor(t.TextMuted).Wrap()
		} else {
			input("number", "发文字号", "某发〔2026〕1号", &p.fields.Number)
		}
		input("signer", "签发人", "上行文才填", &p.fields.Signer)
		label := "份号、密级、紧急程度 ▾"
		if p.more {
			label = "收起 ▴"
		}
		if ui.Button(c.Key("more"), label).FillWidth().Clicked() {
			p.later(func() { p.more = !p.more })
		}
		if p.more {
			input("serial", "份号", "000001", &p.fields.Serial)
			input("secret", "密级", "机密★1年", &p.fields.Secret)
			input("urgent", "紧急程度", "特急", &p.fields.Urgent)
		}
		ui.Text(c, "版记（末页底部，不填则不排）").FontSize(12).Bold()
		input("cc", "抄送", "各监事", &p.fields.CC)
		input("issuer", "印发机关", "综合管理部", &p.fields.Issuer)
		input("idate", "印发日期", "2026年1月5日", &p.fields.IssueDate)
	})
}

// fontNote 提醒本机没装的字体。
func (p *page) fontNote(c *ui.Context, t *ui.Theme, tpl Template) {
	fonts := tpl.fonts()
	if key := strings.Join(fonts, "|"); key != p.checked {
		p.checked, p.missing = key, missingFonts(fonts)
	}
	if len(p.missing) > 0 {
		ui.Text(c, "本机没有安装 "+strings.Join(p.missing, "、")+"。文档里会写明用这些字体，但在这台电脑上显示和打印的是代替字体。").
			FontSize(11).TextColor(t.Warning).Wrap()
	}
}

func (p *page) paraList(c *ui.Context, t *ui.Theme, it *item) {
	if it.doc == nil {
		ui.Column(c.Key("wait")).Grow(1).Center().Padding(20).Children(func() {
			text, color := "正在读取…", t.TextMuted
			if it.state == stBad {
				text, color = it.msg, t.Danger
			}
			ui.Text(c, text).FontSize(13).TextColor(color).Wrap()
		})
		return
	}
	paras := it.doc.Paras
	screens := (len(paras) + rowsPerScreen - 1) / rowsPerScreen
	it.page = min(max(it.page, 0), screens-1)
	ui.Row(c.Key("bar")).Gap(8).AlignItems(ui.Center).Height(34).Children(func() {
		ui.Textf(c, "共 %d 段，识别不对的点一下改", len(paras)).FontSize(12).TextColor(t.TextMuted).Grow(1)
		if screens > 1 {
			if ui.Button(c.Key("prev"), "上一屏").Disabled(it.page == 0).Clicked() {
				p.later(func() { it.page-- })
			}
			ui.Textf(c, "%d / %d", it.page+1, screens).FontSize(12).TextColor(t.TextMuted)
			if ui.Button(c.Key("next"), "下一屏").Disabled(it.page == screens-1).Clicked() {
				p.later(func() { it.page++ })
			}
		}
		if ui.Button(c.Key("preview"), "预览效果").Disabled(p.busy).Clicked() {
			p.later(func() { p.preview(it) })
		}
	})
	for i, n := range it.doc.Notes {
		ui.Text(c.Key(fmt.Sprintf("note-%d", i)), n).FontSize(11).TextColor(t.Warning).Wrap()
	}
	if it.state == stFailed {
		ui.Text(c, it.msg).FontSize(12).TextColor(t.Danger).Wrap()
	}
	ui.Scroll(c.Key(fmt.Sprintf("paras-%d-%d", it.id, it.page))).Grow(1).Children(func() {
		ui.Column(c).FillWidth().Gap(2).Children(func() {
			for i := it.page * rowsPerScreen; i < min((it.page+1)*rowsPerScreen, len(paras)); i++ {
				p.paraRow(c, t, it, i)
			}
		})
	})
}

func (p *page) paraRow(c *ui.Context, t *ui.Theme, it *item, i int) {
	para := it.doc.Paras[i]
	row := ui.Row(c.Key(i)).FillWidth().Padding(4, 8, 4, 8).Gap(10).AlignItems(ui.Center).Radius(6)
	if it.cur == i {
		row.Background(t.Surface).Border(1, t.Accent)
	} else if row.Hovered() {
		row.Background(t.SurfaceHover)
	}
	if row.Clicked() && !para.fixed && it.cur != i {
		p.later(func() { it.cur = i })
	}
	row.Children(func() {
		if it.cur == i {
			name := para.Role.String()
			ui.Select(c.Key("role"), &name, roleNames[:]).Width(140).Shrink(0)
			if name != para.Role.String() {
				p.later(func() {
					para.Role, _ = parseRole(name)
					it.doc.Check()
					it.cur = -1
					if it.state == stSaved || it.state == stFailed {
						it.state = stReady
					}
				})
			}
		} else {
			color := t.Accent
			if para.Role == Body || para.Role == Keep || para.Role == Figure {
				color = t.TextMuted
			}
			ui.Text(c, para.Role.String()).FontSize(12).TextColor(color).Width(64).Shrink(0).SingleLine()
		}
		text := para.Text
		if text == "" {
			text = "（图片）"
		}
		ui.Text(c, clip(text, 120)).FontSize(12).Grow(1).Basis(0).SingleLine()
		if para.Warn != "" {
			ui.Text(c, para.Warn).FontSize(11).TextColor(t.Warning).Shrink(0)
		}
	})
}

func (p *page) previewer(c *ui.Context, t *ui.Theme) {
	ui.Row(c.Key("pbar")).Gap(8).AlignItems(ui.Center).Height(34).Children(func() {
		if ui.Button(c.Key("back"), "返回").Clicked() {
			p.later(func() { p.mode, p.pages = modeParas, nil })
		}
		label := "预览"
		if len(p.pages) > 0 {
			label = fmt.Sprintf("第 %d / %d 页", p.pageNo+1, len(p.pages))
		}
		ui.Text(c, label).FontSize(12).TextColor(t.TextMuted).Grow(1)
		if ui.Button(c.Key("pprev"), "上一页").Disabled(p.pageNo == 0).Clicked() {
			p.later(func() { p.pageNo-- })
		}
		if ui.Button(c.Key("pnext"), "下一页").Disabled(p.pageNo >= len(p.pages)-1).Clicked() {
			p.later(func() { p.pageNo++ })
		}
	})
	ui.Column(c.Key("sheet")).Grow(1).FillWidth().Center().Radius(8).Border(1, t.Border).Background(t.Surface).Padding(8).Children(func() {
		if p.pageNo < len(p.pages) {
			ui.Image(c, p.pages[p.pageNo]).Fill().Fit(ui.Contain)
		} else {
			ui.Text(c, p.pageNote).FontSize(12).TextColor(t.TextMuted).Wrap()
		}
	})
}

// 可选的中文字体；模板里用了别的也会列出来。
var fontChoices = []string{fontTitle, fontBody, "仿宋", fontKai, "楷体", fontHei, fontSong, "华文中宋", "华文仿宋", "微软雅黑"}

func (p *page) editor(c *ui.Context, t *ui.Theme) {
	e := &p.edit
	ui.Row(c.Key("ebar")).Gap(8).AlignItems(ui.Center).Height(34).Children(func() {
		ui.Text(c, "修改模板").FontSize(13).Bold().Grow(1)
		if p.isCustom(p.tplSel) {
			if ui.Button(c.Key("tdel"), "删除这个模板").Clicked() {
				p.later(p.deleteTemplate)
			}
		}
		if ui.Button(c.Key("tcancel"), "取消").Clicked() {
			p.later(func() { p.mode = modeParas; p.setStatus("", false) })
		}
	})
	ui.Scroll(c.Key("editor")).Grow(1).Children(func() {
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			for i, f := range []struct {
				label string
				v     *Font
			}{{"标题", &e.Title}, {"副标题", &e.Sub}, {"一、", &e.H1}, {"（一）", &e.H2}, {"1.", &e.H3}, {"（1）", &e.H4}, {"正文", &e.Body}, {"表格", &e.Table}} {
				ui.Row(c.Key(i)).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, f.label).FontSize(12).Width(48).Shrink(0)
					fonts := fontChoices
					if !slices.Contains(fonts, f.v.Name) {
						fonts = append([]string{f.v.Name}, fonts...)
					}
					ui.Select(c.Key("font"), &f.v.Name, fonts).Grow(1).Basis(0)
					var sizes []string
					cur := sizeLabel(f.v.Size)
					for _, s := range sizeNames {
						sizes = append(sizes, s.Name)
					}
					if !slices.Contains(sizes, cur) {
						sizes = append([]string{cur}, sizes...)
					}
					ui.Select(c.Key("size"), &cur, sizes).Width(140).Shrink(0)
					for _, s := range sizeNames {
						if s.Name == cur {
							f.v.Size = s.Pt
						}
					}
					ui.Checkbox(c.Key("bold"), &f.v.Bold, "加粗").Shrink(0)
				})
			}
			ui.Row(c.Key("line")).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "行距").FontSize(12).Width(48).Shrink(0)
				ui.TextInput(c.Key("v"), &p.line).Width(70)
				ui.Text(c, "磅（固定值）").FontSize(12).TextColor(t.TextMuted)
			})
			ui.Row(c.Key("margins")).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "页边距").FontSize(12).Width(48).Shrink(0)
				for i, l := range []string{"上", "下", "左", "右"} {
					ui.Text(c, l).FontSize(12).TextColor(t.TextMuted)
					ui.TextInput(c.Key(fmt.Sprintf("m-%d", i)), &p.marg[i]).Width(56)
				}
				ui.Text(c, "毫米").FontSize(12).TextColor(t.TextMuted)
			})
			ui.Checkbox(c.Key("dash"), &e.Dash, "页码两侧加一字线（— 1 —）")
			ui.Checkbox(c.Key("red"), &e.Red, "套红头与版记")
		})
	})
	ui.Row(c.Key("tsave")).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "存为").FontSize(12).Shrink(0)
		ui.TextInput(c.Key("tname"), &p.name).Placeholder("模板名称").Grow(1).Basis(0)
		if ui.PrimaryButton(c.Key("tok"), "保存模板").Clicked() {
			p.later(p.saveTemplate)
		}
	})
}

func (p *page) bottomBar(c *ui.Context, t *ui.Theme) {
	ui.Row(c.Key("bottom")).Gap(10).AlignItems(ui.Center).Children(func() {
		text, color := p.status, t.TextMuted
		if p.failed {
			color = t.Danger
		}
		if text == "" && p.ready() > 0 {
			text = "结果存到原文件所在的文件夹，名为「原名_排版」"
		}
		ui.Text(c, text).FontSize(12).TextColor(color).Wrap().Grow(1).Basis(0)
		if p.last != "" {
			if ui.Button(c.Key("open"), "打开").Clicked() {
				_ = mygo.Shell.OpenPath(p.last)
			}
			if ui.Button(c.Key("show"), "所在文件夹").Clicked() {
				mygo.Shell.ShowItemInFolder(p.last)
			}
		}
		if p.mode == modeEdit {
			return
		}
		if n := p.savedCount(); n > 0 && !p.busy {
			next := "清空，排下一批"
			if n < len(p.items) {
				next = fmt.Sprintf("移除已排版的 %d 个", n)
			}
			if ui.Button(c.Key("next"), next).Clicked() {
				p.later(p.removeSaved)
			}
		}
		label := "排版并保存"
		if n := p.ready(); n > 1 {
			label = fmt.Sprintf("排版并保存（%d 个）", n)
		}
		if ui.PrimaryButton(c.Key("go"), label).Disabled(p.busy || p.ready() == 0).Clicked() {
			p.later(p.saveAll)
		}
	})
}
