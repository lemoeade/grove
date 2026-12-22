package ui

import (
	"image/color"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/uitest"
)

// 几个区域的测试都用的小函数，从 shot_test.go、hunks_test.go 搬出来的。

// lightTheme 是默认设置下应用实际画的浅色主题：mygo 的浅色主题套上默认的强调色（森绿，不是 mygo 跟的系统色）。
func lightTheme() *wui.Theme {
	th := wui.LightTheme()
	applyAccent(uitest.Settings(app.Blank()), th)
	return th
}

// rgba 是截图里颜色 c 的样子。
func rgba(c style.Color) color.RGBA { return color.RGBA{c.R, c.G, c.B, 255} }
