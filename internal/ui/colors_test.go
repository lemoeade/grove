package ui

import (
	"go/ast"
	"go/token"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/uitest"
)

// colorFiles 是写颜色的地方：颜色的数字、现场调的透明度只在这几个文件里，视图用它们给的名字。
//   - tones.go 代码怎么变了、哪里停住了；look.go 底、线、字和灰底；accent.go 强调色和选中；floats.go 浮层；codetheme.go 代码；
//   - fileicons.go 是文件类型的颜色表。
var colorFiles = []string{"tones.go", "look.go", "accent.go", "floats.go", "codetheme.go", "fileicons.go"}

// alphaLeft 是别的文件里还留着的 .Alpha(…)，一共几处：磨砂的浓淡跟着设置走，提交图的细线和画到边上淡出去的那段是画法。
// 只许少，不许多。
var alphaLeft = map[string]int{"frost.go": 1, "graph.go": 2}

// TestColorsInPlace 扫源码：颜色的数字和透明度只写在 colorFiles 里，灰底只取 grayStep 的几档、不写数字。
func TestColorsInPlace(t *testing.T) {
	alphas, grays := map[string]int{}, 0
	scanUI(t, func(fset *token.FileSet, _ *ast.File, call *ast.CallExpr) {
		at := fset.Position(call.Pos())
		file := filepath.Base(at.Filename)
		switch fn := call.Fun.(type) {
		case *ast.Ident:
			if fn.Name != "gray" || len(call.Args) != 2 {
				return
			}
			grays++
			if lit, ok := call.Args[1].(*ast.BasicLit); ok {
				t.Errorf("%s：gray(…, %s) 写了数字，用 look.go 的 grayStep 那几档", at, lit.Value)
			}
		case *ast.SelectorExpr:
			if slices.Contains(colorFiles, file) {
				return
			}
			x, _ := fn.X.(*ast.Ident)
			switch name := fn.Sel.Name; {
			case name == "Alpha":
				if alphas[file]++; alphas[file] > alphaLeft[file] {
					t.Errorf("%s：别在视图里调透明度，用 tones.go / look.go / accent.go 里有名字的颜色", at)
				}
			case (name == "Hex" || name == "RGB" || name == "RGBA") && x != nil && (x.Name == "style" || x.Name == "s"):
				t.Errorf("%s：颜色的数字写在 %v 里，视图用它们的名字", at, colorFiles)
			}
		}
	})
	for file, n := range alphaLeft {
		if alphas[file] < n {
			t.Errorf("%s 里的 .Alpha 少了（名单 %d，现在 %d）：把 alphaLeft 也改小", file, n, alphas[file])
		}
	}
	if grays < 25 {
		t.Errorf("只扫到 %d 处 gray，扫漏了？", grays)
	}
}

// 透明的颜色按盖上去之后的样子量：字 4.5:1，图标和提交图的线 3:1，淡底 1.2:1 才看得出。浅色深色、每种强调色都看。
func TestLayerContrast(t *testing.T) {
	for accent := range accentColors {
		for _, th := range []*wui.Theme{wui.LightTheme(), wui.DarkTheme()} {
			set := uitest.Settings(app.Blank())
			set.Accent = accent
			applyAccent(set, th)
			side, ed, f, ct := sideBg(th), editorBg(th), rowFills(th), fullCodeTheme(th)
			check := func(name string, c, bg style.Color, want float64) {
				t.Helper()
				if r := contrast(c.Over(bg), bg); r < want {
					t.Errorf("强调色 %s，深色 %v：%s只有 %.2f:1，要 %.1f:1", accent, th.Dark, name, r, want)
				}
			}
			flats := map[string]style.Color{"侧栏": side, "编辑器": ed, "浮层": overlayBg(th)}
			for on, bg := range flats {
				hover := f.hover.Over(bg)
				check("淡字在"+on, faintInk(th), bg, 4.5)
				check("淡图标在"+on, faintIcon(th), bg, 3)
				wash := 1.1 // 带颜色的强调色靠颜色和那一圈线，默认的黑只靠深浅
				if accent == "black" {
					wash = 1.2
				}
				check("落点的淡底在"+on, accentWash(th), bg, wash)
				check("落点的线在"+on, accentLine(th), bg, 2)
				check("选中的行在"+on, f.selected, bg, 1.14)
				check("淡字在悬停的"+on, faintInk(th), hover, 4.5)
				for name, step := range map[string]grayStep{"次要按钮": grayOn, "按下的次要按钮": grayNow} {
					check(name+"的字在"+on, th.Text, gray(th, step).Over(bg), 4.5)
				}
				check("计数的字在"+on, th.TextMuted, gray(th, grayOn).Over(bg), 4.4)
			}
			lanes := pickLanes(th)
			for _, c := range lanes {
				check("提交图的线", c, side, 3)
			}
			for name, c := range map[string]style.Color{"新增": th.Success, "删除": th.Danger, "改过": modifiedColor(th)} {
				line := changeLine(th, c).Over(ed)
				word := changeWord(th, c).Over(line)
				check(name+"的行", changeLine(th, c), ed, 1.12)
				check(name+"的符号在自己的行上", c, line, 4.5)
				check(name+"的行里的代码", ct.Text, line, 4.5)
				check(name+"的词上的代码", ct.Text, word, 4.5)
				picked := 1.14 // 同选中的行；带颜色的强调色还靠颜色和左边那道竖条，默认的黑只靠深浅
				if accent == "black" {
					picked = 1.2
				}
				check(name+"的行上选中的行", accentRows(th), line, picked)
			}
		}
	}
	for _, th := range []*wui.Theme{wui.LightTheme(), wui.DarkTheme()} { // 默认的黑
		applyAccent(uitest.Settings(app.Blank()), th)
		base, hover, press, fg := primaryFace(th)
		for name, bg := range map[string]style.Color{"平时": base, "悬停": hover, "按下": press} {
			if r := contrast(fg, bg); r < 4.5 {
				t.Errorf("深色 %v：主按钮%s的字只有 %.2f:1", th.Dark, name, r)
			}
		}
		if r := contrast(base, sideBg(th)); r < 3 {
			t.Errorf("深色 %v：主按钮和侧栏只有 %.2f:1", th.Dark, r)
		}
	}
}

// pickLanes 是主题的几条泳道颜色（打头的强调色不算：它跟着设置）。
func pickLanes(t *wui.Theme) []style.Color {
	return pick(t, lightLanes[:], darkLanes[:])
}
