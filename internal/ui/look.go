package ui

import (
	"sync/atomic"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/highlight"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是设置里的“风格”。默认是 VS Code 风格：照 VS Code 1.147 起的两个默认主题 Light 2026 / Dark 2026，
// 不透明的平面——标题栏、侧栏、状态栏和右栏都是 #F5F5F7（深色 #1B1C1E），编辑器组和终端是白底（深色 #141517），
// 中间一道 #E0E0E4（深色 #303236）的线（比 2026 主题的那几档分得开一点）；卡片不要圆角和阴影，窗口底不画色斑、不透；代码是 VS Code 经典的 Light+ / Dark+ 配色，
// 行号、光标、查找、配对括号、缩进参考线也照它。界面是中性的灰：列表的选中是灰的、有键盘的列表选中行左边一道墨色的竖条、当前标签顶上是黑线（深色浅灰），
// 命中只加粗；带颜色的只有代码怎么变了和哪里停住了要处理（tones.go）；强调色默认是黑（#333333，深色中灰 #5C5C61），只用在按钮、开关和选中的文字上，选了「蓝」才是 VS Code 的 #0069CC / #297AA0。“Grove”是原来的样子：柔和底（或纯色、通透）上的圆角卡片、GitHub 配色。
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

// VS Code 风格的界面颜色：side 是标题栏、侧栏、面板、状态栏、标签条，editor 是编辑器，line 是它们之间的线。
var (
	vsSideLight, vsSideDark     = style.Hex("#f5f5f7"), style.Hex("#1b1c1e")
	vsEditorLight, vsEditorDark = style.Hex("#ffffff"), app.EditorDark
	vsLineLight, vsLineDark     = style.Hex("#e0e0e4"), style.Hex("#303236")
)

// vsActiveLine 是当前标签顶上、底栏当前标题底下、视图切换（活动栏）当前那个底下的线（tab.activeBorderTop、
// panelTitle.activeBorder、activityBarTop.activeBorder）：浅色是黑的，深色不照 2026 的 #3994BC（蓝），用正文色。
func vsActiveLine(t *wui.Theme) style.Color {
	return pick(t, style.Hex("#000000"), t.Text)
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

// pick 是 t 的深浅对应的那个。
func pick[T any](t *wui.Theme, light, dark T) T {
	if t.Dark {
		return dark
	}
	return light
}

// applyLook 把主题的绿和红换成 tones.go 的，在 VS Code 风格时再换字色、线色和弹出层的底：
// 正文 #1E1E21（深色 #D2D2D5）、次要的字 #5E5E63（#A0A0A6，在选中行的灰底上也有 4.5:1）、线 #E0E0E4（#303236）、底白（#141517），
// 控件的面（mygo 的输入框、下拉框、步进器拿它垫底）是白（#1B1C1E），悬停、按下深一档。强调色另由 applyAccent 换。
func applyLook(t *wui.Theme) {
	applyTones(t)
	if !vscode() {
		return
	}
	if t.Dark {
		t.Text, t.TextMuted = style.Hex("#d2d2d5"), style.Hex("#a0a0a6")
		t.Surface, t.SurfaceHover, t.SurfacePressed = vsSideDark, style.Hex("#323233"), style.Hex("#3c3d3e")
	} else {
		t.Text, t.TextMuted = style.Hex("#1e1e21"), style.Hex("#5e5e63")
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
	g := pick[uint8](t, 100, 121)
	s.Thumb, s.Hover, s.Active = style.RGBA(g, g, g, 0x40/255.0), style.RGBA(g, g, g, 0x66/255.0), style.RGBA(g, g, g, 0x8c/255.0)
	return s
}

// vsGuide 是文件树缩进参考线的颜色（VS Code 默认的 tree.indentGuidesStroke，2026 主题没改它）。
func vsGuide(t *wui.Theme) style.Color { return pick(t, style.Hex("#a9a9a9"), style.Hex("#585858")) }

// vsSelection 是编辑器里选中的底：强调色的 25%（深色 33%）。
func vsSelection(t *wui.Theme) style.Color {
	return accentTint(t).Alpha(pick[float32](t, 0x40, 0x55) / 255)
}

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

// accentInk 是当字、当图标、当细线用的强调色（HEAD 的胶囊和圆圈、开着的筛选开关、有键盘的输入框的边、拖放的落点……）。
// 深色主题里默认的黑是中灰，是给白字当底的，自己当字只有 2.6:1：换成正文色。
func accentInk(t *wui.Theme) style.Color {
	if t.Dark && neutral(t.Accent) {
		return t.Text
	}
	return t.Accent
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
	hex := func(light, dark string) style.Color { return pick(t, style.Hex(light), style.Hex(dark)) }
	a := accentTint(t)
	tint := func(light, dark float32) style.Color { return a.Alpha(pick(t, light, dark) / 255) }
	ct.Background = vsEditor(t)
	ct.Text, ct.LineNumber = vsCodeText(t), vsLineNumber(t)
	ct.ActiveLineNumber, ct.Cursor = ct.Text, ct.Text
	ct.Selection, ct.InactiveSelection = vsSelection(t), tint(0x1a, 0x2a)
	ct.MatchingBracket, ct.Occurrence = tint(0x40, 0x55), tint(0x26, 0x33)
	ct.Match, ct.CurrentMatch = tint(0x1a, 0x40), tint(0x40, 0x66)
	ct.ActiveLine = hex("#eaeaea", "#242526").Alpha(pick[float32](t, 0x40/255.0, 1))
	ct.IndentGuide, ct.ActiveIndentGuide = hex("#f7f7f7", "#838485").Alpha(pick[float32](t, 0x40, 0x4d)/255), hex("#eeeeee", "#838485")
	ct.WrapGuide = hex("#d3d3d3", "#848484")
	ct.Whitespace = hex("#606060", "#8c8c8c").Alpha(pick[float32](t, 0x40, 0x4d) / 255)
	ct.Error, ct.Warning, ct.Info = hex("#e51400", "#f14c4c"), hex("#bf8803", "#cca700"), hex("#1a85ff", "#3794ff")
	ct.Hint = hex("#6c6c6c", "#eeeeee").Alpha(pick[float32](t, 1, 0.7))
	ct.Added, ct.Deleted, ct.Modified = hex("#587c0c", "#72c892"), hex("#ad0707", "#f28772"), hex("#0069cc", "#3994bc")
	for _, p := range [...]struct {
		kind        text.TokenKind
		light, dark style.Color
	}{
		{text.TokenText, style.Hex("#202020"), style.Hex("#bbbebf")},
		{text.TokenKeyword, style.Hex("#0000ff"), style.Hex("#569cd6")},
		{text.TokenOperator, style.Hex("#202020"), style.Hex("#bbbebf")},
		{text.TokenPunctuation, style.Hex("#202020"), style.Hex("#bbbebf")},
		{text.TokenType, style.Hex("#267f99"), style.Hex("#4ec9b0")},
		{text.TokenFunction, style.Hex("#795e26"), style.Hex("#dcdcaa")},
		{text.TokenMeta, style.Hex("#795e26"), style.Hex("#dcdcaa")},
		{text.TokenVariable, style.Hex("#001080"), style.Hex("#9cdcfe")},
		{text.TokenProperty, style.Hex("#001080"), style.Hex("#9cdcfe")},
		{text.TokenConstant, style.Hex("#0000ff"), style.Hex("#569cd6")},
		{text.TokenNumber, style.Hex("#098658"), style.Hex("#b5cea8")},
		{text.TokenAttribute, style.Hex("#e50000"), style.Hex("#9cdcfe")},
		{text.TokenString, style.Hex("#a31515"), style.Hex("#ce9178")},
		{text.TokenEscape, style.Hex("#ee0000"), style.Hex("#d7ba7d")},
		{text.TokenRegexp, style.Hex("#811f3f"), style.Hex("#d16969")},
		{text.TokenTag, style.Hex("#800000"), style.Hex("#569cd6")},
		{text.TokenComment, style.Hex("#008000"), style.Hex("#6a9955")},
		{text.TokenHeading, style.Hex("#800000"), style.Hex("#569cd6")},
		{text.TokenEmphasis, style.Hex("#202020"), style.Hex("#bbbebf")},
		{text.TokenStrong, style.Hex("#000080"), style.Hex("#569cd6")},
		{text.TokenLink, style.Hex("#a31515"), style.Hex("#ce9178")},
		{text.TokenCode, style.Hex("#800000"), style.Hex("#ce9178")},
		{text.TokenInserted, style.Hex("#098658"), style.Hex("#b5cea8")},
		{text.TokenDeleted, style.Hex("#a31515"), style.Hex("#ce9178")},
		{text.TokenInvalid, style.Hex("#cd3131"), style.Hex("#f44747")},
	} {
		ct.Tokens[p.kind].Color = pick(t, p.light, p.dark)
	}
}

// 侧栏的字号和行高跟着风格：Grove 正文 14、文件树一行 24；VS Code 风格照它的 13 号字、22 高的行；
// 右栏历史一个提交一行 30，VS Code 风格照源代码管理图的 22。
const (
	treeRowGrove, treeRowVS = 24, 22
	histRowGrove, histRowVS = 30, 22
)

// sideFont 是侧栏正文（文件名、仓库名、变更、结果）和右栏历史头部仓库名的字号。
func sideFont() float32 { return lookSize(titleFont, bodyFont) }

// treeRowH 是侧栏里一行文件的高：文件树、打开的编辑器、Git 栏的变更和贮藏、搜索结果都是它（吸顶层也按它对齐）。
func treeRowH() float32 { return lookSize(treeRowGrove, treeRowVS) }

func lookSize(grove, vs float32) float32 {
	if vscode() {
		return vs
	}
	return grove
}

// sideHeadH 是侧栏里分组标题、工作树这种比文件行高一档的行：上下多 2，看得出是一段的头。
func sideHeadH() float32 { return treeRowH() + 4 }

// histRowH 是右栏历史一个提交一行的高。
func histRowH() float32 { return lookSize(histRowGrove, histRowVS) }

// sidePadX 是侧栏列表左右留的：Grove 内缩 4（圆角的选中块不贴边），VS Code 风格的行满宽、不留。
func sidePadX() float32 { return lookSize(4, 0) }

// sideRowRadius 是侧栏列表选中块的圆角：Grove 是 ctlRadius，VS Code 风格方的（mygo 的实心选中块看它；淡底的见 listLook）。
func sideRowRadius() float32 { return lookSize(ctlRadius, 0) }
