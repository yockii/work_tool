//go:build windows

package diskclean

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type phase int

const (
	phIdle phase = iota
	phScanning
	phReady
	phCleaning
)

// 展开一类时最多逐项列出这么多，其余合并成一行说明。
const maxRows = 40

// page 是 C 盘清理的界面状态。
type page struct {
	win     *mygo.Window
	mu      sync.Mutex
	pending []func()

	phase     phase
	cancel    context.CancelFunc
	scanProg  *Progress
	cleanProg *CleanProgress
	res       *Result
	open      map[string]bool // 展开的类别与建议
	confirm   bool            // 正在等用户确认清理
	status    string
	notes     []string

	scan func(context.Context, *Progress) (*Result, error) // 测试时替换
}

func newPage() *page { return &page{open: map[string]bool{}, scan: Scan} }

// SetWindow 在工具窗口创建后注入窗口引用。
func (p *page) SetWindow(w *mygo.Window) { p.win = w }

func (p *page) later(fn func()) {
	p.mu.Lock()
	p.pending = append(p.pending, fn)
	p.mu.Unlock()
	p.invalidate()
}

func (p *page) invalidate() {
	if p.win != nil {
		p.win.Invalidate()
	}
}

// tick 在后台任务期间定时刷新进度，done 关闭时停止。
func (p *page) tick(done <-chan struct{}) {
	t := time.NewTicker(150 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-t.C:
			p.invalidate()
		}
	}
}

func (p *page) startScan() {
	if p.phase == phScanning || p.phase == phCleaning {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	prog := &Progress{}
	p.phase, p.cancel, p.scanProg = phScanning, cancel, prog
	p.res, p.confirm, p.open = nil, false, map[string]bool{}
	go func() {
		defer cancel()
		done := make(chan struct{})
		go p.tick(done)
		res, err := p.scan(ctx, prog)
		close(done)
		p.later(func() {
			p.cancel = nil
			if err != nil {
				p.phase = phIdle
				p.status = "扫描失败：" + err.Error()
				if errors.Is(err, context.Canceled) {
					p.status = "已取消扫描"
				}
				return
			}
			p.phase, p.res = phReady, res
		})
	}()
}

func (p *page) startClean() {
	size, n := p.selected()
	if p.phase != phReady || n == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	prog := &CleanProgress{Total: size}
	res := p.res
	p.phase, p.cancel, p.cleanProg, p.confirm = phCleaning, cancel, prog, false
	go func() {
		defer cancel()
		done := make(chan struct{})
		go p.tick(done)
		out := Clean(ctx, res.Drive, res.Clean, prog)
		stopped := ctx.Err() != nil
		close(done)
		p.later(func() {
			p.status, p.notes = cleanSummary(out, stopped), out.Notes
			p.phase = phIdle
			p.startScan() // 清理后重新扫描，列表与实际保持一致
		})
	}()
}

func cleanSummary(r CleanResult, stopped bool) string {
	parts := []string{"已释放 " + FormatSize(r.Freed)}
	if stopped {
		parts[0] = "已停止，" + parts[0]
	}
	if r.Trashed > 0 {
		parts = append(parts, FormatSize(r.Trashed)+" 安装包已移到回收站，清空回收站后释放")
	}
	if r.Skipped > 0 {
		parts = append(parts, fmt.Sprintf("%d 个文件正在使用或有变化，已跳过", r.Skipped))
	}
	return strings.Join(parts, "；")
}

// selected 返回勾选的总大小与项数。
func (p *page) selected() (size int64, n int) {
	if p.res == nil {
		return 0, 0
	}
	for _, g := range p.res.Clean {
		for _, e := range g.Entries {
			if e.On {
				size += e.Size
				n++
			}
		}
	}
	return size, n
}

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
	ui.Column(c.Key("root")).Fill().Padding(16, 20, 16, 20).Gap(12).Children(func() {
		switch p.phase {
		case phReady, phCleaning:
			p.header(c, t)
			ui.Row(c.Key("body")).Grow(1).Gap(14).AlignItems(ui.Stretch).Children(func() {
				p.cleanColumn(c, t)
				p.adviceColumn(c, t)
			})
			p.bottomBar(c, t)
		default:
			p.startView(c, t)
		}
	})
}

