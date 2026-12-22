//go:build windows

package diskclean

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// File 是扫描到的一个文件；清理时据此核对它没有变化。
type File struct {
	Path string
	Size int64
	Mod  time.Time
}

// Entry 是清理列表里可单独勾选的一项（一个文件，或一个文件夹连同其内容）。
type Entry struct {
	Name  string
	Path  string
	Size  int64
	Files []File
	On    bool // 用户勾选；扫描后一律为 false

	newest time.Time
}

// split 决定一个清理目录下的内容怎样拆成 Entry。
type split int

const (
	splitChild split = iota // 目录下每个直接子项一项
	splitRoot               // 整个目录一项
	splitFile               // 每个文件一项
)

// CleanGroup 是一类可以清理的内容。
type CleanGroup struct {
	ID, Name string
	Note     string // 是什么、删了有什么影响
	Entries  []*Entry
	ToTrash  bool     // 移到回收站而不是直接删除
	Procs    []string // 这些程序运行时不清理（缓存正在使用）
	Bin      bool     // 回收站本身

	minAge time.Duration          // 整项都早于这个时间才列出
	accept func(name string) bool // 只收这些文件；nil=全部
	byPath map[string]*Entry
}

// Size 是这一类的总大小。
func (g *CleanGroup) Size() (n int64) {
	for _, e := range g.Entries {
		n += e.Size
	}
	return n
}

// Advice 是一条需要用户自己处理的建议。
type Advice struct {
	ID, Name string
	Size     int64
	Note     string
	Steps    []string
	Open     string // 「打开」按钮的目标：文件夹或 ms-settings: 地址
	Top      []File // 其中最大的几个文件

	min int64 // 小于这个大小不列出
}

// Result 是一次扫描的结果。
type Result struct {
	Drive       string // 如 C:
	Total, Free int64
	System      int64 // Windows 目录与盘根的系统文件
	Files       int64
	Denied      int64 // 没有权限读取的文件夹数
	Clean       []*CleanGroup
	Advice      []*Advice
	Elapsed     time.Duration
}

// Progress 是扫描进度，可在扫描过程中从其它协程读取。
type Progress struct {
	used         int64
	bytes, files atomic.Int64
	dir          atomic.Pointer[string]
}

// Fraction 是已扫描的字节占已用空间的比例（完成前不超过 0.99）。
func (p *Progress) Fraction() float64 {
	if p.used <= 0 {
		return 0
	}
	return min(float64(p.bytes.Load())/float64(p.used), 0.99)
}

func (p *Progress) Files() int64 { return p.files.Load() }

func (p *Progress) Dir() string {
	if s := p.dir.Load(); s != nil {
		return *s
	}
	return ""
}

// rule 是一个目录的归类；子目录沿用，除非另有规则。
type rule struct {
	clean  *CleanGroup
	root   string
	split  split
	advice *Advice
	noBig  bool // 其中的大文件不进「大文件」建议（系统与软件目录）
	system bool // 计入系统占用
}

const (
	bigFileMin = 300 << 20
	bigFileMax = 15
	topFiles   = 3
)

type scanner struct {
	ctx    context.Context
	prog   *Progress
	marks  map[string]*rule // 小写路径 → 规则
	names  map[string]*rule // 小写文件夹名 → 规则（聊天软件的数据目录可以改位置，按名字认）
	sem    chan struct{}
	wg     sync.WaitGroup
	denied atomic.Int64

	mu     sync.Mutex
	big    []File
	system int64
	home   string           // 用户目录
	others map[string]int64 // 没有归类的文件夹 → 大小
}

func newScanner(ctx context.Context, prog *Progress) *scanner {
	return &scanner{ctx: ctx, prog: prog, marks: map[string]*rule{}, names: map[string]*rule{}, others: map[string]int64{},
		sem: make(chan struct{}, max(runtime.NumCPU(), 4))}
}

func (s *scanner) mark(dir string, r *rule) {
	if dir != "" {
		r.root = filepath.Clean(dir)
		s.marks[strings.ToLower(r.root)] = r
	}
}

// run 扫描 root 下的全部内容，返回时所有协程都已结束。
func (s *scanner) run(root string) {
	s.walk(root, &rule{})
	s.wg.Wait()
}

// walk 读一个目录。目录联接（junction）与符号链接不进入：它们指向别处，既会重复计算，
// 清理时也可能误删目标里的文件。
func (s *scanner) walk(dir string, r *rule) {
	if s.ctx.Err() != nil {
		return
	}
	if m := s.marks[strings.ToLower(dir)]; m != nil {
		r = m
	} else if r.clean == nil {
		if m := s.names[strings.ToLower(filepath.Base(dir))]; m != nil {
			r = m
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		s.denied.Add(1)
	}
	s.prog.dir.Store(&dir)

	var size int64
	var files []scanned
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		if e.IsDir() {
			s.sub(path, r)
			continue
		}
		if !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		f := scanned{File: File{path, info.Size(), info.ModTime()}, created: info.ModTime()}
		if a, ok := info.Sys().(*syscall.Win32FileAttributeData); ok {
			if a.FileAttributes&cloudOnly != 0 {
				continue // 网盘的「仅在线」文件：只有占位，不占空间
			}
			f.created = time.Unix(0, a.CreationTime.Nanoseconds())
		}
		size += f.Size
		files = append(files, f)
	}
	s.prog.bytes.Add(size)
	s.prog.files.Add(int64(len(files)))
	s.record(r, files, size)
}

