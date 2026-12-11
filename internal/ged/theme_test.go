package ged

import (
	"reflect"
	"testing"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// TestThemeMatchesMygo：ged.Theme 和 mygo 的 editor.Theme 字段一一对上，DefaultTheme 的颜色和 mygo 的默认一样；
// 返回的是新的一份，改了不影响下一次。
func TestThemeMatchesMygo(t *testing.T) {
	gt, mt := reflect.TypeFor[Theme](), reflect.TypeFor[editor.Theme]()
	if gt.NumField() != mt.NumField() {
		t.Fatalf("ged.Theme 有 %d 个字段，mygo 的有 %d 个", gt.NumField(), mt.NumField())
	}
	for i := range mt.NumField() {
		if gt.Field(i).Name != mt.Field(i).Name {
			t.Errorf("第 %d 个字段：ged %s，mygo %s", i, gt.Field(i).Name, mt.Field(i).Name)
		}
	}
	if reflect.TypeFor[TokenStyle]().NumField() != reflect.TypeFor[editor.TokenStyle]().NumField() {
		t.Error("TokenStyle 的字段和 mygo 的不一样多")
	}
	for _, th := range []*wui.Theme{wui.LightTheme(), wui.DarkTheme(), wui.LightTheme()} {
		got, want := DefaultTheme(th), editor.DefaultTheme(th)
		gv, wv := reflect.ValueOf(got).Elem(), reflect.ValueOf(want).Elem()
		for i := range mt.NumField() {
			if mt.Field(i).Name == "Tokens" {
				continue
			}
			if !reflect.DeepEqual(gv.Field(i).Interface(), wv.Field(i).Interface()) {
				t.Errorf("dark=%v %s = %v, want %v", th.Dark, mt.Field(i).Name, gv.Field(i), wv.Field(i))
			}
		}
		for k, s := range want.Tokens {
			if got.Tokens[k] != TokenStyle(s) {
				t.Errorf("dark=%v Tokens[%d] = %v, want %v", th.Dark, k, got.Tokens[k], s)
			}
		}
		got.Text = style.RGBA(1, 2, 3, 1)
		if DefaultTheme(th).Text == got.Text {
			t.Fatal("DefaultTheme 返回的是共用的一份")
		}
	}
}
