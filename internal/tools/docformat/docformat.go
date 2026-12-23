// Package docformat 提供公文排版工具：识别 Word 文档里各段的作用（标题、主送、各级标题、
// 正文、落款、附件…），按模板统一格式，可套红头与版记，另存为新文件。
//
// 模板在 template.go，识别在 detect.go，套版在 apply.go（底层读写在 internal/docx），
// 本文件负责注册、文件读写与命令行，界面在 gui.go，MCP 工具在 mcp.go。
package docformat

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yockii/work_tool/internal/officeconv"
	"github.com/yockii/work_tool/internal/registry"
	"github.com/yockii/work_tool/internal/settings"
)

var (
	iconTool  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/><path d="M9 11h6"/><path d="M8 15h8"/><path d="M8 18h5"/></svg>`))
	iconClose = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M18 6 6 18"/><path d="m6 6 12 12"/></svg>`))
)

//go:embed skill.md
var skillMarkdown string

func init() {
	registry.Register(registry.Tool{
		Meta: registry.Meta{
			ID:     "docformat",
			Name:   "公文排版",
			Desc:   "Word 文档拖进来，一键套用公文格式，可套红头",
			Accent: ui.Hex("#DC2626"),
			Order:  32,
			Icon:   iconTool,
		},
		NewPage: func() registry.Page { return newPage() },
		SkillMD: skillMarkdown,
		CLI: []registry.CLICommand{{
			Name: "format-doc",
			Usage: "format-doc 文档.docx... [--template 汇报材料|普通公文|红头文件|自定义名] [-o 输出文件夹] [--check] " +
				"[--org 发文机关] [--number 字号] [--signer 签发人] [--cc 抄送] [--issuer 印发机关] [--issue-date 日期] [--seal|--no-seal]",
			Run: runCLI,
		}},
	})
}

// config 是记住的选择与自定义模板。
type config struct {
	Template string     `json:"template"`
	Fields   Fields     `json:"fields"`
	Custom   []Template `json:"custom,omitempty"`
}

func loadConfig() config {
	var c config
	if raw := settings.Load().DocFormat; len(raw) > 0 {
		_ = json.Unmarshal(raw, &c)
	}
	for i := range c.Custom {
		c.Custom[i] = c.Custom[i].normalize()
	}
	return c
}

// reusable 只留下一份文件还能用的内容；发文字号、签发人、密级等每份都不同，不沿用。
func (f Fields) reusable() Fields { return Fields{Org: f.Org, Issuer: f.Issuer, CC: f.CC} }

func (c config) save() {
	c.Fields = c.Fields.reusable()
	if data, err := json.Marshal(c); err == nil {
		_ = settings.Update(func(s *settings.Config) { s.DocFormat = data })
	}
}

func (c config) templates() []Template { return append(Builtin(), c.Custom...) }

// find 按名称或 ID 找模板；空为第一个。
func (c config) find(name string) (Template, error) {
	list := c.templates()
	if name == "" {
		return list[0], nil
	}
	var names []string
	for _, t := range list {
		if t.ID == name || t.Name == name {
			return t, nil
		}
		names = append(names, t.Name)
	}
	return Template{}, fmt.Errorf("没有模板「%s」（有：%s）", name, strings.Join(names, "、"))
}

// Supported 报告能否处理：.docx 直接处理，旧格式借用本机办公软件转换。
func Supported(path string) bool { return officeconv.KindOf(path) == officeconv.KindWriter }

// readSource 读出文档内容；旧格式先转成 .docx。
func readSource(ctx context.Context, path string) ([]byte, error) {
	if !Supported(path) {
		return nil, fmt.Errorf("不支持的文件：%s（请用 Word 文档）", filepath.Base(path))
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".docx", ".docm", ".dotx":
	default:
		p, err := officeconv.ToDocx(ctx, path)
		if err != nil {
			return nil, err
		}
		path = p
	}
	return os.ReadFile(path)
}

// build 按识别结果（roles 为 nil 时用自动识别的）排版。
func build(data []byte, roles []Role, t Template, f Fields) ([]byte, error) {
	d, err := Load(data)
	if err != nil {
		return nil, err
	}
	if roles != nil {
		if len(roles) != len(d.Paras) {
			return nil, errors.New("识别结果与文档对不上，请重新加入文件")
		}
		for i, p := range d.Paras {
			if !p.fixed {
				p.Role = roles[i]
			}
		}
	}
	return d.Apply(t, f)
}

