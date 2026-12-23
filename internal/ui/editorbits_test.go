package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/snippets"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// 终端标签的提示：名字、shell 报的标题、目录各一行；标题行上不写 shell 的标题。
func TestTermTabTip(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	a, tt, wait := termUI(t, ws, termState(t, true))
	r := uitest.Repos(a)[0]
	wait("git status", uitest.Idle(r))
	p := readyPane(t, a, tt)
	uitest.SetTermTitle(p, "npm run serve") // sh 不设标题，这里放着不会被盖掉
	tt.Frame()
	if tt.HasText("npm run serve") {
		t.Error("标题行上还写着 shell 的标题")
	}
	at, ok := tt.Find("终端")
	if !ok {
		t.Fatal("找不到终端标签")
	}
	tt.Move(at.X+at.W/2, at.Y+at.H/2)
	tt.Advance(2 * time.Second)
	tt.Frame()
	if want := "终端\nnpm run serve\n" + files.Tilde(root); !tt.HasText(want) {
		t.Errorf("提示不是 %q：%q", want, tt.Texts())
	}
	// 分了屏的写几格；标题就是目录名、名字的不重复写
	uitest.SetTermTitle(p, filepath.Base(root))
	tab := uitest.TermTabs(r)[0]
	a.Term().SplitPane(r, tab, p, true)
	a.Term().FocusPane(r, p)
	if got, want := a.Term().TabTip(r, tab), "终端\n"+files.Tilde(root)+"\n分成 2 格"; got != want {
		t.Errorf("提示 %q，应为 %q", got, want)
	}
}

// 镜像标签：标签的右键菜单“在另一组里再开一份”向右分出一组，新的那份标题后面有个双方块，悬停说是第几份；
// 正本的标签没有。
func TestMirrorTabUI(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := newUI(t, ws, termState(t, false))
	r := uitest.Repos(a)[0]
	d := a.Ed().OpenFile(r, "README.md", true)
	wait("读好", func() bool { return uitest.Ready(d) })
	tt.Frame()
	if err := tt.RightClick("标签 README.md"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := chooseMenu(t, tt, "在另一组里再开一份"); err != nil {
		t.Fatalf("标签菜单：%v，%q", err, shownMenu(t, tt))
	}
	tt.Frame()
	tt.Frame()
	m := a.Ed().CurrentDoc()
	if m == d || uitest.CopyNum(m) != 1 || uitest.Buf(m) != uitest.Buf(d) || len(a.Ed().Groups()) != 2 {
		t.Fatalf("没开出镜像：copy %d，%d 组", uitest.CopyNum(m), len(a.Ed().Groups()))
	}
	mark, ok := tt.Find("同一个文件的第 2 份，改动是同一份")
	if !ok {
		t.Fatalf("镜像的标签上没有标记：%q", tt.Texts())
	}
	if mark.X < 1440/2 {
		t.Errorf("标记 %+v 应在右边那组的标签上", mark)
	}
	if strings.Count(strings.Join(tt.Texts(), "\n"), "同一个文件的第") != 1 {
		t.Errorf("正本也有标记：%q", tt.Texts())
	}
}

// 代码片段：在 Go 文件里敲 fo 弹出补全（fori、forr），Tab 接了它，下一帧认出来进跳位会话：$1 的三处一起选中，
// 状态栏“片段 1/2”；打字三处一起改，Tab 到 $2（片段 2/2），再 Tab 到 $0、会话结束、状态栏没了；Esc 也结束。
// 设置的“片段”页：片段目录一项和按语言分节的表。
func TestSnippetUI(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	os.WriteFile(filepath.Join(root, "x.go"), []byte("package main\n\nfunc main() {\n\t\n}\n"), 0o644)
	a, tt, wait := newUI(t, ws, termState(t, false))
	d := a.Ed().OpenFile(uitest.Repos(a)[0], "x.go", true)
	wait("读好", func() bool { return uitest.Ready(d) })
	a.Win().RequestFocus(app.FocusEditor)
	tt.Frame()
	tt.Frame()
	if !d.EditorFocused() {
		t.Fatal("编辑器没拿到焦点")
	}
	d.GoTo(text.Pos{Line: 3, Col: 1})
	tt.Frame()
	tt.Type("f")
	tt.Type("o")
	tt.Frame()
	if uitest.SnippetOffer(d) == nil || !tt.HasText("fori") || !tt.HasText("forr") {
		t.Fatalf("敲 fo 没出片段补全：%q", tt.Texts())
	}
	tt.Key(0, wui.KeyTab)
	tt.Frame()
	tt.Frame()
	if uitest.Snippet(d) == nil || !tt.HasText(i18n.Tf("片段 %d/%d", 1, 2)) || len(d.Selections()) != 3 {
		t.Fatalf("Tab 接了补全没进跳位：%q，%d 处选中", uitest.Text(d), len(d.Selections()))
	}
	tt.Type("k")
	tt.Frame()
	if !strings.Contains(uitest.Text(d), "for k := 0; k < n; k++ {") {
		t.Fatalf("三处一起改：%q", uitest.Text(d))
	}
	tt.Key(0, wui.KeyTab)
	tt.Frame()
	if uitest.Selected(d) != "n" || !tt.HasText(i18n.Tf("片段 %d/%d", 2, 2)) {
		t.Fatalf("Tab 到 $2：选中 %q", uitest.Selected(d))
	}
	tt.Key(0, wui.KeyTab)
	tt.Frame()
	if uitest.Snippet(d) != nil || tt.HasText(i18n.Tf("片段 %d/%d", 2, 2)) || d.CaretPos() != (text.Pos{Line: 4, Col: 2}) {
		t.Fatalf("到 $0：会话 %v，光标 %+v", uitest.Snippet(d) != nil, d.CaretPos())
	}
	tt.Key(0, wui.KeyTab) // 会话结束了：Tab 照编辑器的，缩进
	tt.Frame()
	if !strings.Contains(uitest.Text(d), "\n\t\t\t\n\t}") {
		t.Fatalf("会话外的 Tab：%q", uitest.Text(d))
	}
	a.LSP().InsertSnippet(d, snippetOf(t, a, "iferr"))
	tt.Frame()
	if uitest.Snippet(d) == nil {
		t.Fatal("插入 iferr 没开跳位")
	}
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	if uitest.Snippet(d) != nil || tt.HasText(i18n.Tf("片段 %d/%d", 1, 1)) {
		t.Fatal("Esc 没结束会话")
	}

	st := newTester(t, SettingsView(a), 640, 1400)
	st.SetLocale(i18n.Locale())
	st.Frame()
	mustClick(t, st, "片段")
	for _, s := range []string{"片段目录", "打开片段目录", "重新加载", "Go", "Python", "fori", "for range 循环", "内置"} {
		mustText(t, st, s)
	}
}

// snippetOf 是 Go 能用的、名字是 name 的片段。
func snippetOf(t *testing.T, a *app.App, name string) snippets.Snippet {
	t.Helper()
	for _, sn := range a.LSP().Snippets().For("go") {
		if sn.Name == name {
			return sn
		}
	}
	t.Fatalf("没有 go/%s", name)
	return snippets.Snippet{}
}
