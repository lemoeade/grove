package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

const gedFileSrc = "package demo\n\nfunc foobar() int {\n\tif true {\n\t\treturn 1\n\t}\n\treturn 2\n}\n\nfunc g() {\n\tfoobar()\n}\n"

// openGedFile 在临时仓库里开 demo.go，等到 ged 的编辑器画好。
func openGedFile(t *testing.T) (*app.App, *uitest.Tester, *docs.Doc, string, func(string, func() bool)) {
	t.Helper()
	keepCopy, keepRead := app.System.CopyText, app.System.ReadClipboard
	clip := ""
	app.System.CopyText = func(s string) { clip = s }
	app.System.ReadClipboard = func() string { return clip }
	t.Cleanup(func() { app.System.CopyText, app.System.ReadClipboard = keepCopy, keepRead })
	repo := testutil.NewRepo(t, "gedfile")
	repo.Write("demo.go", gedFileSrc)
	repo.Commit("初始提交")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), t.TempDir())
	r := uitest.Repos(a)[0]
	d := a.Ed().OpenFile(r, "demo.go", true)
	wait("ged 的编辑器", func() bool { tt.Frame(); return uitest.Ready(d) && d.UsingEd() && edViewOf(d).ed.Bounds().H > 0 })
	a.Win().RequestFocus(app.FocusEditor)
	wait("键盘给编辑器", func() bool { tt.Frame(); return edViewOf(d).ed.Focused() })
	return a, tt, d, filepath.Join(repo.Root, "demo.go"), wait
}

// 小地图默认不画，设置里打开后当场就有：不画时点在编辑器最右边（滚动条左边）是正文，光标过去；画着时那 100pt 归小地图，光标不动。
func TestGedFileMinimapOff(t *testing.T) {
	a, tt, d, _, _ := openGedFile(t)
	g := edViewOf(d).ed
	box, lh := g.Bounds(), g.RowHeight()
	click := func(line int) int { // 点第 line 行（从 0 数）的最右边，给出光标在哪一行
		t.Helper()
		tt.ClickAt(box.X+box.W-40, box.Y+(float32(line)+0.5)*lh-g.ScrollY)
		tt.Frame()
		l, _, ok := g.Caret()
		if !ok {
			t.Fatal("编辑器没有光标")
		}
		return l
	}
	if l := click(2); l != 2 {
		t.Fatalf("默认不该有小地图：点第 3 行最右边，光标在第 %d 行", l+1)
	}
	workspace.Toggle("minimap").Set(uitest.Settings(a), true)
	tt.Frame()
	if l := click(6); l != 2 {
		t.Errorf("打开了小地图：点在它上面，光标却到了第 %d 行", l+1)
	}
	workspace.Toggle("minimap").Set(uitest.Settings(a), false)
	tt.Frame()
	if l := click(6); l != 6 {
		t.Errorf("又关掉了：点第 7 行最右边，光标在第 %d 行", l+1)
	}
}