// writeResult 存到 dir（空为原文件所在文件夹），名为「原名_排版.docx」；已存在时另取名字。
func writeResult(src, dir string, data []byte) (string, error) {
	if dir == "" {
		dir = filepath.Dir(src)
	} else if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := strings.TrimSuffix(filepath.Base(src), filepath.Ext(src)) + "_排版"
	for i := 1; ; i++ {
		out := filepath.Join(dir, name+".docx")
		if i > 1 {
			out = filepath.Join(dir, fmt.Sprintf("%s (%d).docx", name, i))
		}
		f, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("无法保存到 %s：%w", dir, err)
		}
		_, err = f.Write(data)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(out)
			return "", err
		}
		return out, nil
	}
}

// fillFields 用文档原有的版头补上没填的发文机关与字号。
func fillFields(f Fields, d *Doc) Fields {
	org, number := d.HeadFields()
	if f.Org == "" {
		f.Org = org
	}
	if f.Number == "" {
		f.Number = number
	}
	return f
}

// checkFields 检查套红必填的内容。
func checkFields(t Template, f Fields) error {
	if t.Red && strings.TrimSpace(f.Org) == "" {
		return errors.New("红头文件要填写发文机关，如「某某公司文件」")
	}
	return nil
}

type cliOptions struct {
	files    []string
	template string
	fields   Fields
	out      string
	check    bool
	seal     *bool
}

func parseArgs(args []string) (cliOptions, error) {
	var o cliOptions
	values := map[string]*string{"--template": &o.template, "-o": &o.out, "--output": &o.out, "--org": &o.fields.Org,
		"--number": &o.fields.Number, "--signer": &o.fields.Signer, "--serial": &o.fields.Serial, "--secret": &o.fields.Secret,
		"--urgent": &o.fields.Urgent, "--cc": &o.fields.CC, "--issuer": &o.fields.Issuer, "--issue-date": &o.fields.IssueDate}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch v := values[a]; {
		case v != nil:
			i++
			if i >= len(args) {
				return o, fmt.Errorf("%s 缺少参数", a)
			}
			*v = args[i]
		case a == "--check":
			o.check = true
		case a == "--seal" || a == "--no-seal":
			b := a == "--seal"
			o.seal = &b
		case strings.HasPrefix(a, "-"):
			return o, fmt.Errorf("未知参数 %s", a)
		default:
			o.files = append(o.files, a)
		}
	}
	if len(o.files) == 0 {
		return o, errors.New("请给出要排版的 Word 文档")
	}
	return o, nil
}

func runCLI(args []string) error {
	o, err := parseArgs(args)
	if err != nil {
		return err
	}
	t, err := loadConfig().find(o.template)
	if err != nil {
		return err
	}
	if o.seal != nil {
		t.Seal = *o.seal
	}
	if list := missingFonts(t.fonts()); len(list) > 0 {
		fmt.Printf("提醒：本机没有安装 %s，打开时会显示成别的字体\n", strings.Join(list, "、"))
	}
	failed := 0
	for _, path := range o.files {
		if err := formatOne(path, t, o); err != nil {
			fmt.Printf("✗ %s：%v\n", filepath.Base(path), err)
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d 个文件没有排版", failed)
	}
	return nil
}

func formatOne(path string, t Template, o cliOptions) error {
	data, err := readSource(context.Background(), path)
	if err != nil {
		return err
	}
	d, err := Load(data)
	if err != nil {
		return err
	}
	for _, n := range d.Notes {
		fmt.Println("  提醒：" + n)
	}
	if o.check {
		fmt.Printf("%s：\n", filepath.Base(path))
		for i, p := range d.Paras {
			fmt.Printf("  %3d [%s] %s%s\n", i+1, p.Role, clip(p.Text, 40), prefix("  ← ", p.Warn))
		}
		return nil
	}
	f := fillFields(o.fields, d)
	if err := checkFields(t, f); err != nil {
		return err
	}
	warn := d.Warnings()
	res, err := d.Apply(t, f)
	if err != nil {
		return err
	}
	out, err := writeResult(path, o.out, res)
	if err != nil {
		return err
	}
	fmt.Printf("✓ %s → %s\n", filepath.Base(path), out)
	if warn > 0 {
		fmt.Printf("  有 %d 处编号可能不对，可用 --check 查看\n", warn)
	}
	return nil
}

func prefix(p, s string) string {
	if s == "" {
		return ""
	}
	return p + s
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// parseRole 按名称找段落作用。
func parseRole(s string) (Role, error) {
	if i := slices.Index(roleNames[:], s); i >= 0 {
		return Role(i), nil
	}
	return Body, fmt.Errorf("没有「%s」这种段落（有：%s）", s, strings.Join(roleNames[:], "、"))
}
