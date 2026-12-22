//go:build windows

package diskclean

import (
	"context"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// put 写一个指定大小的文件。
func put(t *testing.T, size int, parts ...string) string {
	t.Helper()
	p := filepath.Join(parts...)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func scanTree(t *testing.T, root string, setup func(s *scanner)) *scanner {
	t.Helper()
	s := newScanner(context.Background(), &Progress{})
	s.home = root
	setup(s)
	s.run(root)
	return s
}

func TestScanClassify(t *testing.T) {
	root := longPath(t.TempDir())
	put(t, 100, root, "Temp", "app1", "a.bin")
	put(t, 50, root, "Temp", "app1", "sub", "b.bin")
	put(t, 30, root, "Temp", "one.tmp")
	put(t, 70, root, "Downloads", "setup.EXE")
	put(t, 20, root, "Downloads", "报告.docx")
	put(t, 500, root, "Documents", "xwechat_files", "msg", "v.mp4")
	put(t, 10, root, "Documents", "a.txt")
	put(t, 40, root, "AppData", "Local", "Foo", "x", "d.db")

	temp, inst := &CleanGroup{}, &CleanGroup{accept: isInstaller}
	down, docs, chat := &Advice{}, &Advice{}, &Advice{}
	s := scanTree(t, root, func(s *scanner) {
		s.mark(filepath.Join(root, "Temp"), &rule{clean: temp})
		s.mark(filepath.Join(root, "Downloads"), &rule{clean: inst, split: splitFile, advice: down})
		s.mark(filepath.Join(root, "Documents"), &rule{advice: docs})
		s.names["xwechat_files"] = &rule{advice: chat}
	})
	temp.minAge = tempMinAge
	temp.finish(time.Now().Add(2 * tempMinAge))
	inst.finish(time.Now())
	if len(temp.Entries) != 2 || temp.Entries[0].Name != "app1" || temp.Entries[0].Size != 150 || temp.Entries[1].Size != 30 {
		t.Errorf("临时文件: %+v", temp.Entries)
	}
	if len(inst.Entries) != 1 || inst.Entries[0].Name != "setup.EXE" {
		t.Errorf("安装包: %+v", inst.Entries)
	}
	if down.Size != 20 || docs.Size != 10 || chat.Size != 500 {
		t.Errorf("建议大小: 下载 %d 文档 %d 微信 %d", down.Size, docs.Size, chat.Size)
	}
	if got := s.others[filepath.Join(root, "AppData", "Local", "Foo")]; got != 40 {
		t.Errorf("未归类: %v", s.others)
	}
	for _, e := range append(temp.Entries, inst.Entries...) {
		if e.On {
			t.Error("扫描后不应有任何勾选")
		}
	}
}

// 刚写入的临时文件可能正在使用，不列出；一个文件夹里只要有新文件，整个都不列出。
func TestRecentTempHidden(t *testing.T) {
	root := longPath(t.TempDir())
	put(t, 10, root, "Temp", "new", "a")
	g := &CleanGroup{minAge: tempMinAge}
	scanTree(t, root, func(s *scanner) { s.mark(filepath.Join(root, "Temp"), &rule{clean: g}) })
	if g.finish(time.Now()); len(g.Entries) != 0 {
		t.Errorf("不应列出: %+v", g.Entries[0])
	}
}

func TestCleanOnlySelectedAndUnchanged(t *testing.T) {
	root := longPath(t.TempDir())
	tempDir := filepath.Join(root, "Temp")
	a := put(t, 100, tempDir, "pick", "a.bin")
	changed := put(t, 10, tempDir, "pick", "sub", "changed.bin")
	ro := put(t, 5, tempDir, "pick2", "deep", "ro.bin")
	keep := put(t, 30, tempDir, "keep", "c.bin")
	outside := put(t, 40, root, "重要", "合同.docx")
	// 临时文件夹里指向别处的目录联接：不能顺着删到目标里
	link := filepath.Join(tempDir, "pick", "link")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, filepath.Dir(outside)).CombinedOutput(); err != nil {
		t.Fatalf("建立目录联接失败: %s", out)
	}
	g := &CleanGroup{}
	scanTree(t, root, func(s *scanner) { s.mark(tempDir, &rule{clean: g}) })
	g.finish(time.Now())
	for _, e := range g.Entries {
		e.On = e.Name != "keep"
	}
	put(t, 999, changed)                                    // 扫描后被改写
	added := put(t, 7, tempDir, "pick", "sub", "added.bin") // 扫描后新增

	res := Clean(context.Background(), "", []*CleanGroup{g}, &CleanProgress{})
	if exists(a) || exists(filepath.Join(tempDir, "pick2")) || exists(ro) {
		t.Error("勾选的内容应已删除，变空的文件夹也应清掉")
	}
	for _, p := range []string{changed, added, keep, outside, tempDir} {
		if !exists(p) {
			t.Errorf("不应删除 %s", p)
		}
	}
	if res.Freed != 105 || res.Skipped != 1 {
		t.Errorf("结果: %+v", res)
	}
}

func TestSafeTemp(t *testing.T) {
	for dir, want := range map[string]bool{`C:\Users\a\AppData\Local\Temp`: true, `D:\tmp`: true, `C:\`: false,
		`C:\Users\a`: false, `Temp`: false} {
		if safeTemp(dir) != want {
			t.Errorf("safeTemp(%s) 应为 %v", dir, want)
		}
	}
}

func TestBucketOf(t *testing.T) {
	home := `C:\Users\a`
	for in, want := range map[string]string{
		`C:\Users\a\.codex\x\y`:                       `C:\Users\a\.codex`,
		`C:\Users\a\AppData\Local\JianyingPro\d`:      `C:\Users\a\AppData\Local\JianyingPro`,
		`C:\Users\a\AppData\Local\Packages\Foo\Cache`: `C:\Users\a\AppData\Local\Packages\Foo`,
		`C:\ProgramData\Docker\x`:                     `C:\ProgramData\Docker`,
		`C:\wfbuild\a\b`:                              `C:\wfbuild`,
		home:                                          home,
	} {
		if got := bucketOf(home, in); got != want {
			t.Errorf("bucketOf(%s) = %s，期望 %s", in, got, want)
		}
	}
}

// 移到回收站会动用真实的回收站，需显式开启。
func TestMoveToTrash(t *testing.T) {
	if os.Getenv("WORK_TOOL_TRASH_TEST") != "1" {
		t.Skip("设置 WORK_TOOL_TRASH_TEST=1 运行")
	}
	p := put(t, 10, longPath(t.TempDir()), "work_tool 测试.txt")
	drive := filepath.VolumeName(p)
	_, before := recycleBin(drive)
	if err := moveToTrash(p); err != nil {
		t.Fatal(err)
	}
	if _, after := recycleBin(drive); exists(p) || after != before+1 {
		t.Errorf("回收站 %d → %d", before, after)
	}
}

// 扫描 → 默认不勾 → 勾选 → 要再确认一次才清理。
func TestPageFlow(t *testing.T) {
	root := longPath(t.TempDir())
	victim := put(t, 5<<20, root, "Temp", "旧更新包", "a.bin")
	put(t, 1<<20, root, "Temp", "日志", "b.log")
	scans := 0
	p := newPage()
	p.scan = func(ctx context.Context, prog *Progress) (*Result, error) {
		scans++
		g := &CleanGroup{ID: "temp", Name: "临时文件", Note: "软件用完没有删掉的临时内容，只列出 3 天以上没有变动的。"}
		s := newScanner(ctx, prog)
		s.mark(filepath.Join(root, "Temp"), &rule{clean: g})
		s.run(root)
		g.finish(time.Now())
		return &Result{Drive: "C:", Total: 160 << 30, Free: 43 << 30, System: 30 << 30, Clean: []*CleanGroup{g}, Advice: []*Advice{
			{ID: "wechat", Name: "微信", Size: 38 << 30, Note: "聊天里收发的文件、图片和视频。不要直接删文件夹，聊天记录也在里面。", Steps: []string{"打开微信 → 设置"}},
			{ID: "desktop", Name: "桌面文件夹", Size: 12 << 30, Note: "「桌面」默认就放在 C: 盘。", Open: `C:\x`,
				Steps: moveFolderSteps("桌面", `C:\Users\a\Desktop`, "D:", 190<<30), Top: []File{{Path: `C:\Users\a\Desktop\很长的文件名用来看看会不会把大小挤出去的培训录像.mp4`, Size: 3 << 30}}},
		}}, nil
	}
	tt := ui.NewTester(p.View, 880, 620)
	wait := func(ph phase) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			tt.Frame()
			if p.phase == ph {
				tt.Frame()
				return
			}
		}
		t.Fatalf("等待超时，当前 %v", p.phase)
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
	}
	shot := func(name string) {
		if dir := os.Getenv("WORK_TOOL_SHOT_DIR"); dir != "" {
			f, _ := os.Create(filepath.Join(dir, name))
			png.Encode(f, tt.Image())
			f.Close()
		}
	}
	tt.Frame()
	shot("dc-start.png")
	click("开始扫描")
	wait(phReady)
	if _, n := p.selected(); n != 0 {
		t.Fatal("默认不应勾选")
	}
	click("查看内容（2 项）")
	p.open["advice-desktop"] = true
	click("选择 旧更新包")
	if size, n := p.selected(); n != 1 || size != 5<<20 {
		t.Fatalf("已选 %d 项 %d", n, size)
	}
	shot("dc-ready.png")
	click("清理所选")
	if !exists(victim) || !strings.Contains(p.confirmText(), "无法恢复") {
		t.Fatal("确认前不应删除，且应说明无法恢复")
	}
	shot("dc-confirm.png")
	click("确认清理")
	for end := time.Now().Add(10 * time.Second); scans < 2 && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		tt.Frame()
	}
	wait(phReady)
	if exists(victim) || !exists(filepath.Join(root, "Temp", "日志", "b.log")) {
		t.Error("只应删除勾选的一项")
	}
	if !strings.HasPrefix(p.status, "已释放 5 MB") || len(p.res.Clean[0].Entries) != 1 {
		t.Errorf("清理后: %q", p.status)
	}

	// 取消扫描
	p.scan = func(ctx context.Context, _ *Progress) (*Result, error) { <-ctx.Done(); return nil, ctx.Err() }
	click("重新扫描")
	shot("dc-scan.png")
	click("取消")
	wait(phIdle)
	if p.status != "已取消扫描" {
		t.Errorf("取消后: %q", p.status)
	}
}