// 文件标签用 ged 画：点了放光标（模型跟着），打字进缓冲区，App 挪光标 ged 跟着，保存写盘，看得见的行、
// 查找条、折叠命令都走 ged。
func TestGedFileEdit(t *testing.T) {
	a, tt, d, path, _ := openGedFile(t)
	g := edViewOf(d).ed
	line := func(i int) string { return strings.Split(uitest.Text(d), "\n")[i] }
	box, lh := g.Bounds(), g.RowHeight()
	tt.ClickAt(g.LineX(1)+1, box.Y+2.5*lh-g.ScrollY)
	tt.Frame()
	if l, o, ok := g.Caret(); !ok || l != 2 || o != 0 {
		t.Fatalf("点了第 3 行行首，ged 的光标在 %d:%d（%v）", l, o, ok)
	}
	if want := len("package demo\n\n"); uitest.Cursor(d) != want {
		t.Fatalf("模型的光标 %d，应跟到 %d", uitest.Cursor(d), want)
	}
	tt.Type("x")
	tt.Frame()
	if line(2) != "xfunc foobar() int {" {
		t.Fatalf("打了 x：%q", line(2))
	}
	if want := len("package demo\n\nx"); uitest.Cursor(d) != want {
		t.Fatalf("打字后模型的光标 %d，应是 %d", uitest.Cursor(d), want)
	}

	d.GoTo(text.Pos{Line: 6, Col: 1}) // App 挪光标（跳到符号、搜索结果那样）
	tt.Frame()
	if l, o, _ := g.Caret(); l != 6 || o != 1 {
		t.Fatalf("GoTo 后 ged 的光标在 %d:%d", l, o)
	}
	if first, last := d.VisibleLines(); last <= first {
		t.Errorf("看得见的行 %d–%d：该问 ged 的", first, last)
	}

	a.Ed().Save(d)
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), "xfunc foobar") {
		t.Fatalf("保存后磁盘上是 %q", b)
	}

	a.Exec("edit.find")
	tt.Frame()
	if !g.Find.Open {
		t.Error("⌘F 没开 ged 的查找条")
	}
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	if g.Find.Open {
		t.Error("Esc 没关查找条")
	}

	if !d.Run(text.FoldAll) {
		t.Fatal("全部折叠没做")
	}
	tt.Frame()
	if f := g.Folded(); len(f) == 0 {
		t.Error("全部折叠后没有折起来的行")
	}
	d.Run(text.UnfoldAll)
	tt.Frame()
	if f := g.Folded(); len(f) != 0 {
		t.Errorf("全部展开后还折着 %v", f)
	}
}

// 两段键：⌘K 以后状态栏写着在等第二个键；第二下是菜单的键（⌘0 实际大小、⌘J 底栏）也归编辑器；接不成和弦的 ⌥⌘S 照样保存；
// ⌘K Z 是窗口的禅模式、不打字；5 秒没等到就算了。
func TestGedFileChord(t *testing.T) {
	a, tt, d, _, wait := openGedFile(t)
	g := edViewOf(d).ed
	src := uitest.Text(d)
	first := func() {
		t.Helper()
		tt.Key(wui.Cmd, wui.KeyK)
		tt.Frame()
		mustText(t, tt, "⌘K，等第二个键…")
	}
	idle := func(what string) {
		t.Helper()
		tt.Frame()
		if tt.HasText("⌘K，等第二个键…") {
			t.Fatalf("%s以后还在等第二个键", what)
		}
	}
	first()
	if !a.RunKey(wui.Cmd, wui.Key0) { // 菜单栏接到的 ⌘0
		t.Fatal("⌘K 以后的 ⌘0 没人接")
	}
	idle("⌘K ⌘0")
	if len(g.Folded()) == 0 || a.Prefs().Zoomed() {
		t.Fatalf("⌘K ⌘0 该全部折叠：%v", g.Folded())
	}
	bottom := uitest.BottomBar(a)
	first()
	a.RunKey(wui.Cmd, wui.KeyJ)
	idle("⌘K ⌘J")
	if len(g.Folded()) != 0 || uitest.BottomBar(a) != bottom {
		t.Fatalf("⌘K ⌘J 该全部展开、不碰底栏：%v", g.Folded())
	}

	tt.Type("x")
	tt.Frame()
	first()
	tt.Key(wui.Cmd|wui.Alt, wui.KeyS)
	idle("⌘K ⌥⌘S")
	wait("⌘K 以后 ⌥⌘S 照样保存全部", func() bool { tt.Frame(); return !d.Modified() })
	tt.Key(0, wui.KeyBackspace)

	for _, zen := range []bool{true, false} {
		first()
		tt.TypeKeys("z")
		idle("⌘K Z")
		if a.Win().ZenOn() != zen || uitest.Text(d) != src {
			t.Fatalf("⌘K Z 该开关禅模式、不打字：%v %q", a.Win().ZenOn(), uitest.Text(d))
		}
	}

	first()
	tt.Advance(text.ChordWait + time.Second)
	idle("过了 5 秒")
}

