package screenshot

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// history 保管截过的图：原图存在缓存目录，清单记着时间、尺寸与种类，
// 标注另存在同名前缀的 .shapes.json 里。最多留 historyLimit 张，超出删最旧的。
type history struct {
	mu    sync.Mutex
	dir   string
	items []entry // 新的在前
}

// entry 是历史上的一张图；ID 也是文件名（不含扩展名）。
type entry struct {
	ID   string    `json:"id"`
	Time time.Time `json:"time"`
	W    int       `json:"w"`
	H    int       `json:"h"`
	Kind string    `json:"kind"` // 截图 / 长截图
}

const (
	historyLimit = 200
	kindShot     = "截图"
	kindLong     = "长截图"
	shotPrefix   = "shot-"
)

func openHistory(dir string) *history {
	if dir == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			base = os.TempDir()
		}
		dir = filepath.Join(base, "work_tool", "screenshots")
	}
	h := &history{dir: dir}
	h.load()
	return h
}

// load 读出清单；图已经不在的条目跳过，没进清单的图（写到一半没记上）清掉。
func (h *history) load() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.items = nil
	if data, err := os.ReadFile(h.index()); err == nil {
		var all []entry
		if json.Unmarshal(data, &all) == nil {
			for _, e := range all {
				if e.ID == filepath.Base(e.ID) {
					if _, err := os.Stat(h.imagePath(e.ID)); err == nil {
						h.items = append(h.items, e)
					}
				}
			}
		}
	}
	known := map[string]bool{}
	for _, e := range h.items {
		known[e.ID] = true
	}
	for _, pattern := range []string{shotPrefix + "*.png", shotPrefix + "*.shapes.json"} {
		files, _ := filepath.Glob(filepath.Join(h.dir, pattern))
		for _, f := range files {
			id := strings.TrimSuffix(strings.TrimSuffix(filepath.Base(f), ".shapes.json"), ".png")
			if !known[id] {
				os.Remove(f)
			}
		}
	}
}

func (h *history) index() string { return filepath.Join(h.dir, "history.json") }

func (h *history) imagePath(id string) string { return filepath.Join(h.dir, id+".png") }

func (h *history) shapesPath(id string) string {
	return filepath.Join(h.dir, id+".shapes.json")
}

// list 返回历史的副本，新的在前。
func (h *history) list() []entry {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]entry(nil), h.items...)
}

// add 把一张图存进历史并返回它的条目。
func (h *history) add(img *image.RGBA, kind string) (entry, error) {
	if err := os.MkdirAll(h.dir, 0o755); err != nil {
		return entry{}, err
	}
	now := time.Now()
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return entry{}, err
	}
	e := entry{Time: now, W: img.Rect.Dx(), H: img.Rect.Dy(), Kind: kind}
	h.mu.Lock()
	defer h.mu.Unlock()
	base := shotPrefix + now.Format("20060102-150405")
	e.ID = base
	for n := 2; h.has(e.ID); n++ {
		e.ID = base + "-" + strconv.Itoa(n)
	}
	if err := os.WriteFile(h.imagePath(e.ID), buf.Bytes(), 0o644); err != nil {
		return entry{}, err
	}
	h.items = append([]entry{e}, h.items...)
	for len(h.items) > historyLimit {
		last := h.items[len(h.items)-1]
		os.Remove(h.imagePath(last.ID))
		os.Remove(h.shapesPath(last.ID))
		h.items = h.items[:len(h.items)-1]
	}
	h.store()
	return e, nil
}

// has 判断这个 ID 是否已被占用（在清单里，或图片文件已经存在）。
func (h *history) has(id string) bool {
	if slices.ContainsFunc(h.items, func(e entry) bool { return e.ID == id }) {
		return true
	}
	_, err := os.Stat(h.imagePath(id))
	return err == nil
}

// store 写清单；调用方持锁。
func (h *history) store() {
	if data, err := json.Marshal(h.items); err == nil {
		_ = os.WriteFile(h.index(), data, 0o644)
	}
}

// remove 删掉一张图连同它的标注。
func (h *history) remove(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.items = slices.DeleteFunc(h.items, func(e entry) bool { return e.ID == id })
	os.Remove(h.imagePath(id))
	os.Remove(h.shapesPath(id))
	h.store()
}

// image 读出一张图的原图。
func (h *history) image(e entry) (*image.RGBA, error) {
	data, err := os.ReadFile(h.imagePath(e.ID))
	if err != nil {
		return nil, err
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return toRGBA(img), nil
}

// saveShapes 存一张图的标注。
func (h *history) saveShapes(id string, shapes []shape) error {
	return saveShapes(h.shapesPath(id), shapes)
}

// loadShapes 读一张图的标注；没有或读不出都算没有标注。
func (h *history) loadShapes(id string) []shape {
	s, _ := loadShapes(h.shapesPath(id))
	return s
}

func toRGBA(img image.Image) *image.RGBA {
	if rgba, ok := img.(*image.RGBA); ok && rgba.Stride == rgba.Rect.Dx()*4 {
		return rgba
	}
	out := image.NewRGBA(image.Rect(0, 0, img.Bounds().Dx(), img.Bounds().Dy()))
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			out.Set(x-b.Min.X, y-b.Min.Y, img.At(x, y))
		}
	}
	return out
}
