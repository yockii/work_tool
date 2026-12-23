package scan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/scanner"
	"github.com/yockii/work_tool/internal/settings"
	"github.com/yockii/work_tool/internal/tools/img2pdf"
)

// item 是界面上的一页。
type item struct {
	id    int
	file  string // 会话目录里的文件名
	dpi   int
	rot   int
	blank bool
	base  image.Image // 未旋转的缩略图
	thumb *ui.Bitmap
}

// choices 是记住的选择。
type choices struct {
	Device  string `json:"device"`
	Source  int    `json:"source"`
	Color   int    `json:"color"`
	DPI     string `json:"dpi"`
	Paper   string `json:"paper"`
	Duplex  bool   `json:"duplex"`
	Format  int    `json:"format"`
	Dir     string `json:"dir"`
	Enhance bool   `json:"enhance"`
}

type busyKind int

const (
	idle busyKind = iota
	scanning
	saving
)

// page 是扫描工具的界面状态。
type page struct {
	win     *mygo.Window
	mu      sync.Mutex
	pending []func()

	session session
	nextID  int
	items   []*item
	removed *item // 刚删除的一页，可撤销
	at      int   // 它原来的位置
	saved   bool  // 当前各页已保存过、之后没有改动

	c       choices
	devices []scanner.Device
	devSel  string
	caps    map[string]scanner.Capabilities // 扫描仪 ID → 能力
	loading bool
	devErr  string

	busy     busyKind
	cancel   context.CancelFunc
	progress string
	name     string
	status   string
	failed   bool // status 是错误
	files    []string
	confirm  bool // 正在确认清空

	view     *item // 正在放大查看的页
	viewBmp  *ui.Bitmap
	viewNote string

	// 测试时替换
	listFn  func() ([]scanner.Device, error)
	queryFn func(string) (scanner.Capabilities, error)
	scanFn  func(context.Context, string, scanner.Options, scanner.Events) error
}

func newPage() *page {
	p := &page{session: openSession(), caps: map[string]scanner.Capabilities{},
		listFn: scanner.Devices, queryFn: scanner.Query, scanFn: scanner.Scan}
	p.c = choices{DPI: "300", Paper: "A4"}
	if raw := settings.Load().Scan; len(raw) > 0 {
		_ = json.Unmarshal(raw, &p.c)
	}
	p.c.normalize()
	p.name = defaultName()
	return p
}

func (c *choices) normalize() {
	if c.Source < 0 || c.Source > 1 {
		c.Source = 0
	}
	if c.Color < 0 || c.Color > 2 {
		c.Color = 0
	}
	if c.Format < 0 || c.Format >= len(formatNames) {
		c.Format = 0
	}
	if !slices.Contains(paperNames(), c.Paper) {
		c.Paper = "A4"
	}
	if n, err := strconv.Atoi(c.DPI); err != nil || n <= 0 {
		c.DPI = "300"
	}
	if c.Dir == "" {
		if home, err := os.UserHomeDir(); err == nil {
			c.Dir = filepath.Join(home, "Documents", "扫描件")
		}
	}
}

func defaultName() string { return "扫描_" + time.Now().Format("20060102_150405") }

// SetWindow 在工具窗口创建后注入窗口引用，并在后台找扫描仪、恢复上次没保存的页。
func (p *page) SetWindow(w *mygo.Window) {
	p.win = w
	p.restore()
	p.refresh()
}

func (p *page) later(fn func()) {
	p.mu.Lock()
	p.pending = append(p.pending, fn)
	p.mu.Unlock()
	if p.win != nil {
		p.win.Invalidate()
	}
}

