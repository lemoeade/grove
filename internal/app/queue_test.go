package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// remoteRepos 建全部抓取 / 拉取用的三个临时仓库和一个本地的裸仓库当远程：
// ok 跟踪远程，远程上比它多一个提交（能快进）；bad 跟踪的远程目录已经删了（抓取、拉取都失败）；
// none 没有远程（抓取什么也不做，拉取跳过）。
func remoteRepos(t *testing.T) (ok, bad, none *testutil.Repo, ws, remoteHead string) {
	t.Helper()
	dir := t.TempDir()
	bare := func(name string) string {
		p := filepath.Join(dir, name)
		if out, err := exec.Command("git", "init", "-q", "--bare", "-b", "main", p).CombinedOutput(); err != nil {
			t.Fatalf("git init --bare: %v\n%s", err, out)
		}
		return p
	}
	origin, gone := bare("origin.git"), bare("gone.git")

	ok = testutil.NewRepo(t, "ok")
	ok.Write("a.txt", "一\n")
	ok.Commit("ok 1")
	ok.Git("remote", "add", "origin", origin)
	ok.Git("push", "-q", "-u", "origin", "main")
	other := testutil.NewRepo(t, "other") // 别人推了一个提交上去
	other.Git("remote", "add", "origin", origin)
	other.Git("pull", "-q", "origin", "main")
	other.Write("b.txt", "二\n")
	other.Commit("other 2")
	other.Git("push", "-q", "origin", "main")
	remoteHead = other.Git("rev-parse", "HEAD")

	bad = testutil.NewRepo(t, "bad")
	bad.Write("c.txt", "三\n")
	bad.Commit("bad 1")
	bad.Git("remote", "add", "origin", gone)
	bad.Git("push", "-q", "-u", "origin", "main")
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}

	none = testutil.NewRepo(t, "none")
	none.Write("d.txt", "四\n")
	none.Commit("none 1")
	return ok, bad, none, testutil.Workspace(t, ok.Root, bad.Root, none.Root), remoteHead
}

// outputsFor 是输出栏里仓库 name 的条目标题。
func outputsFor(a *App, name string) []string {
	var titles []string
	for _, e := range a.W.Output {
		if e.Repo == name {
			titles = append(titles, e.Title)
		}
	}
	return titles
}

func TestFetchAllPullAll(t *testing.T) {
	ok, _, _, ws, remoteHead := remoteRepos(t)
	a, wait := newTestApp(t, ws)
	if len(a.Ws.Repos) != 3 {
		t.Fatalf("有 %d 个仓库", len(a.Ws.Repos))
	}
	allIdle := func() bool {
		for _, r := range a.Ws.Repos {
			if !idle(r)() {
				return false
			}
		}
		return a.Ws.Net.Batch == nil
	}
	a.Repos().RefreshAll(WhyManual)
	wait("三个仓库的状态", allIdle)

	// 全部抓取：按 Git 栏的顺序一个跑完再下一个；bad 失败不挡后面的
	a.Exec("git.fetchAll")
	b := a.Ws.Net.Batch
	if b == nil || b.Total != 3 || b.Cur != a.Ws.Repos[0] || a.Ws.Repos[0].Ops.Busy != "抓取" || a.Ws.Repos[1].Ops.Busy != "" {
		t.Fatalf("应从第一个仓库开始：%+v", b)
	}
	a.Exec("git.fetchAll") // 跑着时再按：提示，不排第二遍
	if a.Ws.saying.Text != "正在全部抓取（1/3）" {
		t.Errorf("再按：toast=%q", a.Ws.saying.Text)
	}
	wait("全部抓取", allIdle)
	if a.Ws.saying.Text != "全部抓取完成：成功 2 个，失败 1 个（bad）" {
		t.Errorf("汇总：%q", a.Ws.saying.Text)
	}
	for _, name := range []string{"ok", "bad", "none"} {
		if got := outputsFor(a, name); len(got) != 1 || got[0] != "$ git fetch --prune" {
			t.Errorf("%s 的输出：%v", name, got)
		}
	}
	if r := a.Ws.Repos[0]; r.Status.Behind != 1 {
		t.Errorf("抓取后 ok 应落后 1：%+v", r.Status)
	}
	if a.Win().Alerting() != nil {
		t.Errorf("全部抓取不弹失败窗口：%q", a.Win().AlertShown().Msg)
	}

	// 全部拉取：ok 快进，bad 失败，none 没有上游跳过
	a.W.Output = nil
	a.Exec("git.pullAll")
	wait("全部拉取", allIdle)
	if a.Ws.saying.Text != "全部拉取完成：成功 1 个，失败 1 个（bad），跳过 1 个" {
		t.Errorf("汇总：%q", a.Ws.saying.Text)
	}
	if got := ok.Git("rev-parse", "HEAD"); got != remoteHead {
		t.Errorf("ok 没快进到远程：%s ≠ %s", got, remoteHead)
	}
	if got := outputsFor(a, "ok"); len(got) != 1 || got[0] != "$ git pull --ff-only" {
		t.Errorf("ok 的输出：%v", got)
	}
	if got := outputsFor(a, "none"); len(got) != 1 || got[0] != "全部拉取" || !strings.Contains(a.W.Output[len(a.W.Output)-1].Text, "没有上游") {
		t.Errorf("none 的输出：%v", got)
	}
}

