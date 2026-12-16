package ui

import (
	"sync/atomic"

	"github.com/lemoeade/grove/internal/ged"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/highlight"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是设置里的“风格”。默认是 VS Code 风格：照 VS Code 1.147 起的两个默认主题 Light 2026 / Dark 2026，
// 不透明的平面——标题栏、侧栏、状态栏、终端和右栏都是 #FAFAFD（深色 #191A1B），只有编辑器组是白底（深色 #121314），
// 中间一道 #F0F1F2（深色 #2A2B2C）的线；卡片不要圆角和阴影，窗口底不画色斑、不透；代码是 VS Code 经典的 Light+ / Dark+ 配色，
// 行号、光标、查找、配对括号、缩进参考线也照它。界面是中性的灰：列表的选中是灰的、当前标签顶上是黑线（深色浅灰），
// 命中只加粗；强调色默认是黑（#333333，深色中灰 #5C5C61），只用在按钮、开关和选中的文字上，选了「蓝」才是 VS Code 的 #0069CC / #297AA0。“Grove”是原来的样子：柔和底（或纯色、通透）上的圆角卡片、GitHub 配色。
//
// 取颜色的小函数（cardBg、windowBg、headerBg……）只拿得到主题、拿不到 App，而设置是整个应用一份（几个窗口一样），
// 所以换主题时（followTheme）照设置记在 vsLook 里。

var vsLook atomic.Bool

// setLook 照设置记下是不是 VS Code 风格。
// 浮层的不透明度（frost.go）也在这里记。
func setLook(set *workspace.Settings) {
	vsLook.Store(set.Look == "")
	frostPct.Store(int32(set.FrostPercent()))
	highlight.SetDocComments(set.Look != "") // VS Code 风格的 docstring 是字符串色，Grove 风格是注释色
}

// vscode 是 VS Code 风格。
func vscode() bool { return vsLook.Load() }

// VS Code 2026 主题的界面颜色：side 是标题栏、侧栏、面板、状态栏、标签条，editor 是编辑器，line 是它们之间的线。
var (
	vsSideLight, vsSideDark     = style.Hex("#fafafd"), style.Hex("#191a1b")
	vsEditorLight, vsEditorDark = style.Hex("#ffffff"), style.Hex("#121314")
	vsLineLight, vsLineDark     = style.Hex("#f0f1f2"), style.Hex("#2a2b2c")
)

// vsActiveLine 是当前标签顶上、底栏当前标题底下那道线（tab.activeBorderTop、panelTitle.activeBorder）：浅色是黑的，
// 深色不照 2026 的 #3994BC（蓝），用正文色 #BFBFBF，和视图切换那道线一样是中性的。
func vsActiveLine(t *wui.Theme) style.Color {
	return pick(t, style.Hex("#000000"), style.Hex("#bfbfbf"))
}

// vsActivityLine 是视图切换（活动栏）当前那个底下的线（activityBarTop.activeBorder）：浅色黑、深色是正文色。
func vsActivityLine(t *wui.Theme) style.Color {
	return pick(t, style.Hex("#000000"), style.Hex("#bfbfbf"))
}

// vsSecondary 是次要按钮（对话框的“取消”）的底和框：button.secondaryBackground / secondaryBorder，浅色 #EAEAEA，
// 深色透明（这里给对话框的底色）描 #333536。
func vsSecondary(t *wui.Theme) (bg, border style.Color) {
	return pick(t, style.Hex("#eaeaea"), vsOverlayBg(t)), pick(t, style.Hex("#eaeaea"), style.Hex("#333536"))
}

// vsSide、vsEditor、vsLine 是 t 的深浅对应的那一个。
func vsSide(t *wui.Theme) style.Color   { return pick(t, vsSideLight, vsSideDark) }
func vsEditor(t *wui.Theme) style.Color { return pick(t, vsEditorLight, vsEditorDark) }
func vsLine(t *wui.Theme) style.Color   { return pick(t, vsLineLight, vsLineDark) }

func pick(t *wui.Theme, light, dark style.Color) style.Color {
	if t.Dark {
		return dark
	}
	return light
}

// pickF 是 t 的深浅对应的那个数。
func pickF(t *wui.Theme, light, dark float32) float32 {
	if t.Dark {
		return dark
	}
	return light
}

// applyLook 在 VS Code 风格时把主题换成 VS Code 的字色、线色和弹出层的底：
// 正文 #202020（深色 #BFBFBF）、次要的字 #606060（#8C8C8C）、线 #F0F1F2（#2A2B2C）、底白（#121314），
// 控件的面（mygo 的输入框、下拉框、步进器拿它垫底）是 input.background 的白（#191A1B），悬停、按下深一档。强调色另由 applyAccent 换。
func applyLook(t *wui.Theme) {
	if !vscode() {
		return
	}
	if t.Dark {
		t.Text, t.TextMuted = style.Hex("#bfbfbf"), style.Hex("#8c8c8c")
		t.Surface, t.SurfaceHover, t.SurfacePressed = style.Hex("#191a1b"), style.Hex("#323233"), style.Hex("#3c3d3e")
	} else {
		t.Text, t.TextMuted = style.Hex("#202020"), style.Hex("#606060")
		t.Surface, t.SurfaceHover, t.SurfacePressed = style.Hex("#ffffff"), style.Hex("#e3e3e5"), style.Hex("#d6d6d8")
	}
	t.Background, t.Border = vsEditor(t), vsLine(t)
	t.ScrollbarStyle = vsScrollbar(t)
	// 提示和 toast 不是反色的黑块：照 VS Code 的 editorHoverWidget，浮层的浅底、正文色的字（Grove 画的提示再描 vsTipLine 的框，tipStyle）
	t.Inverse, t.InverseText = vsOverlayBg(t), t.Text
}

// vsTipLine 是提示框的边（widget.border）。
func vsTipLine(t *wui.Theme) style.Color { return pick(t, style.Hex("#e2e2e5"), style.Hex("#2a2b2c")) }

// vsScrollbar 是 VS Code 的滚动条：方的、贴着两头、10 宽（列表和编辑器；Diff 自己的概览条 14 宽），
// 轨道透明，滑块是淡淡的灰：不照 2026 主题那块几乎不透的（#646464 的 75%），比 VS Code 以前的默认主题（Light+ / Dark+，40%）
// 还淡：#646464（深色 #797979）的 25%，悬停 40%、拖着 55%，盖在代码上底下的字看得清。
func vsScrollbar(t *wui.Theme) wui.ScrollbarStyle {
	s := wui.ScrollbarStyle{TrackWidth: 10, ThumbWidth: 10, Square: true, Flush: true, MinLength: 20}
	g := uint8(pickF(t, 100, 121))
	s.Thumb, s.Hover, s.Active = style.RGBA(g, g, g, 0x40/255.0), style.RGBA(g, g, g, 0x66/255.0), style.RGBA(g, g, g, 0x8c/255.0)
	return s
}

// vsGuide 是文件树缩进参考线的颜色（VS Code 默认的 tree.indentGuidesStroke，2026 主题没改它）。
func vsGuide(t *wui.Theme) style.Color { return pick(t, style.Hex("#a9a9a9"), style.Hex("#585858")) }

// vsSelection 是编辑器里选中的底：强调色的 25%（深色 33%）。
func vsSelection(t *wui.Theme) style.Color { return accentTint(t).Alpha(pickF(t, 0x40, 0x55) / 255) }

// accentTint 是拿强调色叠淡底时用的颜色（编辑器里的选中、配对括号、查找命中，Grove 风格列表的活动选中、打开的编辑器、
// ged 文件标签里的当前项）：一般是强调色；深色主题里强调色是灰的（默认的黑是中灰配白字）时，中灰叠在深底上几乎看不出，
// 甚至比非活动的灰还暗，换成浅灰 #D4D4D4。
func accentTint(t *wui.Theme) style.Color {
	a := t.Accent
	if t.Dark && neutral(a) {
		return style.Hex("#d4d4d4")
	}
	return a
}

// neutral 报颜色是不是灰的（三个分量差不过 12）。
func neutral(c style.Color) bool {
	hi, lo := max(c.R, c.G, c.B), min(c.R, c.G, c.B)
	return hi-lo <= 12
}

// vsCodeText、vsLineNumber 是 VS Code 2026 编辑器的正文色和行号色。
func vsCodeText(t *wui.Theme) style.Color { return pick(t, style.Hex("#202020"), style.Hex("#bbbebf")) }
func vsLineNumber(t *wui.Theme) style.Color {
	return pick(t, style.Hex("#606060"), style.Hex("#858889"))
}

// vsCodeTheme 把 ct 换成 VS Code 的代码配色：词的颜色是 Light Modern / Dark Modern 用的经典 Light+ / Dark+
// （关键字和 true / nil 蓝、类型青、函数黄褐、变量和属性名深蓝（深色浅蓝）、数字绿、字符串红褐、注释绿；运算符和正文一色），
// 不用 2026 主题那套 GitHub 配色；其余照 2026：
// 底色是编辑器的底，行号 #606060（深色 #858889），光标所在行的行号、光标和正文一色；选中、查找的命中、同名高亮、配对括号
// 不写死它的蓝，跟着强调色（vsSelection：浅色照它的透明度 25% / 10% / 15%，深色淡底配浅字，透明度提一档；默认的黑就是灰的），
// 缩进参考线、空白符号是它的值。粗体、斜体照 mygo 的（Markdown 的标题、强调）。
func vsCodeTheme(ct *ged.Theme, t *wui.Theme) {
	rgb := style.RGB // 直接写 style.Color{R: …} 的样式当它没设，字就成了默认色
	ct.Background = vsEditor(t)
	ct.Text, ct.LineNumber = vsCodeText(t), vsLineNumber(t)
	ct.ActiveLineNumber, ct.Cursor = ct.Text, ct.Text
	a := accentTint(t)
	ct.Selection = vsSelection(t)
	ct.InactiveSelection = a.Alpha(pickF(t, 0x1a, 0x2a) / 255)
	ct.MatchingBracket = a.Alpha(pickF(t, 0x40, 0x55) / 255)
	ct.Match, ct.CurrentMatch = a.Alpha(pickF(t, 0x1a, 0x40)/255), a.Alpha(pickF(t, 0x40, 0x66)/255)
	ct.Occurrence = a.Alpha(pickF(t, 0x26, 0x33) / 255)
	if t.Dark {
		ct.ActiveLine = rgb(0x24, 0x25, 0x26)
		ct.IndentGuide, ct.ActiveIndentGuide = rgb(0x83, 0x84, 0x85).Alpha(0x4d/255.0), rgb(0x83, 0x84, 0x85)
		ct.WrapGuide = rgb(0x84, 0x84, 0x84)
		ct.Whitespace = rgb(0x8c, 0x8c, 0x8c).Alpha(0x4d / 255.0)
		ct.Error, ct.Warning, ct.Info, ct.Hint = rgb(0xf1, 0x4c, 0x4c), rgb(0xcc, 0xa7, 0x00), rgb(0x37, 0x94, 0xff), rgb(0xee, 0xee, 0xee).Alpha(0.7)
		ct.Added, ct.Deleted, ct.Modified = rgb(0x72, 0xc8, 0x92), rgb(0xf2, 0x87, 0x72), rgb(0x39, 0x94, 0xbc)
		for _, p := range [...]struct {
			k text.TokenKind
			c style.Color
		}{
			{text.TokenText, rgb(0xbb, 0xbe, 0xbf)}, {text.TokenKeyword, rgb(0x56, 0x9c, 0xd6)}, {text.TokenOperator, rgb(0xbb, 0xbe, 0xbf)}, {text.TokenPunctuation, rgb(0xbb, 0xbe, 0xbf)},
			{text.TokenType, rgb(0x4e, 0xc9, 0xb0)}, {text.TokenFunction, rgb(0xdc, 0xdc, 0xaa)}, {text.TokenMeta, rgb(0xdc, 0xdc, 0xaa)}, {text.TokenVariable, rgb(0x9c, 0xdc, 0xfe)},
			{text.TokenProperty, rgb(0x9c, 0xdc, 0xfe)}, {text.TokenConstant, rgb(0x56, 0x9c, 0xd6)}, {text.TokenNumber, rgb(0xb5, 0xce, 0xa8)}, {text.TokenAttribute, rgb(0x9c, 0xdc, 0xfe)},
			{text.TokenString, rgb(0xce, 0x91, 0x78)}, {text.TokenEscape, rgb(0xd7, 0xba, 0x7d)}, {text.TokenRegexp, rgb(0xd1, 0x69, 0x69)}, {text.TokenTag, rgb(0x56, 0x9c, 0xd6)},
			{text.TokenComment, rgb(0x6a, 0x99, 0x55)}, {text.TokenHeading, rgb(0x56, 0x9c, 0xd6)}, {text.TokenEmphasis, rgb(0xbb, 0xbe, 0xbf)}, {text.TokenStrong, rgb(0x56, 0x9c, 0xd6)},
			{text.TokenLink, rgb(0xce, 0x91, 0x78)}, {text.TokenCode, rgb(0xce, 0x91, 0x78)}, {text.TokenInserted, rgb(0xb5, 0xce, 0xa8)}, {text.TokenDeleted, rgb(0xce, 0x91, 0x78)},
			{text.TokenInvalid, rgb(0xf4, 0x47, 0x47)},
		} {
			ct.Tokens[p.k].Color = p.c
		}
		return
	}
	ct.ActiveLine = rgb(0xea, 0xea, 0xea).Alpha(0x40 / 255.0)
	ct.IndentGuide, ct.ActiveIndentGuide = rgb(0xf7, 0xf7, 0xf7).Alpha(0x40/255.0), rgb(0xee, 0xee, 0xee)
	ct.WrapGuide = rgb(0xd3, 0xd3, 0xd3)
	ct.Whitespace = rgb(0x60, 0x60, 0x60).Alpha(0x40 / 255.0)
	ct.Error, ct.Warning, ct.Info, ct.Hint = rgb(0xe5, 0x14, 0x00), rgb(0xbf, 0x88, 0x03), rgb(0x1a, 0x85, 0xff), rgb(0x6c, 0x6c, 0x6c)
	ct.Added, ct.Deleted, ct.Modified = rgb(0x58, 0x7c, 0x0c), rgb(0xad, 0x07, 0x07), rgb(0x00, 0x69, 0xcc)
	for _, p := range [...]struct {
		k text.TokenKind
		c style.Color
	}{
		{text.TokenText, rgb(0x20, 0x20, 0x20)}, {text.TokenKeyword, rgb(0x00, 0x00, 0xff)}, {text.TokenOperator, rgb(0x20, 0x20, 0x20)}, {text.TokenPunctuation, rgb(0x20, 0x20, 0x20)},
		{text.TokenType, rgb(0x26, 0x7f, 0x99)}, {text.TokenFunction, rgb(0x79, 0x5e, 0x26)}, {text.TokenMeta, rgb(0x79, 0x5e, 0x26)}, {text.TokenVariable, rgb(0x00, 0x10, 0x80)},
		{text.TokenProperty, rgb(0x00, 0x10, 0x80)}, {text.TokenConstant, rgb(0x00, 0x00, 0xff)}, {text.TokenNumber, rgb(0x09, 0x86, 0x58)}, {text.TokenAttribute, rgb(0xe5, 0x00, 0x00)},
		{text.TokenString, rgb(0xa3, 0x15, 0x15)}, {text.TokenEscape, rgb(0xee, 0x00, 0x00)}, {text.TokenRegexp, rgb(0x81, 0x1f, 0x3f)}, {text.TokenTag, rgb(0x80, 0x00, 0x00)},
		{text.TokenComment, rgb(0x00, 0x80, 0x00)}, {text.TokenHeading, rgb(0x80, 0x00, 0x00)}, {text.TokenEmphasis, rgb(0x20, 0x20, 0x20)}, {text.TokenStrong, rgb(0x00, 0x00, 0x80)},
		{text.TokenLink, rgb(0xa3, 0x15, 0x15)}, {text.TokenCode, rgb(0x80, 0x00, 0x00)}, {text.TokenInserted, rgb(0x09, 0x86, 0x58)}, {text.TokenDeleted, rgb(0xa3, 0x15, 0x15)},
		{text.TokenInvalid, rgb(0xcd, 0x31, 0x31)},
	} {
		ct.Tokens[p.k].Color = p.c
	}
}

// 侧栏的字号和行高跟着风格：Grove 正文 14、仓库名 14.5、文件树一行 24；VS Code 风格照它的 13 号字、22 高的行，
// 仓库名和正文一样 13（VS Code 的列表、源代码管理的仓库行都是 13）；右栏历史一个提交一行 30，VS Code 风格照源代码管理图的 22。
const (
	sideFontGrove, sideFontVS = 14, 13
	repoFontGrove, repoFontVS = 14.5, 13
	treeRowGrove, treeRowVS   = 24, 22
	histRowGrove, histRowVS   = 30, 22
)

// sideFont 是侧栏正文（文件名、仓库名、变更、结果）的字号。
func sideFont() float32 { return lookSize(sideFontGrove, sideFontVS) }

// repoFont 是 Git 栏仓库段头、右栏历史头部的仓库名的字号。
func repoFont() float32 { return lookSize(repoFontGrove, repoFontVS) }

// treeRowH 是文件树目录 / 文件行的高（上下各 3 再凑成整数，行和吸顶层都按它对齐）。
func treeRowH() float32 { return lookSize(treeRowGrove, treeRowVS) }

func lookSize(grove, vs float32) float32 {
	if vscode() {
		return vs
	}
	return grove
}

// histRowH 是右栏历史一个提交一行的高。
func histRowH() float32 { return lookSize(histRowGrove, histRowVS) }

// sidePadX 是侧栏列表左右留的：Grove 内缩 4（圆角的选中块不贴边），VS Code 风格的行满宽、不留。
func sidePadX() float32 { return lookSize(4, 0) }

// sideRowRadius 是侧栏列表选中块的圆角：Grove 5，VS Code 风格方的（mygo 的实心选中块看它；淡底的见 listLook）。
func sideRowRadius() float32 { return lookSize(rowRadius, 0) }
