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
	"github.com/yockii/work_tool/internal/ghfetch"
	"github.com/yockii/work_tool/internal/registry"
	_ "github.com/yockii/work_tool/internal/tools/batchprint"   // 注册：批量打印
	_ "github.com/yockii/work_tool/internal/tools/diskclean"    // 注册：C 盘清理（仅 Windows）
	_ "github.com/yockii/work_tool/internal/tools/img2pdf"      // 注册：图片转 PDF
	_ "github.com/yockii/work_tool/internal/tools/invoiceprint" // 注册：发票打印
	_ "github.com/yockii/work_tool/internal/tools/qrcode"       // 注册：二维码
)

//go:embed assets/icon.png
var iconPNG []byte

func main() {
	// 更新通道走“直连优先、镜像兜底”的传输层（详见 internal/ghfetch）
	mygo.Updater.SetHTTPClient(&http.Client{Transport: &ghfetch.Transport{}})

	syncSkills()                 // 物化 skills/<工具>/SKILL.md 到 exe 旁（内容无变化则跳过）
	app.MaterializeMCP(exeDir()) // 物化内置的 work-tool-mcp.exe（同目录）

	if len(os.Args) > 1 { // CLI 子命令（GUI 子系统下输出需重定向才可见，退出码与产物始终有效）
		if err := runToolCLI(os.Args[1:]); err != nil {
			log.Fatal(err)
		}
		return
	}

	// 无参数：启动图形界面（主窗口为工具启动器）
	mygo.App.WhenReady(func() {
		a := app.New()
		a.SetIcon(iconPNG)
		w := mygo.NewWindow(mygo.WindowOptions{
			Title:     buildinfo.Name,
			Width:     960,
			Height:    640,
			MinWidth:  760,
			MinHeight: 520,
			StateKey:  "main", // 记住窗口位置与大小
			Frameless: true,   // 自绘标题栏（品牌 + 设置/最小化/关闭）
			Vibrancy:  appearance.WindowVibrancy(),
			Content:   ui.View(a.View),
		})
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
	fmt.Println("用法:")
	fmt.Println("  work_tool.exe            启动图形界面")
	for _, t := range registry.All() {
		for _, cmd := range t.CLI {
			fmt.Println("  work_tool.exe", cmd.Usage)
		}
	}
	fmt.Println("  work_tool.exe version    显示版本")
}

// syncSkills 物化 skills 到 exe 旁（安装目录），供 Agent 扫描发现。
func syncSkills() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	dir := filepath.Join(filepath.Dir(exe), "skills")
	if err := registry.SyncSkills(dir, buildinfo.Name, buildinfo.Version); err != nil {
		log.Println("skills 同步失败:", err)
	}
}

// exeDir 返回可执行文件所在目录（安装目录）。
func exeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Dir(exe)
}
