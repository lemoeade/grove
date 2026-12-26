package workspace

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// 这个文件是设置的表（schema）：设置窗口里一项一个值的那些设置，每项一个描述——稳定的键（就是它在 JSON 里的名字，
// 和 SettingsKeys 里的一样）、名字（中文原文：设置窗口里那一项和导入确认里都用它，显示时过 i18n.T），和读、改它的函数；
// 种类就是描述的类型。设置窗口按键找到描述，读用 Get、改用 Set（改完照样调 SettingsChanged），不碰 Settings 的字段；
// 说明、分组、怎么画是界面的事（ui/settingsrows.go）。一项设置的键、名字、能选的值、范围只写在这里：Clamp 照这张表查，
// 界面和导入确认从这张表取名字。
//
// 存反面的开关（noDiagrams、solidSelection…，零值 = 默认）在这里翻过来：ToggleSetting.Get 就是设置窗口里那个开关的样子，
// 开 = 功能开着。Set 跟 settings_edit.go 里有名字的改法一样会整理（夹到范围里、等于默认的存 0、不认的值换回默认）。
// 表格一样的几项（自建的 Git 网站、其他配置、格式化 / 检查命令、语言服务器）不在表里：它们一行一行地改，走 settings_edit.go
// 里带下标（或语言名）的方法。

// Setting 是表里的一项：ChoiceSetting、ToggleSetting、NumberSetting、TextSetting 之一。
type Setting interface {
	SettingKey() string
	SettingLabel() string
}

// ChoiceSetting 是一项下拉。Values 是能选的值，照设置窗口里的顺序（第一个是默认，存成 ""）；
// nil 是能选什么由界面给（字体是系统里的等宽字体，终端配色还有 Ghostty 的主题），表里不查。
type ChoiceSetting struct {
	Key, Label string
	Values     []string
	get        func(*Settings) string
	set        func(*Settings, string)
	field      func(*Settings) *string // 值直接存在一个字符串字段里的：Clamp 照 Values 查它；别的为 nil
}

// ToggleSetting 是一项开关。Inverted 说明存的是反面（字段是 noXxx 一类）：Get / Set 已经翻过来了。
type ToggleSetting struct {
	Key, Label string
	Inverted   bool
	field      func(*Settings) *bool
}

// NumberSetting 是一项数字：Get 是现在的值（存的 0 换成 Default），Set 先夹到 [Min, Max] 里。Unit 是写在数后面的单位（中文原文）。
type NumberSetting struct {
	Key, Label, Unit        string
	Default, Min, Max, Step float64
	get                     func(*Settings) float64
	set                     func(*Settings, float64)
}

// TextSetting 是一项一行文字，存的就是敲的（不整理）。
type TextSetting struct {
	Key, Label string
	field      func(*Settings) *string
}

func (c ChoiceSetting) SettingKey() string { return c.Key }
func (t ToggleSetting) SettingKey() string { return t.Key }
func (n NumberSetting) SettingKey() string { return n.Key }
func (t TextSetting) SettingKey() string   { return t.Key }

func (c ChoiceSetting) SettingLabel() string { return c.Label }
func (t ToggleSetting) SettingLabel() string { return t.Label }
func (n NumberSetting) SettingLabel() string { return n.Label }
func (t TextSetting) SettingLabel() string   { return t.Label }

// Get 是 s 里这一项现在的值。
func (c ChoiceSetting) Get(s *Settings) string { return c.get(s) }

// Set 把这一项改成 v；Values 给了而 v 不在里面时换回默认（""，和 Clamp 一样）。
func (c ChoiceSetting) Set(s *Settings, v string) {
	if c.Values != nil && !slices.Contains(c.Values, v) {
		v = ""
	}
	c.set(s, v)
}

// Get 是这个开关开没开（存反面的已经翻过来）。
func (t ToggleSetting) Get(s *Settings) bool { return *t.field(s) != t.Inverted }

// Set 打开 / 关上这个开关。
func (t ToggleSetting) Set(s *Settings, on bool) { *t.field(s) = on != t.Inverted }

// Get 是这一项现在的值（存的 0 是 Default）。
func (n NumberSetting) Get(s *Settings) float64 { return n.get(s) }

// Set 把这一项改成 v（NaN/Inf 回到 Default，再夹到 [Min, Max] 里）。
func (n NumberSetting) Set(s *Settings, v float64) {
	if badFloat(v) {
		v = n.Default
	}
	n.set(s, min(max(v, n.Min), n.Max))
}

