package docx

import (
	"strconv"
	"strings"
)

// Numbering 按文档顺序计算自动编号的文字（「一、」「（一）」「1.」…），
// 这些编号不在正文文字里，只存在于列表定义中。
type Numbering struct {
	levels map[string]map[int]*Node // abstractNumId → 级别 → w:lvl
	nums   map[string]string        // numId → abstractNumId
	starts map[string]map[int]int   // numId → 级别 → 改写的起始值
	counts map[string][]int         // abstractNumId → 各级当前值
	began  map[string]map[int]bool  // numId 的起始值是否已用过
}

// Numbering 读取列表定义。
func (f *File) Numbering() *Numbering {
	n := &Numbering{levels: map[string]map[int]*Node{}, nums: map[string]string{}, starts: map[string]map[int]int{},
		counts: map[string][]int{}, began: map[string]map[int]bool{}}
	root, err := f.Tree(f.Related("numbering"))
	if err != nil || root == nil {
		return n
	}
	for _, c := range root.Children {
		switch c.Name {
		case "w:abstractNum":
			m := map[int]*Node{}
			for _, l := range c.Children {
				if l.Name == "w:lvl" {
					i, _ := strconv.Atoi(l.Get("w:ilvl"))
					m[i] = l
				}
			}
			n.levels[c.Get("w:abstractNumId")] = m
		case "w:num":
			id := c.Get("w:numId")
			n.nums[id] = c.Child("w:abstractNumId").Get("w:val")
			for _, o := range c.Children {
				if s := o.Child("w:startOverride"); o.Name == "w:lvlOverride" && s != nil {
					i, _ := strconv.Atoi(o.Get("w:ilvl"))
					v, _ := strconv.Atoi(s.Get("w:val"))
					if n.starts[id] == nil {
						n.starts[id] = map[int]int{}
					}
					n.starts[id][i] = v
				}
			}
		}
	}
	return n
}

// Next 推进编号并返回这一段的编号文字；bullet 表示是项目符号。
func (n *Numbering) Next(numID string, level int) (label string, bullet, ok bool) {
	abs, found := n.nums[numID]
	if !found || numID == "0" || level < 0 || level > 8 {
		return "", false, false
	}
	lvls := n.levels[abs]
	lvl := lvls[level]
	if lvl == nil {
		return "", false, false
	}
	if lvl.Child("w:numFmt").Get("w:val") == "bullet" {
		return "", true, true
	}
	c := n.counts[abs]
	if c == nil {
		c = []int{-1, -1, -1, -1, -1, -1, -1, -1, -1}
		n.counts[abs] = c
	}
	start := func(i int) int {
		if v, err := strconv.Atoi(lvls[i].Child("w:start").Get("w:val")); err == nil {
			return v
		}
		return 1
	}
	if v, has := n.starts[numID][level]; has && !n.began[numID][level] {
		if n.began[numID] == nil {
			n.began[numID] = map[int]bool{}
		}
		n.began[numID][level] = true
		c[level] = v
	} else if c[level] < 0 {
		c[level] = start(level)
	} else {
		c[level]++
	}
	for i := level + 1; i < len(c); i++ {
		c[i] = -1
	}
	text := lvl.Child("w:lvlText").Get("w:val")
	legal := lvl.Child("w:isLgl") != nil
	for i := 0; i <= level; i++ {
		mark := "%" + strconv.Itoa(i+1)
		if !strings.Contains(text, mark) {
			continue
		}
		v := c[i]
		if v < 0 {
			v = 1
			if lvls[i] != nil {
				v = start(i)
			}
		}
		kind := "decimal"
		if !legal || i == level {
			kind = lvls[i].Child("w:numFmt").Get("w:val")
		}
		text = strings.ReplaceAll(text, mark, formatNumber(v, kind))
	}
	return text, false, true
}

func formatNumber(v int, kind string) string {
	switch kind {
	case "chineseCounting", "chineseCountingThousand", "japaneseCounting", "taiwaneseCounting", "taiwaneseCountingThousand",
		"ideographTraditional", "koreanCounting":
		return ChineseNumber(v)
	case "ideographDigital", "japaneseDigitalTenThousand", "taiwaneseDigital":
		var b strings.Builder
		for _, d := range strconv.Itoa(v) {
			b.WriteRune([]rune("〇一二三四五六七八九")[d-'0'])
		}
		return b.String()
	case "decimalEnclosedCircle", "decimalEnclosedCircleChinese":
		if v >= 1 && v <= 20 {
			return string(rune('①' + v - 1))
		}
	case "decimalZero":
		if v < 10 {
			return "0" + strconv.Itoa(v)
		}
	case "lowerLetter", "upperLetter":
		if v >= 1 && v <= 26 {
			base := 'a'
			if kind == "upperLetter" {
				base = 'A'
			}
			return string(base + rune(v-1))
		}
	case "lowerRoman", "upperRoman":
		if v >= 1 && v < 100 {
			s := roman(v)
			if kind == "lowerRoman" {
				s = strings.ToLower(s)
			}
			return s
		}
	case "none":
		return ""
	}
	return strconv.Itoa(v)
}

func roman(v int) string {
	var b strings.Builder
	for _, x := range []struct {
		v int
		s string
	}{{90, "XC"}, {50, "L"}, {40, "XL"}, {10, "X"}, {9, "IX"}, {5, "V"}, {4, "IV"}, {1, "I"}} {
		for v >= x.v {
			b.WriteString(x.s)
			v -= x.v
		}
	}
	return b.String()
}

const chineseDigits = "零一二三四五六七八九"

// ChineseNumber 写成中文数字（1–9999；其它原样用阿拉伯数字）。
func ChineseNumber(v int) string {
	if v <= 0 || v > 9999 {
		return strconv.Itoa(v)
	}
	d := []rune(chineseDigits)
	units := []string{"", "十", "百", "千"}
	var parts []string
	zero := false
	for i := 3; i >= 0; i-- {
		p := []int{1, 10, 100, 1000}[i]
		n := v / p % 10
		if n == 0 {
			zero = len(parts) > 0
			continue
		}
		if zero {
			parts = append(parts, "零")
			zero = false
		}
		if i == 1 && n == 1 && len(parts) == 0 {
			parts = append(parts, "十")
		} else {
			parts = append(parts, string(d[n])+units[i])
		}
	}
	return strings.Join(parts, "")
}

// ParseChineseNumber 读中文数字（到「千」）；不是时返回 0。
func ParseChineseNumber(s string) int {
	total, cur := 0, 0
	for _, r := range s {
		if r == '〇' {
			r = '零'
		}
		if i := strings.IndexRune(chineseDigits, r); i >= 0 {
			cur = i / len("零")
			continue
		}
		unit := map[rune]int{'十': 10, '百': 100, '千': 1000}[r]
		if unit == 0 {
			return 0
		}
		if cur == 0 {
			cur = 1
		}
		total += cur * unit
		cur = 0
	}
	return total + cur
}
