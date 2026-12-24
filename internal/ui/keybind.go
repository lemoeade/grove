package ui

import (
	"cmp"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是快捷键自定义（app/keybind.go）在界面这边的部分：设置里的"快捷键"页和录键卡片。

// keysResultsMax 是设置的搜索结果里最多列几条命令，多了给一个"在快捷键页里看全部"。
const keysResultsMax = 20

// keysView 是设置 → 快捷键页的状态（settingsForm 里一份，关了设置窗口再开是空的）。
type keysView struct {
	query  *wui.Signal[string]
	scroll *wui.ScrollState
	sel    *wui.Signal[string] // 选中的行（keyItem.key）
	rec    *wui.Signal[keyRec] // 录键卡片
}

func newKeysView() keysView {
	return keysView{wui.NewSignal(""), wui.NewScrollState(), wui.NewSignal(""), wui.NewSignal(keyRec{})}
}

// keysPane 是画快捷键的几处（快捷键页、搜索结果、录键卡片）要的东西。
type keysPane struct {
	v      keysView
	set    *workspace.Settings
	act    app.PrefsMod
	update func(func()) // 在工作台窗口里跑
	toMain func()       // 回到工作台窗口
	copy   func(text string)
}

// keyItem 是快捷键表的一行：段的标题（id 是空的）或一条命令。
type keyItem struct {
	id     string
	title  string // 段名，或者命令的名字
	keys   string // 现在的键，没有是空的
	holder string // 把它的键占了的命令
	scope  string // 哪里才有用，全局的是空的
	custom bool
	first  bool // 第一段的标题
}

func (it keyItem) key() string { return cmp.Or(it.id, "#"+it.title) }

func keyItemOf(c *app.Command) keyItem {
	it := keyItem{id: c.ID, title: c.Label(), keys: app.ShownKeys(c), custom: c.Custom}
	if c.Context != app.Global {
		it.scope = i18n.T(c.Context.String())
	}
	if w := app.Find(c.Shadowed); c.Shadowed != "" && w != nil {
		it.holder = w.Label()
	}
	return it
}

// keyItems 是对得上 q（小写、去掉了首尾空白）的行：每段先一行标题，段里一条都对不上的整段不要。
func keyItems(q string) []keyItem {
	var out []keyItem
	for _, g := range app.KeyGroups() {
		head := false
		for _, c := range g.Commands {
			if !app.KeyMatches(c, q) {
				continue
			}
			if !head {
				out = append(out, keyItem{title: g.Title, first: len(out) == 0})
				head = true
			}
			out = append(out, keyItemOf(c))
		}
	}
	return out
}

// items 是这一页对得上搜索框的行：搜索词变了、改了键才重新算（几百条命令，不用每次跳都算）。
func (k keysPane) items() *wui.Memo[[]keyItem] {
	rev := read(app.KeysRev)
	return wui.NewMemoFunc(func() []keyItem {
		rev.Get()
		return keyItems(strings.ToLower(strings.TrimSpace(k.v.query.Get())))
	}, slices.Equal)
}

// page 是设置里的"快捷键"页：顶上搜索框和 ⋯（打开 keybindings.json、重置全部），keybindings.json 里有没用上的
// 条目时一块提示，下面所有命令的表（KeyGroups 的顺序，没有键的也在）。双击一行、选中后回车或点"改…"开录键卡片。
func (k keysPane) page() {
	items := k.items()
	wui.Column().Style(s.Grow(1), s.MinHeight(0), s.Padding(4, setPageX, 0), s.Gap(8), s.MaxWidth(setPageW+2*setPageX)).Children(func() {
		wui.Row().Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			searchBox(k.v.query, i18n.T("搜索快捷键"), i18n.T("命令、id 或键（⇧⌘P、cmd+shift+p）"))
			menuButton(iconButton(iconMore, i18n.T("更多"), func() {}), k.menu)
		})
		remake(func() string { return strings.Join(k.act.Keys().Errors(), "\n") }, func(errs string) {
			if errs != "" {
				k.errorsBox(strings.Split(errs, "\n"))
			}
		})
		wui.Show(func() bool { return len(items.Get()) == 0 }, func() {
			message(iconSearch, i18n.T("没有匹配的命令"), "")
		}, func() {
			k.table(items)
			wui.Text(i18n.T("同一处（窗口、终端、文件树……）两条命令同一个键，后改的那条赢，被顶掉的没有快捷键。不支持和弦。")).
				Style(s.FontSize(capFont), s.TextColor(s.Palette.TextMuted), s.Padding(2, 0, 12), s.NoShrink(true))
		})
	})
}

