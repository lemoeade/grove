package ui

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 预览标签换成一个读得慢的文件（这里是还没人写的命名管道）："读取中…"只在 SlowLoad（读了约 150 ms 还没读完）时画，
// 在那之前编辑区只露底；大纲也一样。读完放上内容。
func TestLoadingOnlyWhenSlow(t *testing.T) {
	r := testutil.NewRepo(t, "demo")
	r.Write("a.txt", "hello\n")
	r.Commit("一")
	fifo := filepath.Join(r.Root, "slow.txt")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Skip("建不了命名管道：", err)
	}
	a, tt, wait := newUI(t, testutil.Workspace(t, r.Root), "")
	repo := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(repo, app.WhyManual)
	wait("git status", uitest.Idle(repo))
	first := a.Ed().OpenFile(repo, "a.txt", false)
	wait("读文件", func() bool { return !uitest.Loading(first) && uitest.Buf(first) != nil })
	tt.Frame()

	d := a.Ed().OpenFile(repo, "slow.txt", false) // 换掉预览标签
	if a.Ed().CurrentDoc() != d || !uitest.Loading(d) {
		t.Fatalf("应换成正在读的预览标签：loading=%v", uitest.Loading(d))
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

	f, err := os.OpenFile(fifo, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("slow text\n")
	f.Close()
	wait("读完", func() bool { return !uitest.Loading(d) && uitest.Buf(d) != nil })
	tt.Frame()
	if tt.HasText(label) {
		t.Fatal("读完了不该还画读取中…")
	}
}
