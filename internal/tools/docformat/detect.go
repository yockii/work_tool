package docformat

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/yockii/work_tool/internal/docx"
)

// Role 是一段在公文里的作用，决定它怎么排。
type Role int

const (
	Body       Role = iota // 正文
	Title                  // 标题
	Sub                    // 标题下的单位、日期等
	Address                // 主送机关
	Chapter                // 第×章
	Article                // 第×条
	H1                     // 一、
	H2                     // （一）
	H3                     // 1.
	H4                     // （1）
	AttachNote             // 附件说明
	SignOrg                // 署名
	SignDate               // 成文日期
	Remark                 // 附注
	AttachHead             // 附件标识（另起一页）
	AttachName             // 附件标题
	Figure                 // 图片等
	OldHead                // 原有的版头（发文机关、字号）
	Imprint                // 原有的版记（抄送、印发）
	Keep                   // 保持原样
	roleCount
)

var roleNames = [roleCount]string{"正文", "标题", "副标题", "主送单位", "章", "条", "一级标题", "二级标题", "三级标题", "四级标题",
	"附件说明", "署名", "日期", "附注", "附件标识", "附件标题", "图片", "原版头", "原版记", "保持原样"}

func (r Role) String() string {
	if r >= 0 && r < roleCount {
		return roleNames[r]
	}
	return "?"
}

// Para 是正文里的一个段落。
type Para struct {
	Text string // 含自动编号，去掉首尾空白
	Role Role
	Warn string

	node   *docx.Node
	blank  bool // 没有文字也没有图片等
	object bool // 含图片、公式等，不能用固定行距
	fixed  bool // 不可改（目录等）
	bullet bool // 项目符号列表

	size     float64
	centered bool
	red      bool
}

// Doc 是读入并识别过的文档。
type Doc struct {
	Paras  []*Para // 只含有内容的段落
	Tables int
	Notes  []string // 整篇的提醒

	file   *docx.File
	blocks []block
	styles styleSheet
}

// block 是正文的一个顶层块：段落、表格或其它。
type block struct {
	node *docx.Node
	para *Para // 段落时
}

// Load 读入文档并识别各段。
func Load(data []byte) (*Doc, error) {
	f, err := docx.Read(data)
	if err != nil {
		return nil, err
	}
	d := &Doc{file: f}
	if d.styles, err = loadStyles(f); err != nil {
		return nil, fmt.Errorf("读取样式失败：%w", err)
	}
	num := f.Numbering()
	for _, n := range f.Body().Children {
		switch n.Name {
		case "w:p":
			labelNumber(n, num, d.styles)
			for _, p := range splitBreaks(n) {
				para := d.readPara(p)
				d.blocks = append(d.blocks, block{p, para})
				if !para.blank {
					d.Paras = append(d.Paras, para)
				}
			}
		case "w:tbl":
			d.Tables++
			n.Walk(func(c *docx.Node) bool { // 表格里的编号只推进计数，内容不动
				if c.Name == "w:p" {
					countNumber(c, num, d.styles)
				}
				return true
			})
			d.blocks = append(d.blocks, block{node: n})
		default:
			if n.Name != "" {
				d.blocks = append(d.blocks, block{node: n})
			}
		}
	}
	if len(d.Paras) == 0 {
		return nil, fmt.Errorf("文档里没有文字")
	}
	body := f.Body()
	if body.Contains("w:ins", "w:del", "w:moveFrom", "w:moveTo") {
		d.Notes = append(d.Notes, "文档里有未处理的修订，会原样保留；建议先接受或拒绝修订再排版")
	}
	if body.Contains("w:commentReference") {
		d.Notes = append(d.Notes, "文档里有批注，会原样保留")
	}
	if body.Contains("w:txbxContent") {
		d.Notes = append(d.Notes, "文档里有文本框，其中的文字不会重新排版")
	}
	detect(d.Paras)
	d.Check()
	return d, nil
}

// ---- 样式 ----

type styleSheet struct {
	byID     map[string]*docx.Node
	defaults *docx.Node
	normal   string
}

func loadStyles(f *docx.File) (styleSheet, error) {
	s := styleSheet{byID: map[string]*docx.Node{}}
	root, err := f.Tree(f.Related("styles"))
	if err != nil || root == nil {
		return s, err
	}
	for _, c := range root.Children {
		if c.Name == "w:style" && c.Get("w:type") == "paragraph" {
			s.byID[c.Get("w:styleId")] = c
			if v := c.Get("w:default"); v == "1" || v == "true" {
				s.normal = c.Get("w:styleId")
			}
		}
	}
	s.defaults = root.Child("w:docDefaults").Child("w:rPrDefault").Child("w:rPr")
	return s, nil
}

