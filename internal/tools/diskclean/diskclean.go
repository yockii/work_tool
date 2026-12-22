//go:build windows

package diskclean

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/registry"
)

var iconTool = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M22 12H2"/><path d="M5.45 5.11 2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z"/><path d="M6 16h.01"/><path d="M10 16h.01"/></svg>`))

//go:embed skill.md
var skillMarkdown string

func init() {
	registry.Register(registry.Tool{
		Meta: registry.Meta{
			ID:     "diskclean",
			Name:   "C 盘清理",
			Desc:   "看清空间被谁占了，自己勾选要清理的，其余给出操作步骤",
			Accent: ui.Hex("#22C55E"),
			Order:  50,
			Icon:   iconTool,
		},
		NewPage: func() registry.Page { return newPage() },
		SkillMD: skillMarkdown,
		CLI: []registry.CLICommand{{
			Name:  "disk-scan",
			Usage: "disk-scan    只读扫描系统盘，列出可清理项与建议（不删除任何文件）",
			Run:   runDiskScanCLI,
		}},
	})
}

func runDiskScanCLI(args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("disk-scan 没有参数；清理请在图形界面里勾选")
	}
	prog := &Progress{}
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Second):
				fmt.Fprintf(os.Stderr, "扫描中 %.0f%%…\n", prog.Fraction()*100)
			}
		}
	}()
	res, err := Scan(context.Background(), prog)
	close(stop)
	if err != nil {
		return err
	}
	fmt.Printf("%s 盘共 %s，可用 %s；扫描 %d 个文件，用时 %v，%d 个文件夹无权限读取\n", res.Drive,
		FormatSize(res.Total), FormatSize(res.Free), res.Files, res.Elapsed.Round(time.Second/10), res.Denied)
	fmt.Printf("Windows 系统与虚拟内存等约 %s\n", FormatSize(res.System))
	fmt.Println("\n可以清理（需在图形界面里勾选）：")
	for _, g := range res.Clean {
		fmt.Printf("- %s：%s，%d 项\n", g.Name, FormatSize(g.Size()), len(g.Entries))
		for i, e := range g.Entries {
			if i == 5 {
				fmt.Printf("    …其余 %d 项\n", len(g.Entries)-i)
				break
			}
			fmt.Printf("    %s  %s\n", FormatSize(e.Size), e.Name)
		}
	}
	fmt.Println("\n建议自己处理：")
	for _, a := range res.Advice {
		fmt.Printf("- %s：%s。%s\n", a.Name, FormatSize(a.Size), a.Note)
		for i, s := range a.Steps {
			fmt.Printf("    %d. %s\n", i+1, s)
		}
		for _, f := range a.Top {
			fmt.Printf("    · %s  %s\n", FormatSize(f.Size), f.Path)
		}
	}
	return nil
}
