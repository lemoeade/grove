package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 临时仓库上走一遍 Diff 里的块级操作：J / K 跳改动，光标所在那块的"暂存这一块"只暂存它、
// 已暂存的 diff 里"取消暂存这一块"、"丢弃这一块"（能撤销，不问），⌥J / ⌥K 跳到下一个 / 上一个改动的文件。
func TestHunkOps(t *testing.T) {
	repo := testutil.NewRepo(t, "hunks")
	lines := testutil.DemoLines()
	repo.Write("h.txt", strings.Join(lines, "\n")+"\n")
	repo.Write("z.txt", "z\n")
	repo.Commit("初始提交")
	lines[2], lines[29] = "第 3 行（改过）", "第 30 行（改过）"
	repo.Write("h.txt", strings.Join(lines, "\n")+"\n")
	repo.Write("z.txt", "z（改过）\n")
	ws := testutil.Workspace(t, repo.Root)

	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Exec("view.git")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	h := git.Change{Kind: git.Unstaged, Code: 'M', Path: "h.txt"}
	a.Ed().OpenDiff(r, h, true)
	wait("h.txt 的 diff", func() bool { return diffDoc(a, "") != nil })
	d := diffDoc(a, "")
	if n := len(uitest.DiffModel(d).Hunks()); n != 2 {
		t.Fatalf("h.txt 应有 2 块改动，有 %d", n)
	}

	// 点进新的一侧，Esc 收掉光标，J / K 在两块之间跳
	focusNewSide(t, tt, d)
	tt.Key(0, wui.KeyEscape)
	edViewOf(d).diff.HunkNav().GoTo(0)
	edViewOf(d).diff.Refresh()
	tt.Frame()
	tt.Key(0, wui.KeyJ)
	tt.Frame()
	if i, in := edViewOf(d).diff.HunkNav().Current(); i != 1 || !in {
		t.Fatalf("J 后应在第 2 块: %d %v", i, in)
	}

	tt.Key(0, wui.KeyK)
	tt.Frame()
	if i, _ := edViewOf(d).diff.HunkNav().Current(); i != 0 {
		t.Fatalf("K 后应回第 1 块: %d", i)
	}
	if got := uitest.DiffNew(d).String(); strings.Contains(got, "j") || strings.Contains(got, "k") {
		t.Fatal("没放光标时 J / K 打进 diff 里了")
	}

	// 光标在第 1 块：只暂存它
	mustText(t, tt, "暂存这一块")
	mustText(t, tt, "丢弃这一块")
	if shows(tt, "取消暂存这一块") {
		t.Error("未暂存的 diff 不该有取消暂存这一块")
	}
	mustClick(t, tt, "暂存这一块")
	wait("暂存第 1 块", func() bool { return uitest.Idle(r)() && uitest.Status(r).Staged == 1 })
	cached := repo.Git("diff", "--cached", "--", "h.txt")
	if !strings.Contains(cached, "+第 3 行（改过）") || strings.Contains(cached, "第 30 行（改过）") {
		t.Fatalf("暂存区里应只有第 1 块:\n%s", cached)
	}
	if !strings.Contains(uitest.EntryTitle(uitest.LastOutput(a)), "git apply --cached -") {
		t.Errorf("输出栏没记这条命令: %q", uitest.EntryTitle(uitest.LastOutput(a)))
	}
	wait("未暂存的 diff 重读", func() bool { d := diffDoc(a, ""); return d != nil && len(uitest.DiffModel(d).Hunks()) == 1 })

	// 已暂存的 diff：取消暂存这一块
	a.Ed().OpenDiff(r, git.Change{Kind: git.Staged, Code: 'M', Path: "h.txt"}, true)
	wait("已暂存的 diff", func() bool { d := diffDoc(a, ""); return d != nil && uitest.Change(d).Kind == git.Staged })
	d = diffDoc(a, "")
	focusNewSide(t, tt, d)
	edViewOf(d).diff.HunkNav().GoTo(0)
	edViewOf(d).diff.Refresh()
	tt.Frame()
	if shows(tt, "暂存这一块") || shows(tt, "丢弃这一块") {
		t.Error("已暂存的 diff 不该有暂存 / 丢弃这一块")
	}
	mustClick(t, tt, "取消暂存这一块")
	wait("取消暂存", func() bool { return uitest.Idle(r)() && uitest.Status(r).Staged == 0 })
	if out := repo.Git("diff", "--cached"); out != "" {
		t.Fatalf("取消暂存后暂存区应是空的:\n%s", out)
	}

	// 丢弃第 2 块：能撤销，不问，工作区恢复
	a.Ed().OpenDiff(r, h, true)
	wait("h.txt 的 diff", func() bool {
		tt.Frame()
		d := diffDoc(a, "")
		return d != nil && uitest.Change(d).Kind == git.Unstaged && len(uitest.DiffModel(d).Hunks()) == 2 && uitest.DiffEditable(d)
	})
	d = diffDoc(a, "")
	focusNewSide(t, tt, d)
	edViewOf(d).diff.HunkNav().GoTo(1)
	edViewOf(d).diff.Refresh()
	tt.Frame()
	mustClick(t, tt, "丢弃这一块")
	if a.Win().Confirming() != nil {
		t.Fatalf("能撤销的丢弃不该问: texts=%q", tt.Texts())
	}
	wait("丢弃第 2 块", func() bool {
		data, _ := os.ReadFile(filepath.Join(repo.Root, "h.txt"))
		return uitest.Idle(r)() && !strings.Contains(string(data), "第 30 行（改过）")
	})
	data, _ := os.ReadFile(filepath.Join(repo.Root, "h.txt"))
	if !strings.Contains(string(data), "第 3 行（改过）") {
		t.Error("丢弃第 2 块把第 1 块也丢了")
	}

	// ⌥J / ⌥K：下一个 / 上一个改动的文件（预览标签，不堆标签）
	wait("h.txt 的 diff", func() bool { d := diffDoc(a, ""); return d != nil && uitest.Rel(d) == "h.txt" })
	tabs := len(uitest.Docs(a))
	tt.Key(wui.Alt, wui.KeyJ)
	wait("z.txt 的 diff", func() bool { d := diffDoc(a, ""); return d != nil && uitest.Rel(d) == "z.txt" })
	tt.Key(wui.Alt, wui.KeyJ)
	tt.Frame()
	if d := a.Ed().CurrentDoc(); uitest.Rel(d) != "z.txt" || !tt.HasText("已经是最后一个文件") {
		t.Errorf("到头了应停在 z.txt 并提示: %s %q", uitest.Rel(d), tt.Texts())
	}
	tt.Key(wui.Alt, wui.KeyK)
	wait("回到 h.txt", func() bool { d := a.Ed().CurrentDoc(); return d != nil && uitest.Rel(d) == "h.txt" })
	if len(uitest.Docs(a)) > tabs+1 {
		t.Errorf("一路 ⌥J / ⌥K 开了 %d 个标签", len(uitest.Docs(a))-tabs)
	}
}

