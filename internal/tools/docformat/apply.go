package docformat

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/yockii/work_tool/internal/docx"
)

// Apply 按模板与各段的作用重新排版，返回新文档的内容。d 会被改动，不能再次使用。
//
// 只动格式：写出前会核对正文文字与原文一致（除了被清掉的空格、空行，以及套红时
// 由新版头、新版记取代的旧内容），不一致就报错而不是交出有问题的文件。
func (d *Doc) Apply(t Template, f Fields) ([]byte, error) {
	t = t.normalize()
	body := d.file.Body()
	drop := func(p *Para) bool { return t.Red && (p.Role == OldHead || p.Role == Imprint) }

	before := ""
	for _, b := range d.blocks {
		if b.para == nil || !drop(b.para) {
			before += squeeze(b.node)
		}
	}

	if err := d.addStyles(t); err != nil {
		return nil, err
	}
	out := d.layout(t, drop)
	after := ""
	for _, n := range out {
		after += squeeze(n)
	}
	if before != after {
		return nil, errors.New("排版后文字与原文对不上，已停止，没有生成文件。请把这份文档的情况告诉我们")
	}

	if t.Red {
		out = append(headNodes(t, f), out...)
	}
	out = d.withImprint(out, t, f)
	body.Children = out
	d.stripMarks(body)
	if err := d.setPages(t); err != nil {
		return nil, err
	}
	return d.file.Bytes()
}

// squeeze 取出一个块里的全部可见文字，去掉空白。
func squeeze(n *docx.Node) string {
	var b strings.Builder
	eachText(n, func(x *docx.Node) {
		if x.Name == "w:t" {
			b.WriteString(nodeText(x))
		}
	})
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(spaces+"\r\n", r) {
			return -1
		}
		return r
	}, b.String())
}

func (d *Doc) stripMarks(n *docx.Node) {
	n.Walk(func(c *docx.Node) bool {
		if c.Name == "w:pPr" {
			c.Attrs = slices.DeleteFunc(c.Attrs, func(a docx.Attr) bool { return a.Name == "wt:bullet" })
		}
		return true
	})
}

// ---- 样式 ----

// styleID 是各作用对应的样式。
var styleID = map[Role]string{Body: "GwBody", Title: "GwTitle", Sub: "GwSub", Address: "GwAddress", Chapter: "GwChapter",
	Article: "GwBody", H1: "GwH1", H2: "GwH2", H3: "GwH3", H4: "GwH4", AttachNote: "GwBody", SignOrg: "GwSign", SignDate: "GwSign",
	Remark: "GwBody", AttachHead: "GwAttach", AttachName: "GwTitle", Imprint: "GwImprint"}

func half(pt float64) string { return strconv.Itoa(int(math.Round(pt * 2))) }
func twips(pt float64) int   { return int(math.Round(pt * 20)) }
func mm(v float64) int       { return int(math.Round(v * 1440 / 25.4)) }

func rFonts(cn, latin string) *docx.Node {
	return docx.E("w:rFonts", "w:ascii", latin, "w:eastAsia", cn, "w:hAnsi", latin, "w:cs", latin)
}

func flag(name string, v bool) *docx.Node {
	return docx.E(name, "w:val", map[bool]string{true: "1", false: "0"}[v])
}

