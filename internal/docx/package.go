package docx

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
)

// File 是一个打开的 .docx。
type File struct {
	names []string // 原有顺序
	parts map[string][]byte
	trees map[string]*Node // 已解析（可能改动过）的部件

	doc string // 正文部件，通常是 word/document.xml
}

// maxPart 限制单个部件解压后的大小，防止异常文件耗尽内存。
const maxPart = 512 << 20

// Open 读入一个 .docx。
func Open(name string) (*File, error) {
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	return Read(data)
}

// Read 从内存读入。
func Read(data []byte) (*File, error) {
	if bytes.HasPrefix(data, []byte{0xD0, 0xCF, 0x11, 0xE0}) {
		return nil, errors.New("文件有密码，或其实是旧的 .doc 格式")
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, errors.New("不是有效的 Word 文档（.docx）")
	}
	f := &File{parts: map[string][]byte{}, trees: map[string]*Node{}}
	for _, e := range z.File {
		if strings.HasSuffix(e.Name, "/") {
			continue
		}
		r, err := e.Open()
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(io.LimitReader(r, maxPart+1))
		r.Close()
		if err != nil {
			return nil, fmt.Errorf("读取 %s 失败：%w", e.Name, err)
		}
		if len(b) > maxPart {
			return nil, errors.New("文档异常：内容过大")
		}
		f.names = append(f.names, e.Name)
		f.parts[e.Name] = b
	}
	for _, r := range f.rels("") {
		if strings.HasSuffix(r.Get("Type"), "/officeDocument") {
			f.doc = strings.TrimPrefix(r.Get("Target"), "/")
		}
	}
	if f.parts[f.doc] == nil {
		return nil, errors.New("不是有效的 Word 文档（.docx）")
	}
	root, err := f.Tree(f.doc)
	if err != nil {
		return nil, fmt.Errorf("读取正文失败：%w", err)
	}
	if root.Name != "w:document" || root.Child("w:body") == nil {
		return nil, errors.New("这种 Word 文档的内部格式不支持，请用 Word 或 WPS 另存为 .docx 后再试")
	}
	return f, nil
}

// Body 返回正文节点。
func (f *File) Body() *Node { return f.trees[f.doc].Child("w:body") }

// Declare 确保正文声明了某个命名空间前缀。
func (f *File) Declare(prefix, uri string) {
	if root := f.trees[f.doc]; !root.Has("xmlns:" + prefix) {
		root.Set("xmlns:"+prefix, uri)
	}
}

// Tree 返回某个部件的节点树（修改它，保存时即生效）；部件不存在时返回 nil。
func (f *File) Tree(name string) (*Node, error) {
	if t := f.trees[name]; t != nil {
		return t, nil
	}
	data, ok := f.parts[name]
	if !ok {
		return nil, nil
	}
	t, err := parseXML(data)
	if err != nil {
		return nil, err
	}
	f.trees[name] = t
	return t, nil
}

func relsName(part string) string {
	return path.Join(path.Dir(part), "_rels", path.Base(part)+".rels")
}

func (f *File) rels(part string) []*Node {
	name := "_rels/.rels"
	if part != "" {
		name = relsName(part)
	}
	t, err := f.Tree(name)
	if err != nil || t == nil {
		return nil
	}
	return t.Children
}

// Related 按关系类型的末段（如 "styles"）找正文引用的部件名；没有时为空。
func (f *File) Related(kind string) string {
	for _, r := range f.rels(f.doc) {
		if strings.HasSuffix(r.Get("Type"), "/"+kind) && r.Get("TargetMode") != "External" {
			return f.resolve(r.Get("Target"))
		}
	}
	return ""
}

func (f *File) resolve(target string) string {
	if t, ok := strings.CutPrefix(target, "/"); ok {
		return t
	}
	return path.Join(path.Dir(f.doc), target)
}

const officeRel = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"

// AddPart 加一个由正文引用的部件，返回关系 ID。base 如 "footer"，kind 为关系类型末段。
func (f *File) AddPart(base, kind, contentType string, root *Node) (string, error) {
	name := ""
	for i := 1; ; i++ {
		name = path.Join(path.Dir(f.doc), fmt.Sprintf("%s%d.xml", base, i))
		if _, ok := f.parts[name]; !ok {
			break
		}
	}
	f.names = append(f.names, name)
	f.parts[name] = nil
	f.trees[name] = root

	types, err := f.Tree("[Content_Types].xml")
	if err != nil || types == nil {
		return "", errors.New("文档缺少内容类型清单")
	}
	types.Add(E("Override", "PartName", "/"+name, "ContentType", contentType))

	rn := relsName(f.doc)
	rels, err := f.Tree(rn)
	if err != nil {
		return "", err
	}
	if rels == nil {
		rels = E("Relationships", "xmlns", "http://schemas.openxmlformats.org/package/2006/relationships")
		f.names = append(f.names, rn)
		f.parts[rn] = nil
		f.trees[rn] = rels
	}
	used := map[string]bool{}
	for _, r := range rels.Children {
		used[r.Get("Id")] = true
	}
	id := ""
	for i := 1; id == "" || used[id]; i++ {
		id = fmt.Sprintf("rIdWT%d", i)
	}
	rels.Add(E("Relationship", "Id", id, "Type", officeRel+"/"+kind, "Target", path.Base(name)))
	return id, nil
}

// Bytes 写出整个文档。
func (f *File) Bytes() ([]byte, error) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, name := range f.names {
		data := f.parts[name]
		if t := f.trees[name]; t != nil {
			data = t.bytes()
		}
		w, err := z.Create(name)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(data); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
