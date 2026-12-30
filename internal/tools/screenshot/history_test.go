package screenshot

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func solid(w, h int, c uint8) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c, c, c, 255
	}
	return img
}

func TestHistoryAddRemove(t *testing.T) {
	dir := t.TempDir()
	h := openHistory(dir)
	if len(h.list()) != 0 {
		t.Fatal("新历史应为空")
	}
	a, err := h.add(solid(10, 20, 1), kindShot)
	if err != nil {
		t.Fatal(err)
	}
	b, err := h.add(solid(30, 40, 2), kindLong) // 与前一张同一秒：ID 要另取
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == b.ID {
		t.Fatalf("同一秒的两张 ID 撞了：%q", a.ID)
	}
	list := h.list()
	if len(list) != 2 || list[0].ID != b.ID || list[1].ID != a.ID {
		t.Fatalf("应为新的在前：%+v", list)
	}
	if a.W != 10 || a.H != 20 || a.Kind != kindShot || b.Kind != kindLong {
		t.Fatalf("条目信息：%+v %+v", a, b)
	}
	img, err := h.image(b)
	if err != nil || img.Bounds() != image.Rect(0, 0, 30, 40) || img.Pix[0] != 2 {
		t.Fatalf("读回的图：%v %v", img.Bounds(), err)
	}
	if err := h.saveShapes(a.ID, []shape{{Kind: shapeArrow, Color: "#FF3B30"}}); err != nil {
		t.Fatal(err)
	}
	if s := h.loadShapes(a.ID); len(s) != 1 || s[0].Kind != shapeArrow {
		t.Fatalf("标注没存住：%+v", s)
	}
	if s := h.loadShapes(b.ID); len(s) != 0 {
		t.Fatalf("没有标注的图应返回空：%+v", s)
	}

	// 重新打开：清单还在，图片与标注都在
	h2 := openHistory(dir)
	if list := h2.list(); len(list) != 2 || list[0].ID != b.ID {
		t.Fatalf("重开后清单：%+v", list)
	}
	h2.remove(a.ID)
	if _, err := os.Stat(h.imagePath(a.ID)); !os.IsNotExist(err) {
		t.Fatal("删除后图片文件应不在")
	}
	if _, err := os.Stat(h.shapesPath(a.ID)); !os.IsNotExist(err) {
		t.Fatal("删除后标注文件应不在")
	}
	if list := h2.list(); len(list) != 1 || list[0].ID != b.ID {
		t.Fatalf("删除后清单：%+v", list)
	}
}

func TestHistoryLimit(t *testing.T) {
	h := openHistory(t.TempDir())
	for i := 0; i < historyLimit+3; i++ {
		if _, err := h.add(solid(2, 2, uint8(i)), kindShot); err != nil {
			t.Fatal(err)
		}
	}
	list := h.list()
	if len(list) != historyLimit {
		t.Fatalf("应只留 %d 张，实际 %d", historyLimit, len(list))
	}
	files, _ := filepath.Glob(filepath.Join(h.dir, shotPrefix+"*.png"))
	if len(files) != historyLimit {
		t.Fatalf("被淘汰的图片文件应删掉，现有 %d 个", len(files))
	}
}

// 清单里的图已经不在的条目跳过；不在清单里的图片文件清掉。
func TestHistoryLoadCleans(t *testing.T) {
	dir := t.TempDir()
	orphan := filepath.Join(dir, shotPrefix+"orphan.png")
	if err := os.WriteFile(orphan, testPNG(t, solid(3, 3, 9)), 0o644); err != nil {
		t.Fatal(err)
	}
	h := openHistory(dir)
	e1, err := h.add(solid(4, 4, 1), kindShot)
	if err != nil {
		t.Fatal(err)
	}
	e2, err := h.add(solid(5, 5, 2), kindShot)
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(h.imagePath(e2.ID)) // e2 的图丢了
	h = openHistory(dir)
	list := h.list()
	if len(list) != 1 || list[0].ID != e1.ID {
		t.Fatalf("应只剩图还在的 e1：%+v", list)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatal("不在清单里的图片应被清掉")
	}
}

func testPNG(tb testing.TB, img image.Image) []byte {
	tb.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}
