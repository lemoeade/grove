package app

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/keys"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是快捷键自定义：<状态目录>/keybindings.json 里的条目盖在注册表的默认键上。
// 每次 apply 都从默认键起重算（“重置”= 从文件里删掉那条），命令的 Mods / Key 就是生效的键，菜单栏、窗口快捷键、
// 右键菜单、工具提示照旧从注册表读。冲突按分派域算（keyDomain）：同域同键用户的赢，被顶掉的命令没有键、
// Shadowed 记下是谁。编辑器自带的命令（editor.*）键由编辑器自己接：改了的生成 text.Binding 给编辑器
// （EditorBindings），旧的默认键拿走（NoCommand）。不做和弦、不做 when 条件。命令表是整个进程的，几个窗口共用。

// Keybinding 是 keybindings.json 里的一条：key 为空 = 去掉这条命令的默认键。
type Keybinding struct {
	Command string `json:"command"`
	Key     string `json:"key"`
	bad     string // 不是 {"command": 字符串, "key": 字符串} 的条目原文（紧凑的 JSON）：看不懂，写回时原样留着
}

// keyDefault 是一条命令的默认键：注册表里写的，编辑器自带命令的是 mygo 默认键里显示的那条（hint）和它的第一下。
type keyDefault struct {
	mods     ui.Modifiers
	key      ui.Key
	hint     string
	hintMods ui.Modifiers
	hintKey  ui.Key // 0 = 没有，或是和弦（和弦不参加冲突，只靠第一下被拿走）
}

// Keymap 是整个进程的快捷键：每条命令的默认键、keybindings.json 的条目和 apply 的结果。apply 把键写进命令表
// （Commands 里每条的 Mods / Key / Hint），所以一个进程只有一份，挂在 Process 上（Process.Keys）。
type Keymap struct {
	defaults map[*Command]keyDefault
	file     []Keybinding   // 文件里现在的条目，原样（看不懂的写回时也留着）
	errors   []string       // 看不懂的条目，设置页列出来
	broken   bool           // 整个文件读不了（不是 JSON 数组）：设置页不往里写，免得盖掉
	rev      int            // apply 一次加一：菜单栏跟着重建（menuSignature）
	ed       []text.Binding // 文件标签编辑器的 st.Bindings
	diff     []text.Binding // Diff 的 Bindings：J / K 跳改动、Diff 标签命令拿走的键，再是 ed
	diffEdit []text.Binding // 就地编辑着的 Diff 的 Bindings：diff 去掉不带修饰键的跳改动
	toasted  bool           // 启动时“有几条看不懂”只说一次（几个窗口共用）
	// recording 是设置窗口正在录键：菜单栏先不带快捷键（不然 ⇧⌘P 这种先被菜单接走，录不到）。
	recording bool
}

// 修饰键和键的写法（ParseKeys）。
var (
	modWords = map[string]ui.Modifiers{
		"cmd": ui.Super, "command": ui.Super, "meta": ui.Super, "⌘": ui.Super,
		"ctrl": ui.Ctrl, "control": ui.Ctrl, "⌃": ui.Ctrl,
		"alt": ui.Alt, "option": ui.Alt, "opt": ui.Alt, "⌥": ui.Alt,
		"shift": ui.Shift, "⇧": ui.Shift,
	}
	keyAliases = map[string]ui.Key{
		"esc": ui.KeyEscape, "minus": ui.KeyMinus, "equal": ui.KeyEqual, "comma": ui.KeyComma, "period": ui.KeyPeriod,
		"slash": ui.KeySlash, "semicolon": ui.KeySemicolon, "quote": ui.KeyQuote, "bracketleft": ui.KeyBracketLeft,
		"bracketright": ui.KeyBracketRight, "backslash": ui.KeyBackslash, "backquote": ui.KeyBackquote,
	}
)

// errKeys 是 ParseKeys 看不懂的写法。
var errKeys = errors.New("看不懂的快捷键")

