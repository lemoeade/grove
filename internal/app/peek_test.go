package app

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
)

// 行 → 块：块里的行；纯删除的块算它标记的那一行（删在它上面），删在文件末尾的标在最后一行；块外是 -1。
func TestPeekHunkAt(t *testing.T) {
	hs := []text.DiffHunk{
		{OldStart: 1, OldEnd: 2, NewStart: 1, NewEnd: 3},  // 改了一行成两行：新 1、2
		{OldStart: 5, OldEnd: 7, NewStart: 6, NewEnd: 6},  // 删了两行，标在新第 6 行
		{OldStart: 9, OldEnd: 10, NewStart: 8, NewEnd: 8}, // 删在末尾（新文件 8 行）：标在第 7 行
	}
	for _, c := range []struct{ line, want int }{
		{0, -1}, {1, 0}, {2, 0}, {3, -1}, {5, -1}, {6, 1}, {7, 2},
	} {
		if got := HunkAt(hs, c.line, 8); got != c.want {
			t.Errorf("第 %d 行 → %d，应为 %d", c.line, got, c.want)
		}
	}
	if HunkAt(nil, 0, 1) != -1 {
		t.Error("没有块")
	}
}

// peekRepo 是一个改了两处（第 2 行改了、第 8 行后面加了一行）的临时仓库，打开 a.txt 等它读好（有 HEAD 的对比基准）。
func peekRepo(t *testing.T) (*App, *Repo, *testutil.Repo, func(string, func() bool)) {
	t.Helper()
	repo := testutil.NewRepo(t, "peek")
	repo.Write("a.txt", "1\n2\n3\n4\n5\n6\n7\n8\n9\n")
	repo.Commit("base")
	repo.Write("a.txt", "1\n二\n3\n4\n5\n6\n7\n8\n八点五\n9\n")
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))
	return a, r, repo, wait
}

// 改动块的缓存是进程共用的（最多记 4 个标签）：标签关了、窗口关了（换工作区也走 Close）要把它的那条拿掉，
// 不然关掉的标签的缓冲区和 HEAD 那份一直被缓存拿着。
func TestHunkCacheDropsClosedDocs(t *testing.T) {
	repo := testutil.NewRepo(t, "hunkcache")
	repo.Write("a.txt", "1\n2\n3\n")
	repo.Write("b.txt", "1\n2\n3\n")
	repo.Commit("base")
	repo.Write("a.txt", "1\n二\n3\n")
	repo.Write("b.txt", "1\n2\n三\n")
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	r := a.Ws.Repos[0]
	cached := func(d *docs.Doc) bool {
		return slices.ContainsFunc(a.W.Proc.shared.peek, func(c *peekCache) bool { return c.d == d })
	}
	d := a.Ed().OpenFile(r, "a.txt", true)
	e := a.Ed().OpenFile(r, "b.txt", true)
	wait("读好", func() bool { return d.Buf != nil && d.Base != nil && e.Buf != nil && e.Base != nil })
	if len(a.Ed().DocHunks(d)) != 1 || len(a.Ed().DocHunks(e)) != 1 || !cached(d) || !cached(e) {
		t.Fatal("两个标签的改动块都该记着")
	}
	a.Ed().RemoveDoc(d)
	if cached(d) {
		t.Error("关掉的标签还在改动块的缓存里")
	}
	if !cached(e) {
		t.Error("还开着的标签被拿掉了")
	}
	a.Close()
	if cached(e) {
		t.Error("窗口关了，它的标签还在改动块的缓存里")
	}
}