func (d *Doc) addStyles(t Template) error {
	name := d.file.Related("styles")
	root, err := d.file.Tree(name)
	if err != nil {
		return err
	}
	if root == nil {
		root = docx.E("w:styles", "xmlns:w", "http://schemas.openxmlformats.org/wordprocessingml/2006/main")
		if _, err := d.file.AddPart("styles", "styles",
			"application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml", root); err != nil {
			return err
		}
	}
	type def struct {
		id, name string
		font     Font
		jc       string
		indent   bool // 首行缩进两字
		outline  int  // 大纲级别；-1 无
		keep     bool // 与下段同页
	}
	defs := []def{
		{"GwBody", "公文正文", t.Body, "both", true, -1, false},
		{"GwTitle", "公文标题", t.Title, "center", false, -1, true},
		{"GwSub", "公文副标题", t.Sub, "center", false, -1, false},
		{"GwAddress", "公文主送", t.Body, "both", false, -1, false},
		{"GwChapter", "公文章", t.H1, "center", false, 0, true},
		{"GwH1", "公文一级标题", t.H1, "both", true, 0, true},
		{"GwH2", "公文二级标题", t.H2, "both", true, 1, true},
		{"GwH3", "公文三级标题", t.H3, "both", true, 2, false},
		{"GwH4", "公文四级标题", t.H4, "both", true, 3, false},
		{"GwSign", "公文落款", t.Body, "right", false, -1, false},
		{"GwAttach", "公文附件标识", Font{Name: fontHei, Size: t.Body.Size}, "left", false, -1, true},
		{"GwImprint", "公文版记", Font{Name: t.Body.Name, Size: 14}, "both", false, -1, false},
		{"GwTable", "公文表格", t.Table, "", false, -1, false},
	}
	for _, s := range defs {
		root.Children = slices.DeleteFunc(root.Children, func(n *docx.Node) bool {
			return n.Name == "w:style" && (n.Get("w:styleId") == s.id || n.Child("w:name").Get("w:val") == s.name)
		})
		pr := docx.E("w:pPr")
		if s.keep {
			pr.Add(docx.E("w:keepNext"))
		}
		pr.Add(flag("w:widowControl", false), docx.E("w:kinsoku"), docx.E("w:overflowPunct"),
			docx.E("w:topLinePunct", "w:val", "0"), docx.E("w:autoSpaceDE", "w:val", "0"), docx.E("w:autoSpaceDN", "w:val", "0"))
		line := docx.E("w:spacing", "w:before", "0", "w:beforeAutospacing", "0", "w:after", "0", "w:afterAutospacing", "0",
			"w:line", strconv.Itoa(twips(t.Line)), "w:lineRule", "exact")
		if s.id == "GwTable" {
			line.Set("w:line", "240")
			line.Set("w:lineRule", "auto")
		}
		pr.Add(line)
		ind := docx.E("w:ind", "w:left", "0", "w:right", "0", "w:firstLineChars", "0", "w:firstLine", "0")
		if s.indent {
			ind.Set("w:firstLineChars", "200")
			ind.Set("w:firstLine", strconv.Itoa(twips(s.font.Size*2)))
		}
		pr.Add(ind)
		if s.jc != "" {
			pr.Add(docx.E("w:jc", "w:val", s.jc))
		}
		if s.outline >= 0 {
			pr.Add(docx.E("w:outlineLvl", "w:val", strconv.Itoa(s.outline)))
		}
		root.Add(docx.E("w:style", "w:type", "paragraph", "w:customStyle", "1", "w:styleId", s.id).Add(
			docx.E("w:name", "w:val", s.name), docx.E("w:qFormat"), pr,
			docx.E("w:rPr").Add(rFonts(s.font.Name, t.Latin), flag("w:b", s.font.Bold), flag("w:bCs", s.font.Bold),
				flag("w:i", false), flag("w:iCs", false), docx.E("w:color", "w:val", "000000"), docx.E("w:spacing", "w:val", "0"),
				docx.E("w:kern", "w:val", "0"), docx.E("w:sz", "w:val", half(s.font.Size)), docx.E("w:szCs", "w:val", half(s.font.Size)))))
	}
	return nil
}

// ---- 段落 ----

func blank(style string) *docx.Node {
	return docx.E("w:p").Add(docx.E("w:pPr").Add(docx.E("w:pStyle", "w:val", style)))
}

// layout 依次排好每个块。空行全部去掉，再按公文的要求补上。
func (d *Doc) layout(t Template, drop func(*Para) bool) []*docx.Node {
	var out []*docx.Node
	var marks []*docx.Node // 被清掉的空行里的书签，挪到下一段
	var prev Role = -1     // 上一个有内容的段落的作用
	last := -1             // out 里上一个正文段落的位置
	var orgs []*Para       // 等着与日期对位的署名
	gap := func(n int, keep bool) {
		for range n {
			b := blank("GwBody")
			if keep {
				b.Child("w:pPr").Add(docx.E("w:keepNext"))
			}
			out = append(out, b)
		}
	}
	for i := 0; i < len(d.blocks); i++ {
		b := d.blocks[i]
		if b.para == nil {
			if b.node.Name == "w:sectPr" {
				out = append(out, b.node)
				continue
			}
			if b.node.Name == "w:tbl" {
				if prev == Title || prev == Sub {
					gap(1, false)
				}
				formatTable(b.node)
				fitTable(b.node, mm(textWidthMM-t.Left-t.Right))
			}
			out = append(out, b.node)
			prev, last = Keep, -1
			continue
		}
		p, n := b.para, b.node
		if p.blank && !p.fixed {
			if n.Contains("w:sectPr") || hasPageBreak(n) {
				resetPara(n, "GwBody")
				out = append(out, n)
				continue
			}
			for _, c := range n.Children {
				if c.Name == "w:bookmarkStart" || c.Name == "w:bookmarkEnd" {
					marks = append(marks, c)
				}
			}
			continue
		}
		if drop(p) {
			if s := n.Child("w:pPr").Child("w:sectPr"); s != nil {
				e := blank("GwBody")
				e.Child("w:pPr").Add(s)
				out = append(out, e)
			}
			continue
		}
		if len(marks) > 0 {
			at := slices.Index(n.Children, ppr(n)) + 1
			n.Children = slices.Insert(n.Children, at, marks...)
			marks = nil
		}

		// 段前的空行
		switch p.Role {
		case AttachNote:
			if prev == AttachNote {
				addKeepNext(out[last])
			} else if prev >= 0 {
				gap(1, false)
			}
		case SignOrg, SignDate:
			if prev != SignOrg && prev >= 0 {
				k := 1
				if t.Seal {
					k = 2 // 留出盖章的位置
				}
				if last >= 0 { // 落款不单独落在一页上
					addKeepNext(out[last])
				}
				gap(k, true)
			}
		case AttachName:
			if prev == AttachHead {
				gap(1, true)
			}
		default:
			if prev == Title || prev == Sub || prev == AttachName {
				if p.Role != Title && p.Role != Sub && p.Role != AttachName {
					gap(1, false)
				}
			}
		}
		if (p.Role == Title || p.Role == OldHead) && prev == AttachHead {
			gap(1, true)
		}

		d.formatPara(p, t)
		switch p.Role {
		case SignOrg:
			setIndent(n, 0, 200, t.Body.Size)
			addKeepNext(n)
			orgs = append(orgs, p)
		case SignDate:
			placeSign(orgs, p, t)
			orgs = nil
		case AttachHead:
			if prev >= 0 {
				insertPr(n, docx.E("w:pageBreakBefore"))
			}
		}
		out = append(out, n)
		prev, last = p.Role, len(out)-1
	}
	return out
}

