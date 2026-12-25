package workspace

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// fieldByKey 是 s 里 json 名为 key 的那个字段。
func fieldByKey(t *testing.T, s *Settings, key string) reflect.Value {
	t.Helper()
	for _, f := range settingsFields {
		if f.key == key {
			return reflect.ValueOf(s).Elem().Field(f.index)
		}
	}
	t.Fatalf("Settings 里没有键 %q", key)
	return reflect.Value{}
}

// notInSchema 是一项一个值、却不在设置表里的键：语言服务器页自己画（默认的分钟数在 lsp 包里，改走 SetLSPIdle）。
var notInSchema = []string{"languageServerIdleMinutes"}

// TestSettingsSchemaCoversFields：表里的键都是 Settings 的 json 名、不重；一项一个值的字段（不是表、不是 map）都在表里，
// 种类对得上字段的类型（bool 是开关或下拉，string 是下拉或文字，数字是数字或下拉）。
func TestSettingsSchemaCoversFields(t *testing.T) {
	keys := SettingsKeys()
	seen := map[string]bool{}
	for _, d := range settingsSchema {
		k := d.SettingKey()
		if !slices.Contains(keys, k) {
			t.Errorf("表里的 %q 不是 Settings 的键", k)
		}
		if seen[k] {
			t.Errorf("表里 %q 有两项", k)
		}
		seen[k] = true
	}
	var s Settings
	for _, k := range keys {
		f := fieldByKey(t, &s, k)
		scalar := f.Kind() != reflect.Slice && f.Kind() != reflect.Map
		d, ok := LookupSetting(k)
		switch {
		case !scalar && ok:
			t.Errorf("%q 是表格（%s），该走带下标的方法，不在表里", k, f.Kind())
		case !scalar:
		case slices.Contains(notInSchema, k):
			if ok {
				t.Errorf("%q 在表里了，从 notInSchema 拿掉", k)
			}
		case !ok:
			t.Errorf("一项一个值的 %q（%s）不在设置表里", k, f.Kind())
		default:
			want := map[reflect.Kind][]Setting{
				reflect.Bool:    {ToggleSetting{}, ChoiceSetting{}}, // treeIconsPlain 画成两项的下拉
				reflect.String:  {ChoiceSetting{}, TextSetting{}},
				reflect.Float32: {NumberSetting{}},
				reflect.Int:     {NumberSetting{}, ChoiceSetting{}},
			}[f.Kind()]
			if !slices.ContainsFunc(want, func(w Setting) bool { return reflect.TypeOf(w) == reflect.TypeOf(d) }) {
				t.Errorf("%q 是 %s 字段，表里的种类 %T 不对", k, f.Kind(), d)
			}
		}
	}
}

// TestSettingsSchemaRoundTrip：每一项 Set 了再 Get 拿回来的是设的值；Clamp（读 state.json 时那一遍）不改 Set 存下的；
// 只动自己那个字段。
func TestSettingsSchemaRoundTrip(t *testing.T) {
	check := func(key string, s Settings, before Settings) {
		t.Helper()
		// 别的字段不动
		for _, f := range settingsFields {
			if f.key == key {
				continue
			}
			a, b := reflect.ValueOf(s).Field(f.index).Interface(), reflect.ValueOf(before).Field(f.index).Interface()
			if !reflect.DeepEqual(a, b) {
				t.Errorf("改 %q 动了 %q：%v → %v", key, f.key, b, a)
			}
		}
	}
	for _, d := range settingsSchema {
		key := d.SettingKey()
		switch d := d.(type) {
		case ChoiceSetting:
			values := d.Values
			if values == nil { // 界面给的：随便一个名字（字体、Ghostty 的主题）
				values = []string{"", "Menlo", "Dracula"}
			}
			for _, v := range values {
				var s Settings
				d.Set(&s, v)
				check(key, s, Settings{})
				if got := d.Get(&s); got != v {
					t.Errorf("%s：Set(%q) 后 Get 是 %q", key, v, got)
				}
				s.Clamp()
				if got := d.Get(&s); got != v {
					t.Errorf("%s：Set(%q) 存的 Clamp 后成了 %q", key, v, got)
				}
			}
		case ToggleSetting:
			for _, on := range []bool{true, false, true} {
				var s Settings
				d.Set(&s, on)
				check(key, s, Settings{})
				if d.Get(&s) != on {
					t.Errorf("%s：Set(%v) 后 Get 是 %v", key, on, !on)
				}
				if stored := fieldByKey(t, &s, key).Bool(); stored != (on != d.Inverted) {
					t.Errorf("%s：开关 %v 存成了 %v（Inverted=%v）", key, on, stored, d.Inverted)
				}
			}
		case NumberSetting:
			var zero Settings
			if got := d.Get(&zero); got != d.Default {
				t.Errorf("%s：零值的 Get 是 %v，要默认 %v", key, got, d.Default)
			}
			if d.Min >= d.Max || d.Step <= 0 || d.Default < d.Min || d.Default > d.Max {
				t.Errorf("%s：范围 %v–%v、步长 %v、默认 %v 不对", key, d.Min, d.Max, d.Step, d.Default)
			}
			for _, c := range []struct{ set, want float64 }{
				{d.Min, d.Min}, {d.Max, d.Max}, {d.Default, d.Default}, {d.Min + d.Step, d.Min + d.Step},
				{d.Max + 100, d.Max}, {d.Min - 100, d.Min}, // 越界的夹到两头
			} {
				var s Settings
				d.Set(&s, c.set)
				check(key, s, Settings{})
				if got := d.Get(&s); got != c.want {
					t.Errorf("%s：Set(%v) 后 Get 是 %v，要 %v", key, c.set, got, c.want)
				}
				s.Clamp()
				if got := d.Get(&s); got != c.want {
					t.Errorf("%s：Set(%v) 存的 Clamp 后成了 %v", key, c.set, got)
				}
			}
		case TextSetting:
			for _, v := range []string{"x", " a, b ", ""} {
				s := Settings{}
				d.Set(&s, v)
				check(key, s, Settings{})
				if got := d.Get(&s); got != v {
					t.Errorf("%s：Set(%q) 后 Get 是 %q", key, v, got)
				}
			}
		default:
			t.Errorf("%s：不认识的描述 %T", key, d)
		}
	}
}

