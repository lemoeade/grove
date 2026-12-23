package ui

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/highlight"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/shellrun"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是设置窗口里一项怎么画：一行左边名字和说明、右边控件（settingField），各种控件（settingsTable），和一行一行改的几张表。

// settingRow 是设置窗口里的一项：Label、Desc 是中文原文（显示时过 i18n.T；搜索时中文、英文都认），Draw 画这一项。
// 一项一个值的设置，Label 是 workspace 设置表里的名字（settingsTable 的 toggle / choice / … 按键取）。
// 一项可以画好几行（格式化表、其他配置、自建的 Git 网站）。
type settingRow struct {
	Page        int
	Block       string // 在这一页的哪一块（块的小标题，中文原文）；只有一块的页是空的
	Key         string // 设置键：认得出改没改过、能单独恢复默认；没有的（后台、片段目录、更新的几项）是空的
	Label, Desc string
	Words       []string      // 名字、说明以外，搜索时也算的（一个语言服务器的语言、提醒）
	Now         func() string // 说明里带着快捷键、数的：画出来的说明（跟着变）；nil 就是 Desc
	Changed     func() bool   // 没有设置键、但也说得出改没改过的（一个语言服务器）；nil 是照 Key
	Value       func() string // 现在的值，照界面语言写（命令面板里写在右边）；nil 是没有一个值的（一张表、几个按钮）
	Table       *toolTable    // 是一张每种语言一行的表：搜索时一行一行地挑（settingsForm.hits）
	Draw        func(f settingField)
}

// as 换一个名字：设置表里的名字带着是哪一页的（“编辑器字体”），在那一页里写短的（“字体”）。
func (r settingRow) as(label string) settingRow {
	r.Label = label
	return r
}

// now 换上会变的说明。
func (r settingRow) now(desc func() string) settingRow {
	r.Now = desc
	return r
}

// settingField 是一项画出来的样子。名字、说明已经过 i18n.T。
type settingField struct {
	label   string
	desc    func() string                     // nil 是没有说明
	tail    func()                            // 跟在说明后面的（一个链接）；nil 是没有
	hit     bool                              // 名字加粗（field）
	pad     float32                           // 一行上下的空：平常 8，格式化 / 检查表里一种语言一行，挤一点（toolTable）
	off     func() bool                       // 整行灰着；nil 是从不
	changed func() bool                       // 改过：名字前面一道短竖线（mark）；nil 是从不
	reset   func()                            // 恢复默认：改过的行指针上去有这个按钮；nil 是没有
	keep    func(part string, el wui.Element) // 窗口重建后键盘还给它（settingsForm.keep）；part 是一项里的哪一个，主要的控件是 ""
}

// fieldKey 是 r 的控件在 keep 里的名字。
func fieldKey(r settingRow) string { return strconv.Itoa(r.Page) + r.Label }

// field 是 r 画出来的样子；bold 是名字加粗（搜索时对上了，或者是从命令面板翻过来的）。
func (sf *settingsForm) field(r settingRow, bold bool) settingField {
	f := settingField{label: i18n.T(r.Label), hit: bold, pad: 8, keep: func(part string, el wui.Element) { sf.keep(fieldKey(r)+part, el) }}
	if f.desc = r.Now; f.desc == nil && r.Desc != "" {
		d := i18n.T(r.Desc)
		f.desc = func() string { return d }
	}
	if r.Key != "" || r.Changed != nil {
		f.changed = func() bool { return sf.changed(r) }
	}
	if r.Key != "" {
		f.reset = func() { sf.t.act.ResetSetting(r.Key) }
	}
	return f
}

// titled 是名字是 label、没有说明的一行。
func (f settingField) titled(label string) settingField {
	f.label, f.desc, f.changed, f.reset = label, nil, nil, nil
	return f
}

// 改过的一项名字前面那道短竖线：在这一块左边的留白里，高是名字一行里汉字的高。
const (
	changedMarkW, changedMarkH = 4, 12
	changedMarkX               = -8 // 从名字往左
	nameLineH                  = 18 // 名字一行（bodyFont）的高
)