func hasPageBreak(n *docx.Node) bool {
	found := false
	n.Walk(func(c *docx.Node) bool {
		found = found || c.Name == "w:br" && c.Get("w:type") == "page"
		return !found
	})
	return found
}

func addKeepNext(n *docx.Node) {
	if n.Name == "w:p" && n.Child("w:pPr").Child("w:keepNext") == nil {
		insertPr(n, docx.E("w:keepNext"))
	}
}

// placeSign 按国标摆放署名与日期（右边各空几个字）。
func placeSign(orgs []*Para, date *Para, t Template) {
	wd, wo := width(date.Text), 0.0
	for _, o := range orgs {
		wo = max(wo, width(o.Text))
	}
	right := 2.0
	if t.Seal {
		right = 4
		if (wo-wd)/2 > 4 { // 署名很长：日期相应左移，两者仍居中对齐
			right = (wo - wd) / 2
		}
		for _, o := range orgs { // 署名以日期为准居中
			setIndent(o.node, 0, int((right+(wd-width(o.Text))/2)*100), t.Body.Size)
		}
	} else if len(orgs) > 0 {
		if ro := 2.0; wd > wo { // 日期比署名长：日期右空二字，署名相应左移
			for _, o := range orgs {
				setIndent(o.node, 0, int((ro+2+wd-width(o.Text))*100), t.Body.Size)
			}
		} else { // 署名右空二字，日期首字比署名首字右移二字
			right = wo - wd
		}
	}
	setIndent(date.node, 0, int(right*100), t.Body.Size)
}

// width 估算文字宽度（单位：汉字）。
func width(s string) (w float64) {
	for _, r := range s {
		if r < 0x2000 {
			w += 0.5
		} else {
			w++
		}
	}
	return w
}

// setIndent 设置左右缩进，单位是百分之一字。
func setIndent(p *docx.Node, left, right int, size float64) {
	pr := ppr(p)
	pr.Drop("w:ind")
	tw := func(c int) string { return strconv.Itoa(int(float64(c) / 100 * size * 20)) }
	// 只写长度、不写「字符」单位：后者按文档默认字号换算，不是这一段的字号
	insertPr(p, docx.E("w:ind", "w:left", tw(left), "w:right", tw(right), "w:firstLineChars", "0", "w:firstLine", "0"))
}

// pPr 子元素的规定顺序（只列会用到的）；顺序不对时 Word 会报文件损坏。
var pprOrder = []string{"w:pStyle", "w:keepNext", "w:keepLines", "w:pageBreakBefore", "w:framePr", "w:widowControl", "w:numPr",
	"w:suppressLineNumbers", "w:pBdr", "w:shd", "w:tabs", "w:suppressAutoHyphens", "w:kinsoku", "w:wordWrap", "w:overflowPunct",
	"w:topLinePunct", "w:autoSpaceDE", "w:autoSpaceDN", "w:bidi", "w:adjustRightInd", "w:snapToGrid", "w:spacing", "w:ind",
	"w:contextualSpacing", "w:mirrorIndents", "w:suppressOverlap", "w:jc", "w:textDirection", "w:textAlignment",
	"w:textboxTightWrap", "w:outlineLvl", "w:divId", "w:cnfStyle", "w:rPr", "w:sectPr", "w:pPrChange"}

// insertPr 把一项段落属性放到规定的位置。
func insertPr(p, prop *docx.Node) {
	insertOrdered(ppr(p), prop, pprOrder)
}

