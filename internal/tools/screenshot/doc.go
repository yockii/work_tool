package screenshot

import (
	"encoding/json"
	"image"
	"os"
)

// 标注与文档模型。原图不可变，标注是一条条对象：可选中、移动、缩放、删除，
// 撤销与重做靠快照栈。每次改动 version 加一，界面据此决定是否重新合成画布。

// shapeKind 是标注的种类。
type shapeKind int

const (
	shapeRect    shapeKind = iota // 矩形框
	shapeEllipse                  // 椭圆框
	shapeArrow                    // 箭头
	shapeText                     // 文字
	shapeMosaic                   // 马赛克
)

var kindNames = [...]string{"矩形", "椭圆", "箭头", "文字", "马赛克"}

// shape 是一条标注。坐标是原图上的像素：A 左上、B 右下；箭头从 A 指向 B；
// 文字从 A 起排，字号 Size；马赛克按 Blk 像素一块打码。
type shape struct {
	Kind  shapeKind `json:"k"`
	A     [2]int    `json:"a"`
	B     [2]int    `json:"b"`
	Color string    `json:"c"`           // #RRGGBB
	Width int       `json:"w,omitempty"` // 线宽（像素）
	Text  string    `json:"t,omitempty"`
	Size  int       `json:"s,omitempty"`   // 文字字号（像素）
	Blk   int       `json:"blk,omitempty"` // 马赛克块大小（像素）
}

// rect 是标注的外框（A、B 谁大谁小都行）。
func (s shape) rect() image.Rectangle {
	return image.Rect(min(s.A[0], s.B[0]), min(s.A[1], s.B[1]),
		max(s.A[0], s.B[0]), max(s.A[1], s.B[1]))
}

func (s shape) moved(dx, dy int) shape {
	s.A[0], s.A[1], s.B[0], s.B[1] = s.A[0]+dx, s.A[1]+dy, s.B[0]+dx, s.B[1]+dy
	return s
}

// textBox 是识别出的一块文字：框住的四角与内容。留给之后的 OCR。
type textBox struct {
	Box  [4][2]int `json:"box"`
	Text string    `json:"text"`
}

// doc 是面板里正在编辑的一张图。
type doc struct {
	W, H    int
	shapes  []shape
	texts   []textBox // OCR 识别结果（后续接入）
	undo    [][]shape
	redo    [][]shape
	version int
	saved   int // 上次存盘时的 version；与 version 不等即有未保存的改动
}

const undoLimit = 100

func newDoc(w, h int) *doc {
	return &doc{W: w, H: h}
}

// edit 改动标注列表：记下改动前的状态进撤销栈，改完清空重做栈；没改动就不记。
func (d *doc) edit(fn func(shapes *[]shape)) {
	before := cloneShapes(d.shapes)
	fn(&d.shapes)
	d.commit(before)
}

// commit 登记一次已经就地改过的改动（如拖动、缩放标注）：before 是改动前的副本，进撤销栈。
// 改动前后一样就不记。
func (d *doc) commit(before []shape) {
	if shapesEqual(before, d.shapes) {
		return
	}
	d.undo = append(d.undo, before)
	if len(d.undo) > undoLimit {
		d.undo = d.undo[len(d.undo)-undoLimit:]
	}
	d.redo = nil
	d.version++
}

func shapesEqual(a, b []shape) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (d *doc) Undo() bool {
	if len(d.undo) == 0 {
		return false
	}
	d.redo = append(d.redo, cloneShapes(d.shapes))
	d.shapes = d.undo[len(d.undo)-1]
	d.undo = d.undo[:len(d.undo)-1]
	d.version++
	return true
}

func (d *doc) Redo() bool {
	if len(d.redo) == 0 {
		return false
	}
	d.undo = append(d.undo, cloneShapes(d.shapes))
	d.shapes = d.redo[len(d.redo)-1]
	d.redo = d.redo[:len(d.redo)-1]
	d.version++
	return true
}

func (d *doc) Dirty() bool { return d.version != d.saved }

func cloneShapes(s []shape) []shape {
	return append([]shape(nil), s...)
}

// shapesFile 是标注存盘的格式。
type shapesFile struct {
	Version int     `json:"version"`
	Shapes  []shape `json:"shapes"`
}

func saveShapes(path string, shapes []shape) error {
	data, err := json.Marshal(shapesFile{Version: 1, Shapes: shapes})
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func loadShapes(path string) ([]shape, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f shapesFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, err
	}
	return f.Shapes, nil
}
