package ui

import (
	"testing"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// 外观的底、字、线和代码配色照 VS Code 的 2026 主题，见 look.go 开头。
func TestLook(t *testing.T) {
	set := uitest.Settings(app.Blank())
	for _, dark := range []bool{false, true} {
		th := *wui.LightTheme()
		txt, bg, kw := "#1e1e21", "#ffffff", "#0000ff"
		if dark {
			th = *wui.DarkTheme()
			txt, bg, kw = "#d2d2d5", "#141517", "#569cd6"
		}
		applyAccent(set, &th)
		if th.Text != style.Hex(txt) || th.Background != style.Hex(bg) || th.Border != lineColor(&th) || editorBg(&th) != th.Background {
			t.Errorf("深色 %v：字 %v、底 %v、线 %v", dark, th.Text, th.Background, th.Border)
		}
		if ct := fullCodeTheme(&th); ct.Tokens[text.TokenKeyword].Color != style.Hex(kw) || ct.Background != th.Background {
			t.Errorf("深色 %v：代码的关键字 %v、底 %v", dark, ct.Tokens[text.TokenKeyword].Color, ct.Background)
		}
	}
}

// 滚动条轨道透明、滑块淡（静止时不超过 25%，悬停、拖着时一档比一档深，最深也不到 60%）。
func TestScrollbarClear(t *testing.T) {
	for _, th := range []*wui.Theme{wui.LightTheme(), wui.DarkTheme()} {
		s := scrollbarLook(th)
		if s.Track.A != 0 {
			t.Errorf("dark=%v：轨道该是透明的：%v", th.Dark, s.Track)
		}
		if s.Thumb.A == 0 || s.Thumb.A > 0x40 || s.Hover.A <= s.Thumb.A || s.Active.A <= s.Hover.A || s.Active.A >= 0x99 {
			t.Errorf("dark=%v：滑块该是通透的灰、一档比一档深：%v / %v / %v", th.Dark, s.Thumb, s.Hover, s.Active)
		}
		if s.Thumb.R != s.Thumb.G || s.Thumb.G != s.Thumb.B {
			t.Errorf("dark=%v：滑块该是灰的：%v", th.Dark, s.Thumb)
		}
	}
}

// 深色里默认的黑强调色是中灰，编辑器选中的底换成浅灰叠上去（中灰叠在深底上看不出）；带颜色的强调色照旧用自己。
func TestSelectionNeutralDark(t *testing.T) {
	th := wui.DarkTheme()
	th.Accent = style.Hex("#5C5C61")
	if got := codeSelection(th); got.R != 0xd4 || got.G != 0xd4 || got.B != 0xd4 {
		t.Errorf("深色灰强调色的选中该叠浅灰：%v", got)
	}
	th.Accent = style.Hex("#297AA0")
	if got := codeSelection(th); got.R != 0x29 || got.B != 0xa0 {
		t.Errorf("深色蓝强调色的选中该叠蓝：%v", got)
	}
	lt := wui.LightTheme()
	lt.Accent = style.Hex("#333333")
	if got := codeSelection(lt); got.R != 0x33 {
		t.Errorf("浅色黑强调色的选中该叠黑：%v", got)
	}
}

// 符号小字照 VS Code 的符号图标上色：类橙、函数紫、变量蓝，标题灰。
func TestSymbolColor(t *testing.T) {
	th := wui.LightTheme()
	muted := th.TextMuted
	for k, want := range map[outline.Kind]style.Color{
		outline.Class: style.Hex("#d67e00"), outline.Func: style.Hex("#652d90"), outline.Method: style.Hex("#652d90"),
		outline.Var: style.Hex("#007acc"), outline.Heading: muted, outline.Type: muted,
	} {
		if got := symbolColor(th, k, muted); got != want {
			t.Errorf("%s：%v，应为 %v", symbolGlyph(k), got, want)
		}
	}
	if got := symbolColor(wui.DarkTheme(), outline.Class, muted); got != style.Hex("#ee9d28") {
		t.Errorf("深色的类：%v", got)
	}
}