// menu 是快捷键页搜索框旁边的 ⋯。
func (k keysPane) menu(m menu) {
	m.Item(i18n.T("打开 keybindings.json")).Why(emptyWhy(k.act.KeybindingsPath() == "", "没有状态目录，不存快捷键")).Do(func() {
		k.update(k.act.OpenKeybindings)
		k.toMain()
	})
	m.Separator()
	m.Item(i18n.T("重置全部快捷键…")).Why(emptyWhy(!k.act.Keys().Customized(), "没有改过快捷键")).Do(func() { k.update(k.act.ResetAllKeybindings) })
}

// table 是所有命令的表。
func (k keysPane) table(items *wui.Memo[[]keyItem]) {
	lk := newListLook(k.set)
	list := wui.List(items, keyItem.key, func(it keyItem, r wui.ListRow) {
		if it.id == "" {
			keyHeader(it)
			return
		}
		lk.row(r, func() { k.row(it, r.Selected, lk.on(r)) })
	}).Select(k.v.sel).Header(func(it keyItem) bool { return it.id == "" }).RowLabel(func(it keyItem) string {
		if it.id == "" {
			return it.title
		}
		return it.title + " " + cmp.Or(it.keys, "—")
	}).OnActivate(func(it keyItem) { k.record(it.id) })
	lookList(lk, list, true).Style(s.Grow(1), s.MinHeight(0), s.PaddingY(2)).TrackScroll(k.v.scroll)
}

// errorsBox 是快捷键页顶上 keybindings.json 没用上的条目：一行说几条、每条一行灰字，右边"打开 keybindings.json"。
func (k keysPane) errorsBox(errs []string) {
	t := theme()
	wui.Row().Style(s.Padding(8, setPadX), s.Gap(8), s.Radius(cardRadius), s.Background(gray(t, grayOn)), s.Align(s.Start), s.NoShrink(true)).Children(func() {
		wui.Icon(iconAlert).Style(s.FontSize(iconRow), s.TextColor(t.Danger), s.NoShrink(true), s.AlignSelf(s.Start))
		wui.Column().Style(s.Gap(4), s.Grow(1), s.MinWidth(0)).Children(func() {
			wui.Text(i18n.Tn("keybindings.json 里有 %d 条没用上，其余的照常生效", len(errs))).Style(s.FontSize(noteFont), s.FontWeight(600))
			for _, e := range errs {
				wui.Text(e).Style(s.FontSize(noteFont), s.TextColor(t.TextMuted), s.MinWidth(0))
			}
		})
		if k.act.KeybindingsPath() != "" {
			linkButton(i18n.T("打开"), i18n.T("在编辑器里打开 keybindings.json")).OnClick(func() {
				k.update(k.act.OpenKeybindings)
				k.toMain()
			})
		}
	})
}

// keyHeader 是快捷键表里一段的标题（菜单组、上下文、编辑器的分组）。滚动时吸在顶上，底色盖住滚过去的行。
func keyHeader(it keyItem) {
	top := float32(14)
	if it.first {
		top = 4
	}
	wui.Text(it.title).Style(s.FontSize(noteFont), s.FontWeight(600), s.TextColor(s.Palette.TextMuted), s.Padding(top, setPadX, 4, setPadX), s.Background(s.Palette.Background))
}

