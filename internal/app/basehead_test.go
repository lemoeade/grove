package app

import (
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// TestBaseHeadHeals：HEAD 变了的那次刷新正好跳过了标签（还在读取中），之后只读工作区的刷新也要把对比基准换成新 HEAD 的，
// 不能一直停在旧的 HEAD 上（以前只有 HEAD 变了的那一次刷新会核对）。
func TestBaseHeadHeals(t *testing.T) {
	r := testutil.NewRepo(t, "basehead")
	r.Write("a.go", "package a\n\nvar X = 1\n")
	r.Commit("init")
	r.Write("a.go", "package a\n\nvar X = 2\n") // 磁盘上先改好，提交时文件不动，只有 HEAD 变
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	t.Cleanup(a.Close)
	rp := a.Ws.Repos[0]
	a.Repos().RefreshRepo(rp, WhyOpen)
	wait("首次刷新", func() bool { return rp.Loaded && !rp.Loading })

	d := a.Ed().OpenFile(rp, "a.go", true)
	wait("读文件和 HEAD 基准", func() bool { return !d.Loading && !d.BasePending && d.Base != nil })
	old := d.BaseSum
	if d.Base.String() != "package a\n\nvar X = 1\n" {
		t.Fatalf("基准应是 HEAD 里的：%q", d.Base.String())
	}

	r.Git("commit", "-qam", "two")
	d.Loading = true // 模拟 HEAD 变了的那次刷新时标签还在读取中，被跳过
	a.Repos().RefreshRepo(rp, WhyOpen)
	wait("HEAD 变了的刷新", func() bool { return !rp.Loading && rp.Extra.Head == r.Git("rev-parse", "HEAD") })
	d.Loading = false
	if d.BaseSum != old {
		t.Fatal("跳过的标签不该被核对")
	}

	a.Repos().RefreshRepo(rp, WhyWatchFiles)
	wait("只读工作区的刷新也换上新 HEAD 的基准", func() bool {
		return d.BaseSum != old && d.Base != nil && d.Base.String() == "package a\n\nvar X = 2\n"
	})
}
