package ui

import (
	"testing"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 标签右边那一格（#17）：有没保存的改动时当前标签也是一个点、没有 ×；鼠标移到标签上变成 ×，点了照旧关（会问）；
// 保存以后当前标签回到 ×。没改动的非当前标签悬停才有 ×。那一格总占着，悬停前后标签一样宽。
func TestTabDirtyDot(t *testing.T) {
	r0 := testutil.NewRepo(t, "tabdot")
	r0.Write("a.txt", "a\n")
	r0.Write("b.txt", "b\n")
	r0.Commit("初始提交")
	a, tt, wait := newUI(t, testutil.Workspace(t, r0.Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	db := a.Ed().OpenFile(r, "b.txt", true)
	d := a.Ed().OpenFile(r, "a.txt", true)
	wait("两个文件读进来", func() bool { tt.Frame(); return uitest.Buf(d) != nil && uitest.Buf(db) != nil })
	tt.Move(1, 1) // 指针不在标签上
	tt.Frame()

	dot := i18n.T("有没保存的改动")
	closeA, closeB := i18n.Tf("关闭 %s", "a.txt"), i18n.Tf("关闭 %s", "b.txt")
	tabA, tabB := i18n.Tf("标签 %s", "a.txt"), i18n.Tf("标签 %s", "b.txt")
	if !shows(tt, closeA) || shows(tt, dot) {
		t.Fatalf("没改动的当前标签该是 ×、没有点：%q", tt.Texts())
	}
	if shows(tt, closeB) {
		t.Fatalf("没改动、没悬停的非当前标签不该有 ×：%q", tt.Texts())
	}
	hoverOn(t, tt, tabB)
	if !shows(tt, closeB) {
		t.Fatalf("悬停非当前标签该有 ×：%q", tt.Texts())
	}

	d.Insert("x")
	tt.Move(1, 1)
	tt.Frame()
	if !d.Modified() {
		t.Fatal("打了字该有改动")
	}
	if !shows(tt, dot) || shows(tt, closeA) {
		t.Fatalf("改过的当前标签该是点、没有 ×：%q", tt.Texts())
	}
	w0, _ := tt.Find(tabA)

	hoverOn(t, tt, tabA)
	if !shows(tt, closeA) || shows(tt, dot) {
		t.Fatalf("悬停改过的当前标签该变成 ×：%q", tt.Texts())
	}
	if w1, _ := tt.Find(tabA); w1.W != w0.W {
		t.Errorf("悬停前后标签宽度变了：%v → %v", w0.W, w1.W)
	}

	tt.Move(1, 1)
	tt.Frame()
	a.Exec("file.save")
	wait("保存", func() bool { tt.Frame(); return !d.Modified() })
	tt.Frame()
	if !shows(tt, closeA) || shows(tt, dot) {
		t.Fatalf("保存以后当前标签该回到 ×：%q", tt.Texts())
	}
}

// 双击预览标签（斜体）固定它；连着点两下别的标签的 × 只是关掉它，不固定别的。
func TestTabDoubleClickPins(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	pinned := a.Ed().OpenFile(r, "README.md", true)
	d := a.Ed().OpenFile(r, "a.txt", false)
	wait("读好", func() bool { return uitest.Buf(d) != nil && uitest.Buf(pinned) != nil })
	tt.Frame()
	if uitest.Pinned(d) {
		t.Fatal("预览标签一开始不该是固定的")
	}
	mustClick(t, tt, "标签 a.txt")
	if uitest.Pinned(d) {
		t.Fatal("单击不该固定")
	}
	hoverOn(t, tt, "标签 README.md")
	x, _ := tt.Find("关闭 README.md")
	tt.ClickCount(x.Center(), 2)
	tt.Frame()
	if len(uitest.Docs(a)) != 1 || uitest.Pinned(d) {
		t.Fatalf("× 上双击：剩 %q，a.txt 固定 %v", titles(uitest.Docs(a)), uitest.Pinned(d))
	}
	b, _ := tt.Find("标签 a.txt")
	tt.ClickCount(b.Center(), 1)
	tt.ClickCount(b.Center(), 2)
	tt.Frame()
	if !uitest.Pinned(d) {
		t.Fatal("双击标签该固定")
	}
}