// refresh 在后台重新查找扫描仪。
func (p *page) refresh() {
	if p.loading {
		return
	}
	p.loading, p.devErr = true, ""
	go func() {
		list, err := p.listFn()
		p.later(func() {
			p.loading, p.devices = false, list
			if err != nil {
				p.devErr = err.Error()
			} else if len(list) == 0 {
				p.devErr = "没有找到扫描仪。请确认它已开机，并在 Windows 设置的「打印机和扫描仪」里能看到"
			}
			p.caps = map[string]scanner.Capabilities{}
			p.devSel = ""
			for _, d := range list {
				if d.Name == p.c.Device {
					p.devSel = d.Name
				}
			}
			if p.devSel == "" && len(list) > 0 {
				p.devSel = list[0].Name
			}
			p.loadCaps()
		})
	}()
}

func (p *page) device() (scanner.Device, bool) {
	for _, d := range p.devices {
		if d.Name == p.devSel {
			return d, true
		}
	}
	return scanner.Device{}, false
}

// loadCaps 在后台读取所选扫描仪的能力。
func (p *page) loadCaps() {
	d, ok := p.device()
	if !ok {
		return
	}
	if _, ok := p.caps[d.ID]; ok {
		p.fit()
		return
	}
	go func() {
		c, err := p.queryFn(d.ID)
		p.later(func() {
			if cur, ok := p.device(); !ok || cur.ID != d.ID {
				return
			}
			if err != nil {
				p.devErr = err.Error()
				return
			}
			p.devErr = ""
			p.caps[d.ID] = c
			p.fit()
		})
	}()
}

// sourceCaps 是所选扫描仪、所选来源的能力；还没读到时为 nil。
func (p *page) sourceCaps() *scanner.Caps {
	d, ok := p.device()
	if !ok {
		return nil
	}
	c, ok := p.caps[d.ID]
	if !ok {
		return nil
	}
	return c.Of(scanner.Source(p.c.Source))
}

// fit 把选择调整到扫描仪支持的范围。
func (p *page) fit() {
	d, ok := p.device()
	if !ok {
		return
	}
	c, ok := p.caps[d.ID]
	if !ok {
		return
	}
	if c.Of(scanner.Source(p.c.Source)) == nil {
		p.c.Source = 1 - p.c.Source
	}
	caps := p.sourceCaps()
	if caps == nil {
		return
	}
	want, _ := strconv.Atoi(p.c.DPI)
	if len(caps.DPIs) > 0 && !slices.Contains(caps.DPIs, want) {
		p.c.DPI = strconv.Itoa(nearestDPI(caps.DPIs, want))
	}
	if len(caps.Colors) > 0 && !slices.Contains(caps.Colors, scanner.Color(p.c.Color)) {
		p.c.Color = int(caps.Colors[0])
	}
}

// ---- 页面 ----

func (p *page) restore() {
	for _, s := range p.session.load() {
		p.nextID++
		p.items = append(p.items, &item{id: p.nextID, file: s.File, dpi: s.DPI, rot: s.Rot, blank: s.Blank})
	}
	if len(p.items) == 0 {
		return
	}
	p.status = fmt.Sprintf("已恢复上次没有保存的 %d 页", len(p.items))
	list := slices.Clone(p.items)
	go func() {
		for _, it := range list {
			if img, err := img2pdf.DecodeImageFile(filepath.Join(p.session.dir, it.file)); err == nil {
				small := shrink(img, thumbSide)
				p.later(func() { it.setThumb(small) })
			}
		}
	}()
}

const thumbSide = 260

func (it *item) setThumb(img image.Image) {
	if img != nil {
		it.base = img
	}
	if it.base != nil {
		out, _ := img2pdf.ProcessImage(it.base, img2pdf.ImageOptions{Rotation: it.rot})
		it.thumb = ui.NewBitmap(out)
	}
}

// changed 在页面有改动后调用：记到会话里，并视为未保存。
func (p *page) changed() {
	p.saved = false
	list := make([]savedPage, len(p.items))
	for i, it := range p.items {
		list[i] = savedPage{it.file, it.dpi, it.rot, it.blank}
	}
	p.session.store(list)
}

func (p *page) rotate(it *item) {
	it.rot = (it.rot + 1) % 4
	it.setThumb(nil)
	if p.view == it {
		p.open(it)
	}
	p.changed()
}

