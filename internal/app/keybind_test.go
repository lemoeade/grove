package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/testutil"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/text"
)

// resetKeys 让测试结束时命令表回到默认键（命令表是整个进程的）。
func resetKeys(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		k := keymap()
		k.file, k.errors, k.broken = nil, nil, false
		keymap().apply(nil)
	})
}

func mustFind(t *testing.T, id string) *Command {
	t.Helper()
	c := Find(id)
	if c == nil {
		t.Fatalf("没有命令 %s", id)
	}
	return c
}

// 快捷键的写法：cmd+shift+p、⇧⌘P、Command+Shift+P 都行，大小写随意；写回去是规范写法，读回来一样。
func TestKeyParse(t *testing.T) {
	for _, tc := range []struct {
		in   string
		mods ui.Modifiers
		key  ui.Key
	}{
		{"cmd+shift+p", ui.Super | ui.Shift, ui.KeyP},
		{"⇧⌘P", ui.Super | ui.Shift, ui.KeyP},
		{" Command+Shift+P ", ui.Super | ui.Shift, ui.KeyP},
		{"⌘+⇧+p", ui.Super | ui.Shift, ui.KeyP},
		{"ctrl+alt+F12", ui.Ctrl | ui.Alt, ui.KeyF12},
		{"option+opt+⌃+1", ui.Alt | ui.Ctrl, ui.Key1},
		{"cmd+,", ui.Super, ui.KeyComma},
		{"cmd+bracketleft", ui.Super, ui.KeyBracketLeft},
		{"esc", 0, ui.KeyEscape},
		{"shift+enter", ui.Shift, ui.KeyEnter},
		{"", 0, 0},
	} {
		mods, key, err := ParseKeys(tc.in)
		if err != nil || mods != tc.mods || key != tc.key {
			t.Errorf("ParseKeys(%q) = %v %v %v，应是 %v %v", tc.in, mods, key, err, tc.mods, tc.key)
		}
	}
	for _, bad := range []string{"cmd+", "cmd+shift", "⌘", "hyper+p", "f13", "f01", "cmd+pp", "p+cmd", "cmd+p+q"} {
		if _, _, err := ParseKeys(bad); err == nil {
			t.Errorf("ParseKeys(%q) 该报错", bad)
		}
	}

	if s := FormatKeys(ui.Shift|ui.Super|ui.Alt|ui.Ctrl, ui.KeyP); s != "cmd+ctrl+alt+shift+p" {
		t.Errorf("FormatKeys = %q", s)
	}
	if s := FormatKeys(ui.Super, 0); s != "" {
		t.Errorf("没有键该是空串：%q", s)
	}
	n := 0
	for k := range ui.Key(1024) {
		if !Recordable(k) {
			continue
		}
		n++
		for _, m := range []ui.Modifiers{0, ui.Super, ui.Ctrl | ui.Shift, ui.Super | ui.Alt | ui.Shift} {
			s := FormatKeys(m, k)
			if m2, k2, err := ParseKeys(s); err != nil || m2 != m || k2 != k {
				t.Errorf("%q 读回来是 %v %v %v，应是 %v %v", s, m2, k2, err, m, k)
			}
		}
	}
	if n != 26+10+12+26 { // 字母、数字、F1–F12、有名字的（↩ ⇥ ← / ……）
		t.Errorf("能录的键有 %d 个", n)
	}
	if Recordable(ui.KeyUnknown) {
		t.Error("认不出的键不该能录")
	}
	if s := KeysOf(ui.Super|ui.Shift, ui.KeyP); s != "⇧⌘P" {
		t.Errorf("KeysOf = %q", s)
	}
}