// focusNewSide 点进 Diff 新的一侧第一个不是折叠条的行（折叠条点了会展开），再把指针移开，
// 让块按钮跟着光标而不是指针。
func focusNewSide(t *testing.T, tt *uitest.Tester, d *docs.Doc) {
	t.Helper()
	g := edViewOf(d).diff
	if g == nil {
		t.Fatalf("diff 还没画出来: %q", tt.Texts())
	}
	i := slices.IndexFunc(g.Rows(), func(r ged.Row) bool { return r.Kind != ged.Fold })
	if i < 0 {
		t.Fatalf("diff 里只有折叠条")
	}
	box := g.Bounds()
	tt.ClickAt(g.LineX(1)+1, box.Y+g.RowTop(i)+0.5*g.RowHeight()-g.ScrollY)
	tt.Move(4, box.Y+box.H-4)
	tt.Frame()
}

// Diff 的右键菜单开着时文件在磁盘上变了、diff 重读过：菜单里的"暂存这一块"不按原来的行号去切新内容（那里是别的行），说一声。
func TestHunkMenuAfterReload(t *testing.T) {
	repo := testutil.NewRepo(t, "hunkmenu")
	lines := testutil.DemoLines()
	repo.Write("h.txt", strings.Join(lines, "\n")+"\n")
	repo.Commit("初始提交")
	lines[19] = "第 20 行（改过）"
	repo.Write("h.txt", strings.Join(lines, "\n")+"\n")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	uitest.SetFullDiff(a, true)
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	a.Ed().OpenDiff(r, git.Change{Kind: git.Unstaged, Code: 'M', Path: "h.txt"}, true)
	wait("h.txt 的 diff", func() bool { return diffDoc(a, "") != nil && edViewOf(diffDoc(a, "")).diff != nil })
	d := diffDoc(a, "")
	g := edViewOf(d).diff
	focusNewSide(t, tt, d)
	g.HunkNav().GoTo(0)
	g.Refresh()
	tt.Frame()
	row := slices.IndexFunc(g.Rows(), func(rw ged.Row) bool { return rw.New == 19 })
	tt.RightClickAt(g.LineX(1)+30, g.Bounds().Y+g.RowTop(row)+g.RowHeight()/2-g.ScrollY)
	tt.Frame()
	if m := shownMenu(t, tt); !slices.Contains(m, "暂存这一块") {
		t.Fatalf("菜单里没有暂存这一块：%q", m)
	}

	repo.Write("h.txt", "新一\n新二\n新三\n"+strings.Join(lines, "\n")+"\n")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("重读 diff", func() bool { return uitest.Idle(r)() && len(uitest.DiffModel(d).Hunks()) == 2 })
	choose(t, tt, "暂存这一块")
	wait("暂存完", uitest.Idle(r))
	if cached := repo.Git("diff", "--cached", "--", "h.txt"); cached != "" {
		t.Errorf("暂存了别的行：\n%s", cached)
	}
	mustText(t, tt, "这一块已经和磁盘上的对不上了，等 diff 重读后再试")
}

