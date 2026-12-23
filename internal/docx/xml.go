// Package docx 是读写 .docx 的最小底层：把包里的 XML 读成保留原样的节点树，
// 修改后写回；没有改动的部件逐字节保留。不理解的内容一律原样带过。
package docx

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"
)

// Node 是一个元素或一段文字（Name 为空）。名字带前缀，如 "w:p"。
type Node struct {
	Name     string
	Attrs    []Attr
	Children []*Node
	Text     string
}

// Attr 是一个属性。
type Attr struct{ Name, Value string }

func qname(n xml.Name) string {
	if n.Space != "" {
		return n.Space + ":" + n.Local
	}
	return n.Local
}

// parseXML 读出根元素。用不解析命名空间的方式读，前缀与声明都原样保留。
func parseXML(data []byte) (*Node, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	root := &Node{}
	stack := []*Node{root}
	for {
		tok, err := d.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		top := stack[len(stack)-1]
		switch t := tok.(type) {
		case xml.StartElement:
			n := &Node{Name: qname(t.Name)}
			for _, a := range t.Attr {
				n.Attrs = append(n.Attrs, Attr{qname(a.Name), a.Value})
			}
			top.Children = append(top.Children, n)
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) < 2 || top.Name != qname(t.Name) {
				return nil, errors.New("XML 标签不配对")
			}
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) > 1 {
				top.Children = append(top.Children, &Node{Text: string(t)})
			}
		}
	}
	if len(stack) != 1 {
		return nil, errors.New("XML 不完整")
	}
	for _, c := range root.Children {
		if c.Name != "" {
			return c, nil
		}
	}
	return nil, errors.New("XML 是空的")
}

var (
	textEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\r", "&#13;")
	attrEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "\n", "&#10;", "\r", "&#13;", "\t", "&#9;")
)

func (n *Node) write(b *bytes.Buffer) {
	if n.Name == "" {
		b.WriteString(textEscaper.Replace(n.Text))
		return
	}
	b.WriteByte('<')
	b.WriteString(n.Name)
	for _, a := range n.Attrs {
		b.WriteByte(' ')
		b.WriteString(a.Name)
		b.WriteString(`="`)
		b.WriteString(attrEscaper.Replace(a.Value))
		b.WriteByte('"')
	}
	if len(n.Children) == 0 {
		b.WriteString("/>")
		return
	}
	b.WriteByte('>')
	for _, c := range n.Children {
		c.write(b)
	}
	b.WriteString("</")
	b.WriteString(n.Name)
	b.WriteByte('>')
}

func (n *Node) bytes() []byte {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n")
	n.write(&b)
	return b.Bytes()
}

// E 建一个元素：attrs 为成对的名字与值。
func E(name string, attrs ...string) *Node {
	n := &Node{Name: name}
	for i := 0; i+1 < len(attrs); i += 2 {
		n.Attrs = append(n.Attrs, Attr{attrs[i], attrs[i+1]})
	}
	return n
}

// Add 追加子节点，返回自身。
func (n *Node) Add(kids ...*Node) *Node {
	n.Children = append(n.Children, kids...)
	return n
}

// Get 返回属性值；没有时为空。
func (n *Node) Get(name string) string {
	if n != nil {
		for _, a := range n.Attrs {
			if a.Name == name {
				return a.Value
			}
		}
	}
	return ""
}

// Has 报告是否有某个属性。
func (n *Node) Has(name string) bool {
	for _, a := range n.Attrs {
		if a.Name == name {
			return true
		}
	}
	return false
}

// Set 设置属性。
func (n *Node) Set(name, value string) {
	for i := range n.Attrs {
		if n.Attrs[i].Name == name {
			n.Attrs[i].Value = value
			return
		}
	}
	n.Attrs = append(n.Attrs, Attr{name, value})
}

// Child 返回第一个指定名字的直接子元素；没有时为 nil。
func (n *Node) Child(name string) *Node {
	if n != nil {
		for _, c := range n.Children {
			if c.Name == name {
				return c
			}
		}
	}
	return nil
}

// Drop 去掉指定名字的直接子元素。
func (n *Node) Drop(names ...string) {
	kept := n.Children[:0]
	for _, c := range n.Children {
		drop := false
		for _, name := range names {
			drop = drop || c.Name == name
		}
		if !drop {
			kept = append(kept, c)
		}
	}
	n.Children = kept
}

// Walk 深度优先访问自身与所有下级；fn 返回 false 时不进入它的下级。
func (n *Node) Walk(fn func(*Node) bool) {
	if !fn(n) {
		return
	}
	for _, c := range n.Children {
		c.Walk(fn)
	}
}

// Contains 报告下级里是否有任一名字的元素。
func (n *Node) Contains(names ...string) bool {
	found := false
	n.Walk(func(c *Node) bool {
		for _, name := range names {
			found = found || c != n && c.Name == name
		}
		return !found
	})
	return found
}

// Clone 深拷贝。
func (n *Node) Clone() *Node {
	c := &Node{Name: n.Name, Text: n.Text, Attrs: append([]Attr(nil), n.Attrs...)}
	for _, k := range n.Children {
		c.Children = append(c.Children, k.Clone())
	}
	return c
}
