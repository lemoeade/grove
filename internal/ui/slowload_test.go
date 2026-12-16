package ui

import (
	"testing"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 打开一个读得慢的标签（这里是 git 停住的历史版本）："读取中…"只在 SlowLoad（读了约 150 ms 还没读完）时画，
// 在那之前编辑区只露底；大纲也一样。读完放上内容。
func TestLoadingOnlyWhenSlow(t *testing.T) {
	r := testutil.NewRepo(t, "demo")
	r.Write("a.txt", "hello\n")
	r.Write("slow.txt", "slow text\n")
	r.Commit("一")
	a, tt, wait := newUI(t, testutil.Workspace(t, r.Root), "")
	repo := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(repo, app.WhyManual)
	wait("git status", uitest.Idle(repo))
	first := a.Ed().OpenFile(repo, "a.txt", false)
	wait("读文件", func() bool { return !uitest.Loading(first) && uitest.Buf(first) != nil })
	tt.Frame()

	release := testutil.HoldGit(t, "blob")
	d := a.Ed().OpenVersion(repo, git.Change{Kind: git.InCommit, Path: "slow.txt", Code: 'A', Commit: r.Git("rev-parse", "HEAD")})
	if a.Ed().CurrentDoc() != d || !uitest.Loading(d) {
		t.Fatalf("应换成正在读的标签：loading=%v", uitest.Loading(d))
	}
	label := i18n.T("读取中…")
	tt.Frame()
	if tt.HasText(label) != uitest.SlowLoad(d) { // 机器慢时 150 ms 可能已经过了：画不画只跟着 SlowLoad
		t.Fatalf("SlowLoad=%v 时画了读取中=%v", uitest.SlowLoad(d), tt.HasText(label))
	}
	uitest.MarkSlowLoad(d)
	tt.Frame()
	if !tt.HasText(label) {
		t.Fatal("读得慢了应画读取中…")
	}

	release()
	wait("读完", func() bool { return !uitest.Loading(d) && uitest.Buf(d) != nil })
	tt.Frame()
	if tt.HasText(label) {
		t.Fatal("读完了不该还画读取中…")
	}
}