// ParseKeys 把 "cmd+shift+p"（"⌘⇧P"、"Command+Shift+P"……，大小写随意）读成修饰键和键；空串是没有键（0, 0）。
func ParseKeys(s string) (ui.Modifiers, ui.Key, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return 0, 0, nil
	}
	var mods ui.Modifiers
	for { // 开头的 ⌘⌃⌥⇧ 可以不用 + 连
		r, n := firstRune(s)
		m, ok := modWords[r]
		if !ok || n == len(s) {
			break
		}
		mods |= m
		s = strings.TrimPrefix(s[n:], "+")
	}
	parts := strings.Split(s, "+")
	for i, p := range parts {
		p = strings.TrimSpace(p)
		if m, ok := modWords[p]; ok && i < len(parts)-1 {
			mods |= m
			continue
		}
		if i < len(parts)-1 {
			return 0, 0, errKeys
		}
		if k := keyNamed(p); k != 0 {
			return mods, k, nil
		}
	}
	return 0, 0, errKeys
}

func firstRune(s string) (string, int) {
	for i := range s {
		if i > 0 {
			return s[:i], i
		}
	}
	return s, len(s)
}

// keyNamed 是小写的键名对应的键；不认识为 0。
func keyNamed(p string) ui.Key {
	switch {
	case len(p) == 1 && p[0] >= 'a' && p[0] <= 'z':
		return ui.KeyA + ui.Key(p[0]-'a')
	case len(p) == 1 && p[0] >= '0' && p[0] <= '9':
		return ui.Key0 + ui.Key(p[0]-'0')
	case len(p) >= 2 && p[0] == 'f':
		if n, err := strconv.Atoi(p[1:]); err == nil && n >= 1 && n <= 12 && strconv.Itoa(n) == p[1:] {
			return ui.KeyF1 + ui.Key(n-1)
		}
	}
	if k, ok := keyAliases[p]; ok {
		return k
	}
	return keys.Named(p)
}

// FormatKeys 是 mods+key 的规范写法（"cmd+shift+p"，写回 keybindings.json 用）；没有键为空。
func FormatKeys(mods ui.Modifiers, key ui.Key) string {
	if key == 0 {
		return ""
	}
	var parts []string
	for _, m := range []struct {
		mod  ui.Modifiers
		name string
	}{{ui.Super, "cmd"}, {ui.Ctrl, "ctrl"}, {ui.Alt, "alt"}, {ui.Shift, "shift"}} {
		if mods&m.mod != 0 {
			parts = append(parts, m.name)
		}
	}
	return strings.Join(append(parts, keyWord(key)), "+")
}

// keyWord 是键的规范写法（FormatKeys 写回文件用）；认不出的键为空。
func keyWord(k ui.Key) string { return strings.ToLower(keys.Name(k, false)) }

// Recordable 是这个键能不能当快捷键（录键时用）：后退 / 前进键、菜单键、认不出的键不行。
func Recordable(k ui.Key) bool { return keyWord(k) != "" }

// editorOwn 是键由编辑器自己接的命令（editor.* 里 mygo 自带的那些）。
func editorOwn(c *Command) bool { return c.Local && c.ed != text.NoCommand }

// keyDomain 是命令的键由谁分派：全局、Diff 标签、编辑器、历史的都在窗口上（同一张表），别的各自一张。
func keyDomain(ctx Context) Context {
	if ctx == DiffTab || ctx == Editor || ctx == HistoryList {
		return Global
	}
	return ctx
}

// clash 报告 a、b 用同一个键时算不算冲突：同域，且上下文相同或有一个是全局（⌥⌘F 在 Diff 标签和编辑器里
// 各是一个命令是设计，不算）。
func clash(a, b Context) bool {
	return keyDomain(a) == keyDomain(b) && (a == b || a == Global || b == Global)
}

// strokeOf 是 c 现在占着的键：注册表里的，或编辑器自带命令显示的默认键（和弦不算）。
func strokeOf(c *Command) (ui.Modifiers, ui.Key, bool) {
	if c.Key != 0 {
		return c.Mods, c.Key, true
	}
	if editorOwn(c) && !c.Custom && c.Hint != "" && c.hintKey != 0 {
		return c.hintMods, c.hintKey, true
	}
	return 0, 0, false
}

// saveDefaults 记下每条命令的默认键（第一次 apply 时；之后注册表里的就是改过的了）。
func (km *Keymap) saveDefaults() {
	if len(km.defaults) == len(Commands) {
		return
	}
	for _, c := range Commands {
		if _, ok := km.defaults[c]; !ok {
			km.defaults[c] = keyDefault{c.Mods, c.Key, c.Hint, c.hintMods, c.hintKey}
		}
	}
}

