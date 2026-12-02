package app

import (
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// 装订线上的 blame 对不上现在的内容时画淡：改了没保存，或者提交了 / 保存了、正按新的一版重读（画的还是上一版的）；
// 读回来就不淡了。
func TestBlameDimWhileReloading(t *testing.T) {
	repo := testutil.NewRepo(t, "blame")
	repo.Write("a.txt", "一\n二\n")
	repo.Commit("第一版")
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	r := a.Ws.Current()
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))
	d := a.Ed().OpenFile(r, "a.txt", true)
	wait("读文件", func() bool { return !d.Loading })
	a.Hist().ToggleDocBlame(d)
	a.Hist().EnsureBlame(d)
	wait("blame", func() bool { return BlameOf(d).Blame != nil && !BlameOf(d).Loading })
	if BlameDim(d) {
		t.Fatal("刚读好就画淡了")
	}

	repo.Write("a.txt", "零\n一\n二\n")
	repo.Commit("前面插一行")
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态、重读文件", func() bool { return idle(r)() && !d.Loading && d.Buf.LineCount() >= 3 })
	a.Hist().EnsureBlame(d)
	if !BlameOf(d).Loading || BlameOf(d).Blame == nil {
		t.Fatalf("HEAD 变了没按新的一版重读：%+v", BlameOf(d))
	}
	if !BlameDim(d) {
		t.Error("重读的时候还用上一版的 blame，没画淡")
	}
	wait("重读 blame", func() bool { return !BlameOf(d).Loading })
	if BlameDim(d) || len(BlameOf(d).Blame.Lines) != 3 {
		t.Errorf("读回来了：淡 %v，%d 行", BlameDim(d), len(BlameOf(d).Blame.Lines))
	}
}
