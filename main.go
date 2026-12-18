// 办公小工具箱：常用办公小工具的集合。主窗口是工具入口，
// 每个工具在独立窗口里完成自己的事情。
package main

import (
	_ "embed"
	"log"
	"net/http"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/app"
	"github.com/yockii/work_tool/internal/ghfetch"
	_ "github.com/yockii/work_tool/internal/tools/img2pdf" // 注册：图片转 PDF
)

//go:embed assets/icon.png
var iconPNG []byte

func main() {
	// 更新通道走“直连优先、镜像兜底”的传输层（详见 internal/ghfetch）
	mygo.Updater.SetHTTPClient(&http.Client{Transport: &ghfetch.Transport{}})
	mygo.App.WhenReady(func() {
		a := app.New()
		a.SetIcon(iconPNG)
		w := mygo.NewWindow(mygo.WindowOptions{
			Title:     "办公小工具箱",
			Width:     960,
			Height:    640,
			MinWidth:  760,
			MinHeight: 520,
			StateKey:  "main", // 记住窗口位置与大小
			Content:   ui.View(a.View),
		})
		a.SetLauncher(w)
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