// DefaultKeys 是 c 的默认键的显示写法（编辑器自带命令是 mygo 的默认键）；没有为空。
func (km *Keymap) DefaultKeys(c *Command) string {
	km.saveDefaults()
	d := km.defaults[c]
	if d.key != 0 {
		return keys.Label(d.mods, d.key)
	}
	return d.hint
}

// apply 从默认键起把 list 盖上去，返回看不懂的条目（其余照常生效）。
func (km *Keymap) apply(list []Keybinding) []string {
	km.saveDefaults()
	for _, c := range Commands {
		d := km.defaults[c]
		c.Mods, c.Key, c.Hint, c.Custom, c.Shadowed = d.mods, d.key, d.hint, false, ""
		c.hintMods, c.hintKey = d.hintMods, d.hintKey
	}
	type entry struct {
		c    *Command
		mods ui.Modifiers
		key  ui.Key
	}
	var es []entry
	var errs []string
	for i, b := range list {
		if b.bad != "" {
			errs = append(errs, i18n.Tf("第 %d 条：不是 {\"command\": 字符串, \"key\": 字符串}：%s", i+1, search.Clip(b.bad, 80)))
			continue
		}
		c := Find(b.Command)
		if c == nil {
			errs = append(errs, i18n.Tf("第 %d 条：没有命令 %s", i+1, b.Command))
			continue
		}
		mods, key, err := ParseKeys(b.Key)
		if err != nil {
			errs = append(errs, i18n.Tf("第 %d 条：键 %s 看不懂", i+1, b.Key))
			continue
		}
		es = slices.DeleteFunc(es, func(e entry) bool { return e.c == c }) // 同一条命令写了几次，靠后的算
		es = append(es, entry{c, mods, key})
	}
	for _, e := range es { // 按文件里的顺序：靠后的顶掉靠前的
		u := e.c
		u.Mods, u.Key, u.Custom, u.Shadowed = e.mods, e.key, true, ""
		if editorOwn(u) || u.Chord.Key != 0 {
			u.Hint, u.hintKey = "", 0
		}
		if u.Key == 0 {
			continue
		}
		for _, o := range Commands {
			if o == u || !clash(u.Context, o.Context) {
				continue
			}
			if m, k, ok := strokeOf(o); ok && m == u.Mods && k == u.Key {
				o.Mods, o.Key, o.Shadowed = 0, 0, u.ID
				if editorOwn(o) {
					o.Hint, o.hintKey = "", 0
				}
			}
		}
	}
	for _, c := range Commands { // 窗口的组合键：没有单键时写着它；第一下给了别的命令的按不出来
		if hasChord(c) && c.Key == 0 {
			c.Hint = ""
			if !slices.ContainsFunc(Commands, func(u *Command) bool {
				return u.Custom && u.Mods == c.Chord.Mods && u.Key == c.Chord.Key && clash(u.Context, c.Context)
			}) {
				c.Hint = chordLabel(c.Chord)
			}
		}
	}
	km.editorKeys()
	km.rev++
	return errs
}

// menuKey 是命令 c 的键归菜单栏，编辑器和 shell 不接。终端的不算：键盘在终端里才归它们；查找、替换这些编辑器自己也会做的不算，
// 提交框的 ⌘↩ 也不算。
func menuKey(c *Command) bool {
	return c.Group != "" && c.Key != 0 && (c.Context == Global || c.Context == DiffTab)
}

// menuTaken 是归菜单栏的键（menuKey）。
func menuTaken(cs []*Command) func(ui.Modifiers, ui.Key) bool {
	taken := map[keys.Combo]bool{}
	for _, c := range cs {
		if menuKey(c) {
			taken[keys.Combo{Mods: c.Mods, Key: c.Key}] = true
		}
	}
	return func(m ui.Modifiers, k ui.Key) bool { return taken[keys.Combo{Mods: m, Key: k}] }
}

// edHint 是 mygo 给 cmd 的默认键里第一下没被 taken 占的第一条（显示写法，和弦写两段）和那条绑定。
func edHint(defs []text.Binding, cmd text.Command, taken func(ui.Modifiers, ui.Key) bool) (string, text.Binding, bool) {
	for _, b := range defs {
		if b.Command != cmd || taken(b.Mods, b.Key) {
			continue
		}
		h := keys.Label(b.Mods, b.Key)
		if b.ThenKey != 0 {
			h += " " + keys.Label(b.ThenMods, b.ThenKey)
		}
		return h, b, true
	}
	return "", text.Binding{}, false
}