// chain 从段落的样式开始，沿「基于」往上。
func (s styleSheet) chain(p *docx.Node) (list []*docx.Node) {
	id := p.Child("w:pPr").Child("w:pStyle").Get("w:val")
	if s.byID[id] == nil {
		id = s.normal
	}
	for range 20 {
		st := s.byID[id]
		if st == nil {
			break
		}
		list = append(list, st)
		id = st.Child("w:basedOn").Get("w:val")
	}
	return list
}

func on(n *docx.Node) bool {
	if n == nil {
		return false
	}
	v := n.Get("w:val")
	return v != "0" && v != "false" && v != "none"
}

// ---- 自动编号 ----

func numberOf(p *docx.Node, s styleSheet) (id string, level int, ok bool) {
	pr := p.Child("w:pPr").Child("w:numPr")
	if pr == nil {
		for _, st := range s.chain(p) {
			if pr = st.Child("w:pPr").Child("w:numPr"); pr != nil {
				break
			}
		}
	}
	id = pr.Child("w:numId").Get("w:val")
	level, _ = strconv.Atoi(pr.Child("w:ilvl").Get("w:val"))
	return id, level, id != "" && id != "0"
}

func countNumber(p *docx.Node, num *docx.Numbering, s styleSheet) (string, bool, bool) {
	id, level, ok := numberOf(p, s)
	if !ok {
		return "", false, false
	}
	return num.Next(id, level)
}

// labelNumber 把自动编号换成真正的文字：重新排版会去掉列表格式，编号不能跟着丢。
func labelNumber(p *docx.Node, num *docx.Numbering, s styleSheet) {
	if strings.TrimSpace(plain(p)) == "" {
		return // 空的编号段落在 Word 里也占号，但清掉空行后不应再占
	}
	label, bullet, ok := countNumber(p, num, s)
	if !ok {
		return
	}
	pr := ppr(p)
	pr.Drop("w:numPr")
	if bullet {
		pr.Set("wt:bullet", "1") // 内部标记，写出前去掉
		return
	}
	pr.Add(docx.E("w:numPr").Add(docx.E("w:numId", "w:val", "0"))) // 样式里带的编号也要关掉
	if label != "" {
		run := docx.E("w:r").Add(docx.E("w:t", "xml:space", "preserve").Add(&docx.Node{Text: label}))
		i := slices.Index(p.Children, pr) + 1
		p.Children = slices.Insert(p.Children, i, run)
	}
}

// ---- 段落 ----

// ppr 返回段落属性节点，没有时建一个。
func ppr(p *docx.Node) *docx.Node {
	if n := p.Child("w:pPr"); n != nil {
		return n
	}
	n := docx.E("w:pPr")
	p.Children = slices.Insert(p.Children, 0, n)
	return n
}

var objects = []string{"w:drawing", "w:pict", "w:object", "m:oMath", "m:oMathPara", "mc:AlternateContent"}

// eachText 依次访问段落里可见的文字节点，不进入图片、文本框、已删除的内容与域代码。
func eachText(p *docx.Node, fn func(t *docx.Node)) {
	p.Walk(func(n *docx.Node) bool {
		if slices.Contains(objects, n.Name) || n.Name == "w:del" || n.Name == "w:moveFrom" || n.Name == "w:pPr" || n.Name == "w:rPr" {
			return false
		}
		if n.Name == "w:t" || n.Name == "w:tab" || n.Name == "w:br" || n.Name == "w:cr" || n.Name == "w:noBreakHyphen" {
			fn(n)
			return false
		}
		return true
	})
}

func nodeText(t *docx.Node) string {
	switch t.Name {
	case "w:t":
		var b strings.Builder
		for _, c := range t.Children {
			b.WriteString(c.Text)
		}
		return b.String()
	case "w:noBreakHyphen":
		return "-"
	}
	return " "
}

func plain(p *docx.Node) string {
	var b strings.Builder
	eachText(p, func(t *docx.Node) { b.WriteString(nodeText(t)) })
	return b.String()
}

const spaces = " \t\u3000\u00a0\u2002\u2003\u200b\ufeff"