// startView 是开始前与扫描中的界面。
func (p *page) startView(c *ui.Context, t *ui.Theme) {
	ui.Column(c.Key("start")).Grow(1).FillWidth().Center().Gap(14).Children(func() {
		if p.phase == phScanning {
			f := p.scanProg.Fraction()
			ui.Textf(c, "正在扫描 %.0f%%", f*100).FontSize(18).Bold()
			ui.Column(c).Width(460).Gap(8).Children(func() {
				ui.Progress(c, f).FillWidth().Label("扫描进度")
				ui.Textf(c, "已看过 %d 个文件", p.scanProg.Files()).FontSize(12).TextColor(t.TextMuted)
				ui.Text(c, p.scanProg.Dir()).FontSize(11).TextColor(t.TextMuted).SingleLine().TruncateMiddle()
			})
			if ui.Button(c.Key("cancel"), "取消").Clicked() && p.cancel != nil {
				p.cancel()
			}
		} else {
			ui.Text(c, "看看 C 盘的空间被谁占了").FontSize(18).Bold()
			ui.Text(c, "先扫描，只看不动。扫描完把可以清理的列出来，由你看过后自己勾选；\n不适合代劳的，会告诉你占了多少、怎么处理。").
				FontSize(13).TextColor(t.TextMuted).Wrap().TextAlign(ui.Center)
			if ui.PrimaryButton(c.Key("scan"), "开始扫描").Clicked() {
				p.later(func() { p.status, p.notes = "", nil; p.startScan() })
			}
		}
		p.statusText(c, t)
	})
}

func (p *page) statusText(c *ui.Context, t *ui.Theme) {
	if p.status != "" {
		ui.Text(c, p.status).FontSize(12).TextColor(t.TextMuted).Wrap()
	}
	for _, n := range p.notes {
		ui.Text(c, n).FontSize(12).TextColor(t.Warning).Wrap()
	}
}

func (p *page) header(c *ui.Context, t *ui.Theme) {
	r := p.res
	ui.Column(c.Key("header")).Gap(6).Children(func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Textf(c, "%s 盘还剩 %s", r.Drive, FormatSize(r.Free)).FontSize(16).Bold()
			ui.Textf(c, "共 %s，已用 %s，其中 Windows 系统约 %s", FormatSize(r.Total), FormatSize(r.Total-r.Free), FormatSize(r.System)).FontSize(12).TextColor(t.TextMuted).Grow(1)
			if ui.Button(c.Key("rescan"), "重新扫描").Disabled(p.phase == phCleaning).Clicked() {
				p.later(func() { p.status, p.notes = "", nil; p.startScan() })
			}
		})
		ui.Progress(c, float64(r.Total-r.Free)/float64(max(r.Total, 1))).FillWidth().Label("已用空间")
		p.statusText(c, t)
	})
}

// cleanColumn 是左侧：可以清理的内容，按类别展开、逐项勾选。
func (p *page) cleanColumn(c *ui.Context, t *ui.Theme) {
	ui.Column(c.Key("clean")).Grow(1).Basis(0).Gap(8).Children(func() {
		ui.Text(c, "可以清理（勾选后才会删）").FontSize(13).Bold()
		ui.Scroll(c.Key("cleanScroll")).Grow(1).Children(func() {
			ui.Column(c).FillWidth().Gap(10).Children(func() {
				if len(p.res.Clean) == 0 {
					ui.Text(c, "没有找到可以清理的内容").FontSize(12).TextColor(t.TextMuted)
				}
				for _, g := range p.res.Clean {
					p.groupCard(c, t, g)
				}
			})
		})
	})
}