// row 是快捷键表的一行：命令名、"自定义"胶囊、被顶掉时灰字"（被 X 占了）"，右边键（没有写"—"）；悬停或选中时键左边
// 出"改…"、×（去掉）和自定义的"重置"；右键也有这几样，和复制命令名（keybindings.json 里写的那个）。
// 在强调色的选中块上时 on 为真（listLook.on）。
func (k keysPane) row(it keyItem, sel, on func() bool) wui.Element {
	t := theme()
	muted := mutedText(on)
	over := wui.NewSignal(false)
	cmd := app.Find(it.id)
	record := func() { k.record(it.id) }
	remove := func() { k.bind(cmd, 0, 0) }
	reset := func() {
		k.act.ResetKeybinding(cmd)
		k.update(func() {})
	}
	row := wui.Row().Style(s.Padding(4, setPadX), s.Gap(8), s.Align(s.Center), s.MinHeight(headerHeight)).OnHover(over.Set).Children(func() {
		wui.Text(it.title).Style(s.FontSize(bodyFont), oneLine(), s.Shrink(1)).TooltipTruncated()
		if sel == nil && it.scope != "" { // 搜索结果里没有分段，写上是哪里的
			pill(it.scope, t.TextMuted, on)
		}
		if it.custom {
			pill(i18n.T("自定义"), t.TextMuted, on)
		}
		if it.holder != "" {
			wui.Text(i18n.Tf("（被 %s 占了）", it.holder)).Style(s.FontSize(noteFont), muted, oneLine())
		}
		wui.Box().Style(s.Grow(1))
		wui.Show(func() bool { return over.Get() || sel != nil && sel() }, func() {
			textButtonOn(i18n.T("改…"), i18n.T("按下新的快捷键"), on, nil, record)
			if it.keys != "" {
				rowButton(iconClose, i18n.T("去掉快捷键"), i18n.T("去掉快捷键"), remove)
			}
			if it.custom {
				textButtonOn(i18n.T("重置"), i18n.Tf("回到默认：%s", cmp.Or(k.act.Keys().DefaultKeys(cmd), "—")), on, nil, reset)
			}
		})
		col := muted
		if it.keys != "" {
			col = onAccentText(on, t.Text)
		}
		wui.Text(cmp.Or(it.keys, "—")).Style(s.FontSize(bodyFont), col, s.SingleLine(true), s.NoShrink(true), s.MinWidth(64))
	})
	ctxMenu(row, func(m menu) {
		m.Item(i18n.T("改…")).Do(record)
		m.Item(i18n.T("去掉快捷键")).Why(emptyWhy(it.keys == "", "它没有快捷键")).Do(remove)
		m.Item(i18n.T("重置")).Why(emptyWhy(!it.custom, "现在就是默认的")).Do(reset)
		m.Separator()
		m.Item(i18n.T("复制命令名")).Do(func() { k.copy(it.id) })
	})
	return row
}

// hits 是设置窗口里挑出来的命令：对得上搜索词 q 的，only 时只有改过键的；都没有就是没在挑，空的。
func (k keysPane) hits(q func() string, only func() bool) *wui.Memo[[]keyItem] {
	rev := read(app.KeysRev)
	return wui.NewMemoFunc(func() []keyItem {
		rev.Get()
		q, custom := q(), only()
		if q == "" && !custom {
			return nil
		}
		return slices.DeleteFunc(keyItems(q), func(it keyItem) bool { return it.id == "" || custom && !it.custom })
	}, slices.Equal)
}

