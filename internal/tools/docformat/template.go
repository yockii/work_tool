package docformat

import (
	"fmt"
	"strings"
)

// Font 是一种文字格式。
type Font struct {
	Name string  `json:"name"` // 中文字体
	Size float64 `json:"size"` // 磅
	Bold bool    `json:"bold,omitempty"`
}

// Template 是一套版式。
type Template struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Red  bool   `json:"red,omitempty"`  // 套红：版头与版记
	Seal bool   `json:"seal,omitempty"` // 落款按加盖印章排
	Dash bool   `json:"dash,omitempty"` // 页码两侧加一字线

	Title Font `json:"title"`
	Sub   Font `json:"sub"` // 标题下的单位名称、日期
	H1    Font `json:"h1"`
	H2    Font `json:"h2"`
	H3    Font `json:"h3"`
	H4    Font `json:"h4"`
	Body  Font `json:"body"`
	Table Font `json:"table"`

	Latin string  `json:"latin"` // 数字与字母的字体
	Line  float64 `json:"line"`  // 固定行距（磅）
	// 页边距（毫米）
	Top    float64 `json:"top"`
	Bottom float64 `json:"bottom"`
	Left   float64 `json:"left"`
	Right  float64 `json:"right"`
}

const (
	fontTitle = "方正小标宋简体"
	fontBody  = "仿宋_GB2312"
	fontKai   = "楷体_GB2312"
	fontHei   = "黑体"
	fontSong  = "宋体"
)

// base 是 GB/T 9704—2012 与单位「格式要求」共同的部分。
func base(id, name string) Template {
	return Template{ID: id, Name: name,
		Title: Font{Name: fontTitle, Size: 22}, Sub: Font{Name: fontKai, Size: 16},
		H1: Font{Name: fontHei, Size: 16}, H2: Font{Name: fontKai, Size: 16},
		H3: Font{Name: fontBody, Size: 16}, H4: Font{Name: fontBody, Size: 16},
		Body: Font{Name: fontBody, Size: 16}, Table: Font{Name: fontBody, Size: 12},
		Latin: "Times New Roman", Line: 28, Top: 37, Bottom: 35, Left: 28, Right: 26}
}

// Builtin 是内置模板。
func Builtin() []Template {
	report := base("report", "汇报材料")
	plain := base("official", "普通公文")
	plain.Dash = true
	red := base("red", "红头文件")
	red.Dash, red.Red, red.Seal = true, true, true
	return []Template{report, plain, red}
}

// Fields 是版头与版记里要填的内容；空的不排。
type Fields struct {
	Org    string `json:"org"`    // 发文机关标志，如「某某公司文件」
	Number string `json:"number"` // 发文字号
	Signer string `json:"signer"` // 签发人（上行文）
	Serial string `json:"serial"` // 份号
	Secret string `json:"secret"` // 密级和保密期限
	Urgent string `json:"urgent"` // 紧急程度

	CC        string `json:"cc"`         // 抄送
	Issuer    string `json:"issuer"`     // 印发机关
	IssueDate string `json:"issue_date"` // 印发日期
}

// 中文字号与磅值。
var sizeNames = []struct {
	Name string
	Pt   float64
}{{"初号", 42}, {"小初", 36}, {"一号", 26}, {"小一", 24}, {"二号", 22}, {"小二", 18}, {"三号", 16}, {"小三", 15},
	{"四号", 14}, {"小四", 12}, {"五号", 10.5}, {"小五", 9}}

func sizeLabel(pt float64) string {
	for _, s := range sizeNames {
		if s.Pt == pt {
			return s.Name
		}
	}
	return strings.TrimSuffix(fmt.Sprintf("%.1f", pt), ".0") + "磅"
}

// normalize 补全从设置里读出的模板，避免缺项或离谱的值排坏文档。
func (t Template) normalize() Template {
	d := base(t.ID, t.Name)
	for _, f := range []struct{ v, def *Font }{{&t.Title, &d.Title}, {&t.Sub, &d.Sub}, {&t.H1, &d.H1}, {&t.H2, &d.H2},
		{&t.H3, &d.H3}, {&t.H4, &d.H4}, {&t.Body, &d.Body}, {&t.Table, &d.Table}} {
		if f.v.Name == "" {
			f.v.Name = f.def.Name
		}
		if f.v.Size < 5 || f.v.Size > 100 {
			f.v.Size = f.def.Size
		}
	}
	if t.Latin == "" {
		t.Latin = d.Latin
	}
	if t.Line < 8 || t.Line > 100 {
		t.Line = d.Line
	}
	for _, m := range []struct{ v, def *float64 }{{&t.Top, &d.Top}, {&t.Bottom, &d.Bottom}, {&t.Left, &d.Left}, {&t.Right, &d.Right}} {
		if *m.v < 5 || *m.v > 80 {
			*m.v = *m.def
		}
	}
	return t
}

// fonts 列出模板用到的字体（去重），用来检查是否已安装。
func (t Template) fonts() []string {
	var list []string
	seen := map[string]bool{}
	for _, f := range []string{t.Title.Name, t.Sub.Name, t.H1.Name, t.H2.Name, t.H3.Name, t.H4.Name, t.Body.Name, t.Table.Name, t.Latin} {
		if !seen[f] {
			seen[f] = true
			list = append(list, f)
		}
	}
	return list
}
