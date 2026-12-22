package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
)

// diffCase 是一个开着 Diff 标签的临时仓库。
type diffCase struct {
	*testing.T
	m    *testutil.Repo
	a    *App
	r    *Repo
	wait func(string, func() bool)
}

func newDiffCase(t *testing.T, m *testutil.Repo) *diffCase {
	t.Helper()
	a, wait := newTestApp(t, testutil.NamedWorkspace(t, "diff", m.Root))
	c := &diffCase{t, m, a, a.Ws.Repos[0], wait}
	c.refresh()
	return c
}

func (c *diffCase) refresh() {
	c.Helper()
	c.a.Repos().RefreshRepo(c.r, WhyOpen)
	c.wait("读状态", idle(c.r))
}

// bind 等 d 读完、接上文件（界面每帧调 BindDiffEdit）。
func (c *diffCase) bind(d *docs.Doc) *docs.Doc {
	c.Helper()
	c.wait("Diff 能改", func() bool {
		if d.Loading || d.DiffModel == nil {
			return false
		}
		c.a.Ops().BindDiffEdit(d)
		return DiffEditable(d)
	})
	return d
}

func (c *diffCase) open(path string, pin bool) *docs.Doc {
	c.Helper()
	ch, ok := c.r.ChangeOf(path)
	if !ok {
		c.Fatalf("没有 %s 的改动", path)
	}
	d := c.a.Ed().OpenDiff(c.r, ch, pin)
	c.wait("读 diff", func() bool { return !d.Loading })
	return d
}

func (c *diffCase) disk(path, want string) {
	c.Helper()
	if b, _ := os.ReadFile(filepath.Join(c.m.Root, path)); string(b) != want {
		c.Fatalf("磁盘上的 %s：%q，应为 %q", path, b, want)
	}
}

// outside 是别的程序改了文件（修改时间往后挪 sec 秒）。
func (c *diffCase) outside(path, body string, sec int) {
	c.m.Write(path, body)
	at := time.Now().Add(time.Duration(sec) * time.Second)
	os.Chtimes(filepath.Join(c.m.Root, path), at, at)
}

func (c *diffCase) index(path, want string) {
	c.Helper()
	if b := string(git.Blob(c.m.Root, "", path)); b != want {
		c.Fatalf("暂存区的 %s：%q，应为 %q", path, b, want)
	}
}

func (c *diffCase) noAlert() {
	c.Helper()
	if c.a.Win().Alerting() != nil {
		c.Fatalf("不该弹框：%q", c.a.Win().AlertShown().Msg)
	}
}

func changedRepo(t *testing.T) *testutil.Repo {
	m := testutil.NewRepo(t, "proj")
	m.Write("a.txt", "一\n二\n三\n四\n五\n六\n七\n")
	m.Commit("初始")
	m.Write("a.txt", "一\n二改\n三\n四\n五\n六改\n七\n")
	return m
}

// 右边是工作区的 Diff 直接能改，不另开文件标签；一改就固定；⌘S 在 Diff 里存。打开文件时接过 Diff 手里那份，没存的字还在；
// 关掉其中一个不问，最后一个才问。
func TestDiffEditHeld(t *testing.T) {
	c := newDiffCase(t, changedRepo(t))
	a := c.a
	d := c.bind(c.open("a.txt", false))
	f := d.EditDoc
	if n := len(a.Ed().AllDocs()); n != 1 || d.Pinned || f == nil || DiffDirty(d) {
		t.Fatalf("只看着：标签 %d 个，pinned=%v dirty=%v", n, d.Pinned, DiffDirty(d))
	}
	f.Buf.Edit(text.Edit{Text: "零\n"})
	a.Ops().BindDiffEdit(d)
	if !d.Pinned || !DiffDirty(d) || !a.CanRun(Find("file.save")) || a.Ed().DirtyDocs() != 1 {
		t.Fatalf("改了：pinned=%v dirty=%v", d.Pinned, DiffDirty(d))
	}
	a.Exec("file.save")
	c.wait("保存", func() bool { return !f.Modified() })
	c.disk("a.txt", "零\n一\n二改\n三\n四\n五\n六改\n七\n")

	f.Buf.Edit(text.Edit{Text: "没存\n"})
	if got := a.Ed().OpenFile(c.r, "a.txt", true); got != f || !f.Modified() || len(a.Ed().AllDocs()) != 2 {
		t.Fatalf("打开文件该接过 Diff 手里那份：same=%v modified=%v 标签 %d 个", got == f, f.Modified(), len(a.Ed().AllDocs()))
	}
	a.Ed().CloseDoc(f)
	c.noAlert()
	if len(a.Ed().AllDocs()) != 1 || d.EditDoc != f || !DiffDirty(d) {
		t.Fatal("关掉文件标签，Diff 还开着：没存的字留在 Diff 手里")
	}
	c.bind(d)
	a.Ed().CloseDoc(d)
	if a.Ed().GroupOf(d) == nil || len(a.Win().Dialogs()) == 0 {
		t.Fatal("最后一个拿着没存的字的：关之前该问")
	}
}