func insertOrdered(parent, n *docx.Node, order []string) {
	rank := func(name string) int {
		if i := slices.Index(order, name); i >= 0 {
			return i
		}
		return len(order)
	}
	at := slices.IndexFunc(parent.Children, func(c *docx.Node) bool { return rank(c.Name) > rank(n.Name) })
	if at < 0 {
		at = len(parent.Children)
	}
	parent.Children = slices.Insert(parent.Children, at, n)
}

// resetPara 去掉段落原有的格式，改用指定样式；分节与列表信息按需保留。
func resetPara(p *docx.Node, style string) {
	pr := ppr(p)
	bullet := pr.Get("wt:bullet") != ""
	pr.Children = slices.DeleteFunc(pr.Children, func(c *docx.Node) bool {
		switch c.Name {
		case "w:sectPr":
			return false
		case "w:numPr", "w:ind", "w:tabs":
			return !bullet
		}
		return true
	})
	insertPr(p, docx.E("w:pStyle", "w:val", style))
}

func (d *Doc) formatPara(p *Para, t Template) {
	n := p.node
	switch p.Role {
	case Keep, OldHead:
		return
	case Figure:
		resetPara(n, "GwBody")
		autoLine(n)
		setIndent(n, 0, 0, t.Body.Size)
		insertPr(n, docx.E("w:jc", "w:val", "center"))
		return
	}
	trimStart(n)
	style := styleID[p.Role]
	// 「一、×××。正文……」：标题与正文写在同一段，只有第一句用标题的字体
	lead := 0
	if p.Role == H1 || p.Role == H2 {
		if s := []rune(strings.TrimRight(plain(n), spaces)); len(s) > 0 {
			if k := slices.Index(s, '。'); k >= 0 && k < len(s)-1 {
				lead = k + 1
				style = styleID[Body]
			}
		}
	}
	if p.Role == Article { // 「第×条」三字用黑体，条文用正文字体
		lead = runes(reArticle.FindString(p.Text))
	}
	resetPara(n, style)
	cleanRuns(n, false)
	if lead > 0 {
		f := t.H1
		if p.Role == H2 {
			f = t.H2
		}
		styleLead(n, lead, f, t.Latin)
	}
	if p.object {
		autoLine(n) // 固定行距会把图片、公式切掉
	}
	if p.Role == AttachNote && level(p.Text) == H3 { // 第二个及以后的附件与第一个的序号对齐
		setIndent(n, 500, 0, t.Body.Size)
	}
}

func autoLine(n *docx.Node) {
	insertPr(n, docx.E("w:spacing", "w:before", "0", "w:after", "0", "w:line", "240", "w:lineRule", "auto"))
}

// trimStart 去掉段首用来冒充缩进的空格与制表符。
func trimStart(p *docx.Node) {
	done := false
	eachText(p, func(x *docx.Node) {
		if done {
			return
		}
		if x.Name == "w:tab" {
			x.Name, x.Attrs = "w:t", nil // 变成空文字
			return
		}
		if x.Name != "w:t" {
			done = true
			return
		}
		s := nodeText(x)
		cut := strings.TrimLeft(s, spaces)
		if cut != s {
			x.Children = nil
			if cut != "" {
				x.Children = []*docx.Node{{Text: cut}}
			}
		}
		done = cut != ""
	})
}

// cleanRuns 去掉文字自带的字体、字号、颜色等，只留上下标、下划线、隐藏；bold 决定是否保留加粗。
// 脚注、批注等引用标记不动。
func cleanRuns(p *docx.Node, bold bool) {
	p.Walk(func(n *docx.Node) bool {
		if slices.Contains(objects, n.Name) || n.Name == "w:del" {
			return false
		}
		if n.Name != "w:r" {
			return true
		}
		if n.Contains("w:footnoteReference", "w:endnoteReference", "w:commentReference", "w:annotationRef") {
			return false
		}
		old := n.Child("w:rPr")
		pr := docx.E("w:rPr").Add(docx.E("w:rFonts", "w:hint", "eastAsia")) // 引号、省略号按中文字体显示
		keep := []string{"w:vanish", "w:u", "w:vertAlign"}
		if bold {
			keep = append([]string{"w:b", "w:bCs"}, keep...)
		}
		for _, k := range keep {
			if c := old.Child(k); c != nil {
				pr.Add(c)
			}
		}
		n.Drop("w:rPr")
		n.Children = slices.Insert(n.Children, 0, pr)
		return false
	})
}