// TestSettingsSchemaInverted：存反面的开关（noXxx、treeNoXxx、solidSelection）零值时是开着的，别的零值关着。
func TestSettingsSchemaInverted(t *testing.T) {
	var inv []string
	for _, d := range settingsSchema {
		tg, ok := d.(ToggleSetting)
		if !ok {
			continue
		}
		k := tg.Key
		if want := strings.HasPrefix(k, "no") || strings.HasPrefix(k, "treeNo") || k == "solidSelection"; tg.Inverted != want {
			t.Errorf("%s：Inverted=%v，要 %v", k, tg.Inverted, want)
		}
		var s Settings
		if tg.Get(&s) != tg.Inverted {
			t.Errorf("%s：零值的设置开关是 %v", k, tg.Get(&s))
		}
		if tg.Inverted {
			inv = append(inv, k)
		}
	}
	want := []string{"solidSelection", "noDiagrams", "noRemoteImages", "noPreviewScrollSync", "noEditorScrollSync", "noStickyScroll", "noWordComplete",
		"noContinueLines", "noCloseTags", "noPasteIndent", "noHoverDefinition", "noLocalHistory", "treeNoFollow", "treeNoCompact", "treeNoGuides", "treeNoStatusColors", "noInlineBlame", "noBlameStatus"}
	if !slices.Equal(inv, want) {
		t.Errorf("存反面的开关 %v，要 %v", inv, want)
	}
	// 具体看一个：关掉“粘性滚动”存的是 noStickyScroll: true
	var s Settings
	Toggle("noStickyScroll").Set(&s, false)
	if !s.NoStickyScroll {
		t.Error("关掉粘性滚动没存成 NoStickyScroll")
	}
}

// TestSettingsSchemaTidy：Set 跟 Clamp、有名字的改法一样整理。
func TestSettingsSchemaTidy(t *testing.T) {
	var s Settings
	// 下拉里不认的值换回默认
	Choice("theme").Set(&s, "dark")
	Choice("theme").Set(&s, "sepia")
	if s.Theme != "" {
		t.Errorf("不认的外观存成了 %q", s.Theme)
	}
	Choice("historyDays").Set(&s, "12")
	if s.HistoryDays != 0 || Choice("historyDays").Get(&s) != "30" {
		t.Errorf("不认的天数：存 %d、显示 %q", s.HistoryDays, Choice("historyDays").Get(&s))
	}
	Choice("historyDays").Set(&s, "90")
	if s.HistoryDays != 90 {
		t.Errorf("本地历史保留存成了 %d", s.HistoryDays)
	}
	Choice("termTheme").Set(&s, "bad\nname")
	if s.TermTheme != "" {
		t.Errorf("带换行的终端配色存成了 %q", s.TermTheme)
	}
	Choice("treeIconsPlain").Set(&s, "plain")
	if !s.TreeIconsPlain {
		t.Error("图标风格选线形没存成 treeIconsPlain")
	}
	// 数字：等于默认的存 0（缩放、浮层），字号存选的
	Number("zoom").Set(&s, 100)
	Number("frostOpacity").Set(&s, DefaultFrost)
	if s.Zoom != 0 || s.Frost != 0 {
		t.Errorf("等于默认的缩放、浮层存成了 %d、%d", s.Zoom, s.Frost)
	}
	Number("zoom").Set(&s, 125)
	Number("editorSize").Set(&s, 12.5)
	Number("scrollback").Set(&s, 2000)
	if s.Zoom != 125 || s.EditorSize != 12.5 || s.Scrollback != 1000 {
		t.Errorf("缩放 %d、字号 %v、回滚 %d", s.Zoom, s.EditorSize, s.Scrollback)
	}
}