// mark 画改过的那道短竖线，top 是从所在的那一格的顶上算起。
func (f settingField) mark(top float32) {
	if f.changed == nil {
		return
	}
	wui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Left(changedMarkX), s.Top(top), s.Width(changedMarkW), s.Height(changedMarkH),
		s.Radius(pillRadius), s.Background(s.Palette.TextMuted)).Hidden(read(func() bool { return !f.changed() }))
}

// resetButton 是改过的一项名字那一行右边的“恢复默认值”：指针在这一项上、或者键盘按到它时才看得见。放回去以后按钮没了，键盘给 back。
func (f settingField) resetButton(hot func() bool, back func()) {
	if f.changed == nil || f.reset == nil {
		return
	}
	when(f.changed, func() {
		b := linkButton(i18n.T("恢复默认值"), i18n.Tf("把“%s”放回默认", f.label))
		b.Label(i18n.Tf("把“%s”放回默认", f.label)).Style(s.Margin(-2, 0), s.TextColor(s.Palette.TextMuted), s.Opacity(func() float32 {
			if hot() || b.FocusWithin() {
				return 1
			}
			return 0
		})).OnClick(func() {
			on := b.FocusWithin()
			f.reset()
			if on {
				back()
			}
		})
	}, func() {})
}

// row 画一块里的一行：左边名字（13）、下面一行灰的说明，右边 control 画的控件。control 返回的那个控件拿名字当标签
// （点名字等于点控件、读屏读它）；返回空的 wui.Element{}（几个按钮、一张表，各自有名字）时名字只是字。说明是控件、
// 或者右边那一格的说明。
func (f settingField) row(control func() wui.Element) {
	row := wui.Row().Style(s.Padding(f.pad, setPadX), s.Gap(16), s.Align(s.Center))
	if f.off != nil {
		row.Disabled(read(f.off))
	}
	row.Children(func() {
		var ctl wui.Element
		name, hint := f.head(row, func() { ctl.Focus() })
		box := wui.Row().Style(s.NoShrink(true), s.MaxWidth(420), s.Align(s.Center)).Children(func() { ctl = control() })
		switch {
		case !ctl.Valid():
			ctl = box
		case f.label != "":
			ctl.LabelledBy(name)
			f.keep("", ctl)
		}
		if f.desc != nil {
			ctl.DescribedBy(hint)
		}
	})
}

// head 是一项（画在 row 里）的名字和下面灰的说明，占满剩下的宽；改过的前面有短竖线，指针在 row 上时名字右边有“恢复默认值”，
// 按了键盘给 back。
func (f settingField) head(row wui.Element, back func()) (name, hint wui.Element) {
	hot := wui.NewSignal(false)
	row.OnHover(hot.Set)
	wui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
		wui.Row().Style(s.Gap(8), s.Align(s.Center), s.MinWidth(0)).Children(func() {
			name = wui.Text(f.label).Style(s.FontSize(bodyFont), s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0))
			if f.hit {
				name.Style(s.FontWeight(600))
			}
			f.resetButton(hot.Get, back)
			f.mark((nameLineH - changedMarkH) / 2)
		})
		if f.desc != nil {
			line := func() {
				hint = wui.Text(read(f.desc)).Style(s.FontSize(capFont), s.TextColor(s.Palette.TextMuted), s.MinWidth(0))
			}
			if f.tail == nil {
				line()
			} else {
				wui.Row().Style(s.Gap(8), s.Align(s.Center), s.MinWidth(0)).Children(func() { line(); f.tail() })
			}
		}
	})
	return
}

// list 画一项里能加能减的一列东西（终端的其他配置、自建的 Git 网站）：名字和说明占满一行，下面一个一行、和这一块一样宽，
// 最后一行右边是添加的按钮 add。
func (f settingField) list(n func() int, row func(i int), add func() wui.Element) {
	box := wui.Column().Style(s.Padding(f.pad, setPadX), s.Gap(8))
	box.Children(func() {
		var btn wui.Element
		f.head(box, func() { btn.Focus() })
		eachRow(n, row)
		wui.Row().Style(s.Justify(s.End)).Children(func() { btn = add() })
	})
}

