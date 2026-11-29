package ui

import (
	"testing"

	wui "github.com/egoist/mygo/ui"
)

// 选中里画出来的空白符号（制表符的箭头）比 mygo 默认的淡，浅色、深色都是。
func TestWhitespaceFaint(t *testing.T) {
	var cols []wui.Color
	for _, dark := range []bool{false, true} {
		var th *wui.Theme
		tt := wui.NewTester(func(c *wui.Context) { th = c.Theme() }, 100, 100)
		tt.SetDark(dark)
		tt.Frame()
		// mygo 默认是 TextMuted 的 0.45（不透明的 TextMuted 时 A≈115），这里要淡到 0.3 左右（VS Code 2026 深色是 #8C8C8C 的 0x4D）
		got := fullCodeTheme(th).Whitespace
		if got.A == 0 || float32(got.A) > 0.31*255 {
			t.Errorf("dark=%v 空白符号的颜色 %+v，应比默认的淡", dark, got)
		}
		cols = append(cols, got)
	}
	if cols[0] == cols[1] {
		t.Errorf("浅色、深色的空白符号一个颜色 %+v", cols[0])
	}
}