func (p *page) groupCard(c *ui.Context, t *ui.Theme, g *CleanGroup) {
	locked := p.phase == phCleaning || p.confirm
	card(c, t, "g-"+g.ID, func() {
		on := 0
		for _, e := range g.Entries {
			if e.On {
				on++
			}
		}
		state := ui.CheckOff
		if on == len(g.Entries) {
			state = ui.CheckOn
		} else if on > 0 {
			state = ui.CheckMixed
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if ui.CheckboxState(c.Key("all"), &state, g.Name).Grow(1).Disabled(locked).Changed() {
				for _, e := range g.Entries {
					e.On = state == ui.CheckOn
				}
			}
			ui.Text(c, FormatSize(g.Size())).FontSize(13).Bold().Shrink(0)
		})
		ui.Text(c, g.Note).FontSize(12).TextColor(t.TextMuted).Wrap()
		if g.Bin {
			if ui.Button(c.Key("openBin"), "打开回收站看看").Clicked() {
				openTarget("shell:RecycleBinFolder")
			}
			return
		}
		label := fmt.Sprintf("查看内容（%d 项）", len(g.Entries))
		if p.open[g.ID] {
			label = "收起"
		}
		if ui.Button(c.Key("toggle"), label).Clicked() {
			p.later(func() { p.open[g.ID] = !p.open[g.ID] })
		}
		if !p.open[g.ID] {
			return
		}
		for i, e := range g.Entries {
			if i == maxRows {
				var rest int64
				picked := 0
				for _, x := range g.Entries[i:] {
					rest += x.Size
					if x.On {
						picked++
					}
				}
				ui.Textf(c, "还有 %d 个较小的项，共 %s（已选 %d 个，随上面的总勾选一起选中或取消）", len(g.Entries)-i, FormatSize(rest), picked).
					FontSize(11).TextColor(t.TextMuted).Wrap()
				break
			}
			ui.Row(c.Key(fmt.Sprintf("e-%d", i))).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Checkbox(c, &e.On, "").Shrink(0).Disabled(locked).Label("选择 " + e.Name)
				link(c, t, e.Name, e.Path).Grow(1).Basis(0)
				ui.Text(c, e.newest.Format("2006-01-02")).FontSize(11).TextColor(t.TextMuted).Shrink(0)
				ui.Text(c, FormatSize(e.Size)).FontSize(12).Width(64).TextAlign(ui.End).Shrink(0)
			})
		}
	})
}

// adviceColumn 是右侧：需要用户自己处理的占用与操作步骤。
func (p *page) adviceColumn(c *ui.Context, t *ui.Theme) {
	ui.Column(c.Key("advice")).Width(360).Shrink(0).Gap(8).Children(func() {
		ui.Text(c, "建议自己处理").FontSize(13).Bold()
		ui.Scroll(c.Key("adviceScroll")).Grow(1).Children(func() {
			ui.Column(c).FillWidth().Gap(10).Children(func() {
				if len(p.res.Advice) == 0 {
					ui.Text(c, "没有特别占空间的内容").FontSize(12).TextColor(t.TextMuted)
				}
				for _, a := range p.res.Advice {
					p.adviceCard(c, t, a)
				}
			})
		})
	})
}

func (p *page) adviceCard(c *ui.Context, t *ui.Theme, a *Advice) {
	card(c, t, "a-"+a.ID, func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, a.Name).FontSize(13).Bold().Grow(1)
			ui.Text(c, FormatSize(a.Size)).FontSize(13).Bold().Shrink(0)
		})
		ui.Text(c, a.Note).FontSize(12).TextColor(t.TextMuted).Wrap()
		key := "advice-" + a.ID
		ui.Row(c).Gap(8).Children(func() {
			label := "怎么处理"
			if p.open[key] {
				label = "收起"
			}
			if ui.Button(c.Key("toggle"), label).Clicked() {
				p.later(func() { p.open[key] = !p.open[key] })
			}
			if a.Open != "" {
				text := "打开文件夹"
				if strings.HasPrefix(a.Open, "ms-settings:") {
					text = "打开系统设置"
				}
				if ui.Button(c.Key("open"), text).Clicked() {
					openTarget(a.Open)
				}
			}
		})
		if !p.open[key] {
			return
		}
		for i, s := range a.Steps {
			ui.Row(c.Key(fmt.Sprintf("s-%d", i))).Gap(6).Children(func() {
				ui.Textf(c, "%d.", i+1).FontSize(12).Width(16).Shrink(0)
				ui.Text(c, s).FontSize(12).Wrap().Grow(1).Basis(0)
			})
		}
		if len(a.Top) > 0 {
			ui.Text(c, "占得最多的（点击可定位）").FontSize(11).TextColor(t.TextMuted)
		}
		for i, f := range a.Top {
			ui.Row(c.Key(fmt.Sprintf("f-%d", i))).Gap(8).AlignItems(ui.Center).Children(func() {
				link(c, t, filepath.Base(f.Path), f.Path).Grow(1).Basis(0)
				ui.Text(c, FormatSize(f.Size)).FontSize(12).Shrink(0)
			})
		}
	})
}