// editorKeys 算编辑器自带命令显示的键（Hint）和给编辑器的绑定（km.ed / km.diff / km.diffEdit）。
func (km *Keymap) editorKeys() {
	defs := text.DefaultBindings()
	setEditorHints(defs)
	km.ed = editorBindings(defs)
	km.diff = diffBindings(defs, km.ed)
	// 就地编辑时字母键要打字：跳改动、暂存这些 Diff 自己的键没带 ⌘ / ⌃ / ⌥ 的（默认的 J / K）不给
	km.diffEdit = slices.DeleteFunc(slices.Clone(km.diff), func(b text.Binding) bool {
		return (b.Command == text.NextHunk || b.Command == text.PreviousHunk || text.ForDiff(b.Command)) && b.Mods&(ui.Cmd|ui.Ctrl|ui.Alt) == 0
	})
}

// setEditorHints 给没改过键的编辑器自带命令写上显示的键：defs（mygo 的默认键）里第一条没被菜单栏、用户给别的命令的键占着的。
func setEditorHints(defs []text.Binding) {
	menu := menuTaken(Commands)
	var user []*Command // 用户给了键的：和它一处的（全局、同一种标签）默认键第一下是它就让出来
	for _, c := range Commands {
		if c.Custom && c.Key != 0 {
			user = append(user, c)
		}
	}
	for _, c := range Commands {
		if !editorOwn(c) || c.Custom {
			continue
		}
		taken := func(m ui.Modifiers, k ui.Key) bool {
			return menu(m, k) || slices.ContainsFunc(user, func(u *Command) bool { return u.Mods == m && u.Key == k && clash(u.Context, c.Context) })
		}
		h, b, ok := edHint(defs, c.ed, taken) // 默认那条被占了还有别的默认键就显示它
		c.Hint, c.hintMods, c.hintKey = h, b.Mods, b.Key
		if !ok || b.ThenKey != 0 {
			c.hintKey = 0
		}
		if ok {
			c.Shadowed = ""
		}
	}
}

// bindingList 攒绑定：同一个键（和弦是两下）先加的算数。
type bindingList []text.Binding

func (l *bindingList) add(b text.Binding) {
	if !slices.ContainsFunc(*l, func(x text.Binding) bool {
		return x.Mods == b.Mods && x.Key == b.Key && x.ThenMods == b.ThenMods && x.ThenKey == b.ThenKey
	}) {
		*l = append(*l, b)
	}
}

// bindsFirst 是 defs 里有没有单键或和弦的第一下是 c 的键的。
func bindsFirst(defs []text.Binding, c *Command) bool {
	return slices.ContainsFunc(defs, func(b text.Binding) bool { return b.Mods == c.Mods && b.Key == c.Key })
}

// rebound 加上改了键的命令（which 挑的）的绑定：新键给它，defs 里它的旧默认键拿走（查找那几条的新键在窗口上，只拿走旧的）。
func (l *bindingList) rebound(defs []text.Binding, which func(c *Command) bool) {
	for _, c := range Commands {
		if editorOwn(c) && c.Custom && c.Key != 0 && which(c) {
			l.add(text.Binding{Mods: c.Mods, Key: c.Key, Command: c.ed})
		}
	}
	for _, c := range Commands {
		if c.ed == text.NoCommand || !c.Custom || !which(c) {
			continue
		}
		for _, b := range defs {
			if b.Command == c.ed && !(b.ThenKey == 0 && b.Mods == c.Mods && b.Key == c.Key) {
				l.add(text.Binding{Mods: b.Mods, Key: b.Key, ThenMods: b.ThenMods, ThenKey: b.ThenKey})
			}
		}
	}
}

// editorBindings 是盖在 mygo 默认键 defs 上面的绑定；没有命令的一条是把这个键从编辑器手里拿走。
func editorBindings(defs []text.Binding) []text.Binding {
	var out bindingList
	out.rebound(defs, func(c *Command) bool { return c.Context != DiffTab })
	// 用户给窗口上的命令的键，编辑器默认要接的（单键或和弦的第一下）：让给窗口
	for _, c := range Commands {
		if c.Custom && c.Key != 0 && !editorOwn(c) && (c.Context == Global || c.Context == Editor) && bindsFirst(defs, c) {
			out.add(text.Binding{Mods: c.Mods, Key: c.Key})
		}
	}
	// 菜单栏的键也让给窗口：菜单项灰着时不写键（menu.go），按键会先到编辑器（⇧⌘U 是输出面板，编辑器拿它是重做光标）
	for _, c := range Commands {
		if menuKey(c) && bindsFirst(defs, c) {
			out.add(text.Binding{Mods: c.Mods, Key: c.Key})
		}
	}
	return out
}

