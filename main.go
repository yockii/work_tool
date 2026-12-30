// 办公小工具箱：常用办公小工具的集合。
//
// 单个 exe，多种入口：
//
//	work_tool.exe            启动图形界面（主窗口为工具入口，每个工具独立窗口）
//	work_tool.exe convert …  各工具的 CLI 子命令（与 GUI/MCP 同一管线）
//
// 另有 work-tool-mcp.exe（MCP 服务端，控制台子系统）——见 cmd/work-tool-mcp。
// 启动时自动把全部工具的 SKILL.md 物化到 exe 旁的 skills/ 目录：
// 用户对 Agent 说「我装了个工具在 xxx」时，Agent 扫描该目录即可发现并接入。
package main

import (
	_ "embed"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/app"
	"github.com/yockii/work_tool/internal/appearance"
	"github.com/yockii/work_tool/internal/buildinfo"
	"github.com/yockii/work_tool/internal/chrome"
	"github.com/yockii/work_tool/internal/ghfetch"
	"github.com/yockii/work_tool/internal/registry"
	_ "github.com/yockii/work_tool/internal/tools/batchprint"   // 注册：批量打印
	_ "github.com/yockii/work_tool/internal/tools/diskclean"    // 注册：C 盘清理（仅 Windows）
	_ "github.com/yockii/work_tool/internal/tools/docformat"    // 注册：公文排版
	_ "github.com/yockii/work_tool/internal/tools/img2pdf"      // 注册：图片转 PDF
	_ "github.com/yockii/work_tool/internal/tools/invoiceprint" // 注册：发票打印
	_ "github.com/yockii/work_tool/internal/tools/qrcode"       // 注册：二维码
	_ "github.com/yockii/work_tool/internal/tools/scan"         // 注册：扫描（仅 Windows）
	_ "github.com/yockii/work_tool/internal/tools/screenshot"   // 注册：截图（仅 Windows）
)

//go:embed assets/icon.png
var iconPNG []byte

func main() {
	// 更新通道走“直连优先、镜像兜底”的传输层（详见 internal/ghfetch）
	mygo.Updater.SetHTTPClient(&http.Client{Transport: &ghfetch.Transport{}})

	dir := app.AgentDir()
	syncSkills(dir)         // 物化 skills/<工具>/SKILL.md（内容无变化则跳过）
	app.MaterializeMCP(dir) // 物化内置的 work-tool-mcp.exe（同目录）

	if len(os.Args) > 1 { // CLI 子命令（GUI 子系统下输出需重定向才可见，退出码与产物始终有效）
		if err := runToolCLI(os.Args[1:]); err != nil {
			log.Fatal(err)
		}
		return
	}

	app.SetupLanguage()

	// 无参数：启动图形界面（主窗口为工具启动器）
	mygo.App.WhenReady(func() {
		a := app.New()
		a.SetIcon(iconPNG)
		w := mygo.NewWindow(chrome.Frame(mygo.WindowOptions{
			Title:     buildinfo.Name,
			Width:     960,
			Height:    640,
			MinWidth:  760,
			MinHeight: 520,
			StateKey:  "main", // 记住窗口位置与大小
			Vibrancy:  appearance.WindowVibrancy(),
			Content:   ui.View(a.View),
		}, app.LauncherBarHeight)) // 自绘标题栏（品牌 + 设置/最小化/关闭）
		appearance.Track(w)
		a.SetLauncher(w)
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

// runToolCLI 把子命令交给各工具注册的 CLI（未知子命令打印用法）。
func runToolCLI(args []string) error {
	switch args[0] {
	case "version":
		fmt.Println(buildinfo.Name, buildinfo.Version)
		return nil
	case "help", "-h", "--help":
		usage()
		return nil
	}
	for _, t := range registry.All() {
		for _, cmd := range t.CLI {
			if cmd.Name == args[0] {
				if err := cmd.Run(args[1:]); err != nil {
					return err
				}
				return nil
			}
		}
	}
	usage()
	return fmt.Errorf("未知子命令 %q", args[0])
}

func usage() {
	fmt.Println(buildinfo.Name, buildinfo.Version)
	cli := registry.CLIName(app.AgentDir())
	fmt.Println("用法:")
	fmt.Println(" ", cli, "           启动图形界面")
	for _, t := range registry.All() {
		for _, cmd := range t.CLI {
			fmt.Println(" ", cli, cmd.Usage)
		}
	}
	fmt.Println(" ", cli, "version    显示版本")
}

// syncSkills 物化 skills 到 dir 下，供 Agent 扫描发现。
func syncSkills(dir string) {
	if err := registry.SyncSkills(filepath.Join(dir, "skills"), buildinfo.Name, buildinfo.Version); err != nil {
		log.Println("skills 同步失败:", err)
	}
}