// 盖上去的键：同域同键后来的赢、被顶掉的没有键并记下是谁；不同域（文件树、终端）不算冲突；
// 键写空是去掉；看不懂的条目报出来、其余照常；重新 apply 从默认起算。
func TestKeybindingsApply(t *testing.T) {
	resetKeys(t)
	keymap().apply(nil)
	pal, closeTab, push := mustFind(t, "palette.commands"), mustFind(t, "file.close"), mustFind(t, "git.push")
	treeCopy, termClose := mustFind(t, "tree.copy"), mustFind(t, "term.closePane")
	rev := keymap().rev

	if c := KeyConflict(pal, ui.Super, ui.KeyW); c != closeTab {
		t.Errorf("⌘W 该和 file.close 冲突：%v", c)
	}
	if c := KeyConflict(pal, ui.Super, ui.KeyC); c != nil && c.Context == FileTree {
		t.Errorf("文件树的 ⌘C 不该算冲突：%s", c.ID)
	}

	errs := keymap().apply([]Keybinding{
		{Command: "palette.commands", Key: "cmd+w"},
		{Command: "nope.command", Key: "cmd+1"},
		{Command: "git.push", Key: "hyper+x"},
		{Command: "file.quickOpen", Key: ""},
		{Command: "git.push", Key: "cmd+shift+f9"},
		{Command: "git.fetch", Key: "cmd+shift+f9"},
	})
	if len(errs) != 2 || !strings.Contains(errs[0], "nope.command") || !strings.Contains(errs[1], "hyper+x") {
		t.Errorf("看不懂的条目：%q", errs)
	}
	if keymap().rev != rev+1 {
		t.Errorf("apply 一次 keymap().rev 该加一：%d → %d", rev, keymap().rev)
	}
	if pal.Mods != ui.Super || pal.Key != ui.KeyW || !pal.Custom || pal.Shadowed != "" {
		t.Errorf("palette.commands：%v %v custom=%v", pal.Mods, pal.Key, pal.Custom)
	}
	if closeTab.Key != 0 || closeTab.Shadowed != "palette.commands" || closeTab.Custom {
		t.Errorf("file.close 该被顶掉：%v %q", closeTab.Key, closeTab.Shadowed)
	}
	if termClose.Key != ui.KeyW || termClose.Shadowed != "" {
		t.Errorf("终端的 ⌘W 不是一个域，不该动：%v %q", termClose.Key, termClose.Shadowed)
	}
	if q := mustFind(t, "file.quickOpen"); q.Key != 0 || !q.Custom || q.Shadowed != "" {
		t.Errorf("键写空该去掉：%v custom=%v", q.Key, q.Custom)
	}
	fetch := mustFind(t, "git.fetch")
	if fetch.Key != ui.KeyF9 || push.Key != 0 || push.Shadowed != "git.fetch" || !push.Custom {
		t.Errorf("同一个键两条，后写的赢：fetch %v，push %v %q", fetch.Key, push.Key, push.Shadowed)
	}
	if keymap().DefaultKeys(pal) != "⇧⌘P" || keymap().DefaultKeys(closeTab) != "⌘W" {
		t.Errorf("默认键：%q %q", keymap().DefaultKeys(pal), keymap().DefaultKeys(closeTab))
	}
	if m, k, ok := KeyOf("palette.commands"); !ok || m != ui.Super || k != ui.KeyW {
		t.Errorf("KeyOf：%v %v %v", m, k, ok)
	}
	if _, _, ok := KeyOf("file.close"); ok {
		t.Error("被顶掉的命令 KeyOf 该没有键")
	}

	// 全局的键和文件树的 ⌘C 不在一个域
	keymap().apply([]Keybinding{{Command: "git.push", Key: "cmd+c"}})
	if treeCopy.Key != ui.KeyC || treeCopy.Shadowed != "" {
		t.Errorf("文件树的 ⌘C 不该被全局的顶掉：%v %q", treeCopy.Key, treeCopy.Shadowed)
	}

	// 同一条命令写了几次，靠后的算
	keymap().apply([]Keybinding{{Command: "git.push", Key: "cmd+shift+f7"}, {Command: "git.push", Key: "cmd+shift+f8"}})
	if push.Key != ui.KeyF8 {
		t.Errorf("同一条命令靠后的算：%v", push.Key)
	}

	keymap().apply(nil)
	if pal.Key != ui.KeyP || pal.Mods != ui.Super|ui.Shift || pal.Custom || closeTab.Key != ui.KeyW || closeTab.Shadowed != "" {
		t.Errorf("重新 apply 该回到默认：%v %v / %v %q", pal.Mods, pal.Key, closeTab.Key, closeTab.Shadowed)
	}
}

