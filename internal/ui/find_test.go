package ui

import (
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// 编辑器的查找 / 替换（ged 的查找条）：编辑器有焦点时它自己接 ⌘F / ⌥⌘F。⌥⌘F 在文件标签里是替换，
// 在 Diff 标签里是全文 diff。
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
	mustClick(t, tt, "全部替换（⌥⌘↩）")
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

	// ⌥⌘F 在 Diff 标签里是全文 diff（同一个键按当前标签分派）
	a.Ed().OpenDiff(r, uitest.Status(r).Changes[0], false)
	tt.Frame()
	full := uitest.FullDiff(a)
	tt.Key(wui.Cmd|wui.Alt, wui.KeyF)
	tt.Frame()
	if uitest.FullDiff(a) == full {
		t.Fatal("Diff 标签里 ⌥⌘F 没切全文 diff")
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
