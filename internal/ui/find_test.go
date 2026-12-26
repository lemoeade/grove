package ui

import (
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// 编辑器的查找 / 替换（ged 的查找条）：编辑器有焦点时它自己接 ⌘F / ⌥⌘F。⌥⌘F 在文件标签里是替换，
// 在 Diff 标签里是“只看改动附近”。
func TestFindReplace(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	a.Ed().OpenFile(r, "a.txt", true)
	wait("a.txt", func() bool { d := a.Ed().CurrentDoc(); return d != nil && uitest.Buf(d) != nil })
	d := a.Ed().CurrentDoc()
	a.Win().RequestFocus(app.FocusEditor)
	tt.Frame()
	tt.Frame()
	if !d.EditorFocused() || !d.UsingEd() {
		t.Fatal("ged 的编辑器没拿到焦点")
	}

	// 编辑器有焦点：⌘F 打开查找条，焦点在查找框里，敲字就找
	tt.Key(wui.Cmd, wui.KeyF)
	tt.Frame()
	tt.Frame()
	if !tt.Focused("在文件里查找") {
		t.Fatal("⌘F 没打开查找条或焦点不在查找框")
	}
	tt.Type("第 2")
	tt.Frame()
	tt.Frame()
	if _, n, _ := edViewOf(d).ed.Search().Status(); n != 11 { // 第 2 行、第 20–29 行
		t.Fatalf("“第 2” 找到 %d 处", n)
	}
	mustText(t, tt, "1 / 11")
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	if edViewOf(d).ed.Find.Open || !d.EditorFocused() {
		t.Fatal("Esc 没关掉查找条、键盘没回到编辑器")
	}

	// ⌥⌘F：替换。查找框里敲要找的，替换框里敲替换文字，点"全部替换"
	tt.Key(wui.Cmd|wui.Alt, wui.KeyF)
	tt.Frame()
	tt.Frame()
	if !edViewOf(d).ed.Find.Replace || !tt.Focused("替换为") { // 查找框里已经有字：键盘直接到替换框
		t.Fatal("⌥⌘F 没打开替换")
	}
	mustClick(t, tt, "在文件里查找")
	tt.Key(wui.Cmd, wui.KeyA)
	tt.Type("（改过）")
	tt.Frame()
	mustClick(t, tt, "替换为")
	tt.Type("（替换了）")
	tt.Frame()
	mustClick(t, tt, "全部替换")
	tt.Frame()
	if s := uitest.Text(d); !strings.Contains(s, "第 20 行（替换了）\n") || !d.Modified() {
		t.Fatalf("全部替换没改到：modified=%v", d.Modified())
	}
	d.Run(text.Undo)
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	if d.Modified() {
		t.Fatal("撤销后应回到没改的样子")
	}

	// 框里的三个开关和搜索页一样：点了键盘还在框里，接着打字；正则写错了说一声，替换能用 $1
	tt.Key(wui.Cmd|wui.Alt, wui.KeyF)
	tt.Frame()
	mustClick(t, tt, "在文件里查找")
	mustClick(t, tt, "正则表达式")
	tt.Frame()
	if !tt.Focused("在文件里查找") || !edViewOf(d).ed.Find.Regexp {
		t.Fatal("点了“正则表达式”，键盘离开了查找框或者没开")
	}
	tt.Key(wui.Cmd, wui.KeyA)
	tt.Type("第 (3")
	tt.Frame()
	tt.Frame()
	mustText(t, tt, "正则有误")
	tt.Type(`\d) 行`)
	tt.Frame()
	tt.Frame()
	mustText(t, tt, "1 / 10")
	mustClick(t, tt, "替换为")
	tt.Key(wui.Cmd, wui.KeyA)
	tt.Type("$1 号")
	tt.Frame()
	mustClick(t, tt, "替换")
	tt.Frame()
	if s := uitest.Text(d); !strings.Contains(s, "\n30 号\n第 31 行") {
		t.Fatalf("替换没展开 $1：%q", s)
	}
	d.Run(text.Undo)
	mustClick(t, tt, "正则表达式")
	mustClick(t, tt, "全字匹配")
	mustClick(t, tt, "在文件里查找")
	tt.Key(wui.Cmd, wui.KeyA)
	tt.Type("3")
	tt.Frame()
	tt.Frame()
	mustText(t, tt, "1 / 1")
	mustClick(t, tt, "全字匹配")
	tt.Key(0, wui.KeyEscape)
	tt.Frame()

	// ⌥⌘F 在 Diff 标签里是“只看改动附近”（同一个键按当前标签分派）
	a.Ed().OpenDiff(r, uitest.Status(r).Changes[0], false)
	tt.Frame()
	full := uitest.FullDiff(a)
	tt.Key(wui.Cmd|wui.Alt, wui.KeyF)
	tt.Frame()
	if uitest.FullDiff(a) == full {
		t.Fatal("Diff 标签里 ⌥⌘F 没切“只看改动附近”")
	}
	if tt.HasText("全部替换") {
		t.Fatal("Diff 标签里 ⌥⌘F 不该开替换")
	}
	// Diff 标签里查找走 ged 自己的查找条；右边是工作区的能替换。
	// ged 视图要等 diff 在后台读完、画出一帧才有：机器忙时只隔一帧去问会早（等它，不是数帧）
	wait("Diff 标签上能查找", func() bool { return a.CanRun(app.Find("edit.find")) })
	wait("能改的 Diff 标签上能替换", func() bool { tt.Frame(); return a.CanRun(app.Find("edit.replace")) })
}

// ⌃G 跳行（命令面板的 ":"）；焦点在别处（筛选框）时窗口接到 ⌘F，开的还是当前标签的查找条。
func TestGoToLineWindowFind(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	a.Ed().OpenFile(r, "a.txt", true)
	wait("a.txt", func() bool { d := a.Ed().CurrentDoc(); return d != nil && uitest.Buf(d) != nil })
	d := a.Ed().CurrentDoc()
	a.Win().RequestFocus(app.FocusEditor)
	tt.Frame()
	tt.Frame()
	if !d.EditorFocused() || !d.UsingEd() {
		t.Fatal("ged 的编辑器没拿到焦点")
	}

	// ⌃G：跳到行（命令面板的 ":"）
	d.GoTo(text.Pos{})
	a.Win().RequestFocus(app.FocusEditor)
	tt.Frame()
	tt.Frame()
	tt.Key(wui.Ctrl, wui.KeyG)
	tt.Frame()
	if open, txt := uitest.Palette(a); !open || txt != ":" {
		t.Fatalf("⌃G 没打开跳行：open=%v %q", open, txt)
	}
	tt.Type("30")
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if pos, _ := d.Cursor(); pos.Line != 29 {
		t.Fatalf("⌃G 30 后在第 %d 行", pos.Line+1)
	}

	// 焦点在别处（侧栏的筛选框）：窗口接到 ⌘F，开的还是当前标签的查找条
	mustClick(t, tt, "筛选文件")
	tt.Key(wui.Cmd, wui.KeyF)
	tt.Frame()
	tt.Frame()
	if !tt.Focused("在文件里查找") {
		t.Fatal("焦点在筛选框时 ⌘F 没打开编辑器的查找条")
	}
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
}

// 查找条里 ↑ ↓ 翻以前找过的（连开关一起），选区按钮开关“在选区里找”，全部替换以后说换了几处；
// Esc 以后光标在找到的那处。
func TestFindBarHistoryAndScope(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	a.Ed().OpenFile(r, "a.txt", true)
	wait("a.txt", func() bool { d := a.Ed().CurrentDoc(); return d != nil && uitest.Buf(d) != nil })
	d := a.Ed().CurrentDoc()
	find := func() *ged.Find { return &edViewOf(d).ed.Find }
	frames := func() {
		for range 3 {
			tt.Frame()
		}
	}
	key := func(m wui.Modifiers, k wui.Key) { tt.Key(m, k); frames() }
	replaceAll := func(s string) { key(wui.Cmd, wui.KeyA); tt.Type(s); frames() }
	a.Win().RequestFocus(app.FocusEditor)
	frames()

	key(wui.Cmd, wui.KeyF)
	replaceAll("第 1")
	mustClick(t, tt, "正则表达式")
	key(0, wui.KeyEnter) // 记下“第 1”（正则）
	replaceAll("第 2 行")
	key(0, wui.KeyUp)
	if f := find(); f.Text != "第 1" || !f.Regexp {
		t.Fatalf("↑ 以后是 %q，正则 %v", f.Text, f.Regexp)
	}
	key(0, wui.KeyDown)
	if f := find(); f.Text != "第 2 行" {
		t.Fatalf("↓ 以后是 %q", f.Text)
	}
	mustText(t, tt, "1 / 1")
	key(0, wui.KeyEscape)
	if s := d.SelectedText(); s != "第 2 行" || !d.EditorFocused() {
		t.Fatalf("Esc 以后选着 %q，键盘在编辑器：%v", s, d.EditorFocused())
	}
	if h := a.Search().FindHistory(); len(h) != 2 || h[0].Text != "第 2 行" || h[1].Text != "第 1" || !h[1].Regexp {
		t.Fatalf("以前找过的 %+v", h)
	}

	// 全选以后打开：不拿它当要找的字，选区按钮能按
	d.Run(text.SelectAll)
	key(wui.Cmd, wui.KeyF)
	const scope = "在选区里查找（⌥⌘L）"
	if find().Text != "第 2 行" {
		t.Fatalf("选着好几行按 ⌘F，框里成了 %q", find().Text)
	}
	mustClick(t, tt, scope)
	frames()
	if !edViewOf(d).ed.Search().Scoped() {
		t.Fatal("点了没有开始在选区里找")
	}
	mustClick(t, tt, scope)
	frames()
	if edViewOf(d).ed.Search().Scoped() {
		t.Fatal("再点没有关掉")
	}
	key(0, wui.KeyEscape)

	// 没选着字：按不了
	key(0, wui.KeyLeft)
	key(wui.Cmd|wui.Alt, wui.KeyF)
	if n, ok := tt.AccessNamed(scope); !ok || !n.Disabled {
		t.Errorf("没选着字时“%s”还能按：%+v", scope, n)
	}

	mustClick(t, tt, "在文件里查找")
	replaceAll("第 1")
	n := 0
	if _, n, _ = edViewOf(d).ed.Search().Status(); n == 0 {
		t.Fatal("没找到要换的")
	}
	mustClick(t, tt, "替换为")
	replaceAll("改")
	mustClick(t, tt, "全部替换")
	frames()
	mustText(t, tt, i18n.Tf("换了 %d 处", n))
}