// J / K 一处处走过几个文件：最后一处再往下是下一个文件的第一处，键盘跟过去接着按；图片、二进制的 Diff 没有一处处改动，
// J / K 照样换文件；K 走回来停在前一个文件的最后一处；列表滚到、选中走到的那个文件。⌘F8 走的是同一条路，有没有光标都一样。
func TestHunkWalkKeys(t *testing.T) {
	repo := testutil.NewRepo(t, "walk")
	lines := testutil.DemoLines()
	repo.Write("a.txt", strings.Join(lines, "\n")+"\n")
	repo.Write("b.bin", "a\x00b")
	repo.Write("c.txt", strings.Join(lines, "\n")+"\n")
	for i := range 40 {
		repo.Write(fmt.Sprintf("m%02d.txt", i), "m\n")
	}
	repo.Commit("初始提交")
	lines[2], lines[29] = "第 3 行（改过）", "第 30 行（改过）"
	repo.Write("a.txt", strings.Join(lines, "\n")+"\n")
	repo.Write("b.bin", "a\x00c")
	repo.Write("c.txt", strings.Join(lines, "\n")+"\n")
	for i := range 40 {
		repo.Write(fmt.Sprintf("m%02d.txt", i), "改过\n")
	}
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	a.Exec("view.git")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	a.Ed().OpenDiff(r, git.Change{Kind: git.Unstaged, Code: 'M', Path: "a.txt"}, false)
	wait("a.txt 的 diff", func() bool { return diffDoc(a, "") != nil })
	d := diffDoc(a, "")
	focusNewSide(t, tt, d)
	tt.Key(0, wui.KeyEscape)
	edViewOf(d).diff.HunkNav().GoTo(0)

	at := func(what, path string, hunk int) {
		t.Helper()
		wait(what, func() bool {
			d := a.Ed().CurrentDoc()
			return d != nil && uitest.Rel(d) == path && !uitest.Loading(d)
		})
		tt.Frame()
		tt.Frame()
		if hunk < 0 {
			return
		}
		if i, in := edViewOf(a.Ed().CurrentDoc()).diff.HunkNav().Current(); i != hunk || !in {
			t.Fatalf("%s：在第 %d 处 %v，要 %d", what, i, in, hunk)
		}
	}
	tt.Key(0, wui.KeyJ)
	at("J：第二处", "a.txt", 1)
	tt.Key(0, wui.KeyJ)
	at("J：到二进制文件", "b.bin", -1)
	tt.Key(0, wui.KeyJ)
	at("J：到 c.txt 的第一处", "c.txt", 0)
	tt.Key(0, wui.KeyJ)
	at("J：c.txt 的第二处", "c.txt", 1)
	tt.Key(0, wui.KeyK)
	at("K：c.txt 的第一处", "c.txt", 0)
	tt.Key(0, wui.KeyK)
	at("K：回到二进制文件", "b.bin", -1)
	tt.Key(0, wui.KeyK)
	at("K：a.txt 的最后一处", "a.txt", 1)
	tt.Key(wui.Cmd, wui.KeyF8)
	at("⌘F8：到二进制文件", "b.bin", -1)
	a.Exec("diff.nextHunk")
	at("命令：到 c.txt 的第一处", "c.txt", 0)
	focusNewSide(t, tt, a.Ed().CurrentDoc()) // 放上光标，在第一处上面
	tt.Key(wui.Cmd, wui.KeyF8)
	at("有光标时 ⌘F8：从光标算", "c.txt", 0)
	tt.Key(wui.Cmd, wui.KeyF8)
	at("有光标时 ⌘F8", "c.txt", 1)
	tt.Key(wui.Cmd|wui.Shift, wui.KeyF8)
	at("有光标时 ⇧⌘F8", "c.txt", 0)
	if got := uitest.DiffNew(a.Ed().CurrentDoc()).String(); strings.ContainsAny(got, "jk") {
		t.Error("J / K 打进文件里了")
	}

	// 一路走到列表下面看不见的文件：列表跟着滚，那一行露着
	for range 41 {
		a.Exec("diff.nextFile")
		tt.Frame()
	}
	at("⌥J 到最后一个文件", "m39.txt", 0)
	tt.Frame()
	if _, ok := showsIn(tt, "m39.txt", 0, 300); !ok {
		t.Errorf("列表没滚到 m39.txt：%q", tt.Texts())
	}
}