// keybindings.json：注释和多余的逗号能读；写回去是一条一行的普通 JSON，和默认一样的删掉、去掉写空键；
// 读不了的文件不写；重置全部先问；写的时候不留临时文件；在编辑器里保存了它就重读。
func TestKeybindingsFile(t *testing.T) {
	resetKeys(t)
	a, _ := newTestApp(t, t.TempDir())
	p := a.Prefs().KeybindingsPath()
	if p != filepath.Join(a.W.StateDir, "keybindings.json") {
		t.Fatalf("KeybindingsPath = %q", p)
	}
	read := func() string {
		t.Helper()
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pal, push := mustFind(t, "palette.commands"), mustFind(t, "git.push")

	a.Prefs().LoadKeybindings() // 没有文件：全默认
	if len(keymap().Errors()) != 0 || keymap().Customized() || pal.Key != ui.KeyP {
		t.Fatalf("没有文件该是全默认：%q", keymap().Errors())
	}

	write("// 我的快捷键\n[\n  {\"command\": \"palette.commands\", \"key\": \"cmd+shift+f6\"}, /* 面板 */\n  {\"command\": \"nope\", \"key\": \"cmd+1\"},\n]\n")
	a.Prefs().LoadKeybindings()
	if pal.Key != ui.KeyF6 || len(keymap().Errors()) != 1 || !keymap().Customized() {
		t.Fatalf("带注释的文件：%v，看不懂的 %q", pal.Key, keymap().Errors())
	}
	// 并进别的命令的旧名字（“终端”菜单里的分屏）当成现在的那条
	split := mustFind(t, "term.splitRight")
	if keys, err := parseKeybindings([]byte(`[{"command": "term.splitH", "key": "ctrl+cmd+d"}]`)); err != nil || len(keys) != 1 || Find(keys[0].Command) != split {
		t.Errorf("旧的命令名：%v %v", keys, err)
	}
	for old, id := range oldIDs {
		if Find(old) != nil || Find(id) == nil {
			t.Errorf("oldIDs：%s → %s", old, id)
		}
	}
	if s := keymap().errorsToast(1); !strings.Contains(s, "1") {
		t.Errorf("提示：%q", s)
	}

	// 改一条：看不懂的条目原样留着，新的接在后面
	a.Prefs().SetKeybinding(push, ui.Super|ui.Shift, ui.KeyF5)
	want := "[\n  {\"command\": \"palette.commands\", \"key\": \"cmd+shift+f6\"},\n  {\"command\": \"nope\", \"key\": \"cmd+1\"},\n  {\"command\": \"git.push\", \"key\": \"cmd+shift+f5\"}\n]\n"
	if got := read(); got != want {
		t.Errorf("写回的文件：\n%s\n应是：\n%s", got, want)
	}
	if push.Key != ui.KeyF5 || !push.Custom {
		t.Errorf("写了要马上生效：%v", push.Key)
	}
	// 和默认一样：删掉那条；去掉键：写空
	a.Prefs().SetKeybinding(pal, ui.Super|ui.Shift, ui.KeyP)
	a.Prefs().SetKeybinding(push, 0, 0)
	want = "[\n  {\"command\": \"nope\", \"key\": \"cmd+1\"},\n  {\"command\": \"git.push\", \"key\": \"\"}\n]\n"
	if got := read(); got != want {
		t.Errorf("改回默认、去掉键以后：\n%s", got)
	}
	if pal.Custom || pal.Key != ui.KeyP || push.Key != 0 || !push.Custom {
		t.Errorf("palette %v custom=%v，push %v", pal.Key, pal.Custom, push.Key)
	}
	a.Prefs().ResetKeybinding(push)
	if got := read(); got != "[\n  {\"command\": \"nope\", \"key\": \"cmd+1\"}\n]\n" || push.Custom || push.Key == 0 {
		t.Errorf("重置一条：\n%s", got)
	}

	// 重置全部：先问，确定了写成空数组
	a.Prefs().ResetAllKeybindings()
	if a.Win().Confirming() == nil {
		t.Fatal("重置全部该先问")
	}
	if strings.Contains(read(), "[]") {
		t.Fatal("没确定就写了")
	}
	a.Win().Accept()
	if got := read(); got != "[]\n" || keymap().Customized() || len(keymap().Errors()) != 0 {
		t.Errorf("重置全部以后：%q", got)
	}
	if a.Ws.saying.Text != "快捷键都回到默认了" || a.Ws.saying.Action != "撤销" {
		t.Errorf("重置全部以后说的：%+v", a.Ws.saying)
	}
	a.Win().Cancel()
	a.Prefs().ResetAllKeybindings()
	if a.Win().Confirming() != nil {
		t.Error("没有自定义时重置全部不该问")
	}

	// 读不了的文件：全默认，设置页不往里写
	write("{\"command\": ")
	a.Prefs().LoadKeybindings()
	if !keymap().broken || len(keymap().Errors()) != 1 || pal.Key != ui.KeyP {
		t.Fatalf("读不了的文件：broken=%v %q", keymap().broken, keymap().Errors())
	}
	a.Prefs().SetKeybinding(push, ui.Super|ui.Shift, ui.KeyF5)
	if got := read(); got != "{\"command\": " || a.Win().Alerting() == nil || push.Key == ui.KeyF5 {
		t.Errorf("读不了的文件不该写：%q alert=%v", got, a.Win().Alerting() != nil)
	}
	a.Win().Dismiss(a.Win().Alerting())

	// 在编辑器里保存了它：重读，有看不懂的说一声；别的文件不管
	write("[{\"command\": \"git.push\", \"key\": \"cmd+shift+f4\"}, {\"command\": \"x\", \"key\": \"y\"}]")
	a.Ws.saying = Saying{}
	a.Prefs().keybindingsSaved(&docs.Doc{Document: &docs.Document{Abs: filepath.Join(a.W.StateDir, "other.json")}})
	if push.Key == ui.KeyF4 {
		t.Fatal("别的文件保存了不该重读")
	}
	a.Prefs().keybindingsSaved(&docs.Doc{Document: &docs.Document{Abs: p}})
	if push.Key != ui.KeyF4 || keymap().broken || a.Ws.saying.Text == "" {
		t.Errorf("保存了 keybindings.json 该重读：%v toast=%q", push.Key, a.Ws.saying.Text)
	}

	es, _ := os.ReadDir(a.W.StateDir)
	for _, e := range es {
		if strings.HasPrefix(e.Name(), ".keybindings.json.") {
			t.Errorf("留下了临时文件 %s", e.Name())
		}
	}

	// 没有文件时“打开 keybindings.json”先写一个空数组
	os.Remove(p)
	a.Prefs().OpenKeybindings()
	if got := read(); got != "[]\n" {
		t.Errorf("新建的 keybindings.json：%q", got)
	}
}

// 数组里一条类型不对（"key": 1）：只是那一条看不懂，别的照用；改别的键时它原样留着，重置全部照样能清掉。
func TestKeybindingsBadEntry(t *testing.T) {
	resetKeys(t)
	a, _ := newTestApp(t, t.TempDir())
	p := a.Prefs().KeybindingsPath()
	read := func() string {
		t.Helper()
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	pal, push := mustFind(t, "palette.commands"), mustFind(t, "git.push")
	if err := os.WriteFile(p, []byte("// 注释\n[\n  {\"command\": \"git.push\", \"key\": 1},\n  {\"command\": \"palette.commands\", \"key\": \"cmd+shift+f6\"},\n]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.Prefs().LoadKeybindings()
	if keymap().broken || pal.Key != ui.KeyF6 || len(keymap().Errors()) != 1 || !keymap().Customized() {
		t.Fatalf("一条坏的不该拖累整个文件：broken=%v palette=%v %q", keymap().broken, pal.Key, keymap().Errors())
	}
	if e := keymap().Errors()[0]; !strings.Contains(e, "1") || !strings.Contains(e, `"key":1`) {
		t.Errorf("提示该说是哪一条、原文：%q", e)
	}

	a.Prefs().SetKeybinding(push, ui.Super|ui.Shift, ui.KeyF5)
	want := "[\n  {\"command\":\"git.push\",\"key\":1},\n  {\"command\": \"palette.commands\", \"key\": \"cmd+shift+f6\"},\n  {\"command\": \"git.push\", \"key\": \"cmd+shift+f5\"}\n]\n"
	if got := read(); got != want {
		t.Errorf("写回的文件：\n%s\n应是：\n%s", got, want)
	}
	if push.Key != ui.KeyF5 || len(keymap().Errors()) != 1 {
		t.Errorf("push %v，看不懂的 %q", push.Key, keymap().Errors())
	}

	a.Prefs().ResetAllKeybindings()
	if a.Win().Confirming() == nil {
		t.Fatal("重置全部该先问")
	}
	a.Win().Accept()
	if got := read(); got != "[]\n" || keymap().Customized() || len(keymap().Errors()) != 0 || pal.Key != ui.KeyP {
		t.Errorf("重置全部以后：%q", got)
	}

	// 撤销：原来的文件一个字不差地回来，马上生效；重置之后又改过的不撤销
	undo := a.Ws.saying
	undo.Run()
	if got := read(); got != want || pal.Key != ui.KeyF6 || push.Key != ui.KeyF5 {
		t.Errorf("撤销重置：%q palette=%v push=%v", got, pal.Key, push.Key)
	}
	a.Prefs().ResetAllKeybindings()
	a.Win().Accept()
	undo = a.Ws.saying
	a.Prefs().SetKeybinding(push, ui.Super|ui.Shift, ui.KeyF9)
	kept := read()
	undo.Run()
	if got := read(); got != kept || push.Key != ui.KeyF9 || a.Ws.saying.Text != "快捷键之后又改过了，没有撤销" {
		t.Errorf("又改过了还撤销：%q push=%v %q", got, push.Key, a.Ws.saying.Text)
	}
}

// 启动之后在别的编辑器里改过文件：设置页再改一条、重置一条，那边加的留着（也马上生效）；那边改坏了的不往里写。
func TestKeybindingsEditedElsewhere(t *testing.T) {
	resetKeys(t)
	a, _ := newTestApp(t, t.TempDir())
	p := a.Prefs().KeybindingsPath()
	pal, push := mustFind(t, "palette.commands"), mustFind(t, "git.push")
	a.Prefs().LoadKeybindings()
	const theirs = "{\"command\": \"palette.commands\", \"key\": \"cmd+shift+f6\"}"
	if err := os.WriteFile(p, []byte("[\n  "+theirs+"\n]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.Prefs().SetKeybinding(push, ui.Super|ui.Shift, ui.KeyF5)
	if got := testutil.ReadFile(t, p); !strings.Contains(got, theirs) || !strings.Contains(got, "git.push") || pal.Key != ui.KeyF6 || push.Key != ui.KeyF5 {
		t.Errorf("别处加的盖掉了（palette %v，push %v）：\n%s", pal.Key, push.Key, got)
	}
	a.Prefs().ResetKeybinding(push)
	if got := testutil.ReadFile(t, p); got != "[\n  "+theirs+"\n]\n" {
		t.Errorf("重置一条以后：\n%s", got)
	}
	const broken = "[\n  " + theirs + "\n"
	if err := os.WriteFile(p, []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	a.Prefs().SetKeybinding(push, ui.Super|ui.Shift, ui.KeyF5)
	if got := testutil.ReadFile(t, p); got != broken || a.Win().Alerting() == nil {
		t.Errorf("别处改坏了的不该写：%q", got)
	}
}

// 编辑器自带的命令：改了键，新键交给编辑器、mygo 的旧默认键拿走；窗口上的命令占了编辑器的默认键，
// 编辑器让出来、那条编辑器命令没有键；Diff 的 J / K 跟着 diff.nextHunk / prevHunk。
func TestEditorBindingsOverride(t *testing.T) {
	resetKeys(t)
	a := Blank() // 没有状态目录：SetKeybinding 只改内存里的
	keymap().apply(nil)
	tc, sn := mustFind(t, "editor.toggleComment"), mustFind(t, "editor.selectNext")
	has := func(bs []text.Binding, b text.Binding) bool { return slices.Contains(bs, b) }

	// 没改过键：只把归菜单栏的那几个让出来（菜单项灰着时不写键，按键先到编辑器），没有别的
	defaults := keymap().EditorBindings()
	if tc.Key != 0 || tc.Hint != "⌘/" || ShownKeys(tc) != "⌘/" || len(defaults) == 0 {
		t.Fatalf("默认：key %v hint %q，EditorBindings %v", tc.Key, tc.Hint, defaults)
	}
	taken := menuTaken(Commands)
	for _, b := range defaults {
		if b.Command != text.NoCommand || b.ThenKey != 0 || !taken(b.Mods, b.Key) {
			t.Errorf("默认的 EditorBindings 里多了 %v", b)
		}
	}
	for _, b := range text.DefaultBindings() {
		if taken(b.Mods, b.Key) && !has(defaults, text.Binding{Mods: b.Mods, Key: b.Key}) {
			t.Errorf("归菜单栏的 %v 还在编辑器手里", b)
		}
	}
	if m, k, ok := strokeOf(tc); !ok || m != ui.Super || k != ui.KeySlash {
		t.Errorf("编辑器命令占着它显示的默认键：%v %v %v", m, k, ok)
	}
	ds := keymap().DiffBindings()
	if len(ds) < 2 || ds[0] != (text.Binding{Key: ui.KeyJ, Command: text.NextHunk}) || ds[1] != (text.Binding{Key: ui.KeyK, Command: text.PreviousHunk}) {
		t.Errorf("Diff 默认是 J / K：%v", ds)
	}

	a.Prefs().SetKeybinding(tc, ui.Super|ui.Shift, ui.Key7)
	bs := keymap().EditorBindings()
	if tc.Key != ui.Key7 || tc.Hint != "" || ShownKeys(tc) != "⇧⌘7" ||
		!has(bs, text.Binding{Mods: ui.Super | ui.Shift, Key: ui.Key7, Command: text.ToggleComment}) ||
		!has(bs, text.Binding{Mods: ui.Super, Key: ui.KeySlash}) {
		t.Errorf("改了切换行注释：key %v hint %q，EditorBindings %v", tc.Key, tc.Hint, bs)
	}
	if !has(keymap().DiffBindings(), text.Binding{Mods: ui.Super | ui.Shift, Key: ui.Key7, Command: text.ToggleComment}) {
		t.Error("Diff 里也该用改过的键")
	}
	if KeyMatches(tc, "cmd+/") || !KeyMatches(tc, "⇧⌘7") || !KeyMatches(tc, "toggle comment") && !KeyMatches(tc, "togglecomment") {
		t.Errorf("搜索按现在的键：%q", ShownKeys(tc))
	}
	// 改回默认键：删掉那条
	a.Prefs().SetKeybinding(tc, ui.Super, ui.KeySlash)
	if tc.Custom || tc.Hint != "⌘/" || len(keymap().file) != 0 || !slices.Equal(keymap().EditorBindings(), defaults) {
		t.Errorf("改回 ⌘/：custom=%v hint %q file %v", tc.Custom, tc.Hint, keymap().file)
	}

	// 全局命令拿了 ⌘D：加选下一个让出来，编辑器不再接 ⌘D
	a.Prefs().SetKeybinding(mustFind(t, "git.push"), ui.Super, ui.KeyD)
	if sn.Hint != "" || sn.Shadowed != "git.push" || ShownKeys(sn) != "" || !has(keymap().EditorBindings(), text.Binding{Mods: ui.Super, Key: ui.KeyD}) {
		t.Errorf("加选下一个：hint %q shadowed %q，EditorBindings %v", sn.Hint, sn.Shadowed, keymap().EditorBindings())
	}
	if c := KeyConflict(mustFind(t, "git.fetch"), ui.Super, ui.KeyD); c == nil || c.ID != "git.push" {
		t.Errorf("⌘D 现在是 git.push 的：%v", c)
	}

	// 跳改动换成 N / P
	keymap().apply([]Keybinding{{Command: "diff.nextHunk", Key: "n"}, {Command: "diff.prevHunk", Key: "p"}})
	ds = keymap().DiffBindings()
	if len(ds) < 2 || ds[0] != (text.Binding{Key: ui.KeyN, Command: text.NextHunk}) || ds[1] != (text.Binding{Key: ui.KeyP, Command: text.PreviousHunk}) {
		t.Errorf("Diff 跳改动换成 N / P：%v", ds)
	}

	// 暂存当前改动换成 S：⌘K ⌥⌘S 拿走，编辑器里不受影响
	stage := mustFind(t, "diff.stageLines")
	keymap().apply(nil)
	if ShownKeys(stage) != "⌘K ⌥⌘S" {
		t.Errorf("暂存当前改动默认是 %q", ShownKeys(stage))
	}
	keymap().apply([]Keybinding{{Command: "diff.stageLines", Key: "s"}})
	var k text.Keymap
	if got := k.Lookup(0, ui.KeyS, keymap().DiffBindings(), false); got != text.StageChange || ShownKeys(stage) != "S" {
		t.Errorf("换成 S 以后：%v，写着 %q", got, ShownKeys(stage))
	}
	k.Lookup(ui.Super, ui.KeyK, keymap().DiffBindings(), false)
	if got := k.Lookup(ui.Super|ui.Alt, ui.KeyS, keymap().DiffBindings(), false); got == text.StageChange {
		t.Error("换了键，⌘K ⌥⌘S 还暂存")
	}
	if got := k.Lookup(0, ui.KeyS, keymap().EditorBindings(), true); got == text.StageChange {
		t.Error("在编辑器里打 s 成了暂存")
	}
}

// 快捷键表的分段：每条命令在且只在一段；全局的按菜单组在前，编辑器自带的分组在最后。
func TestKeyGroups(t *testing.T) {
	gs := KeyGroups()
	seen := map[*Command]int{}
	for _, g := range gs {
		if g.Title == "" || len(g.Commands) == 0 {
			t.Errorf("空的一段：%+v", g)
		}
		for _, c := range g.Commands {
			seen[c]++
		}
	}
	for _, c := range Commands {
		if seen[c] != 1 {
			t.Errorf("%s 在 %d 段里", c.ID, seen[c])
		}
	}
	if gs[0].Title != "文件" || !strings.HasPrefix(gs[len(gs)-1].Title, "编辑器 · ") {
		t.Errorf("分段顺序：第一段 %q，最后一段 %q", gs[0].Title, gs[len(gs)-1].Title)
	}
	pal := mustFind(t, "palette.commands")
	for _, q := range []string{"命令面板", "palette.commands", "⇧⌘p", "cmd+shift+p", "command palette"} {
		if !KeyMatches(pal, q) {
			t.Errorf("%q 该搜得到命令面板", q)
		}
	}
	if KeyMatches(pal, "cmd+k") {
		t.Error("cmd+k 不该搜到命令面板")
	}
}

// 菜单栏跟着改过的键：改了的换成新键、被顶掉的不带键；录键时整个菜单栏不带键；改一次、开始录键菜单的签名都变（重建）。
func TestMenuFollowsKeys(t *testing.T) {
	resetKeys(t)
	t.Cleanup(func() { keymap().recording = false })
	keymap().apply(nil)
	a := Blank()
	a.Ws.Repos = []*Repo{repo.New("/x/alpha")}
	var find func(items []*mygo.MenuItem, id string) *mygo.MenuItem
	find = func(items []*mygo.MenuItem, id string) *mygo.MenuItem {
		for _, it := range items {
			if it == nil {
				continue
			}
			if it.ID == id {
				return it
			}
			if x := find(it.Submenu, id); x != nil {
				return x
			}
		}
		return nil
	}
	accel := func(id string) string {
		t.Helper()
		it := find(a.BuildMenu().Items(), id)
		if it == nil {
			t.Fatalf("菜单栏里没有 %s", id)
		}
		return it.Accelerator
	}
	if accel("palette.commands") != "Cmd+Shift+P" || accel("git.refresh") != "Cmd+R" {
		t.Fatalf("默认：%q %q", accel("palette.commands"), accel("git.refresh"))
	}
	sig := a.menuSignature()
	keymap().apply([]Keybinding{{Command: "palette.commands", Key: "cmd+r"}})
	if accel("palette.commands") != "Cmd+R" || accel("git.refresh") != "" {
		t.Errorf("改了以后：%q %q", accel("palette.commands"), accel("git.refresh"))
	}
	if a.menuSignature() == sig {
		t.Error("改了快捷键菜单的签名该变")
	}
	sig = a.menuSignature()
	a.Prefs().SetKeyRecording(true)
	if accel("palette.commands") != "" || accel("app.settings") != "" || a.menuSignature() == sig {
		t.Errorf("录键时菜单栏不该带键：%q %q", accel("palette.commands"), accel("app.settings"))
	}
	a.Prefs().SetKeyRecording(false)
	if accel("app.settings") != "Cmd+," {
		t.Errorf("录完键回来：%q", accel("app.settings"))
	}
}

// keymap 是测试里用的进程快捷键表。
func keymap() *Keymap { return System.Keys() }