// 多光标：模型有两个光标时打字两处都进；Esc 只留一个；⌥点击加光标；注册表里的多光标、删行命令走 ged。
func TestGedFileMultiCursor(t *testing.T) {
	a, tt, d, _, _ := openGedFile(t)
	g := edViewOf(d).ed
	line := func(i int) string { return strings.Split(uitest.Text(d), "\n")[i] }
	off := func(l, c int) int { return uitest.Buf(d).Offset(text.Pos{Line: l, Col: c}) }
	d.SetSelections(text.Selection{Anchor: off(4, 2), Head: off(4, 2)}, text.Selection{Anchor: off(6, 1), Head: off(6, 1)})
	tt.Frame()
	tt.Type("z")
	tt.Frame()
	if line(4) != "\t\tzreturn 1" || line(6) != "\tzreturn 2" {
		t.Fatalf("两个光标打 z：%q / %q", line(4), line(6))
	}
	if l, o, _ := g.Caret(); l != 6 || o != 2 {
		t.Errorf("ged 画的主光标在 %d:%d，应是最新的那个 6:2", l, o)
	}
	tt.Key(0, wui.KeyBackspace)
	tt.Frame()
	if line(4) != "\t\treturn 1" || line(6) != "\treturn 2" {
		t.Fatalf("两个光标 ⌫：%q / %q", line(4), line(6))
	}
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	if n := len(d.Selections()); n != 1 {
		t.Fatalf("Esc 后还有 %d 个光标", n)
	}

	box, lh := g.Bounds(), g.RowHeight()
	tt.ClickAt(g.LineX(1)+1, box.Y+0.5*lh-g.ScrollY)
	tt.ClickAtWith(wui.Alt, g.LineX(1)+1, box.Y+1.5*lh-g.ScrollY)
	tt.Frame()
	if n := len(d.Selections()); n != 2 {
		t.Fatalf("⌥点击后 %d 个光标", n)
	}
	tt.Type("#")
	tt.Frame()
	if line(0) != "#package demo" || line(1) != "#" {
		t.Fatalf("点击 + ⌥点击两处打 #：%q / %q", line(0), line(1))
	}

	// 菜单、命令面板来的编辑器命令（App.Exec → Doc.Run → ged）
	d.GoTo(text.Pos{Line: 4, Col: 2})
	tt.Frame()
	a.Exec("editor.addCursorBelow")
	tt.Frame()
	if n := len(d.Selections()); n != 2 {
		t.Fatalf("加光标后 %d 个光标", n)
	}
	d.GoTo(text.Pos{Line: 4, Col: 3}) // "return"
	tt.Frame()
	a.Exec("editor.selectNext")
	a.Exec("editor.selectAllMatches")
	tt.Frame()
	if n := len(d.Selections()); n != 2 || d.SelectedText() != "return\nreturn" {
		t.Fatalf("选中所有 return：%d 处 %q", n, d.SelectedText())
	}
	txt := uitest.Text(d)
	d.GoTo(text.Pos{Line: 1})
	tt.Frame()
	a.Exec("editor.deleteLine")
	tt.Frame()
	if uitest.Text(d) == txt {
		t.Fatal("删除行没改文字")
	}
	d.Exec(text.Undo)
	if uitest.Text(d) != txt {
		t.Fatal("撤销没回去")
	}
}

// 补全：打标识符里的字时开列表（片段和文件里的词），接着打按打的字筛，回车接选中的那项；Esc 关列表。
func TestGedFileCompletion(t *testing.T) {
	_, tt, d, _, _ := openGedFile(t)
	line := func(i int) string { return strings.Split(uitest.Text(d), "\n")[i] }
	d.GoTo(text.Pos{Line: 12, Col: 0}) // 末尾的空行
	tt.Frame()
	tt.Type("f")
	tt.Frame()
	tt.Type("o")
	tt.Frame()
	tt.Type("o") // 筛到只剩 foobar（片段 for 的前缀对不上 foo）
	tt.Frame()
	if uitest.Completions(d) == nil {
		t.Fatal("打了 foo 没开补全列表")
	}
	if !tt.HasText("foobar") {
		t.Errorf("补全列表里没有 foobar：%q", tt.Texts())
	}
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	if line(12) != "foobar" {
		t.Fatalf("回车接补全：%q", line(12))
	}
	if uitest.Completions(d) != nil {
		t.Error("接了以后列表还开着")
	}
	tt.Type(" ")
	tt.Type("f")
	tt.Frame()
	tt.Type("o")
	tt.Frame()
	if uitest.Completions(d) == nil {
		t.Fatal("又打了 fo 没开列表")
	}
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	if uitest.Completions(d) != nil {
		t.Error("Esc 没关补全列表")
	}
	if line(12) != "foobar fo" {
		t.Errorf("Esc 改了字：%q", line(12))
	}
}

