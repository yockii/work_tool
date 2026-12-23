package scanner

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/image/bmp"
)

func sampleBMP(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	img.Set(3, 5, color.RGBA{200, 0, 0, 255})
	var b bytes.Buffer
	if err := bmp.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// 进纸器扫描时文件头里的高度可能是 0，要按数据量补上。
func TestDecodeBMPUnknownHeight(t *testing.T) {
	data := sampleBMP(t, 31, 20)
	binary.LittleEndian.PutUint32(data[22:], 0)
	img, err := decodeBMP(data)
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 31 || b.Dy() != 20 {
		t.Errorf("尺寸 = %v", b)
	}
	if r, g, _, _ := img.At(3, 5).RGBA(); r>>8 != 200 || g != 0 {
		t.Error("内容不对")
	}
	if _, err := decodeBMP([]byte("not a bitmap")); err == nil {
		t.Error("不是 BMP 应报错")
	}
}

// 多页传输：每页一次；扫完最后一张后报「没纸」是正常结束；取消时交出已扫的页。
func TestCallbackPages(t *testing.T) {
	run := func(ctx context.Context, pages int, endOfStream bool, result error) (got int, err error) {
		dir := t.TempDir()
		c := newCallback(ctx, dir, 300, Events{Page: func(p Page) error { got++; return nil }})
		for i := range pages {
			var out *obj
			if r := c.onNextStream(&out); r != 0 || out == nil {
				t.Fatalf("取写入流失败 %x", r)
			}
			out.release()
			if err := os.WriteFile(filepath.Join(dir, []string{"0001.bmp", "0002.bmp", "0003.bmp"}[i]), sampleBMP(t, 20, 30), 0o644); err != nil {
				t.Fatal(err)
			}
			if endOfStream {
				c.onTransfer(&transferParams{message: msgEndOfStream})
			}
		}
		return got, c.finish(result)
	}
	for _, eos := range []bool{true, false} {
		if n, err := run(context.Background(), 3, eos, hresult(errPaperEmpty)); n != 3 || err != nil {
			t.Errorf("eos=%v: %d 页 %v", eos, n, err)
		}
	}
	if _, err := run(context.Background(), 0, true, hresult(errPaperEmpty)); !errors.Is(err, ErrNoPaper) {
		t.Errorf("没纸: %v", err)
	}
	if n, err := run(context.Background(), 1, true, hresult(errPaperJam)); n != 1 || err == nil {
		t.Errorf("卡纸: %d %v", n, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := newCallback(ctx, t.TempDir(), 300, Events{})
	var out *obj
	if r := c.onNextStream(&out); r != stopResult {
		t.Errorf("取消后应停止: %x", r)
	}
	if err := c.finish(nil); !errors.Is(err, context.Canceled) {
		t.Errorf("取消: %v", err)
	}
}
