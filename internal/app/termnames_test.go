package app

import (
	"slices"
	"testing"

	"github.com/lemoeade/grove/internal/procs"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/workspace"
)

// 终端标签的编号：只有一个的不写；几个时已经有的号不动，新来的拿最小的空号；只剩一个又不写了。改了名的、按终端配置开的各算各的。
func TestTermNumbers(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, _ := newTestApp(t, ws)
	a.W.Shared.Settings.TermProfiles = []workspace.TermProfile{{Name: "fish", Shell: "/bin/sh"}}
	r, tm := a.Ws.Repos[0], a.Term()
	want := func(step string, names ...string) {
		t.Helper()
		got := []string{}
		for _, tab := range tm.TermTabs(r) {
			got = append(got, tm.Label(tab))
		}
		if !slices.Equal(got, names) {
			t.Fatalf("%s：%q，该是 %q", step, got, names)
		}
	}
	want("一个", "终端")
	tm.NewTerminal(r, "")
	tm.NewTerminal(r, "")
	want("三个", "终端", "终端 2", "终端 3")
	tm.CloseTermTab(r, tm.TermTabs(r)[1])
	want("关了中间的", "终端", "终端 3")
	tm.NewTerminalProfile(r, "", "fish")
	want("按配置开的", "终端", "终端 3", "fish")
	tm.SelectTermTab(r, 0)
	tm.NewTerminal(r, "")
	want("补上空号", "终端", "终端 2", "终端 3", "fish")
	tm.RenameTerm(r, tm.TermTabs(r)[0], "服务")
	want("改了名的不占号", "服务", "终端 2", "终端 3", "fish")
	tm.RenameTerm(r, tm.TermTabs(r)[0], "")
	want("去掉名字", "终端", "终端 2", "终端 3", "fish")
	tm.CloseTermTab(r, tm.TermTabs(r)[1])
	tm.CloseTermTab(r, tm.TermTabs(r)[0])
	want("只剩一个", "终端", "fish")

	// 编辑器区的和底栏的一起编；那边的标签名跟着变
	tm.NewEditorTerminal(r)
	ed := TermsOf(r).Ed[0]
	d := tm.termDocOf(r, ed)
	if d == nil || d.Title != "终端 2" {
		t.Fatalf("编辑器区的叫 %v", d)
	}
	tm.CloseTermTab(r, tm.TermTabs(r)[0])
	if d.Title != "终端" {
		t.Fatalf("底栏的关了，编辑器区的还叫 %q", d.Title)
	}
}

// 标签跟着在跑的命令叫：连着两轮都在跑才算（一闪而过的 ls 不改名），跑完马上改回来；分了屏看有键盘的那一格，它闲着看别的格。
// 起了名的、按终端配置开的不变；编辑器区的标签名一起变。
func TestTermNameFollowsJob(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, _ := newTestApp(t, ws)
	a.Ws.Term.agents = &agentPoller{quit: true} // 后台轮询不起：前台命令由测试给
	a.W.Shared.Settings.TermProfiles = []workspace.TermProfile{{Name: "fish", Shell: "/bin/sh"}}
	r, tm := a.Ws.Repos[0], a.Term()
	_, tab, p := tm.ActivePane()
	fakeTerm(t, a, r, p, 900001)
	note := func(p *TermPane, job string, held bool) {
		tm.noteAgents([]agentJob{{p: p, shell: p.shell, job: job, held: held}})
	}
	want := func(step string, tab *TermTab, name string) {
		t.Helper()
		if got := tm.Label(tab); got != name {
			t.Fatalf("%s：叫 %q，该是 %q", step, got, name)
		}
	}
	note(p, "ls", false)
	want("刚开始跑", tab, "终端")
	note(p, "", false)
	want("一闪而过", tab, "终端")
	note(p, "go", false)
	note(p, "go", true)
	want("跑过了一轮", tab, "go")
	note(p, "?", true)
	want("一时问不出来", tab, "go")

	// 再开一个：编号照样排，跑着的那个跑完才看得见
	tm.NewTerminal(r, "")
	_, tab2, _ := tm.ActivePane()
	want("第二个", tab2, "终端 2")
	note(p, "", false)
	want("跑完", tab, "终端")

	// 分屏：有键盘的那一格先，它闲着看别的
	tm.SplitPane(r, tab, p, true)
	q := tab.Active
	fakeTerm(t, a, r, q, 900002)
	note(p, "node", true)
	want("有键盘的闲着", tab, "node")
	tm.noteAgents([]agentJob{{p: p, shell: p.shell, job: "node", held: true}, {p: q, shell: q.shell, job: "vim", held: true}})
	want("两格都在跑", tab, "vim")
	if got := tm.DefaultName(tab); got != "终端" {
		t.Errorf("改名的框里空着时写 %q", got)
	}

	// 改名：原样回车不算起了名，接着跟命令走；起了名就不变了
	tm.StartRenameTerm(r, tab)
	tm.RenameTerm(r, tab, "vim")
	if tab.Name != "" {
		t.Fatalf("没改字就回车，名字成了 %q", tab.Name)
	}
	tm.RenameTerm(r, tab, "服务")
	want("起了名", tab, "服务")

	// 按终端配置开的叫配置名
	tm.NewTerminalProfile(r, "", "fish")
	_, tab3, p3 := tm.ActivePane()
	fakeTerm(t, a, r, p3, 900003)
	note(p3, "make", true)
	want("按配置开的", tab3, "fish")

	// 编辑器区的标签名一起变
	tm.NewEditorTerminal(r)
	ed := TermsOf(r).Ed[0]
	pe := ed.Current()
	fakeTerm(t, a, r, pe, 900004)
	note(pe, "htop", true)
	if d := tm.termDocOf(r, ed); d.Title != "htop" {
		t.Errorf("编辑器区的标签叫 %q", d.Title)
	}
}

// 从标签的右键菜单分一个不是当前的标签：切过去，键盘给新的那一格。
func TestSplitOtherTab(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, _ := newTestApp(t, ws)
	r, tm := a.Ws.Repos[0], a.Term()
	_, first, p := tm.ActivePane()
	tm.NewTerminal(r, "")
	tm.SplitPane(r, first, p, false)
	if tm.CurTermTab(r) != first || first.PaneCount() != 2 || first.Current() == p {
		t.Fatalf("分的不是当前标签：当前 %v，%d 格", tm.CurTermTab(r) == first, first.PaneCount())
	}
}

// 后台轮询怎么算"跑过了几秒"：同一条命令连着两轮在前台才报 held，换了命令重新算。
func TestAgentPollHeld(t *testing.T) {
	p := &TermPane{shell: procs.Known(7)}
	ap := &agentPoller{panes: []agentJob{{p: p, shell: p.shell}}}
	seq := []string{"", "go", "go", "go", "vim", "vim", ""}
	type step struct {
		job  string
		held bool
	}
	var got []step
	i := 0
	ap.poll(0, func(f func()) { f() }, func(*procs.Shell) string {
		job := seq[i]
		if i++; i == len(seq) {
			ap.quit = true // 这一轮照样报
		}
		return job
	}, func(js []agentJob) { got = append(got, step{js[0].job, js[0].held}) })
	want := []step{{"", false}, {"go", false}, {"go", true}, {"vim", false}, {"vim", true}, {"", false}}
	if !slices.Equal(got, want) {
		t.Fatalf("报的是 %v，该是 %v", got, want)
	}
}
