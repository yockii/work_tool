// genicon 把 assets/icon.svg 渲染成多尺寸 Windows ICO 与 README/运行时用的 PNG。
// 在仓库根目录执行：go run ./cmd/genicon
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image/color"
	"image/png"
	"os"

	"github.com/egoist/mygo/ui"
)

// ICO 内嵌的尺寸集合（256 的宽高在 ICONDIR 里记作 0）。
var sizes = []int{16, 24, 32, 48, 64, 128, 256}

// iconDir 是 ICO 文件头（6 字节）。
type iconDir struct {
	Reserved, Type, Count uint16
}

// iconEntry 是单个图像的目录项（16 字节，字段布局无填充）。
type iconEntry struct {
	W, H, Colors, Reserved uint8
	Planes, BitCount       uint16
	Size, Offset           uint32
}

func main() {
	data, err := os.ReadFile("assets/icon.svg")
	if err != nil {
		panic(err)
	}
	svg := ui.MustParseSVG(data)

	// 各尺寸渲染为 PNG blob
	blobs := make([][]byte, len(sizes))
	for i, s := range sizes {
		img := svg.Image(s, s, color.Black) // 图标不使用 currentColor，该参数不参与
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			panic(err)
		}
		blobs[i] = b.Bytes()
	}

	// 手写 ICO（Vista+ 支持 PNG 作为目录项数据）
	var ico bytes.Buffer
	if err := binary.Write(&ico, binary.LittleEndian,
		iconDir{Reserved: 0, Type: 1, Count: uint16(len(sizes))}); err != nil {
		panic(err)
	}
	offset := uint32(6 + 16*len(sizes))
	for i, s := range sizes {
		dim := uint8(s)
		if s == 256 {
			dim = 0
		}
		entry := iconEntry{
			W: dim, H: dim,
			Planes: 1, BitCount: 32,
			Size: uint32(len(blobs[i])), Offset: offset,
		}
		if err := binary.Write(&ico, binary.LittleEndian, entry); err != nil {
			panic(err)
		}
		offset += uint32(len(blobs[i]))
	}
	for _, b := range blobs {
		ico.Write(b)
	}
	if err := os.WriteFile("assets/icon.ico", ico.Bytes(), 0o644); err != nil {
		panic(err)
	}

	// 256 单图 PNG：README 与窗口运行时图标共用
	img := svg.Image(256, 256, color.Black)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		panic(err)
	}
	if err := os.WriteFile("assets/icon.png", b.Bytes(), 0o644); err != nil {
		panic(err)
	}
	fmt.Println("已生成 assets/icon.ico（16-256 七档）与 assets/icon.png（256）")
}