// settingsTable 照设置表（workspace.LookupSetting）造各项：set 是改的那份设置，done 是改完之后（存下来、别的窗口跟上）。
// 控件按键（json 名）找表里的那一项来读、改，不碰 Settings 的字段；存反面的开关表里已经翻过来了（开 = 功能开着）。
// 表格一样的几项走 workspace 带下标的方法。
type settingsTable struct {
	set  *workspace.Settings
	done func()
	act  settingsActs // 恢复默认
}

// settingsActs 是设置窗口的“恢复默认”要的：一项（设置键），或者一张表里的一行。
type settingsActs interface {
	ResetSetting(key string)
	ResetPart(name string, reset, undo func())
}

// toggle 是键为 key 的一项开关。
func (t settingsTable) toggle(page int, key, desc string) settingRow {
	sw := workspace.Toggle(key)
	value := func() string { return onOff(sw.Get(t.set)) }
	return settingRow{Page: page, Key: key, Label: workspace.SettingLabel(key), Desc: desc, Value: value, Draw: func(f settingField) {
		f.row(func() wui.Element {
			return switchBox(boundTo(func() bool { return sw.Get(t.set) }, func(on bool) {
				sw.Set(t.set, on)
				t.done()
			}))
		})
	}}
}

// onOff 是一个开关的值。
func onOff(on bool) string {
	if on {
		return i18n.T("开")
	}
	return i18n.T("关")
}

// choice 是键为 key 的一项下拉，能选的值在设置表里，names 是它们的名字（中文原文）。
func (t settingsTable) choice(page int, key, desc string, names map[string]string) settingRow {
	return t.pick(page, key, desc, nil, named(names))
}

// pick 同 choice：values 是能选的值，nil 用表里的（字体、终端配色表里不列，这里给）；name 是显示的名字。
func (t settingsTable) pick(page int, key, desc string, values func() []string, name func(v string) string) settingRow {
	c := workspace.Choice(key)
	if values == nil {
		values = func() []string { return c.Values }
	}
	value := func() string { return name(c.Get(t.set)) }
	return settingRow{Page: page, Key: key, Label: workspace.SettingLabel(key), Desc: desc, Value: value, Draw: func(f settingField) {
		f.row(func() wui.Element {
			return pickBox(boundTo(func() string { return c.Get(t.set) }, func(v string) {
				c.Set(t.set, v)
				t.done()
			}), values, name)
		})
	}}
}

// number 是键为 key 的一项数字（范围、步长、存 0 时显示的默认都在表里）。
func (t settingsTable) number(page int, key, desc string) settingRow {
	n := workspace.Number(key)
	value := func() string { return numberText(n, n.Get(t.set)) }
	return settingRow{Page: page, Key: key, Label: workspace.SettingLabel(key), Desc: desc, Value: value, Draw: func(f settingField) {
		f.row(func() wui.Element {
			return numberBox(f, n, func() float64 { return n.Get(t.set) }, func(v float64) {
				n.Set(t.set, v)
				t.done()
			})
		})
	}}
}

// text 是键为 key 的一项文字；place 是空着时的灰字，跟着变。
func (t settingsTable) text(page int, key, desc string, place func() string) settingRow {
	x := workspace.Text(key)
	value := func() string { return x.Get(t.set) }
	return settingRow{Page: page, Key: key, Label: workspace.SettingLabel(key), Desc: desc, Value: value, Draw: func(f settingField) {
		f.row(func() wui.Element {
			return t.input(func() string { return x.Get(t.set) }, func(v string) { x.Set(t.set, v) }).Placeholder(read(place)).Style(s.Width(settingCtlW))
		})
	}}
}

// fixed 是不会变的灰字。
func fixed(text string) func() string { return func() string { return text } }

// input 是一个文字框：边敲边存，存的是 set 整理过的，框里跟着变。
func (t settingsTable) input(get func() string, set func(v string)) *wui.TextInputElement {
	return textField(boundTo(get, func(v string) {
		set(v)
		t.done()
	}))
}

