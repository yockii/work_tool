package registry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