// outside 说存着的 v 是不是读不懂（NaN/Inf，或不在 [Min, Max] 里）：Clamp 把这样的换回默认。存的 0 就是默认，不算。
func (n NumberSetting) outside(v float64) bool {
	return badFloat(v) || v != 0 && (v < n.Min || v > n.Max)
}

// Get 是这一项现在的字。
func (t TextSetting) Get(s *Settings) string { return *t.field(s) }

// Set 把这一项改成 v。
func (t TextSetting) Set(s *Settings, v string) { *t.field(s) = v }

// 几种描述的写法：值直接存在一个字段里的用这几个。
func choiceField(key, label string, values []string, f func(*Settings) *string) ChoiceSetting {
	return ChoiceSetting{key, label, values, func(s *Settings) string { return *f(s) }, func(s *Settings, v string) { *f(s) = v }, f}
}

func toggleField(key, label string, f func(*Settings) *bool) ToggleSetting {
	return ToggleSetting{key, label, false, f}
}

// invertedField 是存反面的开关：字段为 true 时开关是关着的。
func invertedField(key, label string, f func(*Settings) *bool) ToggleSetting {
	return ToggleSetting{key, label, true, f}
}

func textField(key, label string, f func(*Settings) *string) TextSetting {
	return TextSetting{key, label, f}
}

// sizeField 是编辑器、终端的字号：0 为 12.5，9–32、一步 0.5；存的就是选的（12.5 也存 12.5）。
func sizeField(key, label string, f func(*Settings) *float32) NumberSetting {
	return floatField(key, label, "pt", 12.5, 9, 32, 0.5, f)
}

// floatField 是一项存成 float32 的数，存 0 就是默认的 def。读出来去掉 float32 的尾数（1.6 不是 1.600000024）。
func floatField(key, label, unit string, def, lo, hi, step float64, f func(*Settings) *float32) NumberSetting {
	return NumberSetting{key, label, unit, def, lo, hi, step,
		func(s *Settings) float64 { return math.Round(float64(cmp.Or(*f(s), float32(def)))*1000) / 1000 },
		func(s *Settings, v float64) { *f(s) = float32(v) }}
}

// historyDayValues 是“本地历史保留”的几个值（HistoryDayOpts 写成字符串）。
func historyDayValues() []string {
	out := make([]string, len(HistoryDayOpts))
	for i, n := range HistoryDayOpts {
		out[i] = strconv.Itoa(n)
	}
	return out
}

