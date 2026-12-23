package docx

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

func build(t *testing.T, parts map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, body := range parts {
		w, _ := z.Create(name)
		w.Write([]byte(body))
	}
	z.Close()
	return b.Bytes()
}

const relHead = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`

func sample(t *testing.T, body, numbering string) *File {
	t.Helper()
	f, err := Read(build(t, map[string]string{
		"[Content_Types].xml":          `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"></Types>`,
		"_rels/.rels":                  relHead + `<Relationship Id="r1" Type="x/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/_rels/document.xml.rels": relHead + `<Relationship Id="r1" Type="x/numbering" Target="numbering.xml"/></Relationships>`,
		"word/document.xml":            `<w:document xmlns:w="u"><w:body>` + body + `</w:body></w:document>`,
		"word/numbering.xml":           `<w:numbering xmlns:w="u">` + numbering + `</w:numbering>`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestRoundTrip(t *testing.T) {
	const body = `<w:p w14:id="1&quot;&amp;"><w:r><w:t xml:space="preserve"> a &lt;b&gt; &amp; “引号” </w:t></w:r><mc:X v="甲"/></w:p>`
	f := sample(t, body, "")
	data, err := f.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	g, err := Read(data)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	for _, c := range g.Body().Children {
		c.write(&b)
	}
	if b.String() != body {
		t.Errorf("往返后：\n%s\n期望：\n%s", b.String(), body)
	}
	if _, err := Read([]byte("hello")); err == nil {
		t.Error("不是 docx 应报错")
	}
}

func TestNumbering(t *testing.T) {
	lvl := func(i, f, txt string) string {
		return `<w:lvl w:ilvl="` + i + `"><w:start w:val="1"/><w:numFmt w:val="` + f + `"/><w:lvlText w:val="` + txt + `"/></w:lvl>`
	}
	f := sample(t, "", `<w:abstractNum w:abstractNumId="7">`+lvl("0", "chineseCounting", "%1、")+lvl("1", "chineseCounting", "（%2）")+
		lvl("2", "decimal", "%3.")+lvl("3", "decimal", "%1.%4")+`</w:abstractNum><w:abstractNum w:abstractNumId="8">`+lvl("0", "bullet", "•")+
		`</w:abstractNum><w:num w:numId="1"><w:abstractNumId w:val="7"/></w:num><w:num w:numId="2"><w:abstractNumId w:val="7"/><w:lvlOverride w:ilvl="2"><w:startOverride w:val="1"/></w:lvlOverride></w:num><w:num w:numId="3"><w:abstractNumId w:val="8"/></w:num>`)
	n := f.Numbering()
	var got []string
	for _, s := range []struct {
		id  string
		lvl int
	}{{"1", 0}, {"1", 1}, {"1", 1}, {"1", 2}, {"1", 2}, {"2", 2}, {"1", 0}, {"1", 1}} {
		l, _, _ := n.Next(s.id, s.lvl)
		got = append(got, l)
	}
	if s := strings.Join(got, " "); s != "一、 （一） （二） 1. 2. 1. 二、 （一）" {
		t.Errorf("编号 = %s", s)
	}
	if _, bullet, ok := n.Next("3", 0); !bullet || !ok {
		t.Error("项目符号")
	}
	if _, _, ok := n.Next("0", 0); ok {
		t.Error("numId 0 表示没有编号")
	}
}

func TestChineseNumber(t *testing.T) {
	for v, s := range map[int]string{1: "一", 10: "十", 11: "十一", 20: "二十", 21: "二十一", 101: "一百零一", 110: "一百一十", 1005: "一千零五"} {
		if got := ChineseNumber(v); got != s {
			t.Errorf("%d = %s，期望 %s", v, got, s)
		}
		if got := ParseChineseNumber(s); got != v {
			t.Errorf("%s = %d", s, got)
		}
	}
	if ParseChineseNumber("甲") != 0 {
		t.Error("不是数字应为 0")
	}
}