// 另开着文件标签时 Diff 接的是同一份；关掉 Diff 不问，文件标签不受影响。
func TestDiffEditShared(t *testing.T) {
	c := newDiffCase(t, changedRepo(t))
	f := c.a.Ed().OpenFile(c.r, "a.txt", true)
	c.wait("读文件", func() bool { return f.Buf != nil && !f.Loading })
	d := c.bind(c.open("a.txt", true))
	if d.EditDoc != f {
		t.Fatal("文件开着标签，该用它的")
	}
	f.Buf.Edit(text.Edit{Text: "零\n"})
	c.a.Ed().CloseDoc(d)
	if c.a.Ed().GroupOf(d) != nil || len(c.a.Win().Dialogs()) != 0 || !f.Modified() {
		t.Fatal("文件还开着：关 Diff 不用问，没存的字还在")
	}
}

// 有没存的字时暂存一块：先存盘再暂存，别的块不动。丢弃改的是缓冲区，能撤销，不问。
func TestDiffEditStageDiscard(t *testing.T) {
	c := newDiffCase(t, changedRepo(t))
	d := c.bind(c.open("a.txt", true))
	f := d.EditDoc
	f.Buf.Edit(text.Edit{Text: "零\n"})
	hs := d.DiffModel.Hunks()
	if len(hs) != 3 {
		t.Fatalf("改动：%+v", hs)
	}
	c.a.Ops().StageHunk(d, hs[0])
	c.wait("暂存", idle(c.r))
	c.noAlert()
	c.disk("a.txt", "零\n一\n二改\n三\n四\n五\n六改\n七\n")
	c.index("a.txt", "零\n一\n二\n三\n四\n五\n六\n七\n")
	c.refresh()
	c.wait("重读 diff", func() bool { return !d.Loading && len(d.DiffModel.Hunks()) == 2 })
	c.bind(d)

	// 丢弃：原来没有没存的字，接着存盘；撤销回得来。最后一处也丢了，Diff 还开着
	for range 2 {
		c.a.Ops().DiscardHunk(d, d.DiffModel.Hunks()[0])
		c.noAlert()
		if len(c.a.Win().Dialogs()) != 0 || f.Modified() {
			t.Fatal("丢弃能撤销，不该问，接着存盘")
		}
	}
	c.disk("a.txt", "零\n一\n二\n三\n四\n五\n六\n七\n")
	c.refresh()
	c.wait("重读", func() bool { return !d.Loading })
	if d.Info != "" || d.DiffModel == nil {
		t.Fatalf("在 Diff 里丢了最后一处：该还开着好撤销，%q", d.Info)
	}
	c.bind(d)
	f.Buf.Undo()
	if got := f.Buf.String(); !strings.Contains(got, "六改") {
		t.Fatalf("撤销：%q", got)
	}
	// 有没存的字：丢弃只改不存
	c.a.Ops().DiscardHunk(d, d.DiffModel.Hunks()[0])
	c.disk("a.txt", "零\n一\n二\n三\n四\n五\n六\n七\n")

	// ⌥⌘Z：光标不在改动里不接
	if c.a.Ops().RevertDiffHunk(d, 0) {
		t.Fatal("没有改动了")
	}
}

