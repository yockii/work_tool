package docformat

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/docx"
	"github.com/yockii/work_tool/internal/officeconv"
)

// 条文式文件：「第×条」下的（一）按正文排，不当二级标题，也不报编号问题。
func TestArticles(t *testing.T) {
	d := mustLoad(t, makeDoc(t, para("公司公文管理办法", center)+para("第一章　总则")+para("第一条　为规范公文管理，制定本办法。")+
		para("第二条　公文包括：")+para("（一）通知。用于发布事项。")+para("（二）报告。")+para("第三条　要求如下：")+para("（一）准确。")))
	if got := roles(d); got != "标题 章 条 条 正文 正文 条 正文" || d.Warnings() != 0 {
		t.Errorf("%s，提醒 %d", got, d.Warnings())
	}
}

// 汇报材料开头：标题、单位名称、日期，没有主送。
func TestReportHead(t *testing.T) {
	big := `<w:sz w:val="44"/>`
	d := mustLoad(t, makeDoc(t, para("创新创业大会专题汇报", center, big)+para("综合管理部", center)+para("2026年9月30日", center)+
		para("一、工作概述")+para("今年以来，各项工作稳步推进。")))
	if got := roles(d); got != "标题 副标题 副标题 一级标题 正文" {
		t.Error(got)
	}
}

// 会议纪要：开头的「会议时间：」等条目与「现将……如下：」都是正文。
func TestMinutes(t *testing.T) {
	d := mustLoad(t, makeDoc(t, para("某某公司", center)+para("会议纪要", center)+para("会议时间：2026年12月4日")+para("会议地点：公司会议室")+
		para("现将会议讨论和决定的有关事项纪要如下：")+para("一、关于采购")+para("会议同意采购。")))
	if got := roles(d); got != "标题 标题 正文 正文 正文 一级标题 正文" {
		t.Error(got)
	}
}

// 原来就有红头的：套红时用新的取代并预填内容；不套红时原样保留。
func TestExistingRedHead(t *testing.T) {
	src := makeDoc(t, para("某某公司文件", center, `<w:color w:val="FF0000"/><w:sz w:val="72"/>`)+para("某发〔2025〕8 号", center)+
		para("关于放假的通知", center)+para("各部门：")+para("现将放假安排通知如下。")+para("抄送：各监事。")+para("综合管理部　2025年9月1日印发"))
	d := mustLoad(t, src)
	if got := roles(d); got != "原版头 原版头 标题 主送单位 正文 原版记 原版记" {
		t.Error(got)
	}
	f := fillFields(Fields{}, d)
	if f.Org != "某某公司文件" || f.Number != "某发〔2025〕8号" {
		t.Errorf("预填: %+v", f)
	}
	for i, want := range []int{1, 1, 1} { // 三个模板里「某某公司文件」都只出现一次
		out, err := build(src, nil, Builtin()[i], f)
		if err != nil {
			t.Fatal(err)
		}
		g, _ := docx.Read(out)
		text := ""
		for _, n := range g.Body().Children {
			text += squeeze(n)
		}
		if n := strings.Count(text, "某某公司文件"); n != want {
			t.Errorf("%s：出现 %d 次", Builtin()[i].Name, n)
		}
	}
}

