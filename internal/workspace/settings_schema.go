package workspace

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// 这个文件是设置的表（schema）：设置窗口里一项一个值的那些设置，每项一个描述——稳定的键（就是它在 JSON 里的名字，
// 和 SettingsKeys、导入确认里的名字一样）、种类，和读、改它的函数。设置窗口按键找到描述，读用 Get、改用 Set
// （改完照样调 SettingsChanged），不碰 Settings 的字段；名字、说明、分组、怎么画是界面的事（ui/settings.go）。
//
// 存反面的开关（noDiagrams、solidSelection…，零值 = 默认）在这里翻过来：ToggleSetting.Get 就是设置窗口里那个开关的样子，
// 开 = 功能开着。Set 跟 settings_edit.go 里有名字的改法一样会整理（夹到范围里、等于默认的存 0、不认的值换回默认）。
// 表格一样的几项（网页风格、其他配置、格式化 / 检查命令、语言服务器）不在表里：它们一行一行地改，走 settings_edit.go
// 里带下标（或语言名）的方法。

// SettingKind 是设置的种类。
type SettingKind int

const (
	KindChoice SettingKind = iota // 下拉：值是字符串
	KindToggle                    // 开关
	KindNumber                    // 数字，有范围和步长
	KindText                      // 一行文字
)

// Setting 是表里的一项：ChoiceSetting、ToggleSetting、NumberSetting、TextSetting 之一。
type Setting interface {
	SettingKey() string
	Kind() SettingKind
}

// ChoiceSetting 是一项下拉。Values 是能选的值，照设置窗口里的顺序（第一个是默认，存成 ""）；
// nil 是能选什么由界面给（字体是系统里的等宽字体，终端配色还有 Ghostty 的主题），表里不查。
type ChoiceSetting struct {
	Key    string
	Values []string
	get    func(*Settings) string
	set    func(*Settings, string)
}

// ToggleSetting 是一项开关。Inverted 说明存的是反面（字段是 noXxx 一类）：Get / Set 已经翻过来了。
type ToggleSetting struct {
	Key      string
	Inverted bool
	field    func(*Settings) *bool
}

// NumberSetting 是一项数字：Get 是现在的值（存的 0 换成 Default），Set 先夹到 [Min, Max] 里。
type NumberSetting struct {
	Key                     string
	Default, Min, Max, Step float64
	get                     func(*Settings) float64
	set                     func(*Settings, float64)
}

// TextSetting 是一项一行文字，存的就是敲的（不整理）。
type TextSetting struct {
	Key   string
	field func(*Settings) *string
}

func (c ChoiceSetting) SettingKey() string { return c.Key }
func (ChoiceSetting) Kind() SettingKind    { return KindChoice }
func (t ToggleSetting) SettingKey() string { return t.Key }
func (ToggleSetting) Kind() SettingKind    { return KindToggle }
func (n NumberSetting) SettingKey() string { return n.Key }
func (NumberSetting) Kind() SettingKind    { return KindNumber }
func (t TextSetting) SettingKey() string   { return t.Key }
func (TextSetting) Kind() SettingKind      { return KindText }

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

// Get 是这一项现在的字。
func (t TextSetting) Get(s *Settings) string { return *t.field(s) }

// Set 把这一项改成 v。
func (t TextSetting) Set(s *Settings, v string) { *t.field(s) = v }

// 几种描述的写法：值直接存在一个字段里的用这几个。
func choiceField(key string, values []string, f func(*Settings) *string) ChoiceSetting {
	return ChoiceSetting{key, values, func(s *Settings) string { return *f(s) }, func(s *Settings, v string) { *f(s) = v }}
}

func toggleField(key string, f func(*Settings) *bool) ToggleSetting {
	return ToggleSetting{key, false, f}
}

// invertedField 是存反面的开关：字段为 true 时开关是关着的。
func invertedField(key string, f func(*Settings) *bool) ToggleSetting {
	return ToggleSetting{key, true, f}
}

func textField(key string, f func(*Settings) *string) TextSetting { return TextSetting{key, f} }