// diffBindings 是 Diff 的绑定：J / K 跳改动（diff.nextHunk / prevHunk 的键），暂存、丢弃改过的键，Diff 标签别的命令的键同样让给窗口，
// 再是文件编辑器那套 ed。
func diffBindings(defs, ed []text.Binding) []text.Binding {
	var out bindingList
	for _, h := range []struct {
		id  string
		cmd text.Command
	}{{"diff.nextHunk", text.NextHunk}, {"diff.prevHunk", text.PreviousHunk}} {
		if c := Find(h.id); c != nil && c.Key != 0 {
			out.add(text.Binding{Mods: c.Mods, Key: c.Key, Command: h.cmd})
		}
	}
	out.rebound(defs, func(c *Command) bool { return c.Context == DiffTab })
	for _, c := range Commands {
		if c.Custom && c.Key != 0 && c.Context == DiffTab && !c.Local && bindsFirst(defs, c) {
			out.add(text.Binding{Mods: c.Mods, Key: c.Key})
		}
	}
	for _, b := range ed {
		out.add(b)
	}
	return out
}

// EditorBindings 是文件标签编辑器（ged 的 Style.Bindings）用的：改了键的编辑器命令。没改过为空。
func (km *Keymap) EditorBindings() []text.Binding { return km.ed }

// DiffBindings 是 Diff 的 Bindings：J / K（或改过的键）跳改动，加上 EditorBindings。
func (km *Keymap) DiffBindings() []text.Binding {
	if km.diff == nil {
		km.editorKeys()
	}
	return km.diff
}

// DiffEditBindings 是就地编辑着的 Diff 的 Bindings：DiffBindings 去掉不带修饰键的跳改动（J / K 留给打字）。
func (km *Keymap) DiffEditBindings() []text.Binding {
	if km.diff == nil {
		km.editorKeys()
	}
	return km.diffEdit
}

// KeyOf 是命令 id 现在的快捷键；没有键（或没有这条命令）ok 为假。右键菜单和界面元素自己接的键从这里读。
func KeyOf(id string) (ui.Modifiers, ui.Key, bool) {
	c := Find(id)
	if c == nil || c.Key == 0 {
		return 0, 0, false
	}
	return c.Mods, c.Key, true
}

// KeyConflict 是给 c 换成 mods+key 以后会被顶掉的命令（录键卡片上提示）；没有为 nil。
func KeyConflict(c *Command, mods ui.Modifiers, key ui.Key) *Command {
	if key == 0 {
		return nil
	}
	for _, o := range Commands {
		if o == c || !clash(c.Context, o.Context) {
			continue
		}
		if m, k, ok := strokeOf(o); ok && m == mods && k == key {
			return o
		}
	}
	return nil
}

// ChordsLost 是给 c 换成 mods+key 以后用不了的和弦（编辑器的、窗口的）有几条：第一个键是它的（⌘K ⌘0 这些），窗口先接走了。
func ChordsLost(c *Command, mods ui.Modifiers, key ui.Key) (n int) {
	for _, o := range Commands {
		if o != c && clash(c.Context, o.Context) && (editorOwn(o) || o.Chord.Key != 0) && !o.Custom && o.hintKey == 0 && strings.HasPrefix(o.Hint, keys.Label(mods, key)+" ") {
			n++
		}
	}
	return n
}

// SetKeyRecording 开始 / 结束录键：录着的时候菜单栏不带快捷键（马上重建）。
func (ps PrefsMod) SetKeyRecording(on bool) {
	km := ps.a.W.Proc.Keys()
	if km.recording != on {
		km.recording = on
		ps.a.SyncMenu()
	}
}

// Errors 是 keybindings.json 里看不懂的条目（设置页列出来）。
func (km *Keymap) Errors() []string { return km.errors }

