package img2pdf

import (
	"slices"
	"testing"
)

func names(items []*item) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.name
	}
	return out
}

func TestFilterNew(t *testing.T) {
	p := &page{items: []*item{{id: 1, path: `C:\a.png`, name: "a.png"}}}
	fresh := p.filterNew([]string{
		`C:\a.png`,     // 已存在，去重
		`C:\b.JPG`,     // 大写扩展名，应命中
		`C:\c.webp`,    // 新增
		`C:\d.txt`,     // 扩展名不支持
		`C:\e.webp`,    // 不同路径，不去重，应保留
		`C:\子目录\f.png`, // 子目录同名不同路径，应保留
	})
	got := names(fresh)
	want := []string{"b.JPG", "c.webp", "e.webp", "f.png"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	ids := map[int]bool{}
	for _, it := range fresh {
		if it.id == 0 || ids[it.id] {
			t.Fatalf("id 分配不唯一: %v", ids)
		}
		ids[it.id] = true
	}
}

func TestMove(t *testing.T) {
	p := &page{items: []*item{
		{name: "a"}, {name: "b"}, {name: "c"}, {name: "d"},
	}}
	p.move(0, 2) // a 移到第 3 位
	if got, want := names(p.items), []string{"b", "c", "a", "d"}; !slices.Equal(got, want) {
		t.Fatalf("move(0,2): got %v, want %v", got, want)
	}
	p.move(3, 1) // d 移到第 2 位
	if got, want := names(p.items), []string{"b", "d", "c", "a"}; !slices.Equal(got, want) {
		t.Fatalf("move(3,1): got %v, want %v", got, want)
	}
	p.move(0, 0) // 原位，无变化
	p.move(-1, 0)
	p.move(0, 4) // 越界，应忽略（拖拽载荷可能过期）
	if got, want := names(p.items), []string{"b", "d", "c", "a"}; !slices.Equal(got, want) {
		t.Fatalf("越界 move 改变了列表: got %v, want %v", got, want)
	}
}

func TestRemove(t *testing.T) {
	p := &page{items: []*item{
		{name: "a"}, {name: "b"}, {name: "c"},
	}}
	p.remove(1)
	if got, want := names(p.items), []string{"a", "c"}; !slices.Equal(got, want) {
		t.Fatalf("remove(1): got %v, want %v", got, want)
	}
	p.remove(5) // 越界，应忽略
	if got, want := names(p.items), []string{"a", "c"}; !slices.Equal(got, want) {
		t.Fatalf("越界 remove 改变了列表: got %v, want %v", got, want)
	}
}

func TestPendingOps(t *testing.T) {
	// 构建期间入队的变更不应立刻生效，下一帧开头统一执行
	p := &page{items: []*item{{name: "a"}, {name: "b"}}}
	p.later(func() { p.remove(0) })
	if len(p.items) != 2 {
		t.Fatalf("入队后不应立刻生效")
	}
	// 模拟下一帧 View 开头的执行
	ops := p.pending
	p.pending = nil
	for _, fn := range ops {
		fn()
	}
	if got, want := names(p.items), []string{"b"}; !slices.Equal(got, want) {
		t.Fatalf("执行 pending 后: got %v, want %v", got, want)
	}
}
