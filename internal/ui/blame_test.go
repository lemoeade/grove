package ui

import (
	"os"
	"slices"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/ged"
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

// editAt 是把第 line 行整行换成 text 的编辑。
func editAt(d *docs.Doc, line int, txt string) text.Edit {
	start := uitest.Buf(d).Offset(text.Pos{Line: line})
	return text.Edit{Start: start, End: start + len(uitest.Line(d, line)), Text: txt}
}

// 状态栏 blame（默认开）：三个仓库各开一个文件，写的是当前标签光标所在行的"作者，多久前"，跟着光标换；没提交的行只写一句；
// 改了没保存时不写；点了在那个仓库的历史里选中那次提交；没跟踪的文件不读；关掉设置就没有了、读好的扔掉。
func TestBlameStatus(t *testing.T) {
	r0, h := blameRepo(t)
	r0.Write("new.txt", "n\n")
	roots := []string{r0.Root}
	for _, who := range []string{"Dave", "Erin"} {
		x := testutil.NewRepo(t, who)
		x.Write("a.txt", "x\n")
		x.Git("add", "-A")
		x.Git("-c", "user.name=x", "commit", "-q", "--author="+who+" <e@example.com>", "-m", "init")
		roots = append(roots, x.Root)
	}
	a, tt, wait := newUI(t, testutil.Workspace(t, roots...), "")
	if uitest.Settings(a).BlameStatus {
		t.Error("状态栏的默认该关着")
	}
	uitest.Settings(a).NoInlineBlame, uitest.Settings(a).BlameStatus = true, true
	rs := uitest.Repos(a)
	for _, r := range rs {
		a.Repos().RefreshRepo(r, app.WhyManual)
		wait("git status", uitest.Idle(r))
	}
	open := func(i int, p string) *docs.Doc {
		d := a.Ed().OpenFile(rs[i], p, true)
		wait("读文件", func() bool { return !uitest.Loading(d) })
		return d
	}
	d := open(0, "a.txt")
	// 接着就换走：第一个还没读完的被顶掉，切回来要能再读
	tt.Frame()
	open(1, "a.txt")
	wait("Dave", func() bool { tt.Frame(); return tt.HasText("blame：Dave，刚刚") })
	open(2, "a.txt")
	wait("Erin", func() bool { tt.Frame(); return tt.HasText("blame：Erin，刚刚") })
	d = open(0, "a.txt")
	cursor := func(line int) {
		at := uitest.Buf(d).Offset(text.Pos{Line: line, Col: 1})
		uitest.Select(d, at, at)
		tt.Frame()
	}
	cursor(2)
	wait("Bob", func() bool { tt.Frame(); return tt.HasText("blame：Bob，10 天前") })
	if uitest.BlameInlay(d).Text != "" || uitest.BlameShown(d) {
		t.Error("状态栏的不该开行内 blame、装订线")
	}
	cursor(4)
	if !tt.HasText("未提交的改动") {
		t.Errorf("没提交的第 5 行：%q", tt.Texts())
	}
	cursor(2)
	mustClick(t, tt, "blame：Bob，10 天前")
	wait("历史里选中", func() bool { return uitest.OpenCommits(app.HistOf(rs[0]))[h[1]] })

	uitest.Buf(d).Edit(editAt(d, 0, "ONE"))
	tt.Frame()
	if tt.HasText("blame：Bob，10 天前") {
		t.Error("改了没保存还写着")
	}
	a.Ed().Save(d)
	wait("保存后重读", func() bool { tt.Frame(); return tt.HasText("blame：Bob，10 天前") })

	n := open(0, "new.txt")
	tt.Frame()
	if uitest.BlameLoading(n) {
		t.Error("没跟踪的文件也去读 blame")
	}
	a.Ed().CloseDoc(n)
	uitest.Settings(a).BlameStatus = false
	a.Prefs().SettingsChanged()
	tt.Frame()
	if tt.HasText("blame：Bob，10 天前") || uitest.Blame(d) != nil {
		t.Error("关掉了还写着，或读好的没扔")
	}
}

// 查看文件历史（file.history、标签右键）：文件标签和它的 Diff 标签都能看；没跟踪的灰着。
func TestDocFileHistory(t *testing.T) {
	r0, h := blameRepo(t)
	r0.Write("new.txt", "n\n")
	a, _, wait := newUI(t, testutil.Workspace(t, r0.Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	if a.Hist().CanShowDocHistory(a.Ed().OpenFile(r, "new.txt", true)) {
		t.Error("没跟踪的文件也能看文件历史")
	}
	f := a.Ed().OpenFile(r, "a.txt", true)
	diff := a.Ed().OpenDiff(r, git.Change{Kind: git.InCommit, Commit: h[1], Parent: h[0], Path: "a.txt", Code: 'M'}, true)
	for _, d := range []*docs.Doc{diff, f} {
		a.Hist().ClearFileHistory(r)
		ds, _ := a.Ed().GroupDocs(a.Ed().FocusedGroup())
		a.Ed().SelectDoc(slices.Index(ds, d))
		a.Exec("file.history")
		if uitest.HistPath(app.HistOf(r)) != "a.txt" || !uitest.RightBar(a) {
			t.Errorf("%v：文件历史看的是 %q", uitest.Kind(d), uitest.HistPath(app.HistOf(r)))
		}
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

// ⌃⌘B 开 blame：每段一块，按行对齐；未提交的一段标出来；底栏写几次提交；单击一段在右栏历史里选中那次提交，
// 右键打开那次提交里这个文件的 diff；改了没保存时淡下去、顶上说一声，保存后重算；再按一次关掉。
// 底色按新旧分深浅：最早的最浅，最新的最深；只有一次提交时没有新旧，用最浅的，不把整栏涂深。
func TestBlameShade(t *testing.T) {
	at := func(day int) *git.BlameCommit {
		return &git.BlameCommit{Time: time.Date(2026, 1, day, 0, 0, 0, 0, time.UTC)}
	}
	oldest, newest := at(1).Time, at(11).Time
	for _, c := range []struct {
		day  int
		want grayStep
	}{{1, grayRow / 2}, {6, (grayRow/2 + grayOn) / 2}, {11, grayOn}} {
		if got := blameShade(at(c.day), oldest, newest); abs32(float32(got-c.want)) > 1e-4 {
			t.Errorf("第 %d 天的底色 %v，要 %v", c.day, got, c.want)
		}
	}
	if got := blameShade(at(1), oldest, oldest); got != grayRow/2 {
		t.Errorf("只有一次提交的底色 %v，要最浅的 %v", got, grayRow/2)
	}
}

func TestBlameGutter(t *testing.T) {
	r0, h := blameRepo(t)
	a, tt, wait := newUI(t, testutil.Workspace(t, r0.Root), "")
	uitest.Settings(a).BlameStatus = true // 默认关着：看开着装订线时它也不写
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
	// 左边每行都写着是谁：行尾和状态栏不再写一遍
	if in := uitest.BlameInlay(d); in.Text != "" || a.Hist().StatusBlame(d) != nil {
		t.Errorf("开着装订线，行尾还写着 %q，状态栏 %v", in.Text, a.Hist().StatusBlame(d))
	}
	// 段按行对齐：Bob 那段从第 3 行起，比第一段低两行
	first, ok1 := tt.Find("blame：" + git.Short(h[0]) + " Alice · 1 个月前 先写六行")
	bob, ok2 := tt.Find("blame：" + git.Short(h[1]) + " Bob · 10 天前 改大写")
	if !ok1 || !ok2 {
		t.Fatalf("找不到段：%v %v", ok1, ok2)
	}
	if want := 2 * edViewOf(d).ed.RowHeight(); abs32(bob.Y-first.Y-want) > 0.5 {
		t.Errorf("Bob 那段在 %v，第一段在 %v，差应是两行 %v", bob.Y, first.Y, want)
	}
	if want := 2 * edViewOf(d).ed.RowHeight(); abs32(bob.H-want) > 0.5 {
		t.Errorf("Bob 那段高 %v，应是两行 %v", bob.H, want)
	}

	// 单击：右栏历史里选中、展开它
	tt.ClickAt(bob.X+bob.W/2, bob.Y+bob.H/2)
	tt.Frame()
	wait("历史里选中", func() bool { return uitest.OpenCommits(app.HistOf(r))[h[1]] })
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
		return !d.Modified() && uitest.Blame(d) != nil && uitest.Blame(d).Segments()[0].Commit.Uncommitted() && !uitest.BlameLoading(d)
	})

	tt.Key(wui.Ctrl|wui.Cmd, wui.KeyB)
	tt.Frame()
	if uitest.BlameShown(d) || tt.HasText("blame · 3 次提交") {
		t.Fatal("再按 ⌃⌘B 没关掉")
	}
	if _, ok := tt.Find("blame 装订线"); ok {
		t.Fatal("关了还有装订线")
	}
	wait("关了装订线，行尾和状态栏又写", func() bool {
		tt.Frame()
		return uitest.BlameInlay(d).Text != "" && a.Hist().StatusBlame(d) != nil
	})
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
	uitest.Settings(a).NoInlineBlame = true // 状态栏的默认关着；这里从都关着开始，只看行内的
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
	if uitest.Settings(a).NoInlineBlame {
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
	if cursor(b, 0); uitest.BlameInlay(b).Text != "" {
		t.Fatalf("开着装订线，行尾还写着 %q", uitest.BlameInlay(b).Text)
	}

	// 关掉行内的：没开装订线的 a.txt 扔掉 blame，b.txt 的留着；行尾都拿掉
	a.Exec("view.inlineBlame")
	tt.Frame()
	if !uitest.Settings(a).NoInlineBlame || uitest.Blame(d) != nil || uitest.Blame(b) == nil || uitest.BlameInlay(b).Text != "" || !tt.HasText("blame · 1 次提交") {
		t.Fatalf("关掉：开着 %v，a.txt %v，b.txt %v %q", !uitest.Settings(a).NoInlineBlame, uitest.Blame(d) != nil, uitest.Blame(b) != nil, uitest.BlameInlay(b).Text)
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
	if !uitest.Settings(a).NoInlineBlame || uitest.Blame(b) != nil || uitest.BlameInlay(b).Text != "" {
		t.Fatalf("关行内 blame：%v %v %q", !uitest.Settings(a).NoInlineBlame, uitest.Blame(b) != nil, uitest.BlameInlay(b).Text)
	}
}

// 停在行内 blame 上（HoverDelay）弹那次提交的卡片：摘要、作者、具体时间和三个链接；停在行尾和淡字之间的空处不弹；
// 点哈希在历史里选中它，卡片收起。
func TestInlineBlameCard(t *testing.T) {
	r0, h := blameRepo(t)
	a, tt, wait := newUI(t, testutil.Workspace(t, r0.Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	d := a.Ed().OpenFile(r, "a.txt", true)
	wait("读文件", func() bool { tt.Frame(); return uitest.Ready(d) && d.UsingEd() && edViewOf(d).ed.Bounds().H > 0 })
	at := uitest.Buf(d).Offset(text.Pos{Line: 2, Col: 1})
	uitest.Select(d, at, at)
	wait("行内 blame", func() bool { tt.Frame(); return uitest.BlameInlay(d).Text != "" })
	tt.Frame()
	g := edViewOf(d).ed
	b, ok := g.CharBox(2, len("THREE"))
	if !ok {
		t.Fatal("第 3 行没画")
	}
	rest := func(dx float32) {
		tt.Move(g.Bounds().X+b.X+dx, g.Bounds().Y+b.Y+b.H/2)
		tt.Frame()
		tt.Advance(ged.HoverDelay + 50*time.Millisecond)
		tt.Frame()
	}
	rest(2 * b.W)
	if tt.HasText("打开 diff") {
		t.Error("停在淡字前面的空处也弹了")
	}
	rest(7 * b.W)
	when := aboutBlame(uitest.Blame(d).Commits[h[1]]).meta(time.Now())
	if !tt.HasText("Bob") || !tt.HasText("改大写") || !tt.HasText(" · "+when) || !tt.HasText("打开 diff") {
		t.Fatalf("停在行内 blame 上没弹卡片：%q", tt.Texts())
	}
	if dir := os.Getenv("WORKBENCH_SHOT"); dir != "" {
		writeShot(t, tt, dir, "blame-card.png")
	}
	mustClick(t, tt, git.Short(h[1]))
	wait("历史里选中", func() bool { return uitest.OpenCommits(app.HistOf(r))[h[1]] })
	tt.Frame()
	if uitest.Tip(d) != nil {
		t.Error("点了卡片没收")
	}
}