// splitBreaks 把段内的手动换行（Shift+Enter，网页粘贴来的常见）拆成独立段落。
// 换行夹在超链接等结构里时不拆。
func splitBreaks(p *docx.Node) []*docx.Node {
	soft := func(n *docx.Node) bool {
		return n.Name == "w:cr" || n.Name == "w:br" && (n.Get("w:type") == "" || n.Get("w:type") == "textWrapping")
	}
	found := false
	for _, r := range p.Children {
		if r.Name == "w:r" && slices.ContainsFunc(r.Children, soft) {
			found = true
		}
	}
	if !found || p.Contains("w:fldChar") {
		return []*docx.Node{p}
	}
	pr := p.Child("w:pPr")
	start := func() *docx.Node {
		n := docx.E("w:p")
		if pr != nil {
			c := pr.Clone()
			c.Drop("w:sectPr")
			n.Add(c)
		}
		return n
	}
	list := []*docx.Node{start()}
	for _, c := range p.Children {
		cur := list[len(list)-1]
		if c == pr {
			continue
		}
		if c.Name != "w:r" || !slices.ContainsFunc(c.Children, soft) {
			cur.Add(c)
			continue
		}
		rpr := c.Child("w:rPr")
		run := func() *docx.Node {
			r := docx.E("w:r")
			if rpr != nil {
				r.Add(rpr.Clone())
			}
			return r
		}
		r := run()
		cur.Add(r)
		for _, k := range c.Children {
			switch {
			case k == rpr:
			case soft(k):
				list = append(list, start())
				r = run()
				list[len(list)-1].Add(r)
			default:
				r.Add(k)
			}
		}
	}
	if sect := pr.Child("w:sectPr"); sect != nil {
		ppr(list[len(list)-1]).Add(sect)
	}
	return list
}

func (d *Doc) readPara(p *docx.Node) *Para {
	text := plain(p)
	para := &Para{node: p, Text: strings.Trim(text, spaces+"\r\n")}
	para.object = p.Contains(objects...)
	para.blank = para.Text == "" && !para.object
	pr := p.Child("w:pPr")
	para.bullet = pr.Get("wt:bullet") != ""
	chain := d.styles.chain(p)
	for _, st := range chain {
		name := strings.ToLower(st.Child("w:name").Get("w:val"))
		if strings.HasPrefix(name, "toc") {
			para.fixed = true // 目录
		}
	}

	// 实际字号、对齐、颜色：段内第一个有文字的 run → 样式 → 默认
	var rpr *docx.Node
	p.Walk(func(n *docx.Node) bool {
		if n.Name == "w:r" && rpr == nil {
			t := ""
			eachText(n, func(x *docx.Node) { t += nodeText(x) })
			if strings.Trim(t, spaces) != "" {
				if rpr = n.Child("w:rPr"); rpr == nil {
					rpr = docx.E("w:rPr")
				}
			}
		}
		return rpr == nil
	})
	sources := []*docx.Node{rpr}
	jc := pr.Child("w:jc").Get("w:val")
	for _, st := range chain {
		sources = append(sources, st.Child("w:rPr"))
		if jc == "" {
			jc = st.Child("w:pPr").Child("w:jc").Get("w:val")
		}
	}
	sources = append(sources, d.styles.defaults)
	para.centered = jc == "center"
	color := ""
	for _, s := range sources {
		if v, err := strconv.ParseFloat(s.Child("w:sz").Get("w:val"), 64); err == nil && para.size == 0 {
			para.size = v / 2
		}
		if color == "" {
			color = strings.ToUpper(s.Child("w:color").Get("w:val"))
		}
	}
	if len(color) == 6 && color != "AUTO" {
		v, _ := strconv.ParseUint(color, 16, 32)
		r, g, b := v>>16, v>>8&255, v&255
		para.red = r >= 0xB0 && g < 0x60 && b < 0x60
	}
	return para
}

// ---- 识别 ----

const cnNum = `[一二三四五六七八九十百零〇]+`

