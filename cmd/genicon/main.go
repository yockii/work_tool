// genicon 把 assets/icon.svg 渲染成应用图标 PNG：
// icon.png（256，README 与窗口运行时图标）与 icon-1024.png（mygo build 的源图标）。
// 在仓库根目录执行：go run ./cmd/genicon
package main

import (
	"bytes"
	"fmt"
	"image/color"
	"image/png"
	"os"

	"github.com/egoist/mygo/ui"
)

func main() {
	data, err := os.ReadFile("assets/icon.svg")
	if err != nil {
		panic(err)
	}
	svg := ui.MustParseSVG(data)

	for _, size := range []int{256, 1024} {
		name := fmt.Sprintf("assets/icon-%d.png", size)
		if size == 256 {
			name = "assets/icon.png"
		}
		img := svg.Image(size, size, color.Black) // 图标不使用 currentColor，该参数不参与
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			panic(err)
		}
		if err := os.WriteFile(name, b.Bytes(), 0o644); err != nil {
			panic(err)
		}
		fmt.Println("已生成", name)
	}
}
