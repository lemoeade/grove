package app

import (
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
)

// 勾上“修改上一次提交”：有提交时框里换成上一次的信息、取消时放回；还没有提交的仓库里框里写好的不被清空。
func TestSetAmend(t *testing.T) {
	empty := testutil.NewRepo(t, "empty")
	full := testutil.NewRepo(t, "full")
	full.Write("a.txt", "a\n")
	full.Commit("上一次")
	a, wait := newTestApp(t, testutil.Workspace(t, empty.Root, full.Root))
	t.Cleanup(a.Close)
	re, rf := a.Ws.Repos[0], a.Ws.Repos[1]

	PanelOf(rf).CommitMsg = "写了一半"
	a.Git().SetAmend(rf, true)
	wait("读上一次的信息", func() bool { return PanelOf(rf).CommitMsg == "上一次" })
	a.Git().SetAmend(rf, false)
	if PanelOf(rf).CommitMsg != "写了一半" {
		t.Errorf("取消后该放回：%q", PanelOf(rf).CommitMsg)
	}

	// 勾着的时候终端里又提交了一个：框里是前一个的信息，提交会把它安到新的那个上，不提交、取消勾选
	a.Git().SetAmend(rf, true)
	wait("读上一次的信息", func() bool { return PanelOf(rf).CommitMsg == "上一次" })
	full.Write("a.txt", "b\n")
	full.Commit("终端里的")
	refresh(a, rf, wait)
	a.Git().Commit(rf)
	wait("跑完", idle(rf))
	if log := full.Git("log", "--format=%s"); log != "终端里的\n上一次" {
		t.Errorf("改了终端里的那个提交:\n%s", log)
	}
	if PanelOf(rf).Amend || PanelOf(rf).CommitMsg != "写了一半" || a.Said().Text != headMoved() || a.Said().Kind != SayingNot {
		t.Errorf("该取消勾选、说一声: %v %q %+v", PanelOf(rf).Amend, PanelOf(rf).CommitMsg, a.Said())
	}

	PanelOf(re).CommitMsg = "第一次提交"
	a.Git().SetAmend(re, true)
	// 读的是一条很快的 git log；回调没跑到时这里会假过、不会假挂
	pause(wait, testutil.Budget(300*time.Millisecond))
	if PanelOf(re).CommitMsg != "第一次提交" {
		t.Errorf("空仓库里写好的信息被换成了 %q", PanelOf(re).CommitMsg)
	}
}
