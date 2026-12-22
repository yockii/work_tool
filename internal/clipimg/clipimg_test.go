package clipimg

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 复制的文件优先，原样返回，不落临时文件。
func TestResolveFiles(t *testing.T) {
	dir := t.TempDir()
	got, err := Resolve([]string{`C:\a.png`, `C:\b.jpg`}, []byte("png"), dir, time.Now())
	if err != nil || len(got) != 2 || got[0] != `C:\a.png` {
		t.Fatalf("got %v, %v", got, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("不应写临时文件: %v", entries)
	}
}

// 图片数据存成临时 PNG；同一秒内多次粘贴不覆盖。
func TestResolveImage(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 21, 15, 4, 5, 0, time.Local)
	a, err := Resolve(nil, []byte("one"), dir, now)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Resolve(nil, []byte("two"), dir, now)
	if err != nil {
		t.Fatal(err)
	}
	if a[0] == b[0] {
		t.Fatalf("同一秒两次粘贴路径相同: %s", a[0])
	}
	if filepath.Base(a[0]) != "剪贴板图片-20261221-150405.png" {
		t.Fatalf("文件名 = %s", filepath.Base(a[0]))
	}
	if data, _ := os.ReadFile(b[0]); string(data) != "two" {
		t.Fatalf("内容 = %q", data)
	}
}

// 剪贴板为空 → ErrEmpty。
func TestResolveEmpty(t *testing.T) {
	if _, err := Resolve(nil, nil, t.TempDir(), time.Now()); !errors.Is(err, ErrEmpty) {
		t.Fatalf("err = %v", err)
	}
}

// 过期的旧粘贴图片会被清理，近期的和别的文件保留。
func TestResolveCleansOld(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	old := filepath.Join(dir, "剪贴板图片-old.png")
	recent := filepath.Join(dir, "剪贴板图片-recent.png")
	other := filepath.Join(dir, "keep.txt")
	for _, p := range []string{old, recent, other} {
		os.WriteFile(p, []byte("x"), 0o644)
	}
	os.Chtimes(old, now.Add(-8*24*time.Hour), now.Add(-8*24*time.Hour))
	os.Chtimes(other, now.Add(-30*24*time.Hour), now.Add(-30*24*time.Hour))

	if _, err := Resolve(nil, []byte("new"), dir, now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("过期粘贴图片未清理")
	}
	for _, p := range []string{recent, other} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("不该删除 %s", filepath.Base(p))
		}
	}
}
