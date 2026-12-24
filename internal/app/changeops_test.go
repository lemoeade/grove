package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
)

// Diff 里的暂存、取消暂存、丢弃按整个文件做的那些（没有一处处可分的）：做完停在这个标签上，写着去哪了，
// 接着看的是同一组里它后面的那个文件，走完了是前面的那个；做不了的说为什么；做成了不弹提示。临时仓库。
func TestChangeOps(t *testing.T) {
	repo := testutil.NewRepo(t, "ops")
	for _, p := range []string{"a.txt", "gone.txt", "z.txt"} {
		repo.Write(p, "一\n二\n三\n")
	}
	repo.Commit("root")
	repo.Write("a.txt", "一\n二改\n三\n")
	os.Remove(filepath.Join(repo.Root, "gone.txt"))
	repo.Write("z.txt", "一\n二改\n三\n")
	repo.Write("n1.txt", "新一\n")
	repo.Write("n2.txt", "新二\n")
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))
	open := func(k git.Kind, code byte, p string) *docs.Doc {
		t.Helper()
		d := a.Ed().OpenDiff(r, git.Change{Kind: k, Code: code, Path: p}, true)
		wait("读 "+p, func() bool { return !d.Loading })
		return d
	}
	on := func(d *docs.Doc, act text.Command, why string) {
		t.Helper()
		if got := a.Ops().ChangeWhy(d, act); got != why {
			t.Errorf("%s 上：%q，该是 %q", d.Change.Path, got, why)
		}
	}
	gone := func(d *docs.Doc, why string, dir int, name string) {
		t.Helper()
		wait("改动不在了", func() bool { return idle(r)() && !d.Loading && d.Info == GoneNote })
		if got := GoneWhy(d); got != why {
			t.Errorf("%s 写着 %q，该是 %q", d.Change.Path, got, why)
		}
		if n, s := a.Ops().AfterGone(d); n != dir || s != name {
			t.Errorf("%s 后面接着看 %d %q，该是 %d %q", d.Change.Path, n, s, dir, name)
		}
		if a.Ed().CurrentDoc() != d {
			t.Errorf("%s 做完换了标签", d.Change.Path)
		}
		if a.Ws.saying.Text != "" {
			t.Errorf("做成了还说 %q", a.Ws.saying.Text)
		}
	}

	del := open(git.Unstaged, 'D', "gone.txt")
	on(del, text.StageChange, "")
	on(del, text.UnstageChange, i18n.T("这些改动还没暂存"))
	if !a.Ops().CanDoFile(del, text.StageChange) || a.Ops().CanDoFile(del, text.UnstageChange) {
		t.Error("删掉的文件该能整个暂存，不能取消暂存")
	}
	a.Ops().DoChange(del, text.StageChange)
	gone(del, "这个文件的改动都暂存了", 1, "z.txt")
	if out := strings.TrimSpace(repo.Git("diff", "--cached", "--name-status")); out != "D\tgone.txt" {
		t.Fatalf("暂存区里是 %q", out)
	}
	if !a.Ops().StepFile(1) || a.Ed().CurrentDoc().Change.Path != "z.txt" {
		t.Errorf("接着看的是 %s，该是 z.txt", a.Ed().CurrentDoc().Change.Path)
	}

	st := open(git.Staged, 'D', "gone.txt")
	on(st, text.StageChange, i18n.T("这些改动已经暂存了"))
	on(st, text.DiscardChange, i18n.T("先取消暂存，再丢弃"))
	a.Ops().DoChange(st, text.UnstageChange)
	gone(st, "这个文件的改动都取消暂存了", 1, "a.txt")

	n2 := open(git.Untracked, '?', "n2.txt")
	a.Ops().DoChange(n2, text.StageChange)
	gone(n2, "这个文件的改动都暂存了", -1, "n1.txt")
	if !a.Ops().StepFile(-1) || a.Ed().CurrentDoc().Change.Path != "n1.txt" {
		t.Errorf("往回看的是 %s，该是 n1.txt", a.Ed().CurrentDoc().Change.Path)
	}

	// 丢弃新文件是删掉它：先问；删完写的是删掉了
	n1 := open(git.Untracked, '?', "n1.txt")
	a.Ops().DoChange(n1, text.DiscardChange)
	if a.Win().Confirming() == nil {
		t.Fatal("删文件该先问")
	}
	a.Win().AnswerConfirm(a.Win().Confirming(), true)
	wait("删掉", func() bool { return idle(r)() && !n1.Loading && n1.Info == GoneNote })
	if got := GoneWhy(n1); got != "这个文件删掉了" {
		t.Errorf("删掉以后写着 %q", got)
	}

	// 暂存以后提交了：不再说「都暂存了」
	za := open(git.Unstaged, 'M', "a.txt")
	a.Ops().StageHunk(za, za.DiffModel.Hunks()[0])
	wait("暂存 a.txt", func() bool { return idle(r)() && !za.Loading && za.Info == GoneNote })
	if got := GoneWhy(za); got != "这个文件的改动都暂存了" {
		t.Errorf("a.txt 写着 %q", got)
	}
	repo.Git("commit", "-qm", "提交")
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))
	if got := GoneWhy(za); got == "这个文件的改动都暂存了" {
		t.Errorf("提交以后还写着 %q", got)
	}
	on(za, text.StageChange, i18n.T("这项改动已经不在了"))
}