var (
	reChapter = regexp.MustCompile(`^第` + cnNum + `[章编篇节]([\s\x{3000}]|$)`)
	reArticle = regexp.MustCompile(`^第` + cnNum + `条(之[一二三四五六七八九十]+)?`)
	reH1      = regexp.MustCompile(`^(` + cnNum + `)、`)
	reH2      = regexp.MustCompile(`^[（(](` + cnNum + `)[）)]`)
	reH3      = regexp.MustCompile(`^(\d{1,3})[.．、](?:[^\d]|$)`)
	reH4      = regexp.MustCompile(`^[（(](\d{1,3})[）)]`)

	reDate       = regexp.MustCompile(`^(\d{4}|[xX×]{1,4}|[〇○零一二三四五六七八九]{4})\s*年\s*(\d{1,2}|[xX×]{1,2}|[一二三四五六七八九十]{1,3})\s*月\s*(\d{1,2}|[xX×]{1,2}|[一二三四五六七八九十]{1,3})\s*日$`)
	reDocNumber  = regexp.MustCompile(`^[^\s，。]{1,20}[〔\[［【（(]\s*\d{4}\s*[〕\]］】）)]\s*第?\s*[\d×xX]+\s*号`)
	reOrgMark    = regexp.MustCompile(`(文件|纪要|令)$`)
	reAttachNote = regexp.MustCompile(`^附件[：:]\s*\S`)
	reAttachHead = regexp.MustCompile(`^附(件|表)\s*(\d{1,2}|` + cnNum + `)?\s*[：:]?$`)
	reCC         = regexp.MustCompile(`^(抄送|抄报|主送)[：:]`)
	reIssue      = regexp.MustCompile(`\d{1,2}\s*日\s*印发$`)
	reKind       = regexp.MustCompile(`(通知|通报|报告|请示|批复|函|意见|方案|纪要|决定|决议|办法|规定|细则|条例|制度|公告|通告|公报|议案|总结|计划|汇报|要点|说明|材料|讲话|倡议书|申请|情况)([（(].*[）)])?$`)
	reLabel      = regexp.MustCompile(`^[^：:]{2,10}[：:].`)
	reNotAddress = regexp.MustCompile(`^(现|为|根据|按照|经|兹|本|以下)|如下[：:]$`)
	reRemark     = regexp.MustCompile(`^[（(].+[）)]$`)
)

func endsSentence(s string) bool {
	return s != "" && strings.ContainsRune("。；！？;!?，,、", []rune(s)[len([]rune(s))-1])
}

func runes(s string) int { return len([]rune(s)) }

// level 按编号判断层级；不是编号开头时返回 Body。
func level(s string) Role {
	switch {
	case reChapter.MatchString(s):
		return Chapter
	case reArticle.MatchString(s):
		return Article
	case reH1.MatchString(s):
		return H1
	case reH2.MatchString(s):
		return H2
	case reH3.MatchString(s):
		return H3
	case reH4.MatchString(s):
		return H4
	}
	return Body
}

// detect 识别各段的作用：先定开头（版头、标题、主送），再定结尾（署名、日期、附件），
// 中间按编号定层级。
func detect(paras []*Para) {
	for _, p := range paras {
		switch {
		case p.fixed:
			p.Role = Keep
		case p.Text == "" && p.object:
			p.Role = Figure
		case reCC.MatchString(p.Text) && !strings.HasPrefix(p.Text, "主送"), reIssue.MatchString(p.Text):
			p.Role = Imprint
		default:
			if p.Role = level(p.Text); p.Role == Chapter && runes(p.Text) > 40 {
				p.Role = Body
			}
		}
	}
	article := false // 「第×条」下面的（一）、1. 是条文的列项，按正文排
	for _, p := range paras {
		switch {
		case p.Role == Article:
			article = true
		case p.Role == Chapter || p.Role == H1:
			article = false
		case article && p.Role >= H2 && p.Role <= H4:
			p.Role = Body
		}
	}
	i := detectHead(paras)
	i = detectTitle(paras, i, Title)
	detectTail(paras, i)
}

// detectHead 找出原有的版头：发文字号及它上面的内容。
func detectHead(paras []*Para) int {
	for i := 0; i < len(paras) && i < 8; i++ {
		if reDocNumber.MatchString(paras[i].Text) && runes(paras[i].Text) < 50 {
			for _, p := range paras[:i+1] {
				p.Role = OldHead
			}
			return i + 1
		}
	}
	if len(paras) > 1 && paras[0].red && reOrgMark.MatchString(paras[0].Text) {
		paras[0].Role = OldHead
		return 1
	}
	return 0
}

// detectTitle 从 i 开始找标题、副标题与主送机关，返回其后的位置。
func detectTitle(paras []*Para, i int, titleRole Role) int {
	if i < len(paras) && reAttachHead.MatchString(paras[i].Text) && titleRole == Title { // 文档本身就是一份附件
		paras[i].Role = AttachHead
		i++
	}
	start := i
	for ; i < len(paras) && i < start+8; i++ {
		p := paras[i]
		if p.Role != Body || runes(p.Text) > 60 || endsSentence(p.Text) || isAddress(p.Text) || reAttachNote.MatchString(p.Text) {
			break
		}
		if !p.centered && reLabel.MatchString(p.Text) {
			break // 「会议时间：……」这类条目
		}
		if i > start && !p.centered && !reDate.MatchString(p.Text) && !reRemark.MatchString(p.Text) && !continues(paras[start:i], p) && runes(p.Text) > 24 {
			break // 不居中的长句：多半已经是正文
		}
	}
	lead := paras[start:i]
	if len(lead) > 0 {
		n := 1
		for n < len(lead) && continues(lead[:n], lead[n]) {
			n++
		}
		for k, p := range lead {
			if p.Role = Sub; k < n {
				p.Role = titleRole
			}
		}
	}
	if i < len(paras) && isAddress(paras[i].Text) && paras[i].Role == Body {
		paras[i].Role = Address
		i++
	}
	return i
}