// named 是照 names（中文原文）显示值的名字；没列的（卸掉了的字体、Ghostty 的主题名）照写。
func named(names map[string]string) func(v string) string {
	return func(v string) string {
		if n, ok := names[v]; ok {
			return i18n.T(n)
		}
		return v
	}
}

// pickBox 是一个下拉；存的值不在 values 里（比如卸掉了的字体）时也列出来。
func pickBox(cur *wui.Signal[string], values func() []string, name func(v string) string) wui.Element {
	return selectBox(cur, func() []string {
		vs, v := values(), cur.Peek()
		if v != "" && !slices.Contains(vs, v) {
			vs = append(slices.Clone(vs), v)
		}
		return vs
	}, name).Style(s.Width(settingCtlW)) // 选中的名字再长也不撑宽
}

// numberBox 是 f 那一项的数字框：输入框（敲完对得上范围的数就算，↑↓ 加减一步）里右边灰着写单位，后面 −、+ 两个按钮；
// 返回输入框。范围、一步多少、单位照 n，读写走 get / set。和 wui.NumberInput 一样，只是自己拼：它的两个按钮都叫
// Increase / Decrease，一页上分不清是哪一项的。
func numberBox(f settingField, n workspace.NumberSetting, get func() float64, set func(v float64)) wui.Element {
	lo, hi, step := n.Min, n.Max, n.Step
	decimals := stepDecimals(n)
	format := func(x float64) string { return strconv.FormatFloat(x, 'f', decimals, 64) }
	put := func(x float64) {
		p := math.Pow(10, float64(decimals))
		if x = math.Round(max(lo, min(hi, x))*p) / p; x != get() {
			set(x)
		}
	}
	now := read(get)
	text := wui.NewSignal(format(get()))
	by := func(d float64) {
		put(get() + d)
		text.Set(format(get()))
	}
	var in wui.Element
	wui.Row().Style(s.Width(settingCtlW), s.Gap(4), s.NoShrink(true), s.Align(s.Center)).Children(func() {
		boxedField(func() {
			in = textField(text).Keyboard(wui.KeyboardDecimal).OnChange(func() {
				if x, err := strconv.ParseFloat(strings.TrimSpace(text.Peek()), 64); err == nil && x >= lo && x <= hi {
					put(x)
				}
			}).Style(inBox(), s.Grow(1), s.MinWidth(0)).OnKey(func(k wui.KeyEvent) bool {
				switch {
				case k.Mods != 0:
					return false
				case k.Key == wui.KeyUp:
					by(step)
				case k.Key == wui.KeyDown:
					by(-step)
				default:
					return false
				}
				return true
			}).OnFocus(func(on bool) {
				if !on { // 敲到一半的、超出范围的换回现在的值
					text.Set(format(get()))
				}
			})
		}, func() {
			wui.Text(i18n.T(n.Unit)).Style(s.FontSize(noteFont), s.TextColor(s.Palette.TextMuted), s.Padding(0, 4)).PassThrough(true)
		}).Style(s.Grow(1), s.MinWidth(0))
		wui.Watch(now.Get, func(v, _ float64) { // 框里敲出来的那个数不动它的写法（"15."）
			if x, err := strconv.ParseFloat(strings.TrimSpace(text.Peek()), 64); err != nil || x != v {
				text.Set(format(v))
			}
		})
		button := func(sign, tip string, d float64, end func(v float64) bool) {
			f.keep(sign, pushButton(sign, btnPlain).Label(tip).Style(s.Width(ctlHeight), s.Padding(0)).
				Disabled(func() bool { return end(now.Get()) }).OnClick(func() { by(d) }))
		}
		button("−", i18n.Tf("%s 减小", f.label), -step, func(v float64) bool { return v <= lo })
		button("+", i18n.Tf("%s 加大", f.label), step, func(v float64) bool { return v >= hi })
	})
	return in
}

// stepDecimals 是一项数字写几位小数：和它的一步一样多。
func stepDecimals(n workspace.NumberSetting) int {
	_, frac, _ := strings.Cut(strconv.FormatFloat(n.Step, 'f', -1, 64), ".")
	return len(frac)
}

