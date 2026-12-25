package ged

import (
	"reflect"
	"slices"
	"testing"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// unusedTheme、unusedToken 是 mygo 的 Theme、TokenStyle 里 ged 不画的字段：装订线 ged 自己画，词只有颜色、斜体、粗体。
// mygo 的默认主题里它们都是零（TestThemeMatchesMygo 检查），所以不抄也不会和 mygo 的默认样子不同。
// ownTheme 是 mygo 的默认主题里有颜色、ged 另有画法的：吸顶行下面 ged 画的是 View.StickyShadow 那道阴影，不是一条线；
// 括号按层着色（mygo 的 BracketColors，默认关）ged 没有。
var (
	unusedTheme = []string{"Transparent", "ActiveLineGutter", "GutterBorder"}
	ownTheme    = []string{"StickyBorder", "Brackets"}
	unusedToken = []string{"Underline", "Strikethrough", "Font", "SizeScale", "BaselineShift"}
)

// fieldNames 是结构 t 的字段名，去掉 skip 里的。skip 里有 t 没有的名字就报错（mygo 删了、改名了）。
func fieldNames(t *testing.T, typ reflect.Type, skip []string) []string {
	t.Helper()
	for _, name := range skip {
		if _, ok := typ.FieldByName(name); !ok {
			t.Errorf("%v 没有字段 %s 了", typ, name)
		}
	}
	var out []string
	for i := range typ.NumField() {
		if name := typ.Field(i).Name; !slices.Contains(skip, name) {
			out = append(out, name)
		}
	}
	return out
}

// TestThemeMatchesMygo：ged.Theme 和 mygo 的 editor.Theme 字段一一对上（除了 unusedTheme、ownTheme、unusedToken），
// DefaultTheme 的颜色和 mygo 的默认一样；返回的是新的一份，改了不影响下一次。
func TestThemeMatchesMygo(t *testing.T) {
	fields := fieldNames(t, reflect.TypeFor[editor.Theme](), slices.Concat(unusedTheme, ownTheme))
	if got := fieldNames(t, reflect.TypeFor[Theme](), nil); !slices.Equal(got, fields) {
		t.Fatalf("ged.Theme 的字段是 %v，mygo 的是 %v", got, fields)
	}
	tokFields := fieldNames(t, reflect.TypeFor[editor.TokenStyle](), unusedToken)
	if got := fieldNames(t, reflect.TypeFor[TokenStyle](), nil); !slices.Equal(got, tokFields) {
		t.Fatalf("ged.TokenStyle 的字段是 %v，mygo 的是 %v", got, tokFields)
	}
	for _, th := range []*wui.Theme{wui.LightTheme(), wui.DarkTheme(), wui.LightTheme()} {
		got, want := DefaultTheme(th), editor.DefaultTheme(th)
		gv, wv := reflect.ValueOf(got).Elem(), reflect.ValueOf(want).Elem()
		for _, name := range fields {
			if name == "Tokens" {
				continue
			}
			if g, w := gv.FieldByName(name), wv.FieldByName(name); !reflect.DeepEqual(g.Interface(), w.Interface()) {
				t.Errorf("dark=%v %s = %v, want %v", th.Dark, name, g, w)
			}
		}
		for _, name := range unusedTheme {
			if w := wv.FieldByName(name); !w.IsZero() {
				t.Errorf("dark=%v mygo 的默认主题有 %s = %v 了，ged 没画它", th.Dark, name, w)
			}
		}
		for k, s := range want.Tokens {
			g, w := reflect.ValueOf(got.Tokens[k]), reflect.ValueOf(s)
			for _, name := range tokFields {
				if !reflect.DeepEqual(g.FieldByName(name).Interface(), w.FieldByName(name).Interface()) {
					t.Errorf("dark=%v Tokens[%d].%s = %v, want %v", th.Dark, k, name, g.FieldByName(name), w.FieldByName(name))
				}
			}
			for _, name := range unusedToken {
				if v := w.FieldByName(name); !v.IsZero() {
					t.Errorf("dark=%v mygo 的默认主题有 Tokens[%d].%s = %v 了，ged 没画它", th.Dark, k, name, v)
				}
			}
		}
		got.Text = style.RGBA(1, 2, 3, 1)
		if DefaultTheme(th).Text == got.Text {
			t.Fatal("DefaultTheme 返回的是共用的一份")
		}
	}
}