func isAddress(s string) bool {
	return (strings.HasSuffix(s, "：") || strings.HasSuffix(s, ":")) && runes(s) <= 120 && !strings.ContainsAny(s, "。；") &&
		level(s) == Body && !reNotAddress.MatchString(s)
}

// continues 判断 p 是不是标题的下一行（标题太长时常被分成两三行）。
func continues(title []*Para, p *Para) bool {
	last := title[len(title)-1]
	if reDate.MatchString(p.Text) || reRemark.MatchString(p.Text) || p.size != last.size || p.centered != last.centered {
		return false
	}
	joined := ""
	for _, t := range title {
		joined += t.Text
	}
	return !reKind.MatchString(joined) && reKind.MatchString(joined+p.Text)
}

// detectTail 识别署名、日期、附注、附件说明与各个附件。
func detectTail(paras []*Para, from int) {
	for i := from; i < len(paras); i++ {
		p := paras[i]
		switch {
		case p.Role == Body && reDate.MatchString(p.Text) && !p.fixed:
			p.Role = SignDate
			for k := i - 1; k >= from && k >= i-3; k-- {
				q := paras[k]
				if q.Role != Body || runes(q.Text) > 30 || endsSentence(q.Text) || isAddress(q.Text) {
					break
				}
				q.Role = SignOrg
			}
			if i+1 < len(paras) && paras[i+1].Role == Body && reRemark.MatchString(paras[i+1].Text) {
				paras[i+1].Role = Remark
				i++
			}
		case p.Role == Body && reAttachNote.MatchString(p.Text):
			p.Role = AttachNote
			for i+1 < len(paras) && paras[i+1].Role == H3 && runes(paras[i+1].Text) <= 60 && !endsSentence(paras[i+1].Text) {
				i++
				paras[i].Role = AttachNote
			}
		case p.Role == Body && reAttachHead.MatchString(p.Text):
			p.Role = AttachHead
			i = detectTitle(paras, i+1, AttachName) - 1
		}
	}
}

// ---- 检查 ----

// Check 检查编号是否连续、是否跳级，把提醒写到各段。改动识别结果后应重新调用。
func (d *Doc) Check() {
	last := map[Role]int{}
	deepest := Body
	for _, p := range d.Paras {
		p.Warn = ""
		switch p.Role {
		case Title, AttachName, AttachHead, Chapter, Article:
			clear(last)
			deepest = Body
		}
		if p.Role < H1 || p.Role > H4 {
			continue
		}
		n := numberIn(p.Text, p.Role)
		if n == 0 {
			continue // 没有编号（手动指定的）
		}
		if p.Role > H1 && last[p.Role-1] == 0 && deepest != Body && p.Role > deepest+1 {
			p.Warn = "编号跳级：上面没有" + (p.Role - 1).String()
		}
		if want := last[p.Role] + 1; n != want && p.Warn == "" {
			p.Warn = fmt.Sprintf("编号不连续：应为第 %d 个", want)
		}
		last[p.Role] = n
		for r := p.Role + 1; r <= H4; r++ {
			delete(last, r)
		}
		deepest = p.Role
	}
}

func numberIn(s string, r Role) int {
	re := map[Role]*regexp.Regexp{H1: reH1, H2: reH2, H3: reH3, H4: reH4}[r]
	m := re.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	if r == H1 || r == H2 {
		return docx.ParseChineseNumber(m[1])
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// Warnings 返回有提醒的段落数。
func (d *Doc) Warnings() (n int) {
	for _, p := range d.Paras {
		if p.Warn != "" {
			n++
		}
	}
	return n
}

// HeadFields 从原有版头里取出发文机关与字号，用来预填套红的内容。
func (d *Doc) HeadFields() (org, number string) {
	for _, p := range d.Paras {
		if p.Role != OldHead {
			continue
		}
		if m := reDocNumber.FindString(p.Text); m != "" {
			number = strings.ReplaceAll(m, " ", "")
		} else if reOrgMark.MatchString(p.Text) {
			org = strings.ReplaceAll(p.Text, " ", "")
		}
	}
	return org, number
}