// numberText 是一项数字的值带着单位：13，100%，10 MB。
func numberText(n workspace.NumberSetting, v float64) string {
	str, unit := strconv.FormatFloat(v, 'f', stepDecimals(n), 64), i18n.T(n.Unit)
	if unit != "" && unit != "%" {
		unit = " " + unit
	}
	return str + unit
}

// buttonRow 是一行几个按钮（和文字、输入框），隔开 gap。
func buttonRow(gap float32, fn func()) {
	wui.Row().Style(s.Gap(gap), s.Align(s.Center)).Children(fn)
}

// rowAt 是 xs 的第 i 个，没有（刚删掉，这一行还没拆）时是零值。
func rowAt[T any](xs []T, i int) (v T) {
	if i < len(xs) {
		v = xs[i]
	}
	return v
}

// eachRow 给 n 行各建一行，第 i 行跟着第 i 个走：加减只动最后一行，别的行里的输入框、键盘留着。
func eachRow(n func() int, row func(i int)) {
	wui.For(readList(func() []int {
		out := make([]int, n())
		for i := range out {
			out[i] = i
		}
		return out
	}), func(i int) int { return i }, row)
}

// removeButton 是表里一行的"移除"。双击只算一下：第二下时这一行没了，鼠标底下已经是挪上来的下一行。
func removeButton(fn func()) wui.Element {
	again := false
	return pushButton(i18n.T("移除"), btnPlain).OnPointer(func(ev wui.PointerEvent) {
		if ev.Kind == wui.PointerPress {
			again = ev.Clicks > 1
		}
	}).OnClick(func() {
		if !again {
			fn()
		}
		again = false
	})
}

// webHosts 是 Git 页的"自建的 Git 网站"表：一行一台主机 → 风格（下拉五种）、"移除"；最后"添加主机"，
// 当前仓库的主机还没列就先填它。没列的主机按名字认（git.KindOf）。
func (t settingsTable) webHosts(f settingField, current func() *app.Repo) {
	f.list(func() int { return len(t.set.WebHosts) }, func(i int) {
		host := func() workspace.WebHost { return rowAt(t.set.WebHosts, i) }
		buttonRow(8, func() {
			t.input(func() string { return host().Host }, func(v string) { t.set.SetWebHost(i, v) }). // 存的是整理过的（去空白、小写），框里也是
															Placeholder("git.example.com").Label(i18n.T("主机")).Style(s.Grow(1), s.MinWidth(0))
			pickBox(boundTo(func() string { return host().Kind }, func(v string) {
				t.set.SetWebHostKind(i, v)
				t.done()
			}), func() []string { return workspace.WebKinds }, named(webKindNames)).Style(s.MinWidth(listCtlW), s.Width(listCtlW))
			removeButton(func() {
				t.set.RemoveWebHost(i)
				t.done()
			}).Tooltip(read(func() string { return i18n.Tf("从自建的 Git 网站里拿掉 %s", host().Host) }))
		})
	}, func() wui.Element {
		return pushButton(i18n.T("添加主机"), btnPlain).OnClick(func() {
			host, kind := "", "gitlab"
			if r := current(); r != nil && r.Extra.Web.OK() && t.set.WebKindFor(r.Extra.Web.Host) == "" {
				host, kind = r.Extra.Web.Host, string(r.Extra.Web.Kind)
			}
			t.set.AddWebHost(host, kind)
			t.done()
		})
	})
}

// listCtlW 是一列东西里一行上不跟着变宽的那一格：配置的名字、主机的风格。
const listCtlW = 160