type scanned struct {
	File
	created time.Time
}

// cloudOnly：FILE_ATTRIBUTE_OFFLINE | RECALL_ON_OPEN | RECALL_ON_DATA_ACCESS
const cloudOnly = 0x1000 | 0x40000 | 0x400000

// sub 扫描子目录：有空闲名额时另开协程，否则就地进行。
func (s *scanner) sub(path string, r *rule) {
	select {
	case s.sem <- struct{}{}:
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer func() { <-s.sem }()
			s.walk(path, r)
		}()
	default:
		s.walk(path, r)
	}
}

// record 把一个目录里的文件计入它的归类。
func (s *scanner) record(r *rule, files []scanned, size int64) {
	if len(files) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case r.advice != nil:
		r.advice.Size += size
	case r.system:
		s.system += size
	case r.clean == nil && !r.noBig:
		s.others[bucketOf(s.home, filepath.Dir(files[0].Path))] += size
	}
	for _, f := range files {
		if g := r.clean; g != nil && (g.accept == nil || g.accept(filepath.Base(f.Path))) {
			g.add(r, f)
			if r.advice != nil {
				r.advice.Size -= f.Size // 已列入可清理，不在建议里重复计算
			}
			continue
		}
		if a := r.advice; a != nil {
			a.Top = insertTop(a.Top, f.File, topFiles)
		}
		if !r.noBig && f.Size >= bigFileMin {
			s.big = insertTop(s.big, f.File, bigFileMax)
		}
	}
}

func (g *CleanGroup) add(r *rule, f scanned) {
	key := r.root
	switch r.split {
	case splitFile:
		key = f.Path
	case splitChild:
		rel, err := filepath.Rel(r.root, f.Path)
		if err != nil {
			return
		}
		first, _, _ := strings.Cut(rel, string(filepath.Separator))
		key = filepath.Join(r.root, first)
	}
	if g.byPath == nil {
		g.byPath = map[string]*Entry{}
	}
	e := g.byPath[key]
	if e == nil {
		e = &Entry{Name: filepath.Base(key), Path: key}
		if r.split == splitRoot { // 如 Default · Cache：同名目录靠上级区分
			e.Name = filepath.Base(filepath.Dir(key)) + " · " + e.Name
		}
		g.byPath[key] = e
	}
	e.Size += f.Size
	e.Files = append(e.Files, f.File)
	for _, t := range []time.Time{f.Mod, f.created} {
		if t.After(e.newest) {
			e.newest = t
		}
	}
}

// finish 整理出最终列表：去掉太新的（可能正在使用）与空的，按大小排序。
func (g *CleanGroup) finish(now time.Time) {
	for _, e := range g.byPath {
		if e.Size == 0 || g.minAge > 0 && now.Sub(e.newest) < g.minAge {
			continue
		}
		g.Entries = append(g.Entries, e)
	}
	g.byPath = nil
	slices.SortFunc(g.Entries, func(a, b *Entry) int {
		if a.Size != b.Size {
			if a.Size > b.Size {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Path, b.Path)
	})
}

// bucketOf 把未归类的目录归到一个看得懂的上级文件夹：用户目录下取第一层，
// AppData 与 ProgramData 里取到具体软件，其它取盘根下第一层。
func bucketOf(home, dir string) string {
	base, depth := filepath.VolumeName(dir)+`\`, 1
	if home != "" && within(home, dir) {
		base = home
	}
	rel, err := filepath.Rel(base, dir)
	if err != nil {
		return dir
	}
	parts := strings.Split(rel, `\`)
	switch strings.ToLower(parts[0]) {
	case "appdata":
		depth = 3 // AppData\Local\软件
		if len(parts) > 2 {
			switch strings.ToLower(parts[2]) {
			case "packages", "microsoft", "tencent", "google": // 厂商目录再细分到产品
				depth = 4
			}
		}
	case "programdata":
		depth = 2
	}
	return filepath.Join(base, filepath.Join(parts[:min(depth, len(parts))]...))
}

// insertTop 把 f 插入按大小降序、最多 n 个的列表。
func insertTop(top []File, f File, n int) []File {
	i := slices.IndexFunc(top, func(t File) bool { return f.Size > t.Size })
	if i < 0 {
		i = len(top)
	}
	if i >= n {
		return top
	}
	top = slices.Insert(top, i, f)
	return top[:min(len(top), n)]
}