// styleLead 让段落开头的 count 个字用标题字体，必要时把文字拆开。
func styleLead(p *docx.Node, count int, f Font, latin string) {
	for i := 0; i < len(p.Children) && count > 0; i++ {
		r := p.Children[i]
		if r.Name != "w:r" {
			if s := plain(r); r.Name != "w:pPr" && s != "" {
				return // 夹着超链接等：到此为止
			}
			continue
		}
		s := []rune(plain(r))
		if len(s) > count {
			ts := 0
			for _, c := range r.Children {
				if c.Name != "w:rPr" {
					ts++
				}
			}
			if ts != 1 || r.Child("w:t") == nil {
				return // 混着制表符等，不拆
			}
			rest := r.Clone()
			setText(r, string(s[:count]))
			setText(rest, string(s[count:]))
			p.Children = slices.Insert(p.Children, i+1, rest)
			s = s[:count]
		}
		count -= len(s)
		pr := r.Child("w:rPr")
		pr.Drop("w:rFonts")
		fonts := rFonts(f.Name, latin)
		fonts.Set("w:hint", "eastAsia")
		pr.Children = slices.Insert(pr.Children, 0, fonts)
		if f.Bold {
			pr.Children = slices.Insert(pr.Children, 1, flag("w:b", true))
		}
	}
}

func setText(r *docx.Node, s string) {
	t := r.Child("w:t")
	t.Set("xml:space", "preserve")
	t.Children = []*docx.Node{{Text: s}}
}

// formatTable 统一表格里的字体字号，行不跨页断开；对齐、边框与加粗不动。
func formatTable(tbl *docx.Node) {
	tbl.Walk(func(n *docx.Node) bool {
		switch n.Name {
		case "w:tr":
			pr := n.Child("w:trPr")
			if pr == nil {
				pr = docx.E("w:trPr")
				at := slices.IndexFunc(n.Children, func(c *docx.Node) bool { return c.Name != "w:tblPrEx" })
				n.Children = slices.Insert(n.Children, max(at, 0), pr)
			}
			pr.Drop("w:cantSplit")
			pr.Add(docx.E("w:cantSplit"))
		case "w:p":
			pr := ppr(n)
			pr.Drop("w:pStyle", "w:spacing", "w:rPr", "w:snapToGrid")
			if n.Contains("w:numPr") {
				return false // 带自动编号的单元格保留原样
			}
			insertPr(n, docx.E("w:pStyle", "w:val", "GwTable"))
			cleanRuns(n, true)
			return false
		}
		return true
	})
}

// fitTable 把比版心还宽的表格按比例收窄并居中，不再伸出页边。
func fitTable(tbl *docx.Node, limit int) {
	total := 0
	grid := tbl.Child("w:tblGrid")
	if grid == nil {
		return
	}
	num := func(n *docx.Node) int { v, _ := strconv.Atoi(n.Get("w:w")); return v }
	for _, g := range grid.Children {
		total += num(g)
	}
	pr := tbl.Child("w:tblPr")
	if total <= limit || pr == nil || pr.Child("w:tblpPr") != nil {
		return
	}
	scale := func(n *docx.Node) {
		if n != nil && (n.Get("w:type") == "" || n.Get("w:type") == "dxa") && num(n) > 0 {
			n.Set("w:w", strconv.Itoa(num(n)*limit/total))
		}
	}
	for _, g := range grid.Children {
		scale(g)
	}
	scale(pr.Child("w:tblW"))
	pr.Drop("w:tblInd", "w:jc")
	insertOrdered(pr, docx.E("w:jc", "w:val", "center"), []string{"w:tblStyle", "w:tblpPr", "w:tblOverlap", "w:bidiVisual",
		"w:tblStyleRowBandSize", "w:tblStyleColBandSize", "w:tblW", "w:jc", "w:tblCellSpacing", "w:tblInd", "w:tblBorders", "w:shd",
		"w:tblLayout", "w:tblCellMar", "w:tblLook"})
	for _, row := range tbl.Children {
		for _, cell := range row.Children {
			if cell.Name == "w:tc" {
				scale(cell.Child("w:tcPr").Child("w:tcW"))
			}
		}
	}
}

// ---- 版头与版记 ----

func run(text string, props ...*docx.Node) *docx.Node {
	return docx.E("w:r").Add(docx.E("w:rPr").Add(props...),
		docx.E("w:t", "xml:space", "preserve").Add(&docx.Node{Text: text}))
}

func hint() *docx.Node { return docx.E("w:rFonts", "w:hint", "eastAsia") }

func fontOf(cn, latin string) *docx.Node {
	n := rFonts(cn, latin)
	n.Set("w:hint", "eastAsia")
	return n
}

const textWidthMM = 210.0

// markSize 决定发文机关标志的字号与横向缩放：尽量大，但不超出版心。
func markSize(name string, widthPt float64) (size float64, scale int) {
	n := max(width(name), 1)
	size = math.Min(54, widthPt*0.96/n)
	if size >= 36 {
		return math.Floor(size), 100
	}
	size = 36 // 名称长：保持高度，把字压扁一些
	scale = int(widthPt * 0.98 / (n * size) * 100)
	if scale < 60 {
		scale = 60
		size = math.Floor(widthPt * 0.98 / (n * 0.6))
	}
	return size, scale
}

