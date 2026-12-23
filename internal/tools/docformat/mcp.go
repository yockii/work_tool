package docformat

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// RegisterMCP 注册公文排版的 MCP 工具。
func RegisterMCP(s *mcp.Server) {
	mcp.AddTool(s, &mcp.Tool{
		Name: "format_document",
		Description: "把 Word 文档排成规范的公文格式（GB/T 9704：字体字号、行距、页边距、各级标题、落款、页码），可套红头与版记；" +
			"只改格式、不改文字，另存为「原名_排版.docx」。先用 check=true 查看每段被识别成什么、编号有无问题；" +
			"识别不对的用 roles 指定（段落序号 → 作用）。",
	}, handler)
}

type input struct {
	Path      string            `json:"path" jsonschema:"Word 文档路径（.docx；.doc/.wps 等借用本机办公软件转换）"`
	Template  string            `json:"template,omitempty" jsonschema:"模板：汇报材料（默认）、普通公文、红头文件，或用户自定义的模板名"`
	Check     bool              `json:"check,omitempty" jsonschema:"只识别、不生成文件"`
	Roles     map[string]string `json:"roles,omitempty" jsonschema:"改正识别结果：键为段落序号（从 1 起），值为作用名，如 正文、标题、副标题、主送单位、一级标题、二级标题、三级标题、署名、日期、附件说明、保持原样"`
	OutputDir string            `json:"output_dir,omitempty" jsonschema:"输出文件夹（缺省与原文件相同）"`
	Seal      *bool             `json:"seal,omitempty" jsonschema:"落款是否按加盖印章排（缺省随模板）"`

	Org       string `json:"org,omitempty" jsonschema:"红头：发文机关标志，如「某某公司文件」"`
	Number    string `json:"number,omitempty" jsonschema:"红头：发文字号，如「某发〔2026〕1号」"`
	Signer    string `json:"signer,omitempty" jsonschema:"红头：签发人，仅上行文"`
	CC        string `json:"cc,omitempty" jsonschema:"版记：抄送机关"`
	Issuer    string `json:"issuer,omitempty" jsonschema:"版记：印发机关"`
	IssueDate string `json:"issue_date,omitempty" jsonschema:"版记：印发日期"`
}

type paraOut struct {
	Index   int    `json:"index"`
	Role    string `json:"role"`
	Text    string `json:"text"`
	Warning string `json:"warning,omitempty"`
}

type output struct {
	Output       string    `json:"output,omitempty"`
	Notes        []string  `json:"notes,omitempty"`
	MissingFonts []string  `json:"missing_fonts,omitempty"`
	Paragraphs   []paraOut `json:"paragraphs"`
}

func handler(ctx context.Context, req *mcp.CallToolRequest, in input) (*mcp.CallToolResult, output, error) {
	out := output{Paragraphs: []paraOut{}}
	if in.Path == "" {
		return nil, out, errors.New("请给出文档路径 path")
	}
	t, err := loadConfig().find(in.Template)
	if err != nil {
		return nil, out, err
	}
	if in.Seal != nil {
		t.Seal = *in.Seal
	}
	data, err := readSource(ctx, in.Path)
	if err != nil {
		return nil, out, err
	}
	d, err := Load(data)
	if err != nil {
		return nil, out, err
	}
	for key, name := range in.Roles {
		i, err := strconv.Atoi(key)
		if err != nil {
			return nil, out, fmt.Errorf("roles 的键应为段落序号：%s", key)
		}
		r, err := parseRole(name)
		if err != nil {
			return nil, out, err
		}
		if i < 1 || i > len(d.Paras) {
			return nil, out, fmt.Errorf("没有第 %d 段（共 %d 段）", i, len(d.Paras))
		}
		if !d.Paras[i-1].fixed {
			d.Paras[i-1].Role = r
		}
	}
	d.Check()
	out.Notes, out.MissingFonts = d.Notes, missingFonts(t.fonts())
	for i, p := range d.Paras {
		out.Paragraphs = append(out.Paragraphs, paraOut{i + 1, p.Role.String(), clip(p.Text, 60), p.Warn})
	}
	if in.Check {
		return nil, out, nil
	}
	f := fillFields(Fields{Org: in.Org, Number: in.Number, Signer: in.Signer, CC: in.CC, Issuer: in.Issuer, IssueDate: in.IssueDate}, d)
	if err := checkFields(t, f); err != nil {
		return nil, out, err
	}
	res, err := d.Apply(t, f)
	if err != nil {
		return nil, out, err
	}
	out.Output, err = writeResult(in.Path, in.OutputDir, res)
	return nil, out, err
}