// 丢弃接着存了盘的，提示上有"撤销"：换回来再存盘；之后又改过的不撤，只说一声。
func TestDiffEditDiscardOffer(t *testing.T) {
	c := newDiffCase(t, changedRepo(t))
	d := c.bind(c.open("a.txt", true))
	f := d.EditDoc
	before := f.Buf.String()
	c.a.Ops().DiscardHunk(d, d.DiffModel.Hunks()[0])
	s := c.a.TakeSaid()
	if s.Text != "已丢弃" || s.Action != "撤销" || f.Buf.String() == before {
		t.Fatalf("提示 %+v", s)
	}
	s.Run()
	if f.Buf.String() != before || f.Modified() || c.a.Said().Kind != SayingDone {
		t.Fatalf("撤销后 %q（没存 %v），提示 %+v", f.Buf.String(), f.Modified(), c.a.Said())
	}
	c.disk("a.txt", before)

	c.a.Ops().DiscardHunk(d, d.DiffModel.Hunks()[0])
	s = c.a.TakeSaid()
	f.Buf.Edit(text.Edit{Text: "零\n"})
	now := f.Buf.String()
	s.Run()
	if f.Buf.String() != now || c.a.Said().Kind != SayingNot {
		t.Fatalf("又改过了还撤：%q，提示 %+v", f.Buf.String(), c.a.Said())
	}
	c.noAlert()
}

// 选中的几行在没存的字上也能暂存、丢弃。
func TestDiffEditLines(t *testing.T) {
	c := newDiffCase(t, changedRepo(t))
	d := c.bind(c.open("a.txt", true))
	f := d.EditDoc
	f.Buf.Edit(text.Edit{Text: "甲\n乙\n"})
	sel := func(i int) {
		d.DiffModel.SetSelectedLines(text.DiffLineRange{Side: text.DiffNew, Start: i, End: i}, true)
	}
	sel(1)
	c.a.Ops().StageLines(d)
	c.wait("暂存", idle(c.r))
	c.noAlert()
	c.index("a.txt", "乙\n一\n二\n三\n四\n五\n六\n七\n")
	c.refresh()
	c.wait("重读", func() bool { return !d.Loading && len(d.DiffModel.Hunks()) == 3 })
	c.bind(d)
	sel(0)
	c.a.Ops().DiscardLines(d)
	if len(c.a.Win().Dialogs()) != 0 {
		t.Fatal("能撤销，不该问")
	}
	c.disk("a.txt", "乙\n一\n二改\n三\n四\n五\n六改\n七\n")
	f.Buf.Undo()
	if got := f.Buf.String(); !strings.HasPrefix(got, "甲\n乙\n") {
		t.Fatalf("撤销：%q", got)
	}
}

// 全暂存了：Diff 写没有改动了；有没存的字时不换掉。
func TestDiffEditGone(t *testing.T) {
	c := newDiffCase(t, changedRepo(t))
	d := c.bind(c.open("a.txt", true))
	f := d.EditDoc
	f.Buf.Edit(text.Edit{Text: "零\n"})
	c.m.Git("add", "a.txt")
	c.refresh()
	c.wait("重读", func() bool { return !d.Loading })
	if d.Info != "" || !DiffDirty(d) {
		t.Fatalf("有没存的字不该换成说明：%q dirty=%v", d.Info, DiffDirty(d))
	}
	c.bind(d)
	f.Buf.Undo()
	c.m.Write("b.txt", "x\n")
	c.refresh()
	c.wait("写没有改动了", func() bool { return !d.Loading && d.Info == GoneNote })
}

// 磁盘上被别处改了：没有没存的字就跟着重读，有就标冲突、不覆盖。
func TestDiffEditOutside(t *testing.T) {
	c := newDiffCase(t, changedRepo(t))
	d := c.bind(c.open("a.txt", true))
	c.outside("a.txt", "外面改的\n", 1)
	c.refresh()
	c.wait("跟着重读", func() bool {
		c.a.Ops().BindDiffEdit(d)
		return DiffEditable(d) && d.DiffModel.New.String() == "外面改的\n"
	})
	f := d.EditDoc
	f.Buf.Edit(text.Edit{Text: "我的\n"})
	c.outside("a.txt", "又改了\n", 2)
	c.refresh()
	c.wait("标冲突", func() bool { return f.Conflict })
	if got := f.Buf.String(); got != "我的\n外面改的\n" {
		t.Fatalf("没存的字不该丢：%q", got)
	}
	c.disk("a.txt", "又改了\n")
	c.a.Ed().Reload(f)
	c.wait("重新读取", func() bool {
		c.a.Ops().BindDiffEdit(d)
		return DiffEditable(d) && d.DiffModel.New.String() == "又改了\n" && !d.EditDoc.Conflict
	})
}