// headNodes 排出版头：份号、密级、紧急程度，发文机关标志，发文字号与签发人，红色分隔线。
func headNodes(t Template, f Fields) (out []*docx.Node) {
	top := 0
	for _, s := range []struct{ text, font string }{{f.Serial, t.Body.Name}, {f.Secret, fontHei}, {f.Urgent, fontHei}} {
		if s.text = strings.TrimSpace(s.text); s.text != "" {
			p := blank("GwAddress")
			out = append(out, p.Add(run(s.text, fontOf(s.font, t.Latin))))
			top++
		}
	}
	const red = "FF0000"
	org := strings.TrimSpace(f.Org)
	if org != "" {
		size, scale := markSize(org, (textWidthMM-t.Left-t.Right)/25.4*72)
		// 标志上边缘距版心上边缘 35 毫米
		before := max(35/25.4*72-float64(top)*t.Line, 0)
		p := blank("GwTitle")
		insertPr(p, docx.E("w:spacing", "w:before", strconv.Itoa(twips(before)), "w:after", "0",
			"w:line", strconv.Itoa(twips(size*1.2)), "w:lineRule", "exact"))
		out = append(out, p.Add(run(org, fontOf(t.Title.Name, t.Latin), docx.E("w:color", "w:val", red),
			docx.E("w:w", "w:val", strconv.Itoa(scale)), docx.E("w:sz", "w:val", half(size)), docx.E("w:szCs", "w:val", half(size)))))
	}
	out = append(out, blank("GwBody"), blank("GwBody"))

	number, signer := strings.TrimSpace(f.Number), strings.TrimSpace(f.Signer)
	p := blank("GwAddress")
	// 发文字号之下 4 毫米为红色分隔线：用段落下边框，与版心等宽
	insertPr(p, docx.E("w:pBdr").Add(docx.E("w:bottom", "w:val", "single", "w:sz", "12", "w:space", "11", "w:color", red)))
	if signer == "" {
		insertPr(p, docx.E("w:jc", "w:val", "center"))
		p.Add(run(number, hint()))
	} else { // 上行文：字号居左空一字，签发人居右空一字
		w := mm(textWidthMM - t.Left - t.Right)
		one := twips(t.Body.Size)
		insertPr(p, docx.E("w:tabs").Add(docx.E("w:tab", "w:val", "right", "w:pos", strconv.Itoa(w-one))))
		p.Add(run("\u3000"+number, hint()), docx.E("w:r").Add(docx.E("w:tab")),
			run("签发人：", hint()), run(signer, fontOf(t.H2.Name, t.Latin)))
	}
	return append(out, p, blank("GwBody"), blank("GwBody"))
}

// withImprint 在末尾加上版记：贴着最后一页版心的下边缘。
func (d *Doc) withImprint(out []*docx.Node, t Template, f Fields) []*docx.Node {
	cc, issuer, date := strings.TrimSpace(f.CC), strings.TrimSpace(f.Issuer), strings.TrimSpace(f.IssueDate)
	if !t.Red || cc == "" && issuer == "" && date == "" {
		return out
	}
	w := mm(textWidthMM - t.Left - t.Right)
	border := func(name string, sz int) *docx.Node {
		return docx.E(name, "w:val", "single", "w:sz", strconv.Itoa(sz), "w:space", "0", "w:color", "000000")
	}
	const thick, thin = 8, 6 // 八分之一磅：约 0.35 毫米与 0.25 毫米
	var rows []*docx.Node
	row := func(p *docx.Node) {
		rows = append(rows, docx.E("w:tr").Add(docx.E("w:trPr").Add(docx.E("w:cantSplit")),
			docx.E("w:tc").Add(docx.E("w:tcPr").Add(docx.E("w:tcW", "w:w", strconv.Itoa(w), "w:type", "dxa"),
				docx.E("w:tcMar").Add(docx.E("w:left", "w:w", "0", "w:type", "dxa"), docx.E("w:right", "w:w", "0", "w:type", "dxa"))), p)))
	}
	if cc != "" {
		if !strings.HasPrefix(cc, "抄送") && !strings.HasPrefix(cc, "主送") {
			cc = "抄送：" + cc
		}
		if !strings.HasSuffix(cc, "。") {
			cc += "。"
		}
		p := blank("GwImprint")
		// 左右各空一字，回行与冒号后的首字对齐
		insertPr(p, docx.E("w:ind", "w:left", "1120", "w:right", "280", "w:hanging", "840"))
		row(p.Add(run(cc, hint())))
	}
	if issuer != "" || date != "" {
		if date != "" && !strings.HasSuffix(date, "印发") {
			date += "印发"
		}
		p := blank("GwImprint")
		insertPr(p, docx.E("w:tabs").Add(docx.E("w:tab", "w:val", "right", "w:pos", strconv.Itoa(w-280))))
		insertPr(p, docx.E("w:ind", "w:left", "280", "w:right", "280", "w:firstLine", "0"))
		row(p.Add(run(issuer, hint()), docx.E("w:r").Add(docx.E("w:tab")), run(date, hint())))
	}
	tbl := docx.E("w:tbl").Add(docx.E("w:tblPr").Add(
		docx.E("w:tblpPr", "w:leftFromText", "0", "w:rightFromText", "0", "w:vertAnchor", "margin", "w:horzAnchor", "margin",
			"w:tblpXSpec", "center", "w:tblpYSpec", "bottom"),
		docx.E("w:tblOverlap", "w:val", "never"),
		docx.E("w:tblW", "w:w", strconv.Itoa(w), "w:type", "dxa"),
		docx.E("w:tblBorders").Add(border("w:top", thick), border("w:bottom", thick), border("w:insideH", thin)),
		docx.E("w:tblLayout", "w:type", "fixed"),
		docx.E("w:tblCellMar").Add(docx.E("w:left", "w:w", "0", "w:type", "dxa"), docx.E("w:right", "w:w", "0", "w:type", "dxa"))),
		docx.E("w:tblGrid").Add(docx.E("w:gridCol", "w:w", strconv.Itoa(w)))).Add(rows...)
	at := len(out)
	if at > 0 && out[at-1].Name == "w:sectPr" {
		at--
	}
	return slices.Insert(out, at, tbl, blank("GwImprint"))
}

