package app

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/text"
)

// 组合键各归一条命令，不和编辑器、Diff 自己的和弦撞；第一下不是窗口上哪条命令的键（不然轮不到它）。
func TestChordsUnique(t *testing.T) {
	type chord struct {
		mods, then ui.Modifiers
		key, last  ui.Key
	}
	of := func(b text.Binding) chord { return chord{b.Mods, b.ThenMods, b.Key, b.ThenKey} }
	seen := map[chord]string{}
	for _, b := range text.DefaultBindings() {
		if b.ThenKey != 0 && b.Command != text.ToggleSoftWrap { // mygo 的 ⌘K Z，让给禅模式：软换行有 ⌥Z
			seen[of(b)] = b.Command.String()
		}
	}
	for _, c := range Commands {
		if c.Context == DiffTab && c.Local && c.Hint != "" {
			for _, w := range Commands {
				if hasChord(w) && chordLabel(w.Chord) == c.Hint {
					t.Errorf("%s 和 Diff 的 %s 都是 %s", w.ID, c.ID, c.Hint)
				}
			}
		}
	}
	n := 0
	for _, c := range Commands {
		if c.Chord.Key == 0 {
			continue
		}
		n++
		if was := seen[of(c.Chord)]; was != "" {
			t.Errorf("%s 的 %s 已经是 %s", c.ID, chordLabel(c.Chord), was)
		}
		seen[of(c.Chord)] = c.ID
		if c.Chord.ThenMods == ui.Cmd && slices.Contains([]ui.Key{ui.KeyQ, ui.KeyH, ui.KeyM, ui.KeyX, ui.KeyC, ui.KeyV, ui.KeyA, ui.KeyZ}, c.Chord.ThenKey) {
			t.Errorf("%s 的第二下是系统菜单项的键，按了先做那一项（⌘Q 会退出）", c.ID)
		}
		for _, w := range Commands {
			if windowKey(w) && w.Mods == c.Chord.Mods && w.Key == c.Chord.Key {
				t.Errorf("%s 的第一下是 %s 的键", c.ID, w.ID)
			}
		}
	}
	if n < 6 {
		t.Errorf("只有 %d 条命令有组合键", n)
	}
}

// 键盘不在编辑器里：⌘K 记在窗口上，第二下是窗口命令的做它；接不上的不等了，光一个字母吃掉、带 ⌘ 的照它自己的意思；等久了不算；
// 改过键的命令没有组合键。
func TestWindowChord(t *testing.T) {
	a := Blank()
	zen := func() bool { return a.Win().ZenOn() }
	first := func() {
		t.Helper()
		if !a.PressKey(ui.Cmd, ui.KeyK) || a.Win().Chord().Key != ui.KeyK {
			t.Fatalf("⌘K 没记下：%+v", a.Win().Chord())
		}
	}
	first()
	if !a.PressKey(0, ui.KeyZ) || !zen() || a.Win().Chord().Key != 0 {
		t.Fatalf("⌘K Z：禅模式 %v，还等着 %+v", zen(), a.Win().Chord())
	}
	first()
	if a.PressKey(0, ui.KeyZ); zen() {
		t.Fatal("再按 ⌘K Z 该退出禅模式")
	}
	first()
	if !a.PressKey(0, ui.KeyQ) || a.Win().Chord().Key != 0 {
		t.Error("接不上的字母该吃掉、不再等")
	}
	if a.PressKey(0, ui.KeyZ); zen() {
		t.Error("没按 ⌘K，Z 不该算")
	}
	first()
	side := a.W.Lay.Sidebar
	if a.PressKey(ui.Cmd, ui.KeyB); a.W.Lay.Sidebar == side {
		t.Error("⌘K 之后的 ⌘B 该照它自己的意思")
	}
	first()
	a.Win().ChordTick(time.Now())
	a.Win().ChordTick(time.Now().Add(time.Minute))
	if a.Win().Chord().Key != 0 {
		t.Error("过了一分钟还在等")
	}

	c := Find("view.zen")
	t.Cleanup(func() { keymap().apply(nil) })
	keymap().apply([]Keybinding{{Command: "view.zen", Key: "f6"}})
	if first(); a.PressKey(0, ui.KeyZ) && zen() || c.Keys() != "F6" {
		t.Errorf("改成 F6 以后 ⌘K Z 还在：%v，键 %s", zen(), c.Keys())
	}
	keymap().apply([]Keybinding{{Command: "file.closeAll", Key: ""}})
	if got := ShownKeys(Find("file.closeAll")); got != "" {
		t.Errorf("去掉了键的关闭全部还写着 %q", got)
	}
	keymap().apply(nil)
	if got := ShownKeys(Find("file.closeAll")); got != "⌘K ⌘W" {
		t.Errorf("关闭全部写着 %q", got)
	}
}