// Customized 是 keybindings.json 里有没有条目。
func (km *Keymap) Customized() bool { return len(km.file) > 0 }

// KeybindingsPath 是 keybindings.json 的位置；没有状态目录（测试）为空。
func (ps PrefsMod) KeybindingsPath() string {
	if ps.a.W.StateDir == "" {
		return ""
	}
	return filepath.Join(ps.a.W.StateDir, "keybindings.json")
}

// LoadKeybindings 读 keybindings.json 再 apply（启动时、在编辑器里保存了它时）；没有这个文件就是全默认。
func (ps PrefsMod) LoadKeybindings() {
	km := ps.a.W.Proc.Keys()
	km.file, km.errors, km.broken = nil, nil, false
	var err error
	if p := ps.KeybindingsPath(); p != "" {
		var data []byte
		if data, err = os.ReadFile(p); err == nil && len(bytes.TrimSpace(data)) > 0 {
			km.file, err = parseKeybindings(data)
		}
		if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
	}
	km.errors = km.apply(km.file)
	if err != nil {
		km.file, km.broken = nil, true
		km.errors = []string{i18n.Tf("整个文件读不了：%s", err.Error())}
	}
}

// rereadKeybindings 在设置页改键之前重读一遍文件：启动之后可能在别的编辑器里改过（没有监听它），拿内存里那份写回去
// 会把那些改动盖掉；改坏了的这时也认得出来，不往里写。
func (ps PrefsMod) rereadKeybindings() *Keymap {
	if ps.KeybindingsPath() != "" {
		ps.LoadKeybindings()
	}
	return ps.a.W.Proc.Keys()
}

// oldIDs 是并进别的命令的旧命令名（v0.5.1 以前“终端”菜单里的分屏和终端里的 ⌘D 各登记了一遍；v0.7.1 以前 ⌥⌘← / ⌥⌘→ 切终端标签）：文件里写着旧名字的当成现在的那条。
var oldIDs = map[string]string{
	"term.splitH": "term.splitRight", "term.splitV": "term.splitDown", "term.closeSplit": "term.closePane", "term.outputTab": "term.openText",
	"term.prevTabAlt": "term.prevTab", "term.nextTabAlt": "term.nextTab",
	"editor.findPrevious": "edit.findPrev",
}

// parseKeybindings 读 keybindings.json（JSONC）。不是数组才算整个读不了；数组里某一条类型不对（"key": 1）
// 只是那一条看不懂（bad 记着原文），别的照用，设置页也照样能改、能重置。
func parseKeybindings(data []byte) ([]Keybinding, error) {
	var raws []json.RawMessage
	if json.Unmarshal(data, &raws) != nil {
		raws = nil
		if err := json.Unmarshal(workspace.StripJSONC(data), &raws); err != nil {
			return nil, err
		}
	}
	list := make([]Keybinding, 0, len(raws))
	for _, r := range raws {
		var k Keybinding
		if json.Unmarshal(r, &k) != nil {
			var b bytes.Buffer
			if json.Compact(&b, r) != nil {
				b.Reset()
				b.Write(r)
			}
			k = Keybinding{bad: b.String()}
		}
		if id := oldIDs[k.Command]; id != "" {
			k.Command = id
		}
		list = append(list, k)
	}
	return list, nil
}

// startKeybindings 是启动时读快捷键；有看不懂的提示一次。
func (ps PrefsMod) startKeybindings() {
	km := ps.a.W.Proc.Keys()
	ps.LoadKeybindings()
	if n := len(km.errors); n > 0 && !km.toasted {
		km.toasted = true
		ps.a.SayFailed(km.errorsToast(n))
	}
}

func (km *Keymap) errorsToast(n int) string {
	if km.broken {
		return i18n.T("keybindings.json 读不了，用的是默认快捷键；见设置 → 快捷键")
	}
	return i18n.Tn("keybindings.json 有 %d 条看不懂，见设置 → 快捷键", n)
}

// keybindingsSaved 是 d 刚写了盘：是 keybindings.json 就重读快捷键，有看不懂的说一声。
func (ps PrefsMod) keybindingsSaved(d *docs.Doc) {
	km := ps.a.W.Proc.Keys()
	if p := ps.KeybindingsPath(); p == "" || d.Abs != p {
		return
	}
	ps.LoadKeybindings()
	if n := len(km.errors); n > 0 {
		ps.a.SayFailed(km.errorsToast(n))
	}
}