// ---- 页面 ----

var sectOrder = []string{"w:headerReference", "w:footerReference", "w:footnotePr", "w:endnotePr", "w:type", "w:pgSz", "w:pgMar",
	"w:paperSrc", "w:pgBorders", "w:lnNumType", "w:pgNumType", "w:cols", "w:formProt", "w:vAlign", "w:noEndnote", "w:titlePg",
	"w:textDirection", "w:bidi", "w:rtlGutter", "w:docGrid", "w:printerSettings", "w:sectPrChange"}

const wNS = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"

// setPages 设置每一节的纸张、页边距、每页行数与页码。
func (d *Doc) setPages(t Template) error {
	body := d.file.Body()
	var sects []*docx.Node
	body.Walk(func(n *docx.Node) bool {
		if n.Name == "w:sectPr" {
			sects = append(sects, n)
			return false
		}
		return true
	})
	if body.Child("w:sectPr") == nil {
		s := docx.E("w:sectPr")
		body.Add(s)
		sects = append(sects, s)
	}
	const footerType = "application/vnd.openxmlformats-officedocument.wordprocessingml.footer+xml"
	odd, err := d.file.AddPart("footer", "footer", footerType, footer(t, "right"))
	if err != nil {
		return err
	}
	even, err := d.file.AddPart("footer", "footer", footerType, footer(t, "left"))
	if err != nil {
		return err
	}
	d.file.Declare("r", "http://schemas.openxmlformats.org/officeDocument/2006/relationships")
	for _, s := range sects {
		landscape := s.Child("w:pgSz").Get("w:orient") == "landscape"
		s.Drop("w:footerReference", "w:pgSz", "w:pgMar", "w:docGrid", "w:titlePg")
		put := func(n *docx.Node) { insertOrdered(s, n, sectOrder) }
		// 开启奇偶页不同后，只有一种页眉的文档偶数页会丢页眉：补上同一个
		var header *docx.Node
		hasEven := false
		for _, c := range s.Children {
			if c.Name == "w:headerReference" {
				switch c.Get("w:type") {
				case "default":
					header = c
				case "even":
					hasEven = true
				}
			}
		}
		if header != nil && !hasEven {
			h := header.Clone()
			h.Set("w:type", "even")
			put(h)
		}
		put(docx.E("w:footerReference", "w:type", "default", "r:id", odd))
		put(docx.E("w:footerReference", "w:type", "even", "r:id", even))
		// 页码在版心下边缘之下 7 毫米
		foot := strconv.Itoa(mm(max(t.Bottom-7-5, 5)))
		mar := func(top, right, bottom, left float64) *docx.Node {
			return docx.E("w:pgMar", "w:top", strconv.Itoa(mm(top)), "w:right", strconv.Itoa(mm(right)), "w:bottom", strconv.Itoa(mm(bottom)),
				"w:left", strconv.Itoa(mm(left)), "w:header", "851", "w:footer", foot, "w:gutter", "0")
		}
		if landscape { // 横排页：订口在上
			put(docx.E("w:pgSz", "w:w", "16838", "w:h", "11906", "w:orient", "landscape"))
			put(mar(t.Left, t.Top, t.Right, t.Bottom))
			continue
		}
		put(docx.E("w:pgSz", "w:w", "11906", "w:h", "16838"))
		put(mar(t.Top, t.Right, t.Bottom, t.Left))
		put(grid(t))
	}
	return d.evenOdd()
}