// results 是设置的搜索结果里的“快捷键”一组（在别的组后面）：hits 里的命令，搜着时最多 keysResultsMax 条，多了给一个
// “在快捷键页里看全部”（more）；只看改过的（only）有多少列多少。双击一行开录键卡片。
func (k keysPane) results(hits *wui.Memo[[]keyItem], only func() bool, more func()) {
	shown := func() int {
		if n := len(hits.Get()); n <= keysResultsMax || only() {
			return n
		}
		return keysResultsMax
	}
	wui.Show(func() bool { return len(hits.Get()) > 0 }, func() {
		wui.Column().Style(s.Gap(2)).Children(func() {
			wui.Text(i18n.T("快捷键")).Style(s.FontSize(noteFont), s.FontWeight(600), s.TextColor(s.Palette.TextMuted), s.Margin(0, 0, 6, 0))
			wui.For(func() []keyItem { return hits.Get()[:shown()] }, keyItem.key, func(it keyItem) {
				k.row(it, nil, nil).ObserveInput(func(ev wui.InputEvent) {
					if ev.Kind == wui.InputPointerDown && ev.Button == 0 && ev.Clicks == 2 {
						k.record(it.id)
					}
				})
			})
			wui.DynamicOn(func() int { return len(hits.Get()) }, func(n int) {
				if n > wui.Untrack(shown) {
					linkButton(i18n.Tn("在快捷键页里看全部 %d 条", n), "").OnClick(more)
				}
			})
		})
	})
}

// keyRec 是录键卡片：给哪条命令录（nil 是没开着）、按下的键（got：按过了；mods、key 都是 0 = 不要快捷键）、
// 按了不能用的键（bad）。
type keyRec struct {
	cmd  *app.Command
	mods wui.Modifiers
	key  wui.Key
	got  bool
	bad  bool
}

// record 给命令 id 开录键卡片。
func (k keysPane) record(id string) { k.v.rec.Set(keyRec{cmd: app.Find(id)}) }

// unnamedKey 是只有位置、没有名字的键：单按的修饰键、Caps Lock、F13 这些，mygo 也作为按键送来（Key 和 Physical 都是
// KeyUnknown，只有 Code），不想对"按了随便一个键"起反应的地方先用它滤掉。
func unnamedKey(key, physical wui.Key) bool {
	return key == wui.KeyUnknown && physical == wui.KeyUnknown
}

// editKeys 是菜单栏"编辑"里那几项的键：录着的时候它们照样先被菜单接到，作为命令（InputCommand）送到有焦点的元素。
var editKeys = map[string]struct {
	mods wui.Modifiers
	key  wui.Key
}{
	"undo": {wui.Cmd, wui.KeyZ}, "redo": {wui.Cmd | wui.Shift, wui.KeyZ}, "cut": {wui.Cmd, wui.KeyX},
	"copy": {wui.Cmd, wui.KeyC}, "paste": {wui.Cmd, wui.KeyV}, "selectAll": {wui.Cmd, wui.KeyA},
}

// press 是录键卡片里按下的键：只按修饰键、Caps Lock 这些不算（unnamedKey，按组合键时先到的那个 ⌘ 不能把卡片标成"不能用"）；
// Esc 取消；还没按过时 ⏎ 是录的键，按过以后 ⏎ 是确定；单按 ⌫ / ⌦ 是不要快捷键；没有名字的键（KeyBack 这些）不让录。
func (k keysPane) press(key, physical wui.Key, mods wui.Modifiers) {
	if unnamedKey(key, physical) {
		return
	}
	mods &= wui.Shift | wui.Ctrl | wui.Alt | wui.Super
	key = cmp.Or(key, physical)
	r := k.v.rec.Peek()
	switch {
	case key == wui.KeyEscape && mods == 0:
		k.close()
		return
	case key == wui.KeyEnter && mods == 0 && r.got:
		k.save()
		return
	case (key == wui.KeyBackspace || key == wui.KeyDelete) && mods == 0:
		r.mods, r.key, r.got, r.bad = 0, 0, true, false
	case !app.Recordable(key):
		r.bad = true
	default:
		r.mods, r.key, r.got, r.bad = mods, key, true, false
	}
	k.v.rec.Set(r)
}

// bind 给命令 cmd 换键，工作台窗口的菜单栏、提示里的键马上跟上。
func (k keysPane) bind(cmd *app.Command, mods wui.Modifiers, key wui.Key) {
	k.act.SetKeybinding(cmd, mods, key)
	k.update(func() {})
}