// settingsSchema 是表，照 Settings 字段的顺序。
var settingsSchema = []Setting{
	// 外观
	choiceField("theme", "主题", Themes, func(s *Settings) *string { return &s.Theme }),
	choiceField("accent", "强调色", Accents, func(s *Settings) *string { return &s.Accent }),
	invertedField("solidSelection", "选中行用淡底", func(s *Settings) *bool { return &s.SolidSelection }), // 开关是“选中行用淡底”
	NumberSetting{"zoom", "界面缩放", "%", 100, 50, 300, 5,
		func(s *Settings) float64 { return float64(s.ZoomPercent()) },
		func(s *Settings, v float64) { s.SetZoom(int(v)) }},
	NumberSetting{"frostOpacity", "浮层不透明度", "%", DefaultFrost, 50, 100, 5,
		func(s *Settings) float64 { return float64(s.FrostPercent()) },
		func(s *Settings, v float64) { s.SetFrost(int(v)) }},
	invertedField("noDiagrams", "Markdown 预览里渲染 Mermaid 图和公式", func(s *Settings) *bool { return &s.NoDiagrams }),
	invertedField("noRemoteImages", "Markdown 预览里显示网上的图片", func(s *Settings) *bool { return &s.NoRemoteImages }),
	invertedField("noPreviewScrollSync", "并排预览跟着编辑器滚", func(s *Settings) *bool { return &s.NoPreviewSync }),
	invertedField("noEditorScrollSync", "编辑器跟着并排预览滚", func(s *Settings) *bool { return &s.NoEditorSync }),

	// 编辑器
	choiceField("editorFont", "编辑器字体", nil, func(s *Settings) *string { return &s.EditorFont }),
	sizeField("editorSize", "编辑器字号", func(s *Settings) *float32 { return &s.EditorSize }),
	floatField("lineHeight", "行高", "倍", 1.5, 1.2, 2.5, 0.1, func(s *Settings) *float32 { return &s.LineHeight }),
	choiceField("indent", "缩进", Indents, func(s *Settings) *string { return &s.Indent }),
	choiceField("wrap", "软换行", Wraps, func(s *Settings) *string { return &s.Wrap }),
	choiceField("whitespace", "显示空白字符", Whitespaces, func(s *Settings) *string { return &s.Whitespace }),
	choiceField("problemText", "行尾显示问题", ProblemTexts, func(s *Settings) *string { return &s.ProblemText }),
	choiceField("autoSave", "自动保存", AutoSaves, func(s *Settings) *string { return &s.AutoSave }),
	invertedField("noKeepUnsaved", "退出时留着没保存的改动", func(s *Settings) *bool { return &s.NoKeepUnsaved }),
	toggleField("trimTrailing", "保存时去掉行尾空白", func(s *Settings) *bool { return &s.TrimTrailing }),
	toggleField("finalNewline", "保存时补上末尾换行", func(s *Settings) *bool { return &s.FinalNewline }),
	invertedField("noStickyScroll", "粘性滚动", func(s *Settings) *bool { return &s.NoStickyScroll }),
	toggleField("minimap", "小地图", func(s *Settings) *bool { return &s.Minimap }),
	invertedField("noWordComplete", "敲字时提示补全", func(s *Settings) *bool { return &s.NoWordComplete }),
	invertedField("noContinueLines", "回车接着写注释和列表", func(s *Settings) *bool { return &s.NoContinueLines }),
	invertedField("noCloseTags", "补上结束标签", func(s *Settings) *bool { return &s.NoCloseTags }),
	invertedField("noPasteIndent", "粘贴时对齐缩进", func(s *Settings) *bool { return &s.NoPasteIndent }),
	invertedField("noHoverDefinition", "悬停时显示定义", func(s *Settings) *bool { return &s.NoHoverDef }),
	toggleField("showIgnored", "显示被忽略的文件", func(s *Settings) *bool { return &s.ShowIgnored }),
	invertedField("noLocalHistory", "本地历史", func(s *Settings) *bool { return &s.NoLocalHistory }),
	ChoiceSetting{"historyDays", "本地历史保留", historyDayValues(),
		func(s *Settings) string { return strconv.Itoa(s.LocalHistoryDays()) },
		func(s *Settings, v string) {
			n, _ := strconv.Atoi(v) // 不认的值 Set 已经换成 ""：n 为 0，就是默认
			s.SetHistoryDays(n)
		}, nil},

	// 文件树
	invertedField("treeNoFollow", "文件树跟随当前文件", func(s *Settings) *bool { return &s.TreeNoFollow }),
	invertedField("treeNoCompact", "合并只有一个子目录的目录", func(s *Settings) *bool { return &s.TreeNoCompact }),
	invertedField("treeNoGuides", "缩进参考线", func(s *Settings) *bool { return &s.TreeNoGuides }),
	invertedField("treeNoStatusColors", "按 Git 状态给文件名着色", func(s *Settings) *bool { return &s.TreeNoStatusColors }),
	ChoiceSetting{"treeIconsPlain", "图标风格", []string{"", "plain"}, // 图标风格：存的是 treeIconsPlain（零值 = 默认的彩色）
		func(s *Settings) string {
			if s.TreeIconsPlain {
				return "plain"
			}
			return ""
		},
		func(s *Settings, v string) { s.TreeIconsPlain = v == "plain" }, nil},
	textField("exclude", "隐藏的文件", func(s *Settings) *string { return &s.Exclude }),
	toggleField("showOpenEditors", "显示打开的编辑器", func(s *Settings) *bool { return &s.ShowOpenEditors }),

	// 终端
	textField("shell", "Shell", func(s *Settings) *string { return &s.Shell }),
	choiceField("termFont", "终端字体", nil, func(s *Settings) *string { return &s.TermFont }),
	sizeField("termSize", "终端字号", func(s *Settings) *float32 { return &s.TermSize }),
	ChoiceSetting{"termTheme", "终端配色", nil, // 还可以是 Ghostty 的主题名，界面给全；太长、带换行的换回跟随外观（和 Clamp 一样）
		func(s *Settings) string { return s.TermTheme },
		func(s *Settings, v string) {
			if len(v) > 200 || strings.ContainsAny(v, "\x00\n") {
				v = ""
			}
			s.TermTheme = v
		}, nil},
	NumberSetting{"scrollback", "回滚", "MB", 10, 1, 1000, 1,
		func(s *Settings) float64 { return float64(cmp.Or(s.Scrollback, 10)) },
		func(s *Settings, v float64) { s.SetScrollback(int(v)) }},
	toggleField("termBlink", "光标闪烁", func(s *Settings) *bool { return &s.TermBlink }),
	choiceField("termDock", "终端位置", TermDocks, func(s *Settings) *string { return &s.TermDock }),
	toggleField("termDaemon", "关掉窗口后终端继续在后台运行", func(s *Settings) *bool { return &s.TermDaemon }),
	toggleField("termOptionAsAlt", "⌥ 作为 Meta 键", func(s *Settings) *bool { return &s.TermOptionAsAlt }),
	toggleField("termCopyOnSelect", "选中即复制", func(s *Settings) *bool { return &s.TermCopyOnSelect }),
	textField("agentNames", "agent 命令", func(s *Settings) *string { return &s.AgentNames }),

	// Git
	choiceField("pullMode", "拉取方式", PullModes, func(s *Settings) *string { return &s.PullMode }),
	toggleField("autoPush", "提交后推送", func(s *Settings) *bool { return &s.AutoPush }),
	toggleField("showWorktrees", "在 Git 栏显示工作树", func(s *Settings) *bool { return &s.ShowWorktrees }),
	toggleField("showStashes", "在 Git 栏显示贮藏", func(s *Settings) *bool { return &s.ShowStashes }),
	textField("authorName", "作者名字", func(s *Settings) *string { return &s.AuthorName }),
	textField("authorEmail", "作者邮箱", func(s *Settings) *string { return &s.AuthorEmail }),
	invertedField("noInlineBlame", "行内 blame", func(s *Settings) *bool { return &s.NoInlineBlame }),
	toggleField("blameStatus", "状态栏 blame", func(s *Settings) *bool { return &s.BlameStatus }),

	// 格式化、检查
	toggleField("formatOnSave", "保存时格式化", func(s *Settings) *bool { return &s.FormatOnSave }),
	toggleField("lintOnSave", "保存时检查", func(s *Settings) *bool { return &s.LintOnSave }),

	// 语言
	choiceField("lang", "界面语言", Langs, func(s *Settings) *string { return &s.Lang }),
}