// 卡开 / 关：点块里的行开，再点同一块关；块外不开。还原：Buffer 那段换回 HEAD 的，文件变脏，⌘Z 撤回；卡留在下一块，没块了就关。
// 光标挪到别处（点了编辑器别处）卡关；光标停到某块开头（上 / 下一处改动）卡跟过去。
func TestPeekRevert(t *testing.T) {
	a, r, _, wait := peekRepo(t)
	d := a.Ed().OpenFile(r, "a.txt", true)
	wait("读 a.txt", func() bool { return d.Buf != nil && d.Base != nil })
	if hs := a.Ed().DocHunks(d); len(hs) != 2 {
		t.Fatalf("块：%+v", hs)
	}
	if a.Ed().TogglePeek(d, 4) || a.Ws.Editor.Peek.Doc != nil {
		t.Fatal("块外不开")
	}
	if !a.Ed().TogglePeek(d, 1) || a.Ws.Editor.Peek.Doc != d || a.Ws.Editor.Peek.Hunk != 0 {
		t.Fatalf("点第 2 行：%+v", a.Ws.Editor.Peek)
	}
	if !a.Ed().TogglePeek(d, 1) || a.Ws.Editor.Peek.Doc != nil {
		t.Fatal("再点同一块该关")
	}

	// 上 / 下一处改动：卡跟过去；点了别处：关
	a.Ed().TogglePeek(d, 1)
	a.Ed().PeekStep(1)
	if _, i, n, ok := a.Ed().PeekHunk(d); !ok || i != 1 || n != 2 || d.CaretPos().Line != 8 {
		t.Fatalf("↓：%d/%d 光标 %v", i, n, d.CaretPos())
	}
	d.GoTo(text.Pos{Line: 1}) // 上一处改动（text.PreviousHunk 要建过编辑器才认得 DiffBase）停到块的开头
	a.Ed().SyncPeek(d)
	if a.Ws.Editor.Peek.Doc != d || a.Ws.Editor.Peek.Hunk != 0 {
		t.Fatalf("上一处改动后卡该跟到第 1 块：%+v", a.Ws.Editor.Peek)
	}
	d.GoTo(text.Pos{Line: 5, Col: 0})
	a.Ed().SyncPeek(d)
	if a.Ws.Editor.Peek.Doc != nil {
		t.Fatal("光标挪到块外该关")
	}

	// 还原第 1 块
	a.Ed().TogglePeek(d, 1)
	a.Ed().PeekRevert()
	if got := d.Buf.Line(1); got != "2" {
		t.Errorf("还原后第 2 行 %q", got)
	}
	if !d.Modified() {
		t.Error("还原后文件该变脏")
	}
	if _, i, n, ok := a.Ed().PeekHunk(d); !ok || i != 0 || n != 1 {
		t.Errorf("还剩一块，卡该在它上面：%v %d/%d", ok, i, n)
	}
	d.Exec(text.Undo)
	if got := d.Buf.Line(1); got != "二" {
		t.Errorf("⌘Z 后第 2 行 %q", got)
	}
	// 两块都还原：没块了就关
	a.Ed().TogglePeek(d, 8)
	a.Ed().PeekRevert()
	if _, i, n, ok := a.Ed().PeekHunk(d); !ok || i != 0 || n != 1 {
		t.Errorf("还原最后一块后卡该落到剩下那块：%v %d/%d", ok, i, n)
	}
	a.Ed().PeekRevert()
	if a.Ws.Editor.Peek.Doc != nil || d.Buf.String() != d.Base.String() {
		t.Errorf("全还原后卡该关、内容同 HEAD：%+v %q", a.Ws.Editor.Peek, d.Buf.String())
	}
}

// 暂存一块：没保存时不做；保存了以后 git apply --cached，暂存区里只有这一块，工作区不动。在 Diff 中打开：停在同一块。
func TestPeekStage(t *testing.T) {
	a, r, repo, wait := peekRepo(t)
	d := a.Ed().OpenFile(r, "a.txt", true)
	wait("读 a.txt", func() bool { return d.Buf != nil && d.Base != nil })
	a.Ed().TogglePeek(d, 8)
	d.GoTo(text.Pos{Line: 8})
	a.Ws.Editor.Peek.sel = d.Selection()
	d.Insert("x")
	a.Ed().PeekStage()
	if r.Ops.Busy != "" || len(r.Ops.Queue) != 0 {
		t.Fatal("没保存不该暂存")
	}
	d.Exec(text.Undo)
	if d.Modified() {
		t.Fatalf("撤回后该是干净的：%q", d.Buf.String())
	}
	a.Ed().ClosePeek()
	a.Ed().TogglePeek(d, 8)
	if a.Ws.Editor.Peek.Doc != d || a.Ws.Editor.Peek.Hunk != 1 {
		t.Fatalf("卡：%+v", a.Ws.Editor.Peek)
	}
	a.Ed().PeekStage()
	wait("暂存", func() bool { return idle(r)() && strings.Contains(repo.Git("diff", "--cached"), "八点五") })
	cached := repo.Git("diff", "--cached")
	if strings.Contains(cached, "二") || !strings.Contains(cached, "+八点五") {
		t.Errorf("暂存区该只有第 2 块：%s", cached)
	}
	if wt := repo.Git("diff"); !strings.Contains(wt, "+二") || strings.Contains(wt, "八点五") {
		t.Errorf("工作区剩第 1 块没暂存：%s", wt)
	}

	// 在 Diff 中打开：未暂存的 diff 里只剩第 1 块，停在它上面
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))
	a.Ed().TogglePeek(d, 1)
	a.Ed().PeekOpenDiff()
	dd := a.Ed().CurrentDoc()
	if dd == nil || dd == d || dd.HunkLine != 2 || !dd.ToHunk || a.Ws.Editor.Peek.Doc != nil {
		t.Fatalf("Diff 标签：%+v", dd)
	}
	wait("读 diff", func() bool { return dd.DiffModel != nil })
	if hs, line := dd.DiffModel.Hunks(), dd.HunkLine-1; len(hs) == 0 || (hs[0].NewEnd <= line && hs[0].NewStart < line) {
		t.Errorf("该停在第 1 块：第 %d 行，改动 %+v", line, hs)
	}
}