// joined 是绑着一列字（终端配置的参数、环境）的信号：存的是拆好的 []string，边敲边拆了再拼会吃掉空格和引号，所以框里的
// 字存成的还是那几个时不动它；存的变得和它不一样（别的窗口、JSON、导入改了）才按存的重新拼。
func (t settingsTable) joined(get func() []string, join func([]string) string, set func(text string)) *wui.Signal[string] {
	own := slices.Clone(get())
	sig := wui.NewSignal(join(own))
	wui.Watch(read(func() string { return join(get()) }).Get, func(text, _ string) {
		if now := get(); !slices.Equal(now, own) {
			own = slices.Clone(now)
			sig.Set(text)
		}
	})
	wui.Watch(sig.Get, func(text, _ string) {
		if text == join(own) {
			return
		}
		set(text)
		own = slices.Clone(get())
		t.done()
	})
	return sig
}

// termProfiles 是终端页的"其他配置"表：一行一个终端配置——名字、命令、"更多"、"移除"；最后"添加配置"。上面的 Shell 是默认。
func (t settingsTable) termProfiles(f settingField) {
	n := func() int { return len(t.set.TermProfiles) }
	f.list(n, func(i int) { wui.Column().Style(s.Gap(8)).Children(func() { t.termProfile(i) }) }, func() wui.Element {
		return pushButton(i18n.T("添加配置"), btnPlain).Disabled(read(func() bool { return n() >= workspace.MaxTermProfiles })).OnClick(func() {
			if t.set.AddTermProfile() {
				t.done()
			}
		})
	})
}

// envBoxH 是任务的环境变量那个框的高：两三行，再多就滚。
const envBoxH = 48

// termProfile 是"其他配置"表的第 i 个。参数（空格分开，引号照 shell 的）和环境变量（每行一个 K=V）平常收在"更多"后面，
// 填过的在下面写一行灰字；点开是两个框。
func (t settingsTable) termProfile(i int) {
	get := func() workspace.TermProfile { return rowAt(t.set.TermProfiles, i) }
	name := func() string { return strings.TrimSpace(get().Name) }
	open := wui.NewSignal(false)
	args := t.joined(func() []string { return get().Args }, func(args []string) string {
		out := make([]string, len(args))
		for j, a := range args {
			out[j] = shellrun.Quote(a)
		}
		return strings.Join(out, " ")
	}, func(text string) { t.set.SetProfileArgs(i, git.SplitWords(text)) })
	env := t.joined(func() []string { return get().Env }, func(env []string) string { return strings.Join(env, "\n") },
		func(text string) { t.set.SetProfileEnv(i, text) })
	buttonRow(8, func() {
		t.input(func() string { return get().Name }, func(v string) { t.set.SetProfileName(i, v) }).
			Placeholder(i18n.T("名字")).Label(i18n.T("配置的名字")).Style(s.Width(listCtlW))
		t.input(func() string { return get().Shell }, func(v string) { t.set.SetProfileShell(i, v) }).
			Keyboard(wui.KeyboardASCII).Placeholder("/opt/homebrew/bin/fish").Label(i18n.T("命令")).Style(s.Grow(1), s.MinWidth(0))
		more := func(label string, on bool) {
			pushButton(label, btnPlain).Label(i18n.T("参数和环境变量")).Tooltip(i18n.T("参数和环境变量")).Expanded(on).OnClick(func() { open.Set(!on) })
		}
		when(open.Get, func() { more(i18n.T("收起"), true) }, func() { more(i18n.T("更多"), false) })
		removeButton(func() {
			t.set.RemoveTermProfile(i)
			t.done()
		}).Tooltip(read(func() string { return i18n.Tf("从其他配置里拿掉 %s", name()) }))
	})
	when(open.Get, func() {
		textField(args).Keyboard(wui.KeyboardASCII).Placeholder(i18n.T("参数，空格分开；空着是 -l")).Label(i18n.T("参数"))
		textArea(env).Placeholder(i18n.T("环境变量，每行一个 KEY=value")).Label(i18n.T("环境变量")).Style(s.Height(envBoxH))
	}, func() {
		set := read(func() string {
			return strings.Join(slices.DeleteFunc([]string{args.Get(), strings.ReplaceAll(env.Get(), "\n", " ")}, func(x string) bool { return x == "" }), " · ")
		})
		wui.Text(set).Style(s.Font(mono()), s.FontSize(capFont), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.MinWidth(0)).TooltipTruncated().Hidden(func() bool { return set.Get() == "" })
	})
	why := read(func() string {
		switch {
		case name() == "" || strings.TrimSpace(get().Shell) == "":
			return i18n.T("名字和命令都填了才用")
		case slices.ContainsFunc(t.set.TermProfiles[:min(i, len(t.set.TermProfiles))], func(p workspace.TermProfile) bool { return strings.TrimSpace(p.Name) == name() }):
			return i18n.T("和前面的重名，不用")
		}
		return ""
	})
	wui.Text(why).Style(s.FontSize(capFont), s.TextColor(s.Palette.Danger)).Hidden(func() bool { return why.Get() == "" })
}