// 改不了的：已暂存的、提交里的、符号链接、删掉的；能改的：未跟踪的空文件、CRLF（存回去还是 CRLF）、比较两个文件。
func TestDiffEditKinds(t *testing.T) {
	m := changedRepo(t)
	m.Write("crlf.txt", "a\r\nb\r\n")
	m.Write("gone.txt", "x\n")
	os.Symlink("a.txt", filepath.Join(m.Root, "link"))
	m.Commit("二")
	m.Write("crlf.txt", "a\r\nB\r\n")
	m.Write("empty.txt", "")
	os.Remove(filepath.Join(m.Root, "gone.txt"))
	os.Remove(filepath.Join(m.Root, "link"))
	os.Symlink("crlf.txt", filepath.Join(m.Root, "link"))
	m.Write("s.txt", "s\n")
	m.Git("add", "s.txt")
	c := newDiffCase(t, m)
	for _, p := range []string{"s.txt", "gone.txt", "link"} {
		d := c.open(p, true)
		c.a.Ops().BindDiffEdit(d)
		if DiffEditable(d) || d.EditDoc != nil {
			t.Errorf("%s 不该能改", p)
		}
		c.a.Ws.saying = Saying{}
		c.a.Ops().SayDiffLocked(d)
		if c.a.Ws.saying.Text == "" {
			t.Errorf("%s：打字该说为什么改不了", p)
		}
	}
	d := c.bind(c.open("crlf.txt", true))
	d.EditDoc.Buf.Edit(text.Edit{Text: "0\n"})
	c.a.Exec("file.save")
	c.wait("保存", func() bool { return !d.EditDoc.Modified() })
	c.disk("crlf.txt", "0\r\na\r\nB\r\n")
	c.refresh()
	c.wait("重读", func() bool { return !d.Loading })
	c.bind(d)
	c.a.Ops().StageHunk(d, d.DiffModel.Hunks()[0])
	c.wait("暂存", idle(c.r))
	c.noAlert()
	c.index("crlf.txt", "0\r\na\r\nb\r\n")
	if d := c.open("empty.txt", true); d.Info == "" {
		c.bind(d)
	} else {
		t.Errorf("空的未跟踪文件该能直接写：%q", d.Info)
	}
}

// .gitattributes 写着 eol=crlf（或 core.autocrlf=true）的文件：磁盘上是 CRLF，暂存区里是 LF。暂存一块、暂存几行放进去的也是 LF，
// 都暂存完就没有未暂存的了；整个文件真从 LF 换成了 CRLF 时，也只暂存看得到的那处改动。暂存区里本来就是 CRLF 的，
// text=auto 时 git add 留着 CRLF，这里也一样。
func TestStageHunkEOL(t *testing.T) {
	for _, tc := range []struct{ name, attr, nl string }{
		{"eol=crlf", "*.bat text eol=crlf\n", "\n"}, {"换了换行符", "", "\n"}, {"暂存区里是 CRLF", "* text=auto\n", "\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := testutil.NewRepo(t, "eol")
			stored := func(s string) string { return strings.ReplaceAll(s, "\n", tc.nl) }
			m.Write("a.bat", stored("a\nb\nc\n"))
			m.Commit("初始")
			m.Write(".gitattributes", tc.attr)
			m.Write("a.bat", "A\r\nb\r\nc\r\nd\r\n")
			c := newDiffCase(t, m)
			d := c.bind(c.open("a.bat", true))
			c.a.Ops().StageHunk(d, d.DiffModel.Hunks()[0])
			c.wait("暂存这一块", idle(c.r))
			c.noAlert()
			c.index("a.bat", stored("A\nb\nc\n"))
			c.wait("重读", func() bool { return !d.Loading && len(d.DiffModel.Hunks()) == 1 })
			c.bind(d)
			d.DiffModel.SetSelectedLines(text.DiffLineRange{Side: text.DiffNew, Start: 3, End: 3}, true)
			c.a.Ops().StageLines(d)
			c.wait("暂存这一行", idle(c.r))
			c.noAlert()
			c.index("a.bat", stored("A\nb\nc\nd\n"))
			if _, left := c.r.ChangeOf("a.bat"); tc.attr != "" && c.r.Status.Unstaged != 0 {
				t.Errorf("都暂存了，还有未暂存的 %v", left)
			}
		})
	}
}