func (p *page) bottomBar(c *ui.Context, t *ui.Theme) {
	size, n := p.selected()
	ui.Row(c.Key("bottom")).Gap(10).AlignItems(ui.Center).Children(func() {
		switch {
		case p.phase == phCleaning:
			f := float64(p.cleanProg.Done.Load()) / float64(max(p.cleanProg.Total, 1))
			ui.Textf(c, "正在清理 %.0f%%", min(f, 1)*100).FontSize(13).Shrink(0)
			ui.Progress(c, min(f, 1)).Grow(1).Label("清理进度")
			if ui.Button(c.Key("stop"), "停止").Clicked() && p.cancel != nil {
				p.cancel()
			}
		case p.confirm:
			ui.Text(c, p.confirmText()).FontSize(12).TextColor(t.Danger).Wrap().Grow(1).Basis(0)
			if ui.Button(c.Key("no"), "再看看").Clicked() {
				p.later(func() { p.confirm = false })
			}
			if ui.PrimaryButton(c.Key("yes"), "确认清理").Clicked() {
				p.later(p.startClean)
			}
		default:
			label := "还没有勾选"
			if n > 0 {
				label = fmt.Sprintf("已选 %d 项，共 %s", n, FormatSize(size))
			}
			ui.Text(c, label).FontSize(13).TextColor(t.TextMuted).Grow(1)
			if ui.PrimaryButton(c.Key("doClean"), "清理所选").Disabled(n == 0).Clicked() {
				p.later(func() { p.confirm = true })
			}
		}
	})
}

// confirmText 说清楚哪些会永久删除、哪些还能找回。
func (p *page) confirmText() string {
	var gone, trash []string
	for _, g := range p.res.Clean {
		var size int64
		for _, e := range g.Entries {
			if e.On {
				size += e.Size
			}
		}
		if size == 0 {
			continue
		}
		s := g.Name + " " + FormatSize(size)
		if g.ToTrash {
			trash = append(trash, s)
		} else {
			gone = append(gone, s)
		}
	}
	var parts []string
	if len(gone) > 0 {
		parts = append(parts, "将永久删除，无法恢复："+strings.Join(gone, "、"))
	}
	if len(trash) > 0 {
		parts = append(parts, "将移到回收站："+strings.Join(trash, "、"))
	}
	return strings.Join(parts, "。") + "。"
}

// link 是可点击的文件名：在资源管理器里定位。
func link(c *ui.Context, t *ui.Theme, name, path string) ui.Element {
	box := ui.Column(c.Key("link")).Tooltip(path)
	color := t.Text
	if box.Hovered() {
		color = t.Accent
	}
	box.Children(func() { ui.Text(c, name).FontSize(12).TextColor(color).SingleLine().TruncateMiddle() })
	if box.Clicked() {
		revealFile(path)
	}
	return box
}

// card 是带边框的分组卡片。
func card(c *ui.Context, t *ui.Theme, key string, body func()) {
	ui.Column(c.Key(key)).Padding(12).Gap(8).Radius(10).Border(1, t.Border).Background(t.Surface).AlignItems(ui.Stretch).Children(body)
}