// grid 是文档网格：把字距微调到每行正好排满整数个字（三号字、156 毫米版心为 28 字）。
func grid(t Template) *docx.Node {
	wPt := (textWidthMM - t.Left - t.Right) / 25.4 * 72
	hPt := (297 - t.Top - t.Bottom) / 25.4 * 72
	chars := math.Round(wPt / t.Body.Size)
	lines := math.Floor(hPt/t.Line + 0.02)
	return docx.E("w:docGrid", "w:type", "linesAndChars", "w:linePitch", strconv.Itoa(int(hPt/lines*20)),
		"w:charSpace", strconv.Itoa(int(math.Floor((wPt/chars-t.Body.Size)*4096))))
}

// footer 是页码：四号字，奇数页居右空一字、偶数页居左空一字。
func footer(t Template, side string) *docx.Node {
	font := func() *docx.Node {
		name := t.Latin
		if t.Dash {
			name = fontSong
		}
		return docx.E("w:rPr").Add(rFonts(fontSong, name), docx.E("w:sz", "w:val", "28"), docx.E("w:szCs", "w:val", "28"))
	}
	text := func(s string) *docx.Node {
		return docx.E("w:r").Add(font(), docx.E("w:t", "xml:space", "preserve").Add(&docx.Node{Text: s}))
	}
	char := func(kind string) *docx.Node {
		return docx.E("w:r").Add(font(), docx.E("w:fldChar", "w:fldCharType", kind))
	}
	p := docx.E("w:p").Add(docx.E("w:pPr").Add(
		docx.E("w:spacing", "w:before", "0", "w:after", "0", "w:line", "240", "w:lineRule", "auto"),
		docx.E("w:ind", "w:left", "280", "w:right", "280", "w:firstLine", "0"),
		docx.E("w:jc", "w:val", side)))
	if t.Dash {
		p.Add(text("— "))
	}
	p.Add(char("begin"), docx.E("w:r").Add(font(), docx.E("w:instrText", "xml:space", "preserve").Add(&docx.Node{Text: " PAGE "})),
		char("separate"), text("1"), char("end"))
	if t.Dash {
		p.Add(text(" —"))
	}
	return docx.E("w:ftr", "xmlns:w", wNS).Add(p)
}

// settings.xml 里排在 evenAndOddHeaders 之后的元素。
var afterEvenOdd = []string{"w:bookFoldRevPrinting", "w:bookFoldPrinting", "w:bookFoldPrintingSheets", "w:drawingGridHorizontalSpacing",
	"w:drawingGridVerticalSpacing", "w:displayHorizontalDrawingGridEvery", "w:displayVerticalDrawingGridEvery",
	"w:doNotUseMarginsForDrawingGridOrigin", "w:drawingGridHorizontalOrigin", "w:drawingGridVerticalOrigin", "w:doNotShadeFormData",
	"w:noPunctuationKerning", "w:characterSpacingControl", "w:printTwoOnOne", "w:strictFirstAndLastChars", "w:noLineBreaksAfter",
	"w:noLineBreaksBefore", "w:savePreviewPicture", "w:doNotValidateAgainstSchema", "w:saveInvalidXml", "w:ignoreMixedContent",
	"w:alwaysShowPlaceholderText", "w:doNotDemarcateInvalidXml", "w:saveXmlDataOnly", "w:useXSLTWhenSaving", "w:saveThroughXslt",
	"w:showXMLTags", "w:alwaysMergeEmptyNamespace", "w:updateFields", "w:hdrShapeDefaults", "w:footnotePr", "w:endnotePr", "w:compat",
	"w:docVars", "w:rsids", "m:mathPr", "w:attachedSchema", "w:themeFontLang", "w:clrSchemeMapping", "w:doNotIncludeSubdocsInStats",
	"w:doNotAutoCompressPictures", "w:forceUpgrade", "w:captions", "w:readModeInkLockDown", "w:smartTagType", "sl:schemaLibrary",
	"w:shapeDefaults", "w:doNotEmbedSmartTags", "w:decimalSymbol", "w:listSeparator"}

func (d *Doc) evenOdd() error {
	root, err := d.file.Tree(d.file.Related("settings"))
	if err != nil {
		return fmt.Errorf("读取文档设置失败：%w", err)
	}
	if root == nil {
		root = docx.E("w:settings", "xmlns:w", wNS)
		if _, err := d.file.AddPart("settings", "settings",
			"application/vnd.openxmlformats-officedocument.wordprocessingml.settings+xml", root); err != nil {
			return err
		}
	}
	root.Drop("w:evenAndOddHeaders")
	at := slices.IndexFunc(root.Children, func(c *docx.Node) bool {
		return slices.Contains(afterEvenOdd, c.Name) || strings.HasPrefix(c.Name, "w14:") || strings.HasPrefix(c.Name, "w15:")
	})
	if at < 0 {
		at = len(root.Children)
	}
	root.Children = slices.Insert(root.Children, at, docx.E("w:evenAndOddHeaders"))
	return nil
}
