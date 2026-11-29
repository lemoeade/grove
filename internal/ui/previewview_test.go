package ui

import (
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// 预览标签被顶掉再点回来，接着看原来的地方；搜索结果那样指明了行的照跳。
func TestPreviewResumesView(t *testing.T) {
	r := testutil.NewRepo(t, "demo")
	r.Write("long.txt", strings.Repeat("一行\n", 2000))
	r.Write("b.txt", "b\n")
	r.Commit("init")
	a, tt, wait := newUI(t, testutil.Workspace(t, r.Root), t.TempDir())
	repo := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(repo, app.WhyManual)
	wait("读状态", func() bool { return uitest.RepoLoaded(repo) && !uitest.RepoLoading(repo) })
	open := func(rel string) *docs.Doc {
		t.Helper()
		d := a.Ed().OpenFile(repo, rel, false)
		wait("读好 "+rel, func() bool { return !uitest.Loading(d) })
		return d
	}
	away := func() {
		t.Helper()
		open("b.txt")
		tt.Frame()
		if len(uitest.Docs(a)) != 1 {
			t.Fatalf("预览没有顶掉上一个：%d 个标签", len(uitest.Docs(a)))
		}
	}

	// 只滚过、光标还在开头：第一帧就在原来的地方，不露出文件开头
	d := open("long.txt")
	tt.Frame()
	d.ScrollTo(300)
	tt.Frame()
	top, _ := d.VisibleLines()
	if top == 0 {
		t.Fatal("没滚动")
	}
	away()
	d = open("long.txt")
	if got, _ := d.VisibleLines(); got != top || d.CaretPos() != (text.Pos{}) {
		t.Fatalf("第一帧：最上面第 %d 行（原来 %d），光标 %v", got, top, d.CaretPos())
	}

	// 光标也回去
	d.GoTo(text.Pos{Line: 700, Col: 1})
	tt.Frame()
	top, _ = d.VisibleLines()
	away()
	d = open("long.txt")
	tt.Frame()
	tt.Frame()
	if got, _ := d.VisibleLines(); got != top || d.CaretPos() != (text.Pos{Line: 700, Col: 1}) {
		t.Fatalf("最上面第 %d 行（原来 %d），光标 %v", got, top, d.CaretPos())
	}

	// 指明了行的不回原来的地方
	away()
	d = a.Ed().OpenAt(repo, "long.txt", docs.Jump{Line: 1500}, false)
	wait("读好", func() bool { return !uitest.Loading(d) })
	tt.Frame()
	tt.Frame()
	if first, last := d.VisibleLines(); d.CaretPos().Line != 1500 || first > 1500 || last < 1500 {
		t.Fatalf("光标 %v，看到第 %d–%d 行", d.CaretPos(), first, last)
	}
}
