package docformat

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/yockii/work_tool/internal/docx"
)

const testNS = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"`

// makeDoc 造一份 docx：body 是正文 XML。
func makeDoc(t *testing.T, body string) []byte {
	t.Helper()
	rel := `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">%s</Relationships>`
	one := `<Relationship Id="%s" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/%s" Target="%s"/>`
	lvl := func(i int, f, s string) string {
		return fmt.Sprintf(`<w:lvl w:ilvl="%d"><w:start w:val="1"/><w:numFmt w:val="%s"/><w:lvlText w:val="%s"/><w:lvlJc w:val="left"/></w:lvl>`, i, f, s)
	}
	const head = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`
	parts := [][2]string{
		{"[Content_Types].xml", head + `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/><Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/><Override PartName="/word/numbering.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.numbering+xml"/></Types>`},
		{"_rels/.rels", head + fmt.Sprintf(rel, fmt.Sprintf(one, "rId1", "officeDocument", "word/document.xml"))},
		{"word/_rels/document.xml.rels", head + fmt.Sprintf(rel, fmt.Sprintf(one, "rId1", "styles", "styles.xml")+fmt.Sprintf(one, "rId2", "numbering", "numbering.xml"))},
		{"word/styles.xml", head + `<w:styles ` + testNS + `><w:docDefaults><w:rPrDefault><w:rPr><w:sz w:val="21"/></w:rPr></w:rPrDefault></w:docDefaults><w:style w:type="paragraph" w:default="1" w:styleId="a"><w:name w:val="Normal"/><w:pPr><w:spacing w:after="160" w:line="300" w:lineRule="auto"/></w:pPr></w:style></w:styles>`},
		{"word/numbering.xml", head + `<w:numbering ` + testNS + `><w:abstractNum w:abstractNumId="0">` + lvl(0, "chineseCounting", "%1、") + lvl(1, "chineseCounting", "（%2）") + lvl(2, "decimal", "%3.") + `</w:abstractNum><w:num w:numId="1"><w:abstractNumId w:val="0"/></w:num></w:numbering>`},
		{"word/document.xml", head + `<w:document ` + testNS + `><w:body>` + body + `<w:sectPr><w:pgSz w:w="12240" w:h="15840"/><w:pgMar w:top="1440" w:right="1800" w:bottom="1440" w:left="1800" w:header="720" w:footer="720" w:gutter="0"/></w:sectPr></w:body></w:document>`},
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, p := range parts {
		w, _ := z.Create(p[0])
		w.Write([]byte(p[1]))
	}
	z.Close()
	return b.Bytes()
}

func esc(s string) string { return strings.NewReplacer("&", "&amp;", "<", "&lt;").Replace(s) }

// para 造一段；props 是 pPr 与 rPr 的内容。
func para(text string, props ...string) string {
	p, r := "", ""
	if len(props) > 0 {
		p = props[0]
	}
	if len(props) > 1 {
		r = props[1]
	}
	return `<w:p><w:pPr>` + p + `</w:pPr><w:r><w:rPr>` + r + `</w:rPr><w:t xml:space="preserve">` + esc(text) + `</w:t></w:r></w:p>`
}

func auto(level int, text string) string {
	return para(text, fmt.Sprintf(`<w:numPr><w:ilvl w:val="%d"/><w:numId w:val="1"/></w:numPr>`, level))
}

const center = `<w:jc w:val="center"/>`

// messy 是一份随手写的通知：自动编号与手打编号混用、空格缩进、空行、手动换行、乱七八糟的字体。
func messy() string {
	long := "为进一步规范公司公文处理工作，提高办文质量和效率，根据《党政机关公文格式》（GB/T 9704—2012）等有关规定，结合公司实际，现就有关事项通知如下，请认真贯彻执行。"
	cell := func(s string) string {
		return `<w:tc><w:tcPr><w:tcW w:w="4000" w:type="dxa"/></w:tcPr>` + para(s, center, `<w:b/><w:sz w:val="36"/>`) + `</w:tc>`
	}
	return strings.Join([]string{
		para("关于进一步规范公司公文格式", center, `<w:b/><w:sz w:val="32"/><w:color w:val="1F4E79"/>`),
		para("有关事项的通知", center, `<w:b/><w:sz w:val="32"/>`),
		para(""), para(""),
		para("各部门、各子公司："),
		para("　　"+long, "", `<w:rFonts w:ascii="Calibri" w:eastAsia="微软雅黑"/><w:color w:val="FF0000"/><w:sz w:val="28"/>`),
		para(""),
		auto(0, "总体要求"),
		para("    坚持“准确规范、精简高效”的原则，2026年底前实现公文格式100%达标。"),
		auto(0, "主要任务"),
		auto(1, "统一格式标准。各部门起草公文应当使用统一模板，字体、字号、行距、页边距等按照附件执行。"),
		auto(1, "加强审核把关"),
		`<w:p><w:r><w:t>1.部门负责人审核内容。</w:t><w:br/><w:t>2.综合管理部审核格式。</w:t></w:r></w:p>`,
		para("4. 分管领导签发。"),
		para("三、工作要求", "", `<w:b/>`),
		para(strings.Repeat(long, 3)),
		`<w:tbl><w:tblPr><w:tblW w:w="8000" w:type="dxa"/><w:tblBorders><w:top w:val="single" w:sz="4"/><w:left w:val="single" w:sz="4"/><w:bottom w:val="single" w:sz="4"/><w:right w:val="single" w:sz="4"/><w:insideH w:val="single" w:sz="4"/><w:insideV w:val="single" w:sz="4"/></w:tblBorders></w:tblPr><w:tblGrid><w:gridCol w:w="4000"/><w:gridCol w:w="4000"/></w:tblGrid><w:tr>` + cell("要素") + cell("字体") + `</w:tr><w:tr>` + cell("正文") + cell("仿宋 3 号") + `</w:tr></w:tbl>`,
		para("联系人：张三，电话 0571-12345678。"),
		para("附件：1.公文格式标准"), para("2.公文审核流程表"),
		para(""), para("杭州某某科技有限公司", `<w:jc w:val="right"/>`), para("2026年12月23日", `<w:jc w:val="right"/>`),
		para("（此件公开发布）"),
		para("附件1"), para("公文格式标准", center), para("一、页面设置。A4纸，上白边37毫米，左白边28毫米。"), para("二、字体字号。正文用三号仿宋。"),
	}, "")
}

func roles(d *Doc) string {
	var s []string
	for _, p := range d.Paras {
		s = append(s, p.Role.String())
	}
	return strings.Join(s, " ")
}

func TestDetect(t *testing.T) {
	d, err := Load(makeDoc(t, messy()))
	if err != nil {
		t.Fatal(err)
	}
	want := "标题 标题 主送单位 正文 一级标题 正文 一级标题 二级标题 二级标题 三级标题 三级标题 三级标题 一级标题 正文 正文 附件说明 附件说明 署名 日期 附注 附件标识 附件标题 一级标题 一级标题"
	if got := roles(d); got != want {
		t.Errorf("识别为：\n%s\n期望：\n%s", got, want)
		for _, p := range d.Paras {
			t.Log(p.Role, p.Text)
		}
	}
	if d.Paras[4].Text != "一、总体要求" || d.Paras[7].Text[:len("（一）")] != "（一）" {
		t.Errorf("自动编号没有还原：%q %q", d.Paras[4].Text, d.Paras[7].Text)
	}
	if d.Warnings() != 1 || !strings.Contains(d.Paras[11].Warn, "第 3 个") {
		t.Errorf("编号检查：%d %q", d.Warnings(), d.Paras[11].Warn)
	}
}

func TestApplyAll(t *testing.T) {
	src := makeDoc(t, messy())
	fields := Fields{Org: "杭州某某科技有限公司文件", Number: "某某发〔2026〕10号", CC: "公司领导，各监事", Issuer: "杭州某某科技有限公司综合管理部", IssueDate: "2026年12月23日"}
	for _, tpl := range Builtin() {
		d, err := Load(src)
		if err != nil {
			t.Fatal(err)
		}
		data, err := d.Apply(tpl, fields)
		if err != nil {
			t.Fatalf("%s: %v", tpl.Name, err)
		}
		f, err := docx.Read(data)
		if err != nil {
			t.Fatal(err)
		}
		if f.Body().Contains("w:numPr") {
			for _, n := range f.Body().Children {
				if v := n.Child("w:pPr").Child("w:numPr").Child("w:numId").Get("w:val"); v != "" && v != "0" {
					t.Error("自动编号应已变成文字")
				}
			}
		}
		if dir := os.Getenv("WORK_TOOL_OUT"); dir != "" {
			os.WriteFile(dir+"/"+tpl.ID+".docx", data, 0o644)
		}
		// 再排一次结果应当一样稳定：识别结果不变
		again, err := Load(data)
		if err != nil {
			t.Fatal(err)
		}
		if !tpl.Red && roles(again) != roles(mustLoad(t, src)) {
			t.Errorf("%s 排版后再识别：\n%s", tpl.Name, roles(again))
		}
	}
}

func mustLoad(t *testing.T, data []byte) *Doc {
	t.Helper()
	d, err := Load(data)
	if err != nil {
		t.Fatal(err)
	}
	return d
}
