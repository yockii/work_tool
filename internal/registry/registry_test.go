package registry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yockii/work_tool/internal/buildinfo"
)

func sample() []Tool {
	return []Tool{
		{Meta: Meta{ID: "alpha", Name: "工具甲", Desc: "第一个"},
			SkillMD: "---\nname: alpha\ndescription: 工具甲\n---\n内容甲",
			CLI:     []CLICommand{{Name: "alpha-do", Run: func([]string) error { return nil }}}},
		{Meta: Meta{ID: "beta", Name: "工具乙", Desc: "第二个"},
			SkillMD: "---\nname: beta\ndescription: 工具乙\n---\n内容乙"},
	}
}

// SyncSkills 物化 SKILL.md + 生成汇总 README，且幂等。
func TestSyncSkills(t *testing.T) {
	dir := t.TempDir()
	old := registered
	registered = sample()
	defer func() { registered = old }()

	if err := SyncSkills(dir, "测试箱", "9.9.9"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		filepath.Join(dir, "README.md"),
		filepath.Join(dir, "alpha", "SKILL.md"),
		filepath.Join(dir, "beta", "SKILL.md"),
	} {
		if _, err := os.Stat(want); err != nil {
			t.Fatalf("缺 %s: %v", want, err)
		}
	}
	data, _ := os.ReadFile(filepath.Join(dir, "alpha", "SKILL.md"))
	if !strings.Contains(string(data), "内容甲") {
		t.Fatal("SKILL.md 内容不对")
	}
	rm, _ := os.ReadFile(filepath.Join(dir, "README.md"))
	if !strings.Contains(string(rm), "9.9.9") || !strings.Contains(string(rm), "工具乙") {
		t.Fatal("README 汇总不对")
	}

	// 内容无变化时重跑应跳过写入（mtime 不变）
	p := filepath.Join(dir, "alpha", "SKILL.md")
	st1, _ := os.Stat(p)
	if err := SyncSkills(dir, "测试箱", "9.9.9"); err != nil {
		t.Fatal(err)
	}
	st2, _ := os.Stat(p)
	if !st1.ModTime().Equal(st2.ModTime()) {
		t.Fatal("内容无变化时不应重写文件")
	}

	// 内容变化后重跑应更新
	registered[0].SkillMD = strings.Replace(registered[0].SkillMD, "内容甲", "内容甲v2", 1)
	if err := SyncSkills(dir, "测试箱", "9.9.9"); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(p)
	if !strings.Contains(string(data), "内容甲v2") {
		t.Fatal("内容变化未同步")
	}
}

// 说明里的命令行程序名要换成目录里实际的程序，Agent 照着调用才找得到。
func TestSkillsUseRealCLIName(t *testing.T) {
	old := registered
	defer func() { registered = old }()
	for _, exe := range []string{buildinfo.Name + ".exe", buildinfo.Slug, "work_tool.exe"} {
		registered = []Tool{{Meta: Meta{ID: "x"}, SkillMD: "`work_tool.exe` 与 `work-tool-mcp.exe`\n<工具目录>/work_tool.exe convert"}}
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, exe), nil, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := SyncSkills(filepath.Join(dir, "skills"), "测试箱", "1"); err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(filepath.Join(dir, "skills", "x", "SKILL.md"))
		if want := "`" + exe + "` 与 `work-tool-mcp.exe`\n<工具目录>/" + exe + " convert"; string(got) != want {
			t.Errorf("%s: %q", exe, got)
		}
	}
	if got := CLIName(t.TempDir()); got != "work_tool.exe" {
		t.Errorf("找不到程序时 = %q", got)
	}
}