// 暂存、丢弃一块和选中的几行都按视图里看到的行算：单独的 \r 在视图里也是换行，补丁不能差出几行去；CRLF 的文件加上、去掉
// 末尾的换行时，不多出一个 \r、不混进 \n。
func TestStageHunkSameLinesAsView(t *testing.T) {
	for _, tc := range []struct{ name, index, disk, first string }{
		{"前面有单独的 \\r", "a\rb\nc\nd\ne\nf\ng\nh\ni\nj\n", "a\rb\nc\nD\nE\nf\ng\nh\nI\nj\n", "a\rb\nc\nD\nE\nf\ng\nh\ni\nj\n"},
		{"改的行里有单独的 \\r", "a\nb\rc\nd\n", "a\nb\rC\nd\n", "a\nb\rC\nd\n"},
		{"都是单独的 \\r", "a\rb\rc", "a\rB\rc", "a\rB\rc"},
		{"CRLF 去掉末尾换行", "a\r\nb\r\n", "a\r\nb", "a\r\nb"},
		{"CRLF 加上末尾换行", "a\r\nb", "a\r\nb\r\n", "a\r\nb\r\n"},
		{"CRLF 末尾没有换行，后面加一行", "a\r\nb", "a\r\nb\r\nc", "a\r\nb\r\nc"},
	} {
		open := func(t *testing.T) (*diffCase, *docs.Doc, text.DiffHunk) {
			m := testutil.NewRepo(t, "view")
			m.Write("a.x", tc.index)
			m.Commit("初始")
			m.Write("a.x", tc.disk)
			c := newDiffCase(t, m)
			d := c.bind(c.open("a.x", true))
			return c, d, d.DiffModel.Hunks()[0]
		}
		t.Run(tc.name, func(t *testing.T) {
			c, d, h := open(t)
			c.a.Ops().StageHunk(d, h)
			c.wait("暂存这一块", idle(c.r))
			c.noAlert()
			c.index("a.x", tc.first)
		})
		t.Run(tc.name+"：选中的行", func(t *testing.T) {
			c, d, h := open(t)
			side, from, to := text.DiffNew, h.NewStart, h.NewEnd
			if from == to {
				side, from, to = text.DiffOld, h.OldStart, h.OldEnd
			}
			d.DiffModel.SetSelectedLines(text.DiffLineRange{Side: side, Start: from, End: to - 1}, true)
			c.a.Ops().StageLines(d)
			c.wait("暂存选中的行", idle(c.r))
			c.noAlert()
			c.index("a.x", tc.first)
		})
	}
}

// git add 会转换内容的文件（.gitattributes 的 working-tree-encoding、filter，混着两种换行又要转换的）：磁盘上的一块
// 原样放进暂存区就坏了，不放，说要暂存整个文件。
func TestStageHunkConverted(t *testing.T) {
	for _, tc := range []struct{ name, attr, index, disk string }{
		{"编码", "*.x working-tree-encoding=GBK\n", "一\n二\n三\n", "\xd2\xbb\n\xb6\xfe\xb6\xfe\n\xc8\xfd\n"}, // 一 二二 三
		{"filter", "*.x filter=up\n", "ONE\nTWO\n", "one\ntwo more\n"},
		{"混着的换行", "*.x text\n", "a\nb\nc\n", "a\nB\r\nc\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := testutil.NewRepo(t, "conv")
			m.Git("config", "filter.up.clean", "tr a-z A-Z")
			m.Write("a.x", tc.index)
			m.Commit("初始")
			m.Write(".gitattributes", tc.attr)
			m.Write("a.x", tc.disk)
			c := newDiffCase(t, m)
			d := c.bind(c.open("a.x", true))
			refused := func(what string) {
				t.Helper()
				c.wait(what, idle(c.r))
				c.index("a.x", tc.index)
				if al := c.a.Win().AlertShown(); al.Msg != "a.x 放进暂存区时 git 要转换内容（编码、换行或 filter），只能暂存整个文件。" {
					t.Fatalf("%s：%+v", what, al)
				}
				c.a.Win().Dismiss(c.a.Win().Alerting())
			}
			c.a.Ops().StageHunk(d, d.DiffModel.Hunks()[0])
			refused("暂存这一块")
			d.DiffModel.SetSelectedLines(text.DiffLineRange{Side: text.DiffNew, Start: 1, End: 1}, true)
			c.a.Ops().StageLines(d)
			refused("暂存选中的行")

			f := c.a.Ed().OpenFile(c.r, "a.x", true) // 编辑器里速览改动的卡也一样
			c.wait("读文件", func() bool { return f.Buf != nil && !f.Loading && f.Base != nil })
			if !c.a.Ed().TogglePeek(f, 1) {
				t.Fatal("第 2 行没有改动")
			}
			c.a.Ed().PeekStage()
			c.wait("暂存卡上这一块", func() bool { return c.a.Win().Alerting() != nil })
			refused("暂存卡上这一块")
		})
	}
}