// TestSettingsSchemaLookup：表里没有的键、种类不对的取法 panic（界面写错了键，测试里一画就知道）。
func TestSettingsSchemaLookup(t *testing.T) {
	if _, ok := LookupSetting("webHosts"); ok {
		t.Error("表格不该在表里")
	}
	if d, _ := LookupSetting("theme"); reflect.TypeOf(d) != reflect.TypeOf(ChoiceSetting{}) {
		t.Errorf("theme：%T", d)
	}
	for name, fn := range map[string]func(){
		"没有的键": func() { Toggle("nope") },
		"种类不对": func() { Toggle("theme") },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s没有 panic", name)
				}
			}()
			fn()
		}()
	}
}

// TestSettingLabels：每个设置键都有名字，名字不重（导入确认里靠它分得清是哪一项）；不在表里的那几项（tableLabels）
// 都是设置键，没有和表里重的。
func TestSettingLabels(t *testing.T) {
	seen := map[string]string{}
	for _, k := range SettingsKeys() {
		l := SettingLabel(k)
		if l == "" {
			t.Errorf("设置键 %s 没有名字：表里的写在 settingsSchema 那一项上，别的写进 tableLabels", k)
			continue
		}
		if prev, ok := seen[l]; ok {
			t.Errorf("%s 和 %s 的名字都是 %q", prev, k, l)
		}
		seen[l] = k
	}
	for k := range tableLabels {
		if !slices.Contains(SettingsKeys(), k) {
			t.Errorf("tableLabels 里的 %s 不是设置键", k)
		}
		if _, ok := LookupSetting(k); ok {
			t.Errorf("%s 在设置表里，名字该写在那一项上，不是 tableLabels", k)
		}
	}
	if SettingLabel("nope") != "" {
		t.Error("不是设置键的不该有名字")
	}
}

// TestClampFollowsSchema：Clamp 照设置表查——每项下拉不认的值换回默认、认的留着；每项数字出了范围的换回默认（0），
// 范围两头的留着。表里加一项，不用再去 Clamp 里写一遍。
func TestClampFollowsSchema(t *testing.T) {
	for _, d := range settingsSchema {
		switch d := d.(type) {
		case ChoiceSetting:
			if d.Values == nil {
				continue
			}
			var s Settings
			if d.field != nil { // 值直接存在字段里的：不认的换回 ""（默认）
				*d.field(&s) = "不认的值"
				s.Clamp()
				if got := *d.field(&s); got != "" {
					t.Errorf("%s：不认的值 Clamp 后是 %q，要换回默认", d.Key, got)
				}
			}
			for _, v := range d.Values {
				s = Settings{}
				d.set(&s, v)
				s.Clamp()
				if got := d.Get(&s); got != v {
					t.Errorf("%s：%q Clamp 后成了 %q", d.Key, v, got)
				}
			}
		case NumberSetting:
			for _, v := range []float64{d.Min, d.Max} {
				var s Settings
				d.Set(&s, v)
				s.Clamp()
				if got := d.Get(&s); got != v {
					t.Errorf("%s：范围边上的 %v Clamp 后成了 %v", d.Key, v, got)
				}
			}
			if !d.outside(d.Max+d.Step) || !d.outside(d.Min-d.Step) && d.Min-d.Step != 0 || d.outside(0) {
				t.Errorf("%s：outside 判断错（范围 %v–%v）", d.Key, d.Min, d.Max)
			}
		}
	}
	// 存着的数出了范围：换回默认
	s := Settings{EditorSize: 99, TermSize: 3, Scrollback: -5, Zoom: 999, Frost: 7}
	s.Clamp()
	if s.EditorSize != 0 || s.TermSize != 0 || s.Scrollback != 0 || s.Zoom != 0 || s.Frost != 0 {
		t.Errorf("出了范围的数该换回默认：%+v", s)
	}
}