func (p *page) remove(it *item) {
	i := slices.Index(p.items, it)
	if i < 0 {
		return
	}
	p.items = slices.Delete(p.items, i, i+1)
	p.removed, p.at = it, i
	p.setStatus(fmt.Sprintf("已删除第 %d 页", i+1), false)
	if len(p.items) == 0 { // 会话清空会删掉图片，保留它以便撤销
		p.saved = false
		return
	}
	p.changed()
}

func (p *page) undoRemove() {
	if p.removed == nil {
		return
	}
	p.items = slices.Insert(p.items, min(p.at, len(p.items)), p.removed)
	p.removed = nil
	p.setStatus("", false)
	p.changed()
}

func (p *page) removeBlank() {
	n := len(p.items)
	p.items = slices.DeleteFunc(p.items, func(it *item) bool { return it.blank })
	p.removed = nil
	p.setStatus(fmt.Sprintf("已删除 %d 张空白页", n-len(p.items)), false)
	p.changed()
}

func (p *page) move(from, to int) {
	if from == to || from < 0 || to < 0 || from >= len(p.items) || to >= len(p.items) {
		return
	}
	it := p.items[from]
	p.items = slices.Insert(slices.Delete(p.items, from, from+1), to, it)
	p.changed()
}

func (p *page) clear() {
	p.items, p.removed, p.view, p.confirm, p.saved, p.files = nil, nil, nil, false, false, nil
	p.session.clear()
	p.name = defaultName()
	p.setStatus("", false)
}

func (p *page) setStatus(s string, failed bool) { p.status, p.failed, p.files = s, failed, nil }

// open 放大查看一页。
func (p *page) open(it *item) {
	p.view, p.viewBmp, p.viewNote = it, nil, "正在读取…"
	rot := it.rot
	go func() {
		img, err := img2pdf.DecodeImageFile(filepath.Join(p.session.dir, it.file))
		var bmp *ui.Bitmap
		if err == nil {
			out, _ := img2pdf.ProcessImage(shrink(img, 1600), img2pdf.ImageOptions{Rotation: rot})
			bmp = ui.NewBitmap(out)
		}
		p.later(func() {
			if p.view != it || it.rot != rot {
				return
			}
			p.viewBmp, p.viewNote = bmp, ""
			if err != nil {
				p.viewNote = "读取失败：" + err.Error()
			}
		})
	}()
}

// ---- 扫描与保存 ----

func (p *page) options() scanner.Options {
	dpi, _ := strconv.Atoi(p.c.DPI)
	w, h, _ := paperSize(p.c.Paper)
	o := scanner.Options{Source: scanner.Source(p.c.Source), Color: scanner.Color(p.c.Color), DPI: dpi, W: w, H: h}
	caps := p.sourceCaps()
	o.Duplex = p.c.Duplex && o.Source == scanner.Feeder && caps != nil && caps.Duplex
	return o
}