// 键盘离开编辑器（⌘F 去打查找框）时补全列表跟着收：上下键、回车已经不归它了。按在列表上键盘不走，点一项照样接。
func TestGedFileCompletionFollowsKeyboard(t *testing.T) {
	a, tt, d, _, _ := openGedFile(t)
	open := func(pos text.Pos) {
		t.Helper()
		d.GoTo(pos)
		tt.Frame()
		tt.Type("fo")
		tt.Frame()
		tt.Type("o")
		tt.Frame()
		if uitest.Completions(d) == nil {
			t.Fatal("打了 foo 没开补全列表")
		}
	}
	open(text.Pos{Line: 12, Col: 0})
	if err := tt.Click("foobar"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := strings.Split(uitest.Text(d), "\n")[12]; got != "foobar" {
		t.Fatalf("点补全列表里的一项：%q", got)
	}
	tt.Type("\n")
	open(text.Pos{Line: 13, Col: 0})
	tt.SetDark(true) // 换主题重建界面，键盘空一下又回来：不算走了
	tt.Frame()
	tt.Frame()
	if uitest.Completions(d) == nil {
		t.Error("换了主题，补全列表没了")
	}
	a.Exec("edit.find")
	tt.Frame()
	tt.Frame()
	if uitest.Completions(d) != nil {
		t.Error("键盘去了查找框，补全列表还开着")
	}
}

// 补全列表在一帧里被前一个键关了（Esc、回车接受、打了不是词的字），同一帧里接着来的 ↓ / ↑ / 回车：列表是建那一帧时的
// （还有项），不再当列表的键（之前拿着关掉的列表 Step、取 Sel，解引用 nil 崩溃），归编辑器。Tester 每个键以后都建一帧，
// 碰不到“两个键之间没建帧”，所以直接拿那一帧的列表调 edComplKey。
func TestGedFileCompletionClosedSameFrame(t *testing.T) {
	_, tt, d, _, _ := openGedFile(t)
	d.GoTo(text.Pos{Line: 12, Col: 0}) // 末尾的空行
	tt.Frame()
	for _, s := range []string{"f", "o", "o"} {
		tt.Type(s)
		tt.Frame()
	}
	list := edCompletions(d) // 建这一帧时的列表
	if uitest.Completions(d) == nil || len(list) == 0 {
		t.Fatal("打了 foo 没开补全列表")
	}
	pop := langclient.PopupsOf(d)
	accepted, cancelled := 0, 0
	accept := func(text.Completion) { accepted++ }
	cancel := func() { cancelled++ }
	key := func(k wui.Key) bool {
		return edComplKey(pop, list, edCompletionRows, ged.InputEvent{Kind: ged.InputKeyDown, Key: k}, accept, cancel)
	}
	if !key(wui.KeyDown) || !key(wui.KeyEnter) || accepted != 1 {
		t.Fatalf("列表开着：↓、回车该归列表（接受了 %d 次）", accepted)
	}
	tt.Key(0, wui.KeyEscape) // 关了（Tester 接着建了一帧，list 还是关之前那一帧的）
	if uitest.Completions(d) != nil {
		t.Fatal("Esc 没关补全列表")
	}
	for _, k := range []wui.Key{wui.KeyDown, wui.KeyUp, wui.KeyEnter, wui.KeyTab, wui.KeyEscape} {
		if key(k) {
			t.Errorf("列表关了以后 %v 还归列表", k)
		}
	}
	if accepted != 1 || cancelled != 0 {
		t.Errorf("列表关了以后又接受了 %d 次、取消了 %d 次", accepted-1, cancelled)
	}
}

// 只读的标签也用 ged 画（Style.ReadOnly）：光标照样放、挪，打字、退格、粘贴不改字；可写回来就又能打字。
func TestGedFileReadOnly(t *testing.T) {
	_, tt, d, _, wait := openGedFile(t)
	d.SetReadOnly(true)
	wait("只读的还用 ged", func() bool { tt.Frame(); return d.UsingEd() && edViewOf(d).ed.Focused() })
	before := uitest.Text(d)
	uitest.Select(d, 0, 0)
	tt.Frame()
	tt.Type("x")
	tt.Key(0, wui.KeyBackspace)
	tt.Key(wui.Super, wui.KeyV)
	tt.Key(0, wui.KeyRight)
	tt.Frame()
	if uitest.Text(d) != before || d.Modified() {
		t.Fatalf("只读时改了字：%q", uitest.Text(d)[:20])
	}
	if l, o, ok := edViewOf(d).ed.Caret(); !ok || l != 0 || o != 1 {
		t.Errorf("只读时 → 没挪光标：%d:%d（%v）", l, o, ok)
	}
	d.SetReadOnly(false)
	tt.Frame()
	tt.Type("y")
	tt.Frame()
	if !strings.HasPrefix(uitest.Text(d), "pyackage") {
		t.Errorf("能写以后打字没进去：%q", uitest.Text(d)[:20])
	}
}

// 悬停提示：编辑器的“显示悬停”命令（和指针停稳一样走 Style.Hover 的那条路）在名字上开声明的提示，Esc 关掉。
func TestGedFileHover(t *testing.T) {
	a, tt, d, _, wait := openGedFile(t)
	at := uitest.Buf(d).Offset(text.Pos{Line: 10, Col: len("\tfoo")}) // g 里调 foobar 的那处
	wait("符号索引", func() bool { tt.Frame(); return a.LSP().HoverAt(d, at) != nil })
	uitest.Select(d, at, at)
	tt.Frame()
	d.Run(text.ShowHover)
	tt.Frame()
	if uitest.Tip(d) == nil {
		t.Fatal("显示悬停没开提示")
	}
	if !strings.Contains(uitest.TipCode(d), "foobar") {
		t.Errorf("提示的声明是 %q", uitest.TipCode(d))
	}
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	if uitest.Tip(d) != nil {
		t.Error("Esc 没关提示")
	}
}

// 改动竖条和就地卡：改了的行在行号右边有竖条（Style.Changes 从 DocHunks 来），点那一行的行号开这一块的卡，再点关上；
// 诊断画波浪线，指针停在上面的提示里有消息。
func TestGedFileMarks(t *testing.T) {
	a, tt, d, _, wait := openGedFile(t)
	g := edViewOf(d).ed
	d.GoTo(text.Pos{Line: 4, Col: 2})
	tt.Frame()
	tt.Type("y")
	tt.Frame()
	wait("改动块", func() bool { tt.Frame(); return len(a.Ed().DocHunks(d)) > 0 })
	cs := edChanges(a.Ed().DocHunks(d))
	if len(cs) != 1 || cs[0].Start != 4 || cs[0].End != 5 || cs[0].Kind != 1 {
		t.Fatalf("改了第 5 行：%+v", cs)
	}
	box, lh := g.Bounds(), g.RowHeight()
	tt.ClickAt(box.X+6, box.Y+4.5*lh-g.ScrollY)
	tt.Frame()
	if uitest.PeekDoc(a) != d {
		t.Fatal("点改了的那行的行号没开卡")
	}
	if !tt.HasText(i18n.Tf("第 %d / %d 处改动", 1, 1)) {
		t.Errorf("卡没画出来：%q", tt.Texts())
	}
	// 原来的那一行也在，和 Diff 一样标出改了的字（怎么标见 ged 的 TestOldLines）
	old := uitest.Base(d).Line(4)
	if want := strings.ReplaceAll(old, "\t", "    "); !slices.Contains(tt.Texts(), want) {
		t.Errorf("卡里没有原来的那一行 %q：%q", want, tt.Texts())
	}
	tt.ClickAt(box.X+6, box.Y+4.5*lh-g.ScrollY)
	tt.Frame()
	if uitest.PeekDoc(a) != nil {
		t.Error("再点没关卡")
	}

	at := uitest.Buf(d).Offset(text.Pos{Line: 6, Col: 1})
	d.SetDiagnostics(uitest.Buf(d).Snapshot(), []text.Diagnostic{{Start: at, End: at + len("return"), Severity: text.SeverityWarning, Message: "别这样写", Source: "vet"}})
	tt.Frame()
	sq := edSquiggles(d, fullCodeTheme(lightTheme()))
	if len(sq) != 1 || sq[0].AL != 6 || sq[0].AO != 1 || sq[0].BO != 7 {
		t.Fatalf("波浪线：%+v", sq)
	}
	edHover(uitest.Settings(a), a.LSP(), d, at+2)
	tt.Frame()
	if uitest.Tip(d) == nil || !tt.HasText("别这样写") {
		t.Fatalf("停在诊断上的提示：%v %q", uitest.Tip(d), tt.Texts())
	}
}

// 菜单上写的键照 VS Code：更改所有匹配项有 ⇧⌘L 和 ⌘F2 两个键，写 ⌘F2；跳到定义只有 F12。
func TestEdMenuKeys(t *testing.T) {
	if b, ok := edBindingOf(app.System.Keys().EditorBindings(), text.SelectAllMatches); !ok || b.Key != wui.KeyF2 || b.Mods != wui.Cmd {
		t.Errorf("更改所有匹配项该写 ⌘F2，是 %+v（%v）", b, ok)
	}
	if b, ok := edBindingOf(app.System.Keys().EditorBindings(), text.GoToDefinition); !ok || b.Key != wui.KeyF12 || b.Mods != 0 {
		t.Errorf("跳到定义该写 F12，是 %+v（%v）", b, ok)
	}
}

// TestWordOccurrenceUI：文件标签里光标停在一个词上 ged.OccurRest 以后，这个词在别的行的出现涂一层（整词）；打字时不涂。
func TestWordOccurrenceUI(t *testing.T) {
	_, tt, d, _, _ := openGedFile(t)
	d.GoTo(text.Pos{Line: 10, Col: 2}) // g 里调用的 foobar
	tt.Frame()
	tt.Frame()
	if got := edViewOf(d).ed.Occurrences(1, 2); len(got) != 0 {
		t.Fatalf("还没停稳就涂了：%v", got)
	}
	tt.Advance(ged.OccurRest + 50*time.Millisecond)
	tt.Frame()
	if got := edViewOf(d).ed.Occurrences(1, 2); len(got) != 1 {
		t.Errorf("第 3 行声明的 foobar 该涂：%v", got)
	}
	tt.Type("x")
	tt.Frame()
	if got := edViewOf(d).ed.Occurrences(1, 2); len(got) != 0 {
		t.Errorf("打了字还在涂：%v", got)
	}
}

// 光标在看不见的地方时，别处（格式化、另一个程序）改了这个文件：光标跟着字走，正看着的地方不跳到光标那里去；
// App 放的光标才滚过去。
func TestGedFileOutsideEditKeepsView(t *testing.T) {
	_, tt, d, _, _ := openGedFile(t)
	buf, g := uitest.Buf(d), edViewOf(d).ed
	frame := func() { g.Refresh(); tt.Frame(); tt.Frame() }
	buf.Set(gedFileSrc + strings.Repeat("// line\n", 400))
	at := buf.Offset(text.Pos{Line: 300, Col: 2})
	d.Select(at, at)
	frame()
	if first, last := g.Viewport().VisibleLines(); first > 300 || last < 300 {
		t.Fatalf("App 放的光标没滚进来：看得见 %d–%d", first, last)
	}
	g.Viewport().ScrollToLine(20)
	frame()
	top := g.ScrollY
	if first, last := g.Viewport().VisibleLines(); first != 20 {
		t.Fatalf("没滚到第 20 行：看得见 %d–%d", first, last)
	}
	buf.Edit(text.Edit{Start: buf.Offset(text.Pos{Line: 200}), End: buf.Offset(text.Pos{Line: 200}), Text: "// 加一行\n"})
	frame()
	if l, off, _ := g.Caret(); l != 301 || off != 2 || d.CaretPos() != (text.Pos{Line: 301, Col: 2}) {
		t.Errorf("光标在 %d:%d（模型 %v），要跟到 301:2", l, off, d.CaretPos())
	}
	if g.ScrollY != top {
		t.Errorf("视图从 %v 跳到了 %v", top, g.ScrollY)
	}
}

// 内容整个换掉（大文件重新读了、搜索编辑器重搜、设置改了重新生成 settings.json）时，光标留在原来那行，滚到别处看着的视图
// 不跳回去；光标在日志最后一行的跟到新的最后一行。
func TestReloadKeepsView(t *testing.T) {
	// scrolled 把视图滚到第 line 行，看 change 前后：视图没动，光标还在原来那行。
	scrolled := func(t *testing.T, tt *uitest.Tester, d *docs.Doc, line int, change func()) {
		t.Helper()
		g := edViewOf(d).ed
		frame := func() { g.Refresh(); tt.Frame(); tt.Frame() }
		frame()
		g.Viewport().ScrollToLine(line)
		frame()
		top, at := g.ScrollY, d.CaretPos().Line
		if top == 0 {
			t.Fatal("没滚下去")
		}
		change()
		frame()
		if moved := g.ScrollY - top; max(moved, -moved) >= 1 || d.CaretPos().Line != at {
			t.Errorf("视图 %v → %v，光标第 %d 行 → 第 %d 行", top, g.ScrollY, at, d.CaretPos().Line)
		}
	}
	t.Run("大文件", func(t *testing.T) {
		a, tt, d, path, wait := openGedFile(t)
		src := strings.Repeat("a log line that is long enough to fill the file quickly 0123456789\n", docs.MaxEditBytes/60)
		reload := func() {
			t.Helper()
			src += "one more\n"
			if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}
			a.Ed().Reload(d)
			wait("重新读", func() bool { tt.Frame(); return uitest.Buf(d).Len() == len(src) })
		}
		reload()
		d.GoTo(text.Pos{Line: 2})
		scrolled(t, tt, d, 5000, reload)
		d.GoTo(text.Pos{Line: uitest.Buf(d).LineCount() - 1})
		reload()
		tt.Frame()
		tt.Frame()
		end := uitest.Buf(d).LineCount() - 1
		if _, last := edViewOf(d).ed.Viewport().VisibleLines(); d.CaretPos().Line != end || last < end {
			t.Errorf("该跟到最后一行 %d：光标在 %d，看得见到 %d", end, d.CaretPos().Line, last)
		}
	})
	t.Run("搜索编辑器", func(t *testing.T) {
		repo := testutil.NewRepo(t, "s")
		repo.Write("a.txt", strings.Repeat("needle\n\n\n\n\n\n\n", 400))
		repo.Commit("a")
		a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), t.TempDir())
		a.Repos().RefreshAll(app.WhyManual)
		wait("git status", uitest.AllLoaded(a))
		tt.Key(wui.Cmd|wui.Shift, wui.KeyF)
		tt.Frame()
		tt.Type("needle")
		tt.Key(wui.Alt, wui.KeyEnter)
		wait("开成搜索编辑器", func() bool {
			d := a.Ed().CurrentDoc()
			return d != nil && uitest.Kind(d) == docs.SearchDoc && uitest.Ready(d) && d.UsingEd()
		})
		d := a.Ed().CurrentDoc()
		scrolled(t, tt, d, 900, func() {
			ver := uitest.Buf(d).Version()
			a.Search().ResearchSearchDoc(d)
			wait("重搜", func() bool { tt.Frame(); return !app.SearchDocRunning(d) && uitest.Buf(d).Version() != ver })
		})
	})
	t.Run("设置文件", func(t *testing.T) {
		_, ws := testutil.TempRepo(t)
		a, tt, wait := newUI(t, ws, t.TempDir())
		a.Prefs().OpenSettingsDoc()
		wait("设置文件", func() bool {
			tt.Frame()
			d := a.Ed().CurrentDoc()
			return d != nil && uitest.Buf(d) != nil && d.UsingEd()
		})
		d := a.Ed().CurrentDoc()
		d.JumpTo(docs.Jump{Line: 3})
		scrolled(t, tt, d, uitest.Buf(d).LineCount()-1, func() { // 放大再缩回来：行高照旧，文字重新生成了两次
			a.Prefs().SetZoom(110)
			tt.Frame()
			a.Prefs().SetZoom(100)
		})
	})
}
