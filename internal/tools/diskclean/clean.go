//go:build windows

package diskclean

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
)

// CleanResult 是一次清理的结果。
type CleanResult struct {
	Freed   int64 // 直接释放的字节数
	Trashed int64 // 移到回收站的字节数（清空回收站后才释放）
	Skipped int   // 正在使用、已变化或没有权限而跳过的文件数
	Notes   []string
}

// CleanProgress 是清理进度（按字节）。
type CleanProgress struct {
	Total int64
	Done  atomic.Int64
}

// Clean 只处理勾选了的项。每个文件删除前都核对大小与修改时间，和扫描时不一致就跳过。
// 回收站最先清空：这次移进去的安装包仍可从回收站找回。
func Clean(ctx context.Context, drive string, groups []*CleanGroup, prog *CleanProgress) CleanResult {
	var res CleanResult
	groups = slices.Clone(groups)
	slices.SortStableFunc(groups, func(a, b *CleanGroup) int {
		switch {
		case a.Bin == b.Bin:
			return 0
		case a.Bin:
			return -1
		}
		return 1
	})
	for _, g := range groups {
		if !slices.ContainsFunc(g.Entries, func(e *Entry) bool { return e.On }) {
			continue
		}
		if exe := runningAny(g.Procs); exe != "" {
			res.Notes = append(res.Notes, fmt.Sprintf("%s：浏览器还开着（可能在后台），没有清理", g.Name))
			continue
		}
		for _, e := range g.Entries {
			if !e.On || ctx.Err() != nil {
				continue
			}
			if g.Bin {
				if err := emptyRecycleBin(drive); err != nil {
					res.Notes = append(res.Notes, err.Error())
				} else {
					res.Freed += e.Size
				}
				prog.Done.Add(e.Size)
				continue
			}
			cleanEntry(ctx, g, e, prog, &res)
		}
	}
	return res
}

func cleanEntry(ctx context.Context, g *CleanGroup, e *Entry, prog *CleanProgress, res *CleanResult) {
	dirs := map[string]bool{}
	for _, f := range e.Files {
		if ctx.Err() != nil {
			return
		}
		prog.Done.Add(f.Size)
		if !within(e.Path, f.Path) || !unchanged(f) {
			res.Skipped++
			continue
		}
		if g.ToTrash {
			if err := moveToTrash(f.Path); err != nil {
				res.Skipped++
				continue
			}
			res.Trashed += f.Size
			continue
		}
		if err := os.Remove(f.Path); err != nil {
			res.Skipped++
			continue
		}
		res.Freed += f.Size
		if f.Path != e.Path { // 单个文件的项不动它所在的文件夹
			for d := filepath.Dir(f.Path); within(e.Path, d) && !dirs[d]; d = filepath.Dir(d) {
				dirs[d] = true
			}
		}
	}
	// 只删因此变空的文件夹：由深到浅，非空的删除会失败，正好保留
	list := make([]string, 0, len(dirs))
	for d := range dirs {
		list = append(list, d)
	}
	slices.SortFunc(list, func(a, b string) int { return strings.Count(b, `\`) - strings.Count(a, `\`) })
	for _, d := range list {
		_ = os.Remove(d)
	}
}

// unchanged 确认文件还是扫描时的那个。
func unchanged(f File) bool {
	fi, err := os.Lstat(f.Path)
	return err == nil && fi.Mode().IsRegular() && fi.Size() == f.Size && fi.ModTime().Equal(f.Mod)
}