// 图片、修订、脚注、超链接、分节等不认识或不该动的内容都要保留。
func TestKeepsContent(t *testing.T) {
	img := `<w:p><w:r><w:drawing><wp:inline xmlns:wp="x"/></w:drawing></w:r></w:p>`
	mixed := `<w:p><w:pPr><w:sectPr><w:pgSz w:w="15840" w:h="12240" w:orient="landscape"/></w:sectPr></w:pPr><w:r><w:t>前</w:t></w:r><w:hyperlink><w:r><w:t>链接</w:t></w:r></w:hyperlink>` +
		`<w:ins w:id="1"><w:r><w:t>插入</w:t></w:r></w:ins><w:del w:id="2"><w:r><w:delText>删掉的</w:delText></w:r></w:del>` +
		`<w:r><w:rPr><w:vertAlign w:val="superscript"/></w:rPr><w:footnoteReference w:id="2"/></w:r><w:r><w:rPr><w:vertAlign w:val="subscript"/><w:b/></w:rPr><w:t>下标。</w:t></w:r></w:p>`
	d := mustLoad(t, makeDoc(t, para("标题报告", center)+para("正文第一段，说明情况。")+img+mixed+para("结尾。")))
	if len(d.Notes) == 0 {
		t.Error("有修订应提醒")
	}
	out, err := d.Apply(Builtin()[0], Fields{})
	if err != nil {
		t.Fatal(err)
	}
	f, _ := docx.Read(out)
	root, _ := f.Tree("word/document.xml")
	for _, name := range []string{"w:drawing", "w:hyperlink", "w:ins", "w:delText", "w:footnoteReference", "w:vertAlign"} {
		if !root.Contains(name) {
			t.Errorf("%s 丢了", name)
		}
	}
	if root.Contains("w:b") {
		t.Error("正文不应加粗")
	}
	sects, land := 0, 0
	root.Walk(func(n *docx.Node) bool {
		if n.Name == "w:sectPr" {
			sects++
			if n.Child("w:pgSz").Get("w:orient") == "landscape" {
				land++
			}
			if n.Children[0].Name != "w:footerReference" {
				t.Error("分节属性顺序不对")
			}
		}
		if n.Name == "w:pPr" && n.Has("wt:bullet") {
			t.Error("内部标记没有清掉")
		}
		return true
	})
	if sects != 2 || land != 1 {
		t.Errorf("分节 %d 横排 %d", sects, land)
	}
}

func TestFitTable(t *testing.T) {
	cell := `<w:tc><w:tcPr><w:tcW w:w="6000" w:type="dxa"/></w:tcPr><w:p/></w:tc>`
	d := mustLoad(t, makeDoc(t, para("报告", center)+`<w:tbl><w:tblPr><w:tblW w:w="12000" w:type="dxa"/><w:tblInd w:w="-300"/></w:tblPr><w:tblGrid><w:gridCol w:w="6000"/><w:gridCol w:w="6000"/></w:tblGrid><w:tr>`+cell+cell+`</w:tr></w:tbl>`))
	out, err := d.Apply(Builtin()[0], Fields{})
	if err != nil {
		t.Fatal(err)
	}
	f, _ := docx.Read(out)
	tbl := f.Body().Child("w:tbl")
	if w := tbl.Child("w:tblPr").Child("w:tblW").Get("w:w"); w != "8844" || tbl.Child("w:tr").Child("w:tc").Child("w:tcPr").Child("w:tcW").Get("w:w") != "4422" {
		t.Errorf("宽度 %s", w)
	}
}

func TestMarkSize(t *testing.T) {
	const w = 442.2
	for _, name := range []string{"某公司文件", "杭州某某科技有限公司文件", "杭州西湖某某某某智能计算公共服务有限责任公司文件"} {
		size, scale := markSize(name, w)
		if got := width(name) * size * float64(scale) / 100; got > w || size < 20 {
			t.Errorf("%s: %v 磅 %d%% 宽 %v", name, size, scale, got)
		}
	}
}

func TestParseArgs(t *testing.T) {
	o, err := parseArgs([]string{"a.docx", "--template", "红头文件", "--org", "某公司文件", "--no-seal", "b.docx", "-o", "out", "--check"})
	if err != nil || len(o.files) != 2 || o.fields.Org != "某公司文件" || o.seal == nil || *o.seal || o.out != "out" || !o.check {
		t.Errorf("%+v %v", o, err)
	}
	for _, bad := range [][]string{{}, {"--org"}, {"a.docx", "--x"}} {
		if _, err := parseArgs(bad); err == nil {
			t.Errorf("%v 应报错", bad)
		}
	}
}