func (p *page) startScan() {
	d, ok := p.device()
	if !ok || p.busy != idle || p.sourceCaps() == nil {
		return
	}
	p.remember()
	opts := p.options()
	ctx, cancel := context.WithCancel(context.Background())
	p.busy, p.cancel, p.confirm, p.view = scanning, cancel, false, nil
	p.progress = "正在启动扫描仪…"
	p.setStatus("", false)
	go func() {
		defer cancel()
		n := 0
		err := p.scanFn(ctx, d.ID, opts, scanner.Events{
			Progress: func(pg, percent int) {
				text := fmt.Sprintf("正在扫描 %d%%", percent)
				if opts.Source == scanner.Feeder {
					text = fmt.Sprintf("正在扫描第 %d 页 %d%%", pg, percent)
				}
				p.later(func() { p.progress = text })
			},
			Page: func(pg scanner.Page) error {
				img := normalize(pg.Image, opts.Color)
				data, err := encodePNG(img, pg.DPI)
				if err != nil {
					return err
				}
				file, err := p.session.write(data)
				if err != nil {
					return fmt.Errorf("暂存扫描页失败：%w", err)
				}
				n++
				small, blank := shrink(img, thumbSide), isBlank(img)
				p.later(func() {
					p.nextID++
					it := &item{id: p.nextID, file: file, dpi: pg.DPI, blank: blank}
					it.setThumb(small)
					p.items = append(p.items, it)
					p.removed = nil
					p.changed()
				})
				return nil
			},
		})
		p.later(func() {
			p.busy, p.cancel = idle, nil
			switch {
			case errors.Is(err, context.Canceled):
				p.setStatus(fmt.Sprintf("已停止，本次扫描了 %d 页", n), false)
			case err != nil && n > 0:
				p.setStatus(fmt.Sprintf("扫描了 %d 页后出错：%v", n, err), true)
			case err != nil:
				p.setStatus(err.Error(), true)
			default:
				p.setStatus(fmt.Sprintf("本次扫描了 %d 页", n), false)
			}
		})
	}()
}

func (p *page) startSave() {
	if p.busy != idle || len(p.items) == 0 {
		return
	}
	p.remember()
	refs := make([]Ref, len(p.items))
	for i, it := range p.items {
		refs[i] = Ref{Path: filepath.Join(p.session.dir, it.file), DPI: it.dpi, Rot: it.rot}
	}
	dir, name, f, enhance := p.c.Dir, p.name, Format(p.c.Format), p.c.Enhance
	ctx, cancel := context.WithCancel(context.Background())
	p.busy, p.cancel, p.confirm = saving, cancel, false
	p.progress = "正在保存…"
	p.setStatus("", false)
	go func() {
		defer cancel()
		files, err := Save(ctx, refs, dir, name, f, enhance, func(done, total int) {
			p.later(func() { p.progress = fmt.Sprintf("正在保存 %d / %d", done+1, total) })
		})
		p.later(func() {
			p.busy, p.cancel = idle, nil
			if errors.Is(err, context.Canceled) {
				p.setStatus("已取消保存", false)
				return
			}
			if err != nil {
				p.setStatus("保存失败："+err.Error(), true)
				return
			}
			p.saved = true
			p.session.forget() // 已保存，下次打开不必恢复
			if len(files) == 1 {
				p.setStatus("已保存 "+filepath.Base(files[0]), false)
			} else {
				p.setStatus(fmt.Sprintf("已保存 %d 张图片", len(files)), false)
			}
			p.files = files
		})
	}()
}

func (p *page) remember() {
	p.c.Device = p.devSel
	if data, err := json.Marshal(p.c); err == nil {
		_ = settings.Update(func(cfg *settings.Config) { cfg.Scan = data })
	}
}

func (p *page) pickDir() {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: p.win, Title: "选择保存位置", Directory: true})
	if err != nil {
		p.later(func() { p.setStatus(err.Error(), true) })
		return
	}
	if len(paths) > 0 {
		p.later(func() { p.c.Dir = paths[0]; p.remember() })
	}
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
	ui.Row(c.Key("root")).Fill().Padding(16, 20, 16, 20).Gap(14).AlignItems(ui.Stretch).Children(func() {
		p.settingsColumn(c, t)
		ui.Column(c.Key("right")).Grow(1).Basis(0).Gap(10).Children(func() {
			if p.view != nil {
				p.viewer(c, t)
				return
			}
			p.toolbar(c, t)
			p.pagesGrid(c, t)
			p.saveCard(c, t)
		})
	})
}