// 工作区里是 CRLF、提交里是 LF 的文件（core.autocrlf）：放进暂存区的那一块也是 LF，不混着。
func TestPeekStageCRLF(t *testing.T) {
	r0 := testutil.NewRepo(t, "crlf")
	r0.Git("config", "core.autocrlf", "true")
	r0.Write("a.txt", "1\r\n2\r\n3\r\n")
	r0.Commit("初始")
	r0.Write("a.txt", "1\r\n二\r\n3\r\n")
	a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))
	d := a.Ed().OpenFile(r, "a.txt", true)
	wait("读文件", func() bool { return d.Buf != nil && !d.Loading && d.Base != nil })
	if !a.Ed().TogglePeek(d, 1) {
		t.Fatal("第 2 行没有改动")
	}
	a.Ed().PeekStage()
	wait("暂存", func() bool {
		return a.Win().Alerting() != nil || idle(r)() && strings.Contains(a.Ws.saying.Text, "暂存这一块")
	})
	if got := r0.Git("show", ":a.txt"); got != "1\n二\n3" && got != "1\n二\n3\n" {
		t.Fatalf("暂存区里是 %q，提示 %+v", got, a.Win().AlertShown())
	}
}

// 磁盘上刚被别的程序改了、标签还没重读：卡上看到的不是磁盘上的那几行，不暂存，说对不上了。
func TestPeekStageChangedOnDisk(t *testing.T) {
	a, r, repo, wait := peekRepo(t)
	d := a.Ed().OpenFile(r, "a.txt", true)
	wait("读 a.txt", func() bool { return d.Buf != nil && d.Base != nil })
	a.Ed().TogglePeek(d, 1)
	repo.Write("a.txt", "1\n没看过的一行\n3\n4\n5\n6\n7\n8\n八点五\n9\n")
	a.Ed().PeekStage()
	wait("做完", func() bool {
		return a.Win().Alerting() != nil || strings.Contains(a.Ws.saying.Text, "暂存这一块") && idle(r)()
	})
	if cached := repo.Git("diff", "--cached"); cached != "" || a.Win().Alerting() == nil {
		t.Fatalf("暂存了没看过的内容：%s", cached)
	}
}

