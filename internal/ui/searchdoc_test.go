package ui

import (
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 搜索编辑器：搜索框里 ⌥⏎ 搜完开成只读的纯文本标签，顶上一行是怎么打开、上下文行数、重新搜索；
// 每处标底色，光标放在匹配行上回车打开那个文件、选中那一处；摘要行的图标也开它。
func TestSearchEditorUI(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))

	tt.Key(wui.Cmd|wui.Shift, wui.KeyF)
	tt.Frame()
	tt.Type("改过")
	tt.Key(wui.Alt, wui.KeyEnter)
	wait("开成搜索编辑器", func() bool {
		d := a.Ed().CurrentDoc()
		return d != nil && uitest.Kind(d) == docs.SearchDoc && uitest.Ready(d)
	})
	tt.Frame()
	d := a.Ed().CurrentDoc()
	if uitest.FullTitle(d) != "改过 · 搜索结果" || !strings.Contains(uitest.Text(d), "\n\na.txt:\n") || !strings.Contains(uitest.Text(d), "20: 第 20 行（改过）") {
		t.Fatalf("%s：%q", uitest.Title(d), uitest.Text(d))
	}
	mustText(t, tt, "双击、回车或 ⌘点一行，打开那个文件到那一行")
	mustText(t, tt, "上下文 2 行")
	mustText(t, tt, "只读 · 搜索结果")
	if !d.UsingEd() {
		t.Fatal("搜索编辑器没用 ged 的编辑器")
	}
	marks := 0
	for i, l := range strings.Split(uitest.Text(d), "\n") {
		for _, m := range searchLineMarks(d, s.Color{})(i) {
			if got := l[m.Start:m.End]; got != "改过" {
				t.Errorf("第 %d 行涂了 %q", i, got)
			}
			marks++
		}
	}
	if marks != 1 {
		t.Errorf("涂了 %d 处", marks)
	}
	at, ok := edViewOf(d).ed.CharBox(0, 0)
	if !ok {
		t.Fatal("第 1 行没画")
	}
	accessCheck(t, tt, "搜索编辑器")

	// 光标放到匹配行上回车：打开 a.txt、选中那一处
	line := -1
	for i, h := range uitest.SearchHits(d) {
		if uitest.HitMarks(h) > 0 {
			line = i
		}
	}
	d.JumpTo(docs.Jump{Line: line})
	a.Win().RequestFocus(app.FocusEditor)
	tt.Frame()
	tt.Frame()
	tt.Key(0, wui.KeyEnter)
	wait("打开 a.txt", func() bool { f := a.Ed().CurrentDoc(); return uitest.Kind(f) == docs.File && uitest.Buf(f) != nil })
	tt.Frame()
	if f := a.Ed().CurrentDoc(); uitest.Rel(f) != "a.txt" || uitest.Selected(f) != "改过" || f.CaretPos().Line != 19 {
		t.Fatalf("回车打开了 %s，选中 %q", uitest.Rel(f), uitest.Selected(f))
	}

	// 搜索编辑器每行开头写着文件里的行号，左边不再写一列：字比普通文件靠左一个行号的宽
	if box, ok := edViewOf(a.Ed().CurrentDoc()).ed.CharBox(19, 0); !ok || box.X-at.X < 2*box.W {
		t.Errorf("搜索编辑器的字从 %v 起，a.txt 的从 %v 起（%v），应少掉行号那一列", at.X, box.X, ok)
	}

	// 摘要行的图标：开回同一个标签
	n := len(a.Ed().AllDocs())
	mustClick(t, tt, "在编辑器中打开搜索结果")
	wait("切回搜索编辑器", func() bool { return a.Ed().CurrentDoc() == d && !uitest.Loading(d) })
	if len(a.Ed().AllDocs()) != n {
		t.Errorf("又开了一个标签：%d → %d", n, len(a.Ed().AllDocs()))
	}
}
