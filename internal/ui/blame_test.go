package ui

import (
	"slices"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// blameRepo 是一个文件三段历史：Alice 写了 6 行，Bob 改了第 3、4 行，Alice 又改了第 6 行；工作区里第 5 行改了没提交。
func blameRepo(t *testing.T) (*testutil.Repo, [3]string) {
	t.Helper()
	r := testutil.NewRepo(t, "work")
	commit := func(author, msg string, when time.Time) string {
		d := when.Format(time.RFC3339)
		r.Git("add", "-A")
		r.Git("-c", "user.name=x", "commit", "-q", "--author="+author, "--date="+d, "-m", msg)
		return r.Git("rev-parse", "HEAD")
	}
	now := time.Now()
	var h [3]string
	r.Write("a.txt", "one\ntwo\nthree\nfour\nfive\nsix\n")
	h[0] = commit("Alice <alice@example.com>", "先写六行", now.Add(-40*24*time.Hour))
	r.Write("a.txt", "one\ntwo\nTHREE\nFOUR\nfive\nsix\n")
	h[1] = commit("Bob <bob@example.com>", "改大写", now.Add(-10*24*time.Hour))
	r.Write("a.txt", "one\ntwo\nTHREE\nFOUR\nfive\nSIX\n")
	h[2] = commit("Alice <alice@example.com>", "最后一行也大写", now.Add(-2*24*time.Hour))
	r.Write("a.txt", "one\ntwo\nTHREE\nFOUR\nFIVE\nSIX\n")
	return r, h
}

// ⌃⌘B 开 blame：每段一块，按行对齐；未提交的一段标出来；底栏写几次提交；单击一段在右栏历史里选中那次提交，
// 右键打开那次提交里这个文件的 diff；改了没保存时淡下去、顶上说一声，保存后重算；再按一次关掉。
func TestBlameGutter(t *testing.T) {
	r0, h := blameRepo(t)
	a, tt, wait := newUI(t, testutil.Workspace(t, r0.Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	d := a.Ed().OpenFile(r, "a.txt", true)
	wait("读文件", func() bool { return !uitest.Loading(d) })
	tt.Key(wui.Ctrl|wui.Cmd, wui.KeyB)
	if !uitest.BlameShown(d) {
		t.Fatal("⌃⌘B 没开 blame")
	}
	wait("blame", func() bool { return uitest.Blame(d) != nil && tt.HasText("Bob · 10 天前") })
	if !d.UsingEd() {
		t.Fatal("开着 blame 没用 ged 的编辑器")
	}
	if _, last := d.VisibleLines(); last < 5 {
		t.Fatalf("开了装订线，编辑器只看得见 %d 行（没撑满高）", last+1)
	}
	if len(uitest.Blame(d).Lines) != 6 {
		t.Fatalf("blame 有 %d 行", len(uitest.Blame(d).Lines))
	}
	for _, s := range []string{"Alice · 1 个月前", "Alice · 2 天前", "未提交", "blame · 3 次提交", git.Short(h[1])} {
		if !tt.HasText(s) {
			t.Errorf("装订线上没有 %q：%q", s, tt.Texts())
		}
	}
	// 段按行对齐：Bob 那段从第 3 行起，比第一段低两行
	first, ok1 := tt.Find("blame：" + git.Short(h[0]) + " Alice · 1 个月前 先写六行")
	bob, ok2 := tt.Find("blame：" + git.Short(h[1]) + " Bob · 10 天前 改大写")
	if !ok1 || !ok2 {
		t.Fatalf("找不到段：%v %v", ok1, ok2)
	}
	if want := 2 * viewOf(d).ed.RowHeight(); abs32(bob.Y-first.Y-want) > 0.5 {
		t.Errorf("Bob 那段在 %v，第一段在 %v，差应是两行 %v", bob.Y, first.Y, want)
	}
	if want := 2 * viewOf(d).ed.RowHeight(); abs32(bob.H-want) > 0.5 {
		t.Errorf("Bob 那段高 %v，应是两行 %v", bob.H, want)
	}

	// 单击：右栏历史里选中、展开它
	tt.ClickAt(bob.X+bob.W/2, bob.Y+bob.H/2)
	tt.Frame()
	wait("历史里选中", func() bool { return uitest.ExpandedCommit(app.HistOf(r)) == h[1] })
	if !uitest.RightBar(a) || uitest.Layout(a).HistAll {
		t.Errorf("右栏没切到当前仓库的历史：RightBar=%v HistAll=%v", uitest.RightBar(a), uitest.Layout(a).HistAll)
	}

	// 右键：打开这次提交里这个文件的 diff（和 Alice 的第一版比）
	tt.RightClickAt(bob.X+bob.W/2, bob.Y+bob.H/2)
	tt.Frame()
	if err := chooseMenu(t, tt, "打开这次提交里这个文件的 diff"); err != nil {
		t.Fatalf("右键菜单：%v %q", err, shownMenu(t, tt))
	}
	tt.Frame()
	dd := a.Ed().CurrentDoc()
	if uitest.Kind(dd) != docs.Diff || uitest.Change(dd).Commit != h[1] || uitest.Change(dd).Parent != h[0] || uitest.Change(dd).Path != "a.txt" {
		t.Fatalf("打开的是 %v %+v", uitest.Kind(dd), uitest.Change(dd))
	}
	a.Ed().CloseDoc(dd)
	tt.Frame()

	// 改了没保存：淡下去、说一声，不重读；保存后重读，未提交的那段变成两段（第 1、5 行）
	if a.Ed().CurrentDoc() != d {
		t.Fatal("关了 diff 标签没回到 a.txt")
	}
	uitest.Buf(d).Edit(editAt(d, 0, "ONE"))
	tt.Frame()
	if !tt.HasText("改了没保存，blame 的行号可能对不上；保存后重算") {
		t.Errorf("改了没保存没说：%q", tt.Texts())
	}
	a.Ed().Save(d)
	wait("保存后重算", func() bool {
		return !d.Modified() && uitest.Blame(d) != nil && uitest.Blame(d).Lines[0].Hash == git.ZeroHash && !uitest.BlameLoading(d)
	})

	tt.Key(wui.Ctrl|wui.Cmd, wui.KeyB)
	tt.Frame()
	if uitest.BlameShown(d) || tt.HasText("blame · 3 次提交") {
		t.Fatal("再按 ⌃⌘B 没关掉")
	}
	if _, ok := tt.Find("blame 装订线"); ok {
		t.Fatal("关了还有装订线")
	}
}

// editAt 是把第 line 行整行换成 text 的编辑。
func editAt(d *docs.Doc, line int, txt string) text.Edit {
	start := uitest.Buf(d).Offset(text.Pos{Line: line})
	return text.Edit{Start: start, End: start + len(uitest.Line(d, line)), Text: txt}
}

// 行内 blame（设置 Git 页 / view.inlineBlame）：键盘所在的文件标签光标行行尾一条"作者，多久前 · 摘要"
// （四个空格隔开），跟着光标换行；未提交的行写"未提交的改动"；摘要太长截断；改了没保存时拿掉，保存后重读再放；
// 分屏时只放在键盘那组；关掉后没开装订线的标签扔掉读好的 blame，开着装订线的留着。
func TestInlineBlame(t *testing.T) {
	r0, _ := blameRepo(t)
	long := "这是一条特别长的提交摘要，用来看行内 blame 会不会截断：一二三四五六七八九十，一二三四五六七八九十，一二三四五六七八九十，一二三四五"
	r0.Write("b.txt", "x\n")
	r0.Git("add", "b.txt")
	r0.Git("-c", "user.name=x", "commit", "-q", "--author=Carol <carol@example.com>", "-m", long)
	a, tt, wait := newUI(t, testutil.Workspace(t, r0.Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	d := a.Ed().OpenFile(r, "a.txt", true)
	wait("读文件", func() bool { return !uitest.Loading(d) })
	tt.Frame()
	if uitest.Blame(d) != nil || uitest.BlameLoading(d) || uitest.BlameInlay(d).Text != "" {
		t.Fatal("没开就读了 blame")
	}
	cursor := func(d *docs.Doc, line int) {
		at := uitest.Buf(d).Offset(text.Pos{Line: line, Col: 1})
		uitest.Select(d, at, at)
		tt.Frame()
	}
	end := func(d *docs.Doc, line int) int {
		return uitest.Buf(d).Offset(text.Pos{Line: line, Col: len(uitest.Line(d, line))})
	}
	a.Exec("view.inlineBlame")
	if !uitest.Settings(a).InlineBlame {
		t.Fatal("命令没开行内 blame")
	}
	cursor(d, 2)
	wait("行内 blame", func() bool { return uitest.BlameInlay(d).Text != "" })
	if in := uitest.BlameInlay(d); in.Text != "    Bob，10 天前 · 改大写" || in.Offset != end(d, 2) {
		t.Fatalf("第 3 行：%q @%d", in.Text, in.Offset)
	}
	if uitest.BlameShown(d) || tt.HasText("blame · 3 次提交") {
		t.Error("行内 blame 不该开装订线")
	}
	cursor(d, 5)
	if in := uitest.BlameInlay(d); in.Text != "    Alice，2 天前 · 最后一行也大写" || in.Offset != end(d, 5) {
		t.Fatalf("第 6 行：%q", in.Text)
	}
	cursor(d, 4)
	if uitest.BlameInlay(d).Text != "    未提交的改动" {
		t.Fatalf("没提交的第 5 行：%q", uitest.BlameInlay(d).Text)
	}

	// 改了没保存：拿掉；保存后重读、再放（第 1 行成了未提交的）
	uitest.Buf(d).Edit(editAt(d, 0, "ONE"))
	cursor(d, 0)
	if uitest.BlameInlay(d).Text != "" {
		t.Fatalf("改了没保存还放着 %q", uitest.BlameInlay(d).Text)
	}
	a.Ed().Save(d)
	wait("保存后重读", func() bool { return !uitest.BlameLoading(d) && uitest.BlameInlay(d).Text == "    未提交的改动" })

	// 摘要太长：60 个字加…；分屏到右边，键盘跟过去：左边那组的 a.txt 拿掉
	b := a.Ed().OpenFile(r, "b.txt", false)
	wait("读 b.txt", func() bool { return !uitest.Loading(b) })
	a.Ed().SplitDoc(b, app.SideRight)
	cursor(b, 0)
	wait("b.txt 的行内 blame", func() bool { return uitest.BlameInlay(b).Text != "" })
	if want := "    Carol，刚刚 · " + string([]rune(long)[:60]) + "…"; uitest.BlameInlay(b).Text != want {
		t.Fatalf("长摘要：%q", uitest.BlameInlay(b).Text)
	}
	if a.Ed().CurrentDoc() != b || uitest.BlameInlay(d).Text != "" {
		t.Fatalf("分屏后左边那组还放着 %q", uitest.BlameInlay(d).Text)
	}

	// 编辑器右键（右边那组的编辑器中间）照 VS Code 没有 blame（放光标）；两种 blame 走菜单栏的命令
	st, ok := tt.Find("行 1，列 2")
	if !ok {
		t.Fatalf("状态栏没有行列：%q", tt.Texts())
	}
	choose := func(item string) {
		t.Helper()
		tt.RightClickAt(st.X-300, 400)
		tt.Frame()
		if m := shownMenu(t, tt); slices.Contains(m, "显示 blame 装订线") || m[len(m)-1] != "命令面板…" {
			t.Fatalf("编辑器右键 %q", m)
		}
		tt.Key(0, wui.KeyEscape)
		tt.Frame()
		a.Exec(map[string]string{"显示 blame 装订线": "view.blame", "显示行内 blame": "view.inlineBlame"}[item])
		tt.Frame()
	}
	choose("显示 blame 装订线")
	if !uitest.BlameShown(b) || !tt.HasText("blame · 1 次提交") {
		t.Fatal("没开 b.txt 的装订线")
	}

	// 关掉行内的：没开装订线的 a.txt 扔掉 blame，b.txt 的留着；行尾都拿掉
	a.Exec("view.inlineBlame")
	tt.Frame()
	if uitest.Settings(a).InlineBlame || uitest.Blame(d) != nil || uitest.Blame(b) == nil || uitest.BlameInlay(b).Text != "" || !tt.HasText("blame · 1 次提交") {
		t.Fatalf("关掉：开着 %v，a.txt %v，b.txt %v %q", uitest.Settings(a).InlineBlame, uitest.Blame(d) != nil, uitest.Blame(b) != nil, uitest.BlameInlay(b).Text)
	}
	tt.Key(wui.Ctrl|wui.Cmd, wui.KeyB) // 两个都关了：扔掉
	tt.Frame()
	if uitest.BlameShown(b) || uitest.Blame(b) != nil {
		t.Fatalf("关装订线：%v %v", uitest.BlameShown(b), uitest.Blame(b) != nil)
	}
	a.Exec("view.inlineBlame")
	cursor(b, 0) // 右键把光标放到了点的地方（最后的空行）
	wait("再开", func() bool { return uitest.BlameInlay(b).Text != "" })
	choose("显示行内 blame")
	if uitest.Settings(a).InlineBlame || uitest.Blame(b) != nil || uitest.BlameInlay(b).Text != "" {
		t.Fatalf("关行内 blame：%v %v %q", uitest.Settings(a).InlineBlame, uitest.Blame(b) != nil, uitest.BlameInlay(b).Text)
	}
}

// 装订线挑看得见的段：滚到大文件底下时只量视口附近的几段（以前每帧从第一段量到视口），结果和从头量一样。
func TestBlameVisible(t *testing.T) {
	const n, lh = 20000, 17
	cm := &git.BlameCommit{Hash: "a"}
	segs := make([]git.BlameSeg, n)
	for i := range segs {
		segs[i] = git.BlameSeg{Start: i, End: i + 1, Commit: cm}
	}
	for _, scroll := range []int{0, 7, 19000, n - 10} {
		calls := 0
		top := func(line int) float32 { calls++; return float32((line - scroll) * lh) }
		shown, got := blameVisible(segs, n, 600, top)
		want := min(600/lh+1, n-scroll) // 第 scroll 行起到视口底
		if len(shown) != want || got != lh || shown[0].s.Start != scroll || shown[0].top != 0 {
			t.Errorf("滚到 %d：%d 段（要 %d）lh=%v 第一段 %+v", scroll, len(shown), want, got, shown[0])
		}
		if calls > 200 {
			t.Errorf("滚到 %d：量了 %d 次行顶（只该量视口附近）", scroll, calls)
		}
	}
	// 第 4–9 行折起来藏着：它们和后面露着的第 10 行同一个 y，那几段高为 0，跳过
	fold := func(line int) float32 {
		switch {
		case line > 10:
			line -= 6
		case line > 3:
			line = 4
		}
		return float32(line * lh)
	}
	shown, _ := blameVisible(segs[:20], 20, 600, fold)
	if len(shown) != 20-6 || shown[3].s.Start != 3 || shown[4].s.Start != 10 || shown[4].top != 4*lh {
		t.Errorf("折叠：%d 段 %+v", len(shown), shown[3:5])
	}
}