// sizeField 是编辑器、终端的字号：0 为 12.5，9–32、一步 0.5；存的就是选的（12.5 也存 12.5）。
func sizeField(key string, f func(*Settings) *float32) NumberSetting {
	return NumberSetting{key, 12.5, 9, 32, 0.5,
		func(s *Settings) float64 { return float64(cmp.Or(*f(s), 12.5)) },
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
	choiceField("theme", Themes, func(s *Settings) *string { return &s.Theme }),
	choiceField("look", Looks, func(s *Settings) *string { return &s.Look }),
	choiceField("backdrop", Backdrops, func(s *Settings) *string { return &s.Backdrop }),
	choiceField("material", Materials, func(s *Settings) *string { return &s.Material }),
	choiceField("accent", Accents, func(s *Settings) *string { return &s.Accent }),
	invertedField("solidSelection", func(s *Settings) *bool { return &s.SolidSelection }), // 开关是“选中行用淡底”
	NumberSetting{"zoom", 100, 50, 300, 5,
		func(s *Settings) float64 { return float64(s.ZoomPercent()) },
		func(s *Settings, v float64) { s.SetZoom(int(v)) }},
	NumberSetting{"frostOpacity", DefaultFrost, 50, 100, 5,
		func(s *Settings) float64 { return float64(s.FrostPercent()) },
		func(s *Settings, v float64) { s.SetFrost(int(v)) }},
	invertedField("noDiagrams", func(s *Settings) *bool { return &s.NoDiagrams }),
	invertedField("noRemoteImages", func(s *Settings) *bool { return &s.NoRemoteImages }),
	invertedField("noPreviewScrollSync", func(s *Settings) *bool { return &s.NoPreviewSync }),
	invertedField("noEditorScrollSync", func(s *Settings) *bool { return &s.NoEditorSync }),

	// 编辑器
	choiceField("editorFont", nil, func(s *Settings) *string { return &s.EditorFont }),
	sizeField("editorSize", func(s *Settings) *float32 { return &s.EditorSize }),
	choiceField("indent", Indents, func(s *Settings) *string { return &s.Indent }),
	choiceField("wrap", Wraps, func(s *Settings) *string { return &s.Wrap }),
	choiceField("whitespace", Whitespaces, func(s *Settings) *string { return &s.Whitespace }),
	choiceField("autoSave", AutoSaves, func(s *Settings) *string { return &s.AutoSave }),
	toggleField("trimTrailing", func(s *Settings) *bool { return &s.TrimTrailing }),
	toggleField("finalNewline", func(s *Settings) *bool { return &s.FinalNewline }),
	invertedField("noStickyScroll", func(s *Settings) *bool { return &s.NoStickyScroll }),
	invertedField("noWordComplete", func(s *Settings) *bool { return &s.NoWordComplete }),
	invertedField("noHoverDefinition", func(s *Settings) *bool { return &s.NoHoverDef }),
	toggleField("showIgnored", func(s *Settings) *bool { return &s.ShowIgnored }),
	invertedField("noLocalHistory", func(s *Settings) *bool { return &s.NoLocalHistory }),
	ChoiceSetting{"historyDays", historyDayValues(),
		func(s *Settings) string { return strconv.Itoa(s.LocalHistoryDays()) },
		func(s *Settings, v string) {
			n, _ := strconv.Atoi(v) // 不认的值 Set 已经换成 ""：n 为 0，就是默认
			s.SetHistoryDays(n)
		}},

	// 文件树
	invertedField("treeNoFollow", func(s *Settings) *bool { return &s.TreeNoFollow }),
	invertedField("treeNoCompact", func(s *Settings) *bool { return &s.TreeNoCompact }),
	invertedField("treeNoGuides", func(s *Settings) *bool { return &s.TreeNoGuides }),
	invertedField("treeNoStatusColors", func(s *Settings) *bool { return &s.TreeNoStatusColors }),
	ChoiceSetting{"treeIconsPlain", []string{"", "plain"}, // 图标风格：存的是 treeIconsPlain（零值 = 默认的彩色底块）
		func(s *Settings) string {
			if s.TreeIconsPlain {
				return "plain"
			}
			return ""
		},
		func(s *Settings, v string) { s.TreeIconsPlain = v == "plain" }},
	textField("exclude", func(s *Settings) *string { return &s.Exclude }),
	toggleField("showOpenEditors", func(s *Settings) *bool { return &s.ShowOpenEditors }),

	// 终端
	textField("shell", func(s *Settings) *string { return &s.Shell }),
	choiceField("termFont", nil, func(s *Settings) *string { return &s.TermFont }),
	sizeField("termSize", func(s *Settings) *float32 { return &s.TermSize }),
	ChoiceSetting{"termTheme", nil, // 还可以是 Ghostty 的主题名，界面给全；太长、带换行的换回跟随外观（和 Clamp 一样）
		func(s *Settings) string { return s.TermTheme },
		func(s *Settings, v string) {
			if len(v) > 200 || strings.ContainsAny(v, "\x00\n") {
				v = ""
			}
			s.TermTheme = v
		}},
	NumberSetting{"scrollback", 10, 1, 1000, 1,
		func(s *Settings) float64 { return float64(cmp.Or(s.Scrollback, 10)) },
		func(s *Settings, v float64) { s.SetScrollback(int(v)) }},
	toggleField("termBlink", func(s *Settings) *bool { return &s.TermBlink }),
	choiceField("termDock", TermDocks, func(s *Settings) *string { return &s.TermDock }),
	toggleField("termDaemon", func(s *Settings) *bool { return &s.TermDaemon }),
	toggleField("termOptionAsAlt", func(s *Settings) *bool { return &s.TermOptionAsAlt }),
	toggleField("termCopyOnSelect", func(s *Settings) *bool { return &s.TermCopyOnSelect }),
	textField("agentNames", func(s *Settings) *string { return &s.AgentNames }),
	invertedField("noAgentNotify", func(s *Settings) *bool { return &s.NoAgentNotify }),

	// Git
	choiceField("pullMode", PullModes, func(s *Settings) *string { return &s.PullMode }),
	toggleField("autoPush", func(s *Settings) *bool { return &s.AutoPush }),
	toggleField("showWorktrees", func(s *Settings) *bool { return &s.ShowWorktrees }),
	toggleField("showStashes", func(s *Settings) *bool { return &s.ShowStashes }),
	textField("authorName", func(s *Settings) *string { return &s.AuthorName }),
	textField("authorEmail", func(s *Settings) *string { return &s.AuthorEmail }),
	invertedField("noInlineBlame", func(s *Settings) *bool { return &s.NoInlineBlame }),
	invertedField("noBlameStatus", func(s *Settings) *bool { return &s.NoBlameStatus }),

	// 格式化、检查
	toggleField("formatOnSave", func(s *Settings) *bool { return &s.FormatOnSave }),
	toggleField("lintOnSave", func(s *Settings) *bool { return &s.LintOnSave }),

	// 语言
	ChoiceSetting{"lang", Langs, func(s *Settings) string { return s.Lang }, func(s *Settings, v string) { s.SetLang(v) }},
}

// SettingsSchema 是设置的表（照 Settings 字段的顺序）；返回的切片是新的，描述本身别改。
func SettingsSchema() []Setting { return slices.Clone(settingsSchema) }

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