// SetKeybinding 把命令 c 的键换成 mods+key（key 为 0 = 去掉），写进 keybindings.json 再 apply。
// 和默认的一样就只删掉文件里的那条。
func (ps PrefsMod) SetKeybinding(c *Command, mods ui.Modifiers, key ui.Key) {
	km := ps.rereadKeybindings()
	km.saveDefaults()
	d := km.defaults[c]
	list := slices.DeleteFunc(slices.Clone(km.file), func(b Keybinding) bool { return b.Command == c.ID })
	same := key == d.key && (key == 0 && d.hint == "" || key != 0 && mods == d.mods)
	if editorOwn(c) {
		same = key == d.hintKey && mods == d.hintMods && d.hintKey != 0 || key == 0 && d.hint == ""
	}
	if !same {
		list = append(list, Keybinding{Command: c.ID, Key: FormatKeys(mods, key)})
	}
	ps.writeKeybindings(list)
}

// ResetKeybinding 把命令 c 放回默认键（删掉文件里它的条目）。
func (ps PrefsMod) ResetKeybinding(c *Command) {
	km := ps.rereadKeybindings()
	ps.writeKeybindings(slices.DeleteFunc(slices.Clone(km.file), func(b Keybinding) bool { return b.Command == c.ID }))
}

// ResetAllKeybindings 问过以后把所有快捷键放回默认（文件写成空数组），提示上有“撤销”：把原来的文件（连注释）放回去。
func (ps PrefsMod) ResetAllKeybindings() {
	km := ps.rereadKeybindings()
	n := len(km.file)
	if n == 0 {
		return
	}
	ps.a.askSettings(i18n.T("重置全部快捷键？"), i18n.Tn("keybindings.json 里的 %d 条都会删掉，所有命令回到默认键。", n), i18n.T("重置"), false, func() {
		p := ps.KeybindingsPath()
		was, err := os.ReadFile(p)
		if !ps.writeKeybindings([]Keybinding{}) {
			return
		}
		ps.a.Say(i18n.T("快捷键都回到默认了"))
		if err != nil { // 没有文件（没有存的地方）
			return
		}
		ps.a.Offer(i18n.T("撤销"), func() {
			if len(ps.rereadKeybindings().file) > 0 || ps.a.W.Proc.Keys().broken {
				ps.a.SayNot(i18n.T("快捷键之后又改过了，没有撤销"))
				return
			}
			if err := writeFileAtomic(p, was); err != nil {
				ps.a.Fail(i18n.T("改快捷键失败"), err)
				return
			}
			ps.LoadKeybindings()
			ps.reloadKeysDoc()
			ps.a.Say(i18n.T("快捷键换回来了"))
		})
	})
}

// writeKeybindings 把 list 写进 keybindings.json（普通 JSON，一条一行；原来的注释会丢）再 apply；
// 开着它的标签没改动的话跟着重读。文件读不了时不写（会盖掉用户手写的），提示去编辑器里改。返回写成了没有。
func (ps PrefsMod) writeKeybindings(list []Keybinding) bool {
	km := ps.a.W.Proc.Keys()
	p := ps.KeybindingsPath()
	if p == "" {
		km.file = list
		km.errors = km.apply(list)
		return true
	}
	if km.broken {
		ps.a.Fail(i18n.T("改快捷键失败"), errors.New(i18n.T("keybindings.json 读不了，先在编辑器里改好它")))
		return false
	}
	var b strings.Builder
	b.WriteString("[")
	for i, k := range list {
		if i > 0 {
			b.WriteString(",")
		}
		if k.bad != "" { // 看不懂的条目原样留着
			fmt.Fprintf(&b, "\n  %s", k.bad)
			continue
		}
		cmd, _ := json.Marshal(k.Command)
		key, _ := json.Marshal(k.Key)
		fmt.Fprintf(&b, "\n  {\"command\": %s, \"key\": %s}", cmd, key)
	}
	if len(list) > 0 {
		b.WriteString("\n")
	}
	b.WriteString("]\n")
	if err := writeFileAtomic(p, []byte(b.String())); err != nil {
		ps.a.Fail(i18n.T("改快捷键失败"), err)
		return false
	}
	km.file = list
	km.errors = km.apply(list)
	ps.reloadKeysDoc()
	return true
}