// tableLabels 是不在表里的那几项（一行一行改的表，和语言服务器的空闲时间）的名字。
var tableLabels = map[string]string{
	"termProfiles":              "其他配置",
	"webHosts":                  "自建的 Git 网站",
	"formatters":                "格式化命令",
	"linters":                   "检查命令",
	"languageServers":           "语言服务器",
	"languageServerIdleMinutes": "语言服务器空闲多久后停止",
}

// SettingLabel 是设置键 key（json 名）的名字，中文原文（显示时过 i18n.T）；不是设置键的为 ""。
// 几处同名的（字体、字号）带着是哪一页的：设置窗口里那一页自己写短的。
func SettingLabel(key string) string {
	if d, ok := LookupSetting(key); ok {
		return d.SettingLabel()
	}
	return tableLabels[key]
}

// LookupSetting 是键为 key 的那一项；表里没有为 nil, false。
func LookupSetting(key string) (Setting, bool) {
	for _, d := range settingsSchema {
		if d.SettingKey() == key {
			return d, true
		}
	}
	return nil, false
}

// settingOf 是键为 key、种类是 T 的那一项；没有或种类不对是写错了代码，直接 panic（界面每一项都有测试画到）。
func settingOf[T Setting](key string) T {
	d, ok := LookupSetting(key)
	if !ok {
		panic(fmt.Sprintf("workspace: 设置表里没有 %q", key))
	}
	t, ok := d.(T)
	if !ok {
		panic(fmt.Sprintf("workspace: 设置 %q 不是 %T", key, t))
	}
	return t
}

// Choice、Toggle、Number、Text 是键为 key 的那一项下拉、开关、数字、文字（键不对、种类不对 panic）。
func Choice(key string) ChoiceSetting { return settingOf[ChoiceSetting](key) }
func Toggle(key string) ToggleSetting { return settingOf[ToggleSetting](key) }
func Number(key string) NumberSetting { return settingOf[NumberSetting](key) }
func Text(key string) TextSetting     { return settingOf[TextSetting](key) }