func (p *page) settingsColumn(c *ui.Context, t *ui.Theme) {
	ui.Column(c.Key("settings")).Width(264).Shrink(0).Gap(12).Children(func() {
		ui.Scroll(c.Key("opts")).Grow(1).Children(func() {
			ui.Column(c).FillWidth().Gap(12).Children(func() {
				locked := p.busy != idle
				field(c, t, "扫描仪", func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						var names []string
						for _, d := range p.devices {
							names = append(names, d.Name)
						}
						prev := p.devSel
						ui.Select(c.Key("device"), &p.devSel, names).Grow(1).Basis(0).Disabled(locked || len(names) == 0)
						if p.devSel != prev {
							p.later(p.loadCaps)
						}
						if ui.Button(c.Key("refresh"), "刷新").Disabled(locked || p.loading).Clicked() {
							p.later(p.refresh)
						}
					})
				})
				switch {
				case p.loading:
					ui.Text(c, "正在查找扫描仪…").FontSize(12).TextColor(t.TextMuted)
				case p.devErr != "":
					ui.Text(c, p.devErr).FontSize(12).TextColor(t.Danger).Wrap()
				}
				d, has := p.device()
				full, ready := p.caps[d.ID]
				if !has {
					return
				}
				if !ready {
					if p.devErr == "" {
						ui.Text(c, "正在读取扫描仪的能力…").FontSize(12).TextColor(t.TextMuted)
					}
					return
				}
				if full.Flatbed != nil && full.Feeder != nil {
					field(c, t, "来源", func() {
						if ui.Segmented(c.Key("source"), &p.c.Source, sourceNames...).Disabled(locked).Changed() {
							p.later(p.fit)
						}
					})
				}
				caps := p.sourceCaps()
				if caps == nil {
					return
				}
				if p.c.Source == int(scanner.Feeder) && caps.Duplex {
					ui.Checkbox(c.Key("duplex"), &p.c.Duplex, "双面扫描").Disabled(locked)
				}
				field(c, t, "色彩", func() {
					ui.Segmented(c.Key("color"), &p.c.Color, colorNames...).Disabled(locked)
				})
				field(c, t, "分辨率（DPI）", func() {
					var dpis []string
					for _, d := range caps.DPIs {
						dpis = append(dpis, strconv.Itoa(d))
					}
					ui.Select(c.Key("dpi"), &p.c.DPI, dpis).FillWidth().Disabled(locked)
				})
				field(c, t, "幅面", func() {
					ui.Select(c.Key("paper"), &p.c.Paper, paperNames()).FillWidth().Disabled(locked)
				})
			})
		})
		p.scanButtons(c, t)
	})
}

func (p *page) scanButtons(c *ui.Context, t *ui.Theme) {
	if p.busy == scanning {
		ui.Text(c, p.progress).FontSize(12).TextColor(t.TextMuted)
		if ui.Button(c.Key("stop"), "停止扫描").FillWidth().Clicked() && p.cancel != nil {
			p.cancel()
			p.progress = "正在停止…"
		}
		return
	}
	can := p.busy == idle && p.sourceCaps() != nil
	if len(p.items) == 0 {
		if ui.PrimaryButton(c.Key("scan"), "开始扫描").FillWidth().Disabled(!can).Clicked() {
			p.later(p.startScan)
		}
		return
	}
	if p.saved { // 上一份已经存好：默认开始新的一份
		if ui.PrimaryButton(c.Key("scanNew"), "扫描下一份").FillWidth().Disabled(!can).
			Tooltip("清掉已保存的这几页，重新开始").Clicked() {
			p.later(func() { p.clear(); p.startScan() })
		}
		if ui.Button(c.Key("scanMore"), "继续追加").FillWidth().Disabled(!can).Clicked() {
			p.later(p.startScan)
		}
		return
	}
	if ui.PrimaryButton(c.Key("scanMore"), "继续扫描（追加）").FillWidth().Disabled(!can).Clicked() {
		p.later(p.startScan)
	}
}