// reloadKeysDoc 让开着 keybindings.json、没改动的标签重读：文件刚被设置页写过。
func (ps PrefsMod) reloadKeysDoc() {
	p := ps.KeybindingsPath()
	for _, d := range ps.a.Ed().AllDocs() {
		if d.Abs == p && !d.Modified() {
			ps.a.Ed().Reload(d)
		}
	}
}

// writeFileAtomic 先建目录再经 files.WriteAtomic 原子落盘（0600），写到一半不会留下半个文件。
func writeFileAtomic(p string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return files.WriteAtomic(p, data, 0o600)
}

// OpenKeybindings 在主窗口里把 keybindings.json 开成标签（没有就先写一个空数组）。
func (ps PrefsMod) OpenKeybindings() {
	p := ps.KeybindingsPath()
	if p == "" {
		return
	}
	if _, err := os.Stat(p); errors.Is(err, fs.ErrNotExist) {
		if err := writeFileAtomic(p, []byte("[]\n")); err != nil {
			ps.a.Fail(i18n.T("打开 keybindings.json 失败"), err)
			return
		}
	}
	ps.a.Ed().OpenPath(p)
}

// KeysOf 是 mods+key 显示的写法（⇧⌘P）；key 为 0 是空串。
func KeysOf(mods ui.Modifiers, key ui.Key) string { return keys.Label(mods, key) }

// ShownKeys 是快捷键表、命令面板里写的键：生效的键，编辑器自带的没改过时是它的默认键（可能是和弦）；没有为空。
func ShownKeys(c *Command) string {
	if k := c.Keys(); k != "" {
		return k
	}
	return c.Hint
}

// KeyGroup 是设置 → 快捷键表的一段（KeyGroups）：标题已经翻译好。
type KeyGroup struct {
	Title    string
	Commands []*Command
}

// KeyGroups 是快捷键表的分段，和 docs/shortcuts.md 一个顺序：全局的按菜单组（菜单栏的顺序，没有组的在"其他"），
// 再是编辑器、Diff、文件树……各个上下文，最后编辑器自带的按分组（"编辑器 · 折叠"）。没有键的命令也在里面（能配一个）。
func KeyGroups() []KeyGroup {
	var gs []KeyGroup
	at := map[string]int{}
	add := func(title string, c *Command) {
		i, ok := at[title]
		if !ok {
			i = len(gs)
			at[title] = i
			gs = append(gs, KeyGroup{Title: title})
		}
		gs[i].Commands = append(gs[i].Commands, c)
	}
	for _, c := range Commands {
		if c.Context == Global && c.Section == "" {
			add(i18n.T(cmp.Or(c.Group, "其他")), c)
		}
	}
	for ctx := Editor; ctx <= HistoryList; ctx++ {
		for _, c := range Commands {
			if c.Context == ctx && c.Section == "" {
				add(i18n.T(ctx.String()), c)
			}
		}
	}
	for _, c := range Commands {
		if c.Section != "" {
			add(i18n.T("编辑器")+" · "+i18n.T(c.Section), c)
		}
	}
	return gs
}

// KeyMatches 是命令 c 对不对得上快捷键的搜索词 q（小写、去掉了首尾空白）：标题（中文原文、译文）、id、
// 键的两种写法（⇧⌘P 和 cmd+shift+p），不分大小写。
func KeyMatches(c *Command, q string) bool {
	if q == "" {
		return true
	}
	cmdKeys := ""
	if mods, key, ok := strokeOf(c); ok {
		cmdKeys = FormatKeys(mods, key)
	}
	for _, s := range []string{c.Title, i18n.English()[c.Title], c.Label(), c.ID, ShownKeys(c), cmdKeys} {
		if s != "" && strings.Contains(strings.ToLower(s), q) {
			return true
		}
	}
	return false
}

// Recording 是是否在录键（设置的快捷键页开着录键卡片）。
func (km *Keymap) Recording() bool { return km.recording }

// Keys 是这个进程的快捷键表（设置的快捷键页读它：默认键、看不懂的条目、改没改过）。
func (ps PrefsMod) Keys() *Keymap { return ps.a.W.Proc.Keys() }

// editorBindings 是文件标签编辑器改过键的编辑器命令（这个进程的快捷键表里的）。
func (ps PrefsMod) editorBindings() []text.Binding { return ps.a.W.Proc.Keys().EditorBindings() }