// save 把录的键写进 keybindings.json，关掉卡片。
func (k keysPane) save() {
	if r := k.v.rec.Peek(); r.got {
		k.bind(r.cmd, r.mods, r.key)
	}
	k.close()
}

func (k keysPane) close() { k.v.rec.Set(keyRec{}) }

// recorder 是录键卡片（dialogFrame 那种居中小卡）：一行大字是按下的键（还没按是灰字"等你按…"），下面一行说结果
// （和谁冲突、没有冲突）。开着的时候菜单栏不带快捷键（不然 ⌘ 组合键先被菜单接走），关掉时回来。
func (k keysPane) recorder() {
	t, rec := theme(), k.v.rec
	wui.DynamicOn(func() *app.Command { return rec.Get().cmd }, func(cmd *app.Command) {
		if cmd == nil {
			return
		}
		k.act.SetKeyRecording(true)
		wui.OnCleanup(func() { k.act.SetKeyRecording(false) })
		dialogFrame(dialogOpts{Title: i18n.T("按下新的快捷键"), Note: cmd.Label()}, k.close, func() {
			wui.Box().Focusable().AutoFocus().Label(i18n.T("按下新的快捷键")).Style(s.Height(64), s.Radius(cardRadius), s.Background(gray(t, grayOn)), s.Align(s.Center), s.Justify(s.Center)).
				OnKey(func(ev wui.KeyEvent) bool {
					if !ev.Repeat { // 在行上按 ⏎ 开的卡片，手没松时连发的 ⏎ 会被录下、再存掉
						k.press(ev.Key, ev.Physical, ev.Mods)
					}
					return true
				}).
				ObserveInput(func(ev wui.InputEvent) {
					if e, ok := editKeys[ev.Text]; ok && ev.Kind == wui.InputCommand {
						k.press(e.key, e.key, e.mods)
					}
				}).
				Children(func() {
					wui.Text(func() string {
						switch r := rec.Get(); {
						case !r.got:
							return i18n.T("等你按…")
						case r.key == 0:
							return i18n.T("不要快捷键")
						default:
							return app.KeysOf(r.mods, r.key)
						}
					}).Style(s.Dynamic(func() s.Attr {
						if rec.Get().key == 0 {
							return s.Of(s.FontSize(titleFont), s.TextColor(t.TextMuted))
						}
						return s.Of(s.FontSize(headFont), s.FontWeight(600))
					}))
				})
			wui.Text(func() string { return keyRecLine(rec.Get()) }).Style(s.FontSize(noteFont), s.MinWidth(0), s.TextColor(func() s.Color {
				switch r := rec.Get(); {
				case r.bad:
					return t.Danger
				case r.got && r.key != 0 && (app.KeyConflict(r.cmd, r.mods, r.key) != nil || app.ChordsLost(r.cmd, r.mods, r.key) > 0):
					return t.Text
				}
				return t.TextMuted
			}))
		}, func() {
			dlgCancel(k.close)
			dlgButton(i18n.T("确定"), btnPrimary, func() bool { return !rec.Get().got }, false, k.save)
		})
	})
}

// keyRecLine 是录键卡片大字下面那一行。
func keyRecLine(r keyRec) string {
	if r.cmd == nil {
		return ""
	}
	keys := app.KeysOf(r.mods, r.key)
	switch {
	case r.bad:
		return i18n.T("这个键不能用")
	case !r.got:
		return i18n.T("按一个键或组合键；单按 ⌫ 是不要快捷键")
	case r.key == 0:
		return i18n.T("保存后这条命令没有快捷键")
	case keys == app.ShownKeys(r.cmd):
		return i18n.T("和现在的一样")
	}
	if o := app.KeyConflict(r.cmd, r.mods, r.key); o != nil {
		return i18n.Tf("%s — 已被 %s 用着，保存后它没有快捷键", keys, o.Label())
	}
	if n := app.ChordsLost(r.cmd, r.mods, r.key); n > 0 {
		return i18n.Tn("编辑器有 %d 条命令的键以它开头，保存后它们没有快捷键", n)
	}
	return i18n.T("没有冲突")
}