func (p *page) toolbar(c *ui.Context, t *ui.Theme) {
	blanks := 0
	for _, it := range p.items {
		if it.blank {
			blanks++
		}
	}
	ui.Row(c.Key("toolbar")).Gap(8).AlignItems(ui.Center).Height(34).Children(func() {
		label := "还没有扫描"
		if len(p.items) > 0 {
			label = fmt.Sprintf("共 %d 页，可拖动调整顺序", len(p.items))
		}
		if p.confirm {
			ui.Textf(c, "清空后这 %d 页就没有了", len(p.items)).FontSize(12).TextColor(t.Danger).Grow(1)
			if ui.Button(c.Key("keep"), "保留").Clicked() {
				p.later(func() { p.confirm = false })
			}
			if ui.PrimaryButton(c.Key("clearYes"), "确定清空").Clicked() {
				p.later(p.clear)
			}
			return
		}
		ui.Text(c, label).FontSize(12).TextColor(t.TextMuted).Grow(1)
		if blanks > 0 {
			if ui.Button(c.Key("blank"), fmt.Sprintf("删除 %d 张空白页", blanks)).Disabled(p.busy != idle).Clicked() {
				p.later(p.removeBlank)
			}
		}
		if len(p.items) > 0 {
			if ui.Button(c.Key("clear"), "清空").Disabled(p.busy != idle).Clicked() {
				p.later(func() {
					if p.saved {
						p.clear()
					} else {
						p.confirm = true
					}
				})
			}
		}
	})
}

const gridColumns = 4

func (p *page) pagesGrid(c *ui.Context, t *ui.Theme) {
	if len(p.items) == 0 {
		ui.Column(c.Key("empty")).Grow(1).Radius(10).Border(2, t.Border).Center().Gap(8).Padding(20).Children(func() {
			ui.Text(c, "放好纸，点「开始扫描」").FontSize(14).Bold()
			ui.Text(c, "平板每次扫一页，可以换纸接着扫；进纸器一次扫完所有纸。\n全部扫完再一起保存成 PDF 或图片。").
				FontSize(12).TextColor(t.TextMuted).Wrap().TextAlign(ui.Center)
		})
		return
	}
	ui.Scroll(c.Key("pages")).Grow(1).Children(func() {
		ui.Grid(c).FillWidth().Columns(gridColumns).Gap(10).Children(func() {
			for i, it := range p.items {
				p.pageCard(c, t, i, it)
			}
		})
	})
}

func (p *page) pageCard(c *ui.Context, t *ui.Theme, idx int, it *item) {
	card := ui.Column(c.Key(it.id)).Padding(6).Gap(4).Radius(8).Border(1, t.Border).Background(t.Surface)
	if src, over := ui.DragOver[int](card); over && src != idx {
		card.Border(2, t.Accent)
	}
	if p.busy == idle {
		card.Drag(idx)
		if src, ok := ui.Drop[int](card); ok && src != idx {
			p.later(func() { p.move(src, idx) })
		}
	}
	if card.Clicked() {
		p.later(func() { p.open(it) })
	}
	card.Children(func() {
		ui.Column(c.Key("thumb")).Height(132).FillWidth().Center().Children(func() {
			if it.thumb != nil {
				ui.Image(c, it.thumb).Fill().Fit(ui.Contain)
			}
		})
		ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
			label, color := strconv.Itoa(idx+1), t.TextMuted
			if it.blank {
				label, color = label+" 空白？", t.Warning
			}
			ui.Text(c, label).FontSize(11).TextColor(color).Grow(1).SingleLine()
			if iconButton(c, t, "turn", iconTurn, "顺时针旋转", p.busy != idle) {
				p.later(func() { p.rotate(it) })
			}
			if iconButton(c, t, "del", iconClose, "删除这一页", p.busy != idle) {
				p.later(func() { p.remove(it) })
			}
		})
	})
}

func iconButton(c *ui.Context, t *ui.Theme, key string, icon *ui.SVG, tip string, disabled bool) bool {
	b := ui.Column(c.Key(key)).Width(22).Height(22).Shrink(0).Radius(5).Center().Tooltip(tip).Label(tip)
	if b.Hovered() && !disabled {
		b.Background(t.SurfaceHover)
	}
	b.Children(func() { ui.Icon(c, icon) })
	return b.Clicked() && !disabled
}

