package scan

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// session 保管界面上还没保存的页：存在缓存目录里，误关窗口或程序退出后再打开还在。
type session struct{ dir string }

// savedPage 是会话文件里的一页。
type savedPage struct {
	File  string `json:"file"`
	DPI   int    `json:"dpi"`
	Rot   int    `json:"rot"`
	Blank bool   `json:"blank"`
}

func openSession() session {
	base, err := os.UserCacheDir()
	if err != nil {
		base = os.TempDir()
	}
	return session{filepath.Join(base, "work_tool", "scan-pages")}
}

func (s session) index() string { return filepath.Join(s.dir, "pages.json") }

// load 读出上次留下的页（图片已不在的跳过）。
func (s session) load() (pages []savedPage) {
	data, err := os.ReadFile(s.index())
	if err != nil {
		s.clear() // 没有清单：剩下的图片都是已保存或已放弃的
		return nil
	}
	var all []savedPage
	if json.Unmarshal(data, &all) != nil {
		return nil
	}
	for _, p := range all {
		if p.File != filepath.Base(p.File) {
			continue
		}
		if _, err := os.Stat(filepath.Join(s.dir, p.File)); err == nil {
			pages = append(pages, p)
		}
	}
	return pages
}

// store 记下当前的页；没有页时连同图片一起清掉。
func (s session) store(pages []savedPage) {
	if len(pages) == 0 {
		s.clear()
		return
	}
	if data, err := json.Marshal(pages); err == nil {
		_ = os.WriteFile(s.index(), data, 0o644)
	}
}

// forget 不再记着这些页（图片还在，当前窗口仍可继续用），下次打开时清掉。
func (s session) forget() { os.Remove(s.index()) }

func (s session) clear() {
	files, _ := filepath.Glob(filepath.Join(s.dir, "page-*.png"))
	for _, f := range files {
		os.Remove(f)
	}
	os.Remove(s.index())
}

// write 存下新扫描的一页，返回文件名。
func (s session) write(data []byte) (string, error) {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(s.dir, "page-*.png")
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return filepath.Base(f.Name()), nil
}
