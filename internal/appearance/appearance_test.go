package appearance

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// 老设置文件没有外观字段：默认深色、不透明、海蓝（与改版前一致）。
func TestNormalizedDefaults(t *testing.T) {
	o := Options{}.Normalized()
	if o.Mode != ModeDark || o.Material != MaterialNone || o.Accent != "blue" {
		t.Fatalf("defaults = %+v", o)
	}
	if o := (Options{Mode: "bogus", Material: "glass"}).Normalized(); o.Mode != ModeDark || o.Material != MaterialNone {
		t.Fatalf("invalid values not reset: %+v", o)
	}
}

func TestResolveAccent(t *testing.T) {
	sys := ui.Hex("#123456")
	cases := []struct {
		id   string
		sys  ui.Color
		want ui.Color
	}{
		{"teal", sys, ui.Hex("#14B8A6")},
		{AccentSystem, sys, sys},
		{AccentSystem, ui.Color{}, Accents[0].Color}, // 系统没有强调色
		{"#AA2200", sys, ui.Hex("#AA2200")},
		{"nope", sys, Accents[0].Color},
	}
	for _, c := range cases {
		if got := ResolveAccent(c.id, c.sys); got != c.want {
			t.Errorf("ResolveAccent(%q) = %v, want %v", c.id, got, c.want)
		}
	}
}

// 不透明主题底色不透明；半透明主题底色带透明度，且亚克力比云母遮罩更重（可读性）。
func TestBuildTranslucency(t *testing.T) {
	accent := Accents[0].Color
	for _, dark := range []bool{true, false} {
		solid := Build(dark, false, MaterialMica, accent)
		mica := Build(dark, true, MaterialMica, accent)
		acrylic := Build(dark, true, MaterialAcrylic, accent)
		if solid.Background.A != 255 || solid.Dark != dark {
			t.Fatalf("dark=%v 不透明底色 alpha=%d", dark, solid.Background.A)
		}
		if mica.Background.A == 255 || acrylic.Background.A <= mica.Background.A {
			t.Fatalf("dark=%v alpha: mica %d acrylic %d", dark, mica.Background.A, acrylic.Background.A)
		}
		if solid.Accent != accent || solid.InactiveAccent != accent {
			t.Fatalf("强调色未应用: %v", solid.Accent)
		}
	}
}

// 透明度越大，半透明底色越透；老设置（0）取默认，越界值被夹住。
func TestTransparency(t *testing.T) {
	if o := (Options{}).Normalized(); o.Transparency != DefaultTransparency {
		t.Fatalf("default = %d", o.Transparency)
	}
	if o := (Options{Transparency: 999}).Normalized(); o.Transparency != MaxTransparency {
		t.Fatalf("clamp = %d", o.Transparency)
	}
	a := Accents[0].Color
	for _, dark := range []bool{true, false} {
		for _, m := range []string{MaterialMica, MaterialAcrylic} {
			lo := BuildWith(dark, true, m, MinTransparency, a).Background.A
			hi := BuildWith(dark, true, m, MaxTransparency, a).Background.A
			if hi >= lo || hi == 0 {
				t.Fatalf("dark=%v %s: alpha at 10%%=%d 90%%=%d", dark, m, lo, hi)
			}
		}
	}
}