// viewer 放大查看一页，确认扫得是否清楚。
func (p *page) viewer(c *ui.Context, t *ui.Theme) {
	i := slices.Index(p.items, p.view)
	if i < 0 {
		p.view = nil
		return
	}
	ui.Row(c.Key("viewbar")).Gap(8).AlignItems(ui.Center).Height(34).Children(func() {
		if ui.Button(c.Key("back"), "返回").Clicked() {
			p.later(func() { p.view, p.viewBmp = nil, nil })
		}
		ui.Textf(c, "第 %d / %d 页", i+1, len(p.items)).FontSize(12).TextColor(t.TextMuted).Grow(1)
		if ui.Button(c.Key("prev"), "上一页").Disabled(i == 0).Clicked() {
			p.later(func() { p.open(p.items[i-1]) })
		}
		if ui.Button(c.Key("next"), "下一页").Disabled(i == len(p.items)-1).Clicked() {
			p.later(func() { p.open(p.items[i+1]) })
		}
		if ui.Button(c.Key("rotate"), "旋转").Disabled(p.busy != idle).Clicked() {
			it := p.view
			p.later(func() { p.rotate(it) })
		}
	})
	ui.Column(c.Key("big")).Grow(1).FillWidth().Center().Radius(8).Border(1, t.Border).Background(t.Surface).Padding(8).Children(func() {
		if p.viewBmp != nil {
			ui.Image(c, p.viewBmp).Fill().Fit(ui.Contain)
		} else {
			ui.Text(c, p.viewNote).FontSize(12).TextColor(t.TextMuted)
		}
	})
}

func (p *page) saveCard(c *ui.Context, t *ui.Theme) {
	ui.Column(c.Key("save")).Padding(12).Gap(10).Radius(10).Border(1, t.Border).Background(t.Surface).Children(func() {
		locked := p.busy == saving
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Segmented(c.Key("format"), &p.c.Format, formatNames...).Disabled(locked)
			ui.TextInput(c.Key("name"), &p.name).Placeholder("文件名").Grow(1).Basis(0).Disabled(locked)
			ui.Checkbox(c.Key("enhance"), &p.c.Enhance, "压白").Disabled(locked).Tooltip("去掉灰底与背面透过来的字，印章等颜色保持不变")
		})
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Text(c, p.c.Dir).FontSize(12).TextColor(t.TextMuted).Grow(1).Basis(0).SingleLine().TruncateMiddle()
			if ui.Button(c.Key("dir"), "更改位置").Disabled(locked).Clicked() {
				p.later(p.pickDir)
			}
			label := "合成 PDF 保存"
			if Format(p.c.Format) != PDF {
				label = "保存图片"
			}
			if ui.PrimaryButton(c.Key("doSave"), label).Disabled(len(p.items) == 0 || p.busy != idle).Clicked() {
				p.later(p.startSave)
			}
		})
		text, color := p.status, t.TextMuted
		if p.busy == saving {
			text = p.progress
		} else if p.failed {
			color = t.Danger
		}
		if text == "" {
			return
		}
		ui.Row(c.Key("status")).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Text(c, text).FontSize(12).TextColor(color).Wrap().Grow(1).Basis(0)
			if p.removed != nil && p.busy == idle {
				if ui.Button(c.Key("undo"), "撤销删除").Clicked() {
					p.later(p.undoRemove)
				}
			}
			if len(p.files) > 0 {
				if ui.Button(c.Key("show"), "打开所在文件夹").Clicked() {
					mygo.Shell.ShowItemInFolder(p.files[0])
				}
			}
		})
	})
}

func field(c *ui.Context, t *ui.Theme, label string, body func()) {
	ui.Column(c.Key("f-" + label)).FillWidth().Gap(5).Children(func() {
		ui.Text(c, label).FontSize(12).TextColor(t.TextMuted)
		body()
	})
}