// 旧格式经本机办公软件转换（会在后台启动办公软件，需显式开启）。
func TestOldFormat(t *testing.T) {
	if os.Getenv("WORK_TOOL_OFFICE_TEST") != "1" {
		t.Skip("设置 WORK_TOOL_OFFICE_TEST=1 运行")
	}
	src := filepath.Join(t.TempDir(), "旧文档.rtf")
	os.WriteFile(src, []byte(`{\rtf1\ansi\ansicpg936 {\b Title}\par 1. body\par}`), 0o644)
	p, err := officeconv.ToDocx(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(p)
	if d := mustLoad(t, data); len(d.Paras) != 2 {
		t.Errorf("%d 段", len(d.Paras))
	}
}

func TestPageFlow(t *testing.T) {
	base := t.TempDir()
	for _, k := range []string{"AppData", "XDG_CONFIG_HOME", "HOME"} {
		t.Setenv(k, base)
	}
	src := filepath.Join(base, "通知.docx")
	orig := makeDoc(t, messy())
	if err := os.WriteFile(src, orig, 0o644); err != nil {
		t.Fatal(err)
	}
	p := newPage()
	p.previewFn = func(context.Context, []byte) ([]image.Image, error) {
		return []image.Image{image.NewRGBA(image.Rect(0, 0, 210, 297))}, nil
	}
	tt := ui.NewTester(p.View, 880, 620)
	wait := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			tt.Frame()
			if ok() {
				tt.Frame()
				tt.Frame()
				return
			}
		}
		t.Fatalf("等待超时：%s（%q）", what, p.status)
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
	p.OpenFiles([]string{src, filepath.Join(base, "图片.png")})
	wait("读入", func() bool { return len(p.items) == 1 && p.items[0].doc != nil })
	shot("df-list.png")

	// 改识别结果
	it := p.items[0]
	p.later(func() { it.cur = 3 })
	tt.Frame()
	tt.Frame()
	shot("df-role.png")
	it.doc.Paras[3].Role = Keep

	// 套红：没填发文机关时拦下
	p.tplSel, p.seal = "红头文件", true
	tt.Frame()
	click("排版并保存")
	if !p.failed || !strings.Contains(p.status, "发文机关") {
		t.Errorf("应提示填写发文机关：%q", p.status)
	}
	p.fields.Org, p.fields.Number = "某某公司文件", "某发〔2026〕1号"
	tt.Frame()
	shot("df-red.png")
	click("预览效果")
	wait("预览", func() bool { return len(p.pages) == 1 })
	click("返回")
	click("排版并保存")
	wait("保存", func() bool { return !p.busy && p.last != "" })
	out := filepath.Join(base, "通知_排版.docx")
	if data, err := os.ReadFile(out); err != nil || mustLoad(t, data).Paras[0].Role != OldHead {
		t.Errorf("结果文件: %v", err)
	}
	if now, _ := os.ReadFile(src); !bytes.Equal(now, orig) {
		t.Error("原文件不应改动")
	}

	// 下一批：移除已排版的，只对这份文件有效的发文字号不能带到下一份
	shot("df-done.png")
	if r, ok := tt.Find("排版并保存"); !ok || r.X+r.W > 880 {
		t.Errorf("完成后底部按钮超出窗口: %+v %v", r, ok)
	}
	p.later(func() { p.items = append(p.items, &item{id: 99, name: "新.docx", cur: -1}) })
	tt.Frame()
	tt.Frame()
	click("移除已排版的 1 个")
	if len(p.items) != 1 || p.items[0].id != 99 || p.sel != 0 {
		t.Errorf("应只留下新加的: %d 个，选中 %d", len(p.items), p.sel)
	}
	p.later(func() { p.items[0].state = stSaved })
	tt.Frame()
	tt.Frame()
	click("清空，排下一批")
	if len(p.items) != 0 || p.sel != -1 || p.fields.Number != "" || p.fields.Org != "某某公司文件" {
		t.Errorf("清空后: %d 个 %+v", len(p.items), p.fields)
	}

	// 自定义模板
	click("修改")
	shot("df-edit.png")
	p.edit.Body.Name, p.line, p.name = "仿宋", "30", "公司通知"
	tt.Frame()
	click("保存模板")
	if p.tplSel != "公司通知" || p.template().Line != 30 || p.template().Body.Name != "仿宋" {
		t.Errorf("自定义模板: %+v", p.template())
	}
	if q := newPage(); q.tplSel != "公司通知" || q.template().Line != 30 || q.fields.Org != "某某公司文件" || q.fields.Number != "" {
		t.Errorf("重新打开后: %q %+v", q.tplSel, q.fields)
	}
}