// 比较两个文件：右边能改，存的是右边那个；有冲突的文件在 Diff 里也能改。
func TestDiffEditCompareConflict(t *testing.T) {
	m := changedRepo(t)
	m.Write("b.txt", "乙\n")
	m.Commit("二")
	m.Git("switch", "-q", "-c", "other")
	m.Write("b.txt", "乙 other\n")
	m.Commit("other")
	m.Git("switch", "-q", "main")
	m.Write("b.txt", "乙 main\n")
	m.Commit("main")
	exec.Command("git", "-C", m.Root, "merge", "other").Run() // 有冲突，退出码 1
	c := newDiffCase(t, m)
	d := c.bind(c.a.Tree().CompareFiles(filepath.Join(m.Root, "b.txt"), filepath.Join(m.Root, "a.txt")))
	d.EditDoc.Buf.Edit(text.Edit{Text: "右\n"})
	c.a.Exec("file.save")
	c.wait("保存", func() bool { return !d.EditDoc.Modified() })
	c.disk("a.txt", "右\n一\n二改\n三\n四\n五\n六改\n七\n")

	if ch, _ := c.r.ChangeOf("b.txt"); ch.Kind != git.Conflict {
		t.Fatalf("该有冲突：%+v", ch)
	}
	d = c.bind(c.open("b.txt", true))
	n := d.EditDoc.Buf.Len()
	d.EditDoc.Buf.Edit(text.Edit{Start: 0, End: n, Text: "合好了\n"})
	c.a.Exec("file.save")
	c.wait("保存", func() bool { return !d.EditDoc.Modified() })
	c.disk("b.txt", "合好了\n")
}

// 三个仓库各自的 Diff 改各自的文件，全部保存都写到；Diff 手里没存的字算进离开工作区前要问的。
func TestDiffEditThreeRepos(t *testing.T) {
	alpha, beta, _, ws := testutil.ThreeRepos(t)
	a, wait := newTestApp(t, ws)
	for _, r := range a.Ws.Repos {
		a.Repos().RefreshRepo(r, WhyOpen)
		wait("读状态", idle(r))
	}
	for i, p := range []string{"alpha.txt", "beta.go"} {
		c := &diffCase{t, nil, a, a.Ws.Repos[i], wait}
		c.bind(c.open(p, true)).EditDoc.Buf.Edit(text.Edit{Text: "// 改 " + p + "\n"})
	}
	if n := a.Ed().DirtyDocs(); n != 2 {
		t.Fatalf("没存的文件 %d 个，应为 2", n)
	}
	a.Ed().SaveAll()
	wait("全部保存", func() bool { return a.Ed().DirtyDocs() == 0 })
	for p, root := range map[string]string{"alpha.txt": alpha.Root, "beta.go": beta.Root} {
		if b, _ := os.ReadFile(filepath.Join(root, p)); !strings.HasPrefix(string(b), "// 改 "+p+"\n") {
			t.Errorf("%s：%q", p, b)
		}
	}
}

// 就地编辑着的 Diff 不拿不带修饰键的跳改动键（默认的 J / K）：那是要打的字。别的绑定原样留着。
func TestDiffEditBindings(t *testing.T) {
	plain := func(bs []text.Binding) (n int) {
		for _, b := range bs {
			if (b.Command == text.NextHunk || b.Command == text.PreviousHunk) && b.Mods&(ui.Cmd|ui.Ctrl|ui.Alt) == 0 {
				n++
			}
		}
		return n
	}
	all, ed := System.Keys().DiffBindings(), System.Keys().DiffEditBindings()
	if plain(all) != 2 {
		t.Fatalf("Diff 平时该有 J / K 两条跳改动：%d", plain(all))
	}
	if plain(ed) != 0 || len(ed) != len(all)-2 {
		t.Fatalf("就地编辑时该去掉这两条、别的留着：%d 条里还有 %d 条，平时 %d 条", len(ed), plain(ed), len(all))
	}
}