// peek.go：PeekStage 在 apply.whitespace=error 下照常暂存，且与并发 d.Moved 在 -race 下无数据竞争。
func TestPeekStageWhitespaceAndMove(t *testing.T) {
	r0 := testutil.NewRepo(t, "peekws")
	r0.Write("a.txt", "line1\nline2\nline3\n")
	r0.Commit("init")
	r0.Git("config", "apply.whitespace", "error")
	// 改动行带尾随空格
	r0.Write("a.txt", "line1\nline2 changed   \nline3\n")

	a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))

	d := a.Ed().OpenFile(r, "a.txt", true)
	wait("读文件", func() bool { return d.Buf != nil && !d.Loading && d.Base != nil })
	if !a.Ed().TogglePeek(d, 1) {
		t.Fatal("未能在第 2 行打开 peek")
	}
	a.Ed().PeekStage()
	wait("暂存完成", func() bool {
		return idle(r)() && strings.Contains(a.Ws.saying.Text, "暂存这一块") || a.Win().Alerting() != nil
	})
	if a.Win().Alerting() != nil {
		t.Fatalf("apply.whitespace=error 下 PeekStage 失败：%+v", a.Win().AlertShown())
	}
	if staged := r0.Git("diff", "--cached", "--", "a.txt"); !strings.Contains(staged, "+line2 changed   ") {
		t.Fatalf("带尾随空格的块未成功暂存：%q", staged)
	}

	// 并发调用 d.Moved 验证 -race 下无数据竞争
	r0.Write("a.txt", "line1\nline2 changed   \nline3 changed\n")
	d2 := a.Ed().OpenFile(r, "a.txt", true)
	a.Ed().Reload(d2)
	wait("重读", func() bool { return d2.Buf != nil && !d2.Loading && d2.Base != nil })
	if a.Ed().TogglePeek(d2, 2) {
		a.Ed().PeekStage()
		d2.Moved("moved.txt") // 立即在主线程改名，后台 goroutine 不应读 d2.Rel/d2.Abs
		wait("等待告警或空闲", func() bool { return a.Win().Alerting() != nil || idle(r)() })
		a.Win().Dismiss(a.Win().Alerting())
	}
}

// UTF-16 的文件从编辑器的改动卡上暂存一块：行按解码后的算（原样的字节里 \r、\n 中间隔着 0，“上”“不”里又有这两个字节），暂存区里只有那一块变了。
func TestPeekStageUTF16(t *testing.T) {
	for _, enc := range []textenc.Encoding{textenc.UTF16LE, textenc.UTF16BE, textenc.UTF16LENoBOM} {
		for _, nl := range []string{"\n", "\r\n", "\r"} {
			t.Run(string(enc)+strconv.Quote(nl), func(t *testing.T) {
				text := func(s string) string { return string(textenc.EncodeUTF16(strings.ReplaceAll(s, "\n", nl), enc)) }
				m := testutil.NewRepo(t, "utf16")
				m.Write("a.txt", text("a 上\nbc 不\nd\ne 下\n"))
				m.Commit("初始")
				m.Write("a.txt", text("a 上\nBC 不上\nd\nE 下\n"))
				c := newDiffCase(t, m)
				f := c.a.Ed().OpenFile(c.r, "a.txt", true)
				c.wait("读文件", func() bool { return f.Buf != nil && !f.Loading && f.Base != nil })
				if !c.a.Ed().TogglePeek(f, 1) {
					t.Fatal("第 2 行没有改动")
				}
				c.a.Ed().PeekStage()
				c.wait("暂存卡上这一块", func() bool {
					return c.a.Win().Alerting() != nil || string(git.Blob(m.Root, "", "a.txt")) != text("a 上\nbc 不\nd\ne 下\n")
				})
				c.noAlert()
				c.index("a.txt", text("a 上\nBC 不上\nd\ne 下\n"))
			})
		}
	}
}

// 仓库里存成 UTF-8、工作区里是 UTF-16 的（working-tree-encoding）：两边原样的字节按行对不上，说要转换、只能暂存整个文件。
func TestPeekStageConvertedUTF16(t *testing.T) {
	m := testutil.NewRepo(t, "wte")
	m.Write("a.txt", "a\nb\nc\n")
	m.Commit("初始")
	m.Write(".gitattributes", "*.txt working-tree-encoding=UTF-16LE-BOM\n")
	m.Write("a.txt", string(textenc.Encode("a\nB\nc\n", textenc.UTF16LE)))
	c := newDiffCase(t, m)
	f := c.a.Ed().OpenFile(c.r, "a.txt", true)
	c.wait("读文件", func() bool { return f.Buf != nil && !f.Loading && f.Base != nil })
	if !c.a.Ed().TogglePeek(f, 1) {
		t.Fatal("第 2 行没有改动")
	}
	c.a.Ed().PeekStage()
	c.wait("说不能暂存", func() bool { return c.a.Win().Alerting() != nil })
	if al := c.a.Win().AlertShown(); al.Msg != "a.txt 放进暂存区时 git 要转换内容（编码、换行或 filter），只能暂存整个文件。" {
		t.Errorf("%+v", al)
	}
	c.index("a.txt", "a\nb\nc\n")
}
