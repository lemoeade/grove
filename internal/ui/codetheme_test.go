package ui

import (
	"testing"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/ged"
)

// 选中里画出来的空白符号（制表符的箭头）比 mygo 默认的淡，浅色、深色都是。
func TestWhitespaceFaint(t *testing.T) {
	var cols []s.Color
	for _, dark := range []bool{false, true} {
		var c *wui.Context
		tt := newTester(t, func() { c = wui.Current() }, 100, 100)
		tt.SetDark(dark)
		tt.Frame()
		// mygo 默认是 TextMuted 的 0.45（不透明的 TextMuted 时 A≈115），这里要淡到 0.3 左右（VS Code 2026 深色是 #8C8C8C 的 0x4D）
		got := fullCodeTheme(c.Theme()).Whitespace
		if got.A == 0 || float32(got.A) > 0.31*255 {
			t.Errorf("dark=%v 空白符号的颜色 %+v，应比默认的淡", dark, got)
		}
		cols = append(cols, got)
	}
	if cols[0] == cols[1] {
		t.Errorf("浅色、深色的空白符号一个颜色 %+v", cols[0])
	}
}

// VS Code 配色的每种词的颜色放进样式里也算数（style.Color 直接写字面量的当没设，补全列表的记号、签名的参数就成了正文色）。
func TestVSCodeTokenColorsSet(t *testing.T) {
	for _, th := range []*wui.Theme{wui.LightTheme(), wui.DarkTheme()} {
		ct := ged.DefaultTheme(th)
		vsCodeTheme(ct, th)
		for k, tok := range ct.Tokens {
			if c := tok.Color; c.A == 255 && c != s.RGB(c.R, c.G, c.B) {
				t.Errorf("dark=%v 第 %d 种词的颜色 %+v 没设", th.Dark, k, c)
			}
		}
	}
}