// toolTable 是格式化表和检查表共用的一张表：每种语言一行命令输入框，空着时灰字是内置默认；
// 先列有内置默认的几种（langs，这个工作区里没有的收着，见 split），再是设置里另加的（后面有“移除”），最后“添加一种语言”。
type toolTable struct {
	t         settingsTable
	cmds      func() map[string]string                // s.Formatters / s.Linters（只读：改走下面两个）
	set       func(lang, cmd string, hasDefault bool) // s.SetFormatter / s.SetLinter
	remove    func(lang string)                       // s.RemoveFormatter / s.RemoveLinter
	defaults  map[string]string                       // 内置默认
	langs     []string                                // 先列的（都有内置默认），按这个顺序
	extra     func() []string                         // 设置里另加的
	tree      app.TreeMod                             // 问这个工作区里有哪些语言的文件
	open      *wui.Signal[bool]                       // 收着的那几种展开了
	what      func(lang string) string
	hint      string // 没有内置默认的语言空着时的灰字
	removeTip func(lang string) string
}

// formatterTable 是格式化表。
func formatterTable(t settingsTable, extra func() []string, tree app.TreeMod, open *wui.Signal[bool]) *toolTable {
	return &toolTable{t, func() map[string]string { return t.set.Formatters }, t.set.SetFormatter, t.set.RemoveFormatter, langclient.DefaultFormatters, langclient.FormatterLangs, extra, tree, open,
		func(l string) string { return i18n.Tf("%s 的格式化命令", l) }, i18n.T("从标准输入读、写到标准输出的命令"),
		func(l string) string { return i18n.Tf("从格式化表里拿掉 %s", l) }}
}

// linterTable 是检查表。
func linterTable(t settingsTable, extra func() []string, tree app.TreeMod, open *wui.Signal[bool]) *toolTable {
	return &toolTable{t, func() map[string]string { return t.set.Linters }, t.set.SetLinter, t.set.RemoveLinter, problems.DefaultLinters, problems.LinterLangs, extra, tree, open,
		func(l string) string { return i18n.Tf("%s 的检查命令", l) }, i18n.T("输出 路径:行:列: 信息 的命令"),
		func(l string) string { return i18n.Tf("从检查表里拿掉 %s", l) }}
}

// draw 画整张表。
func (tt *toolTable) draw(f settingField) {
	f.pad = 4
	row := func(l string) {
		tt.row(f, l)
		settingsSep()
	}
	tt.tree.EnsureAllFiles()
	remake(tt.tree.AllListed, func(bool) { // 收着的仓库这时才读文件列表，读好了重分一次
		first, rest := tt.split()
		for _, l := range first {
			row(l)
		}
		wui.For(readList(tt.extra), func(l string) string { return l }, row)
		if len(rest) > 0 {
			tt.others(f, len(rest))
			settingsSep()
			when(tt.open.Get, func() {
				for _, l := range rest {
					row(l)
				}
			})
		}
	})
	tt.add(f)
}

// foldLangs 是至少几种语言才值得收起来：收一两种省不了地方。
const foldLangs = 3

