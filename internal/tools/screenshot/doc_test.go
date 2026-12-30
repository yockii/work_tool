package screenshot

import (
	"image"
	"testing"
)

func TestDocUndoRedo(t *testing.T) {
	d := newDoc(100, 80)
	if d.Undo() || d.Redo() {
		t.Fatal("空的文档没有可撤销或重做的")
	}
	d.edit(func(s *[]shape) { *s = append(*s, shape{Kind: shapeRect, A: [2]int{1, 2}, B: [2]int{30, 40}}) })
	d.edit(func(s *[]shape) { (*s)[0] = (*s)[0].moved(5, 5) })
	if len(d.shapes) != 1 || d.shapes[0].A != [2]int{6, 7} {
		t.Fatalf("改动后的标注：%+v", d.shapes)
	}
	if !d.Dirty() {
		t.Fatal("改动后应有未保存的改动")
	}
	if !d.Undo() || d.shapes[0].A != [2]int{1, 2} {
		t.Fatalf("撤销一次应回到移动前：%+v", d.shapes)
	}
	if !d.Undo() || len(d.shapes) != 0 {
		t.Fatal("再撤销一次应没有标注")
	}
	if d.Undo() {
		t.Fatal("撤销栈已空")
	}
	if !d.Redo() || len(d.shapes) != 1 || d.shapes[0].A != [2]int{1, 2} {
		t.Fatalf("重做一次应回到第一条：%+v", d.shapes)
	}
	if !d.Redo() || d.shapes[0].A != [2]int{6, 7} {
		t.Fatal("再重做一次应是移动后的")
	}
	if d.Redo() {
		t.Fatal("重做栈已空")
	}
	// 新改动清空重做栈
	d.Undo()
	d.edit(func(s *[]shape) { *s = append(*s, shape{Kind: shapeArrow}) })
	if d.Redo() {
		t.Fatal("改动后重做栈应清空")
	}
}

func TestShapeGeometry(t *testing.T) {
	s := shape{Kind: shapeRect, A: [2]int{30, 40}, B: [2]int{1, 2}}
	if r := s.rect(); r != image.Rect(1, 2, 30, 40) {
		t.Fatalf("外框应与 A、B 的大小顺序无关：%v", r)
	}
	m := s.moved(-1, 3)
	if m.A != [2]int{29, 43} || m.B != [2]int{0, 5} {
		t.Fatalf("移动后：%+v", m)
	}
}

func TestShapesRoundTrip(t *testing.T) {
	path := t.TempDir() + "/x.shapes.json"
	in := []shape{
		{Kind: shapeRect, A: [2]int{1, 2}, B: [2]int{3, 4}, Color: "#FF3B30", Width: 4},
		{Kind: shapeText, A: [2]int{5, 6}, Color: "#FFFFFF", Text: "重点", Size: 24},
		{Kind: shapeMosaic, A: [2]int{0, 0}, B: [2]int{9, 9}, Blk: 16},
	}
	if err := saveShapes(path, in); err != nil {
		t.Fatal(err)
	}
	out, err := loadShapes(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != len(in) || out[0] != in[0] || out[1] != in[1] || out[2] != in[2] {
		t.Fatalf("存盘再读回不一致：%+v", out)
	}
}