// ⌃`：没有终端时开一个；底栏收着、停在别的页、键盘在别处都是把键盘给终端；键盘已经在里面才收起。编辑器区的终端里按是去底栏的。
func TestToggleTerm(t *testing.T) {
	a := Blank()
	r := repo.New("/x/term")
	a.Ws.Repos = []*Repo{r}
	press := func(when string, shown bool) {
		t.Helper()
		a.Win().DropFocus(FocusTerminal)
		if !a.PressKey(ui.Ctrl, ui.KeyBackquote) || a.Term().TermShown() != shown || a.Win().WantsFocus(FocusTerminal) != shown {
			t.Errorf("%s：终端露着 %v、要键盘 %v，都该是 %v", when, a.Term().TermShown(), a.Win().WantsFocus(FocusTerminal), shown)
		}
	}
	a.W.Lay.BottomBar = false
	press("底栏收着，没有终端", true)
	if len(TermsOf(r).Tabs) != 1 {
		t.Fatalf("%d 个终端标签", len(TermsOf(r).Tabs))
	}
	press("开着，键盘在编辑器里", true)
	a.Ws.Term.focused = true
	press("键盘在终端里", false)
	a.Ws.Term.focused = false
	press("收着", true)
	a.W.BottomTab = BottomOutput
	press("停在输出", true)
	a.Ws.Term.focused, a.Ws.Term.edTab = true, &TermTab{}
	press("键盘在编辑器区的终端里", true)
	if len(TermsOf(r).Tabs) != 1 {
		t.Errorf("多开了终端：%d 个标签", len(TermsOf(r).Tabs))
	}
}

// ⇧⌘U 打开输出，再按收起；停在终端时是翻过去。
func TestToggleOutput(t *testing.T) {
	a := Blank()
	a.W.Lay.BottomBar, a.W.BottomTab = true, BottomTerminal
	for i, want := range []bool{true, false, true} {
		if a.PressKey(ui.Cmd|ui.Shift, ui.KeyU); a.Win().OutputShown() != want {
			t.Errorf("第 %d 次 ⇧⌘U：输出露着 %v", i+1, !want)
		}
	}
}

// 键盘在终端里：⌥⌘→ / ⌥⌘← 在拆开的格子之间走，到头绕回；只有一格时切终端标签。
func TestStepPane(t *testing.T) {
	a := Blank()
	r := repo.New("/x/term")
	a.Ws.Repos = []*Repo{r}
	a.Ws.Editor.Docs = []*docs.Doc{}
	tab := a.Term().CurTermTab(r)
	a.Ws.Term.focused = true
	a.Term().SplitTerm(true)
	a.Term().SplitTerm(false)
	all := tab.Root.Leaves()
	at := func() int {
		for i, p := range all {
			if p == tab.Active {
				return i
			}
		}
		return -1
	}
	if len(all) != 3 || at() != 2 {
		t.Fatalf("%d 格，在第 %d 格", len(all), at())
	}
	for i, k := range []struct {
		key  ui.Key
		want int
	}{{ui.KeyRight, 0}, {ui.KeyRight, 1}, {ui.KeyLeft, 0}, {ui.KeyLeft, 2}, {ui.KeyUp, 1}, {ui.KeyDown, 2}} {
		if !a.RunKey(ui.Cmd|ui.Alt, k.key) || at() != k.want {
			t.Errorf("第 %d 下到了第 %d 格，应为 %d", i+1, at(), k.want)
		}
	}
	a.Term().NewTerminal(r, "")
	if a.RunKey(ui.Cmd|ui.Alt, ui.KeyRight); a.Term().CurTermTab(r) != tab {
		t.Error("只有一格时 ⌥⌘→ 该切标签")
	}
}