// split 把有内置默认的几种分成两拨：这个工作区里有的、改过的照常列着（first），别的收在“另外几种语言”后面（rest）。工作区里
// 一种都没有时全列着。文件列表读齐以后分一次：命令改回默认、多了一种文件，正看着的行不会跳走。
func (tt *toolTable) split() (first, rest []string) {
	here := tt.tree.Languages()
	for _, l := range tt.langs {
		if here[l] || tt.changed(l) {
			first = append(first, l)
		} else {
			rest = append(rest, l)
		}
	}
	if len(first) == 0 || len(rest) < foldLangs {
		return tt.langs, nil
	}
	return first, rest
}

// others 是“另外 n 种语言”那一行，按一下展开、收起。
func (tt *toolTable) others(f settingField, n int) {
	t, name := theme(), i18n.Tn("另外 %d 种语言", n)
	wui.ButtonBase().Label(foldName(name, tt.open.Get)).Style(s.Padding(f.pad, setPadX), s.Gap(6), s.Align(s.Center), s.Justify(s.Start),
		s.Cursor(s.CursorPointer), s.TextColor(t.TextMuted), s.Hover(s.TextColor(t.Text))).
		OnClick(func() { tt.open.Set(!tt.open.Peek()) }).Children(func() {
		wui.Row().Style(s.Height(ctlHeight), s.Gap(6), s.Align(s.Center)).Children(func() {
			foldArrow(iconInline, tt.open.Get)
			wui.Text(name).Style(s.FontSize(bodyFont))
		})
	})
}

// setting 是设置里的一项：整张表，名字不画（每行是语言名），说明 desc 在这一页底下。
func (tt *toolTable) setting(page int, key, desc string) settingRow {
	return settingRow{Page: page, Key: key, Label: workspace.SettingLabel(key), Desc: desc, Table: tt, Draw: tt.draw}
}

// changed 是 lang 的命令改过，或者是自己加的。
func (tt *toolTable) changed(lang string) bool {
	_, ok := tt.cmds()[lang]
	return ok
}

// command 是 lang 用的命令：设置里的，没有就是内置的默认。
func (tt *toolTable) command(lang string) string { return cmp.Or(tt.cmds()[lang], tt.defaults[lang]) }

// row 是表里一种语言的一行。
func (tt *toolTable) row(f settingField, lang string) {
	def, builtin := tt.defaults[lang]
	if !builtin {
		def = tt.hint
	}
	f = f.titled(lang)
	f.changed = func() bool { return tt.changed(lang) }
	if builtin { // 自己加的有“移除”
		f.reset = func() {
			was := tt.cmds()[lang]
			tt.t.act.ResetPart(tt.what(lang), func() { tt.set(lang, "", true) }, func() { tt.set(lang, was, true) })
		}
	}
	f.row(func() (none wui.Element) {
		wui.Row().Style(s.Width(settingCtlW), s.Gap(8), s.Align(s.Center)).Children(func() { // 有“移除”的框窄一点，左边还是一条线
			tt.t.input(func() string { return tt.cmds()[lang] }, func(v string) { tt.set(lang, v, builtin) }). // 有内置默认的空着是回到默认（拿掉这一项）
																Placeholder(def).Label(tt.what(lang)).Style(s.Grow(1), s.MinWidth(0)) // 自己有名字（"Go 的格式化命令"），不拿语言名当标签
			if !builtin {
				removeButton(func() {
					tt.remove(lang)
					tt.t.done()
				}).Tooltip(tt.removeTip(lang))
			}
		})
		return
	})
}

// add 是表最后的“添加一种语言”：表里还没有的语言里选一种，加一行空的命令。
func (tt *toolTable) add(f settingField) {
	none := i18n.T("选一种语言…")
	langs := func() []string {
		opts := []string{none}
		for _, l := range highlight.Languages() {
			name := text.LanguageName(l)
			_, builtin := tt.defaults[name]
			if _, listed := tt.cmds()[name]; !builtin && !listed {
				opts = append(opts, name)
			}
		}
		return opts
	}
	f.titled(i18n.T("添加一种语言")).row(func() wui.Element {
		sel := boundTo(func() string { return none }, func(lang string) { // 选完回到"选一种语言…"
			tt.set(lang, "", false) // 新加的语言没有内置默认：空着也留一行
			tt.t.done()
		})
		return selectBox(sel, langs, nil)
	})
}