// slowOp 排一条 30 秒的 git 命令（alias 跑 sleep），等取消。
func slowOp(a *App, r *Repo) {
	a.Ops().RunOp(r, "慢命令", "-c", "alias.slow=!sleep 30", "slow")
}

func TestQueueCancel(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	r := a.Ws.Current()
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))

	// 同一个仓库：第二条排在第一条后面；取消第一条，第二条接着跑
	slowOp(a, r)
	a.Ops().StageAll(r)
	if r.Running() == nil || r.Running().Label != "慢命令" || len(r.Ops.Queue) != 1 {
		t.Fatalf("应一条在跑一条排队：%v %d", r.Running(), len(r.Ops.Queue))
	}
	a.Exec("git.cancel")
	wait("取消后跑排着的", func() bool { return idle(r)() && r.Status.Staged == 2 })
	if len(a.W.Output) != 2 || !a.W.Output[0].Failed || !strings.HasSuffix(a.W.Output[0].Text, "已取消：慢命令") || a.W.Output[1].Title != "$ git add -A" {
		t.Fatalf("输出：%+v", a.W.Output)
	}
	if a.Win().Alerting() != nil {
		t.Errorf("没留下锁文件不该弹窗：%q", a.Win().AlertShown().Msg)
	}

	// 取消时仓库里有 index.lock：提醒，不删
	lock := filepath.Join(root, ".git", "index.lock")
	slowOp(a, r)
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	a.Ops().CancelOp(r)
	wait("取消", func() bool { return r.Running() == nil && a.Win().Alerting() != nil })
	if a.Win().AlertShown().Title != "取消后留下了锁文件" || !strings.Contains(a.Win().AlertShown().Msg, "index.lock") {
		t.Errorf("锁文件提醒：%q %q", a.Win().AlertShown().Title, a.Win().AlertShown().Msg)
	}
	if _, err := os.Stat(lock); err != nil {
		t.Errorf("不该删锁文件：%v", err)
	}
	os.Remove(lock)
	a.Win().Dismiss(a.Win().Alerting())

	// 全部抓取排在别的命令后面时停止：它移出队列，后面的仓库不跑
	wait("读状态", idle(r))
	slowOp(a, r)
	a.Ops().FetchAll()
	if len(r.Ops.Queue) != 1 || a.Ws.Net.Batch == nil {
		t.Fatalf("抓取应排在慢命令后面：%d", len(r.Ops.Queue))
	}
	a.Exec("git.stopAll")
	if a.Ws.Net.Batch != nil || len(r.Ops.Queue) != 0 || a.Ws.saying.Text != "全部抓取已停止：成功 0 个，跳过 1 个" {
		t.Errorf("停止：batch=%v queue=%d toast=%q", a.Ws.Net.Batch, len(r.Ops.Queue), a.Ws.saying.Text)
	}
	if w := a.Ops().WritesRunning(); len(w) != 1 || w[0] != "demo：慢命令" {
		t.Errorf("还在跑的：%v", w)
	}

	// 关掉（切工作区、退出）：在跑的取消，回调只记输出
	n := len(a.W.Output)
	a.Close()
	wait("关掉后取消", func() bool { return r.Running() == nil })
	if last := a.W.Output[len(a.W.Output)-1]; len(a.W.Output) != n+1 || !strings.Contains(last.Text, "已取消：慢命令") {
		t.Errorf("关掉后的输出：%+v", last)
	}
}
