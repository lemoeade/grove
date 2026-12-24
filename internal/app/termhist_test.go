package app

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/workspace"
)

// 分屏记进会话：左右分、右边再上下分，各格自己的目录、比例照记；重开后树一样（不启动 shell），有键盘的是第一格；
// Sids 照写（这里没开 termd，是空的）。
func TestTermSplitRoundTrip(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	for _, d := range []string{"docs", "src"} {
		if err := os.Mkdir(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	state := t.TempDir()
	a, wait := newTestAppIn(t, ws, state)
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读完状态", idle(r))
	a.Term().SplitTerm(true)
	_, tab, right := a.Term().ActivePane()
	right.Dir = filepath.Join(root, "docs")
	a.Term().SplitTerm(false)
	_, _, low := a.Term().ActivePane()
	low.Dir = filepath.Join(root, "src")
	tab.Root.Ratio = 0.3
	tab.Root.B.Ratio = 0.6
	a.Flush()
	a.Close()

	st, err := loadState(state)
	if err != nil {
		t.Fatal(err)
	}
	s := st.Sessions[a.Space().sessionKey()]
	if s == nil || s.Terms[r.Root] == nil || len(s.Terms[r.Root].Tabs) != 1 || s.Terms[r.Root].Tabs[0].Split == nil {
		t.Fatalf("会话里没记分屏：%+v", s)
	}
	if n := len(s.Terms[r.Root].Tabs[0].Split.Leaves()); n != 3 {
		t.Fatalf("记了 %d 格", n)
	}

	b, wait2 := newTestAppIn(t, ws, state)
	r2 := b.Ws.Repos[0]
	b.Repos().RefreshRepo(r2, WhyManual)
	wait2("读完状态", idle(r2))
	tabs := b.Term().TermTabs(r2)
	if len(tabs) != 1 {
		t.Fatalf("重开后 %d 个标签", len(tabs))
	}
	n := tabs[0].Root
	if n.Leaf != nil || !n.Row || n.Ratio != 0.3 || n.A.Leaf == nil || n.B.Leaf != nil || n.B.Row || n.B.Ratio != 0.6 {
		t.Fatalf("重开后的树不对：%+v", n)
	}
	if n.A.Leaf.Dir != "" || n.B.A.Leaf.Dir != filepath.Join(root, "docs") || n.B.B.Leaf.Dir != filepath.Join(root, "src") {
		t.Fatalf("各格的目录：%q %q %q", n.A.Leaf.Dir, n.B.A.Leaf.Dir, n.B.B.Leaf.Dir)
	}
	if tabs[0].Current() != n.A.Leaf || b.Term().StartedPanes() != 0 {
		t.Fatalf("有键盘的应是第一格、一个都不启动：起了 %d 个", b.Term().StartedPanes())
	}
}

// termhist 的清理：这个工作区里格上没记的、别的工作区会话里没记的、没有会话的工作区的目录都删；
// 记着的留着；整个目录超过上限先删最老的。
func TestTermHistGC(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	state := t.TempDir()
	other := filepath.Join(t.TempDir(), "other.code-workspace")
	otherRoot := t.TempDir()
	st := workspace.Default()
	st.Sessions = map[string]*workspace.Session{other: {Terms: map[string]*workspace.Terms{
		otherRoot: {Tabs: []workspace.TermTab{{Split: &workspace.TermSplit{Hist: "1-1.vt"}}}},
	}}}
	if err := workspace.SaveState(state, st); err != nil {
		t.Fatal(err)
	}
	a, wait := newTestAppIn(t, ws, state)
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读完状态", idle(r))
	hroot := filepath.Join(state, "termhist")
	mine, theirs, gone := a.Term().termHistDir(), filepath.Join(hroot, termHistKey(other)), filepath.Join(hroot, termHistKey("/没有了.code-workspace"))
	write := func(dir, name string, size int, age time.Duration) string {
		t.Helper()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		os.Chtimes(p, at, at)
		return p
	}
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	_, _, p := a.Term().ActivePane()
	p.hist = "5-1.vt"
	kept := write(mine, "5-1.vt", 10, time.Hour)
	stale := write(mine, "4-1.vt", 10, time.Hour)
	theirsKept := write(theirs, "1-1.vt", 10, time.Hour)
	theirsStale := write(theirs, "2-2.vt", 10, time.Hour)
	goneFile := write(gone, "3-3.vt", 10, time.Hour)
	a.Term().gcTermHist()
	if !exists(kept) || exists(stale) || !exists(theirsKept) || exists(theirsStale) || exists(goneFile) || exists(gone) {
		t.Fatalf("清理之后：本工作区记着的 %v、没记的 %v；别的工作区记着的 %v、没记的 %v；没有会话的 %v（目录 %v）",
			exists(kept), exists(stale), exists(theirsKept), exists(theirsStale), exists(goneFile), exists(gone))
	}

	// 上限：最老的那个（别的工作区的，一小时前）先删
	old := a.W.Proc.TermHistMax
	a.W.Proc.TermHistMax = 15
	t.Cleanup(func() { a.W.Proc.TermHistMax = old })
	write(mine, "5-1.vt", 10, time.Minute)
	a.Term().gcTermHist()
	if !exists(kept) || exists(theirsKept) {
		t.Fatalf("超过上限应先删最老的：新的 %v、老的 %v", exists(kept), exists(theirsKept))
	}
}

// 截回滚：留最后 limit 字节以内、从一行的开头起；一行都放不下为空。
func TestTrimHist(t *testing.T) {
	h := []byte("one\r\ntwo\r\nthree\r\n")
	if got := string(trimHist(h, 100)); got != string(h) {
		t.Fatalf("没超的原样：%q", got)
	}
	if got := string(trimHist(h, 9)); got != "three\r\n" {
		t.Fatalf("截了：%q", got)
	}
	if got := trimHist([]byte("a-very-long-line"), 4); got != nil {
		t.Fatalf("一行都放不下：%q", got)
	}
}

// termhist.go：同一毫秒内保存不自删刚写的文件；takeHist / dropHist 拒绝路径穿越名。
func TestTermHistSameMsAndNames(t *testing.T) {
	_, _, _, ws := testutil.ThreeRepos(t)
	stateDir := t.TempDir()
	a, _ := newTestAppIn(t, ws, stateDir)
	t.Cleanup(a.Close)

	r := a.Ws.Repos[0]
	a.Term().initTerms(r)
	p := TermsOf(r).Tabs[0].Current()
	fakeTerm(t, a, r, p, 900111)
	p.Term.Feed([]byte("hello termhist\r\n"))

	// 模拟同一毫秒内重复保存：先跑一次保存拿到 name，立刻再把 p.hist 设为相同或连续再保存，文件绝不能被自删
	a.Term().SaveTermHist()
	if p.hist == "" {
		t.Fatal("第一次 saveTermHist 未生成回滚文件")
	}
	dir := a.Term().termHistDir()
	// 连续调用多次（同一毫秒内触发 p.hist == name 路径）
	for range 5 {
		a.Term().SaveTermHist()
	}
	if _, err := os.Stat(filepath.Join(dir, p.hist)); err != nil {
		t.Fatalf("同毫秒重复 saveTermHist 把刚写的回滚文件删掉了：%v", err)
	}

	// 路径穿越名必须被 takeHist 与 dropHist 拒绝，不能删或读上级目录文件
	outside := filepath.Join(filepath.Dir(dir), "keep-me.vt")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	p.hist = "../keep-me.vt"
	if got := a.Term().takeHist(p); got != nil {
		t.Fatalf("takeHist 不应读取上级目录文件：%q", got)
	}
	a.Term().dropHist("../keep-me.vt")
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("takeHist / dropHist 误删了上级目录文件：%v", err)
	}
}

// 几格一起启动时后面的排着队：文件读了、删了，还没喂给新终端。这时关窗口（换工作区）也得写回去，下次照样读得到。
func TestTermHistWhileWaiting(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, wait := newTestAppIn(t, ws, t.TempDir())
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读完状态", idle(r))
	_, _, p := a.Term().ActivePane()
	dir := a.Term().termHistDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "1-1.vt"), []byte("上次编译的输出\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p.hist = "1-1.vt"
	p.feed = a.Term().takeHist(p)
	if len(p.feed) == 0 || p.hist != "" {
		t.Fatalf("没读回来：%q，记着 %q", p.feed, p.hist)
	}
	a.Term().SaveTermHist()
	if p.hist == "" {
		t.Fatal("还没喂进去的回滚没写回去")
	}
	if got := a.Term().takeHist(p); !bytes.Contains(got, []byte("上次编译的输出")) {
		t.Fatalf("写回去的读不出来：%q", got)
	}
}
