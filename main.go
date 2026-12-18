// 办公小工具箱：常用办公小工具的集合。主窗口是工具入口，
// 每个工具在独立窗口里完成自己的事情。
package main

import (
	_ "embed"
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/app"
	_ "github.com/yockii/work_tool/internal/tools/img2pdf" // 注册：图片转 PDF
)

//go:embed assets/icon.png
var iconPNG []byte

func main() {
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
