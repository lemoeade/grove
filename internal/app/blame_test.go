package app

import (
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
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

// blame.go / replacepreview.go / repos.go：行内 blame、PreviewPlace、ChangedIn。
func TestInlineBlamePreviewPlaceAndChangedIn(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	a, _ := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]

	// 16a. 行内 blame 的那一条；dropBlame 之后没有
	d := docs.NewFile(r.Root, "alpha.txt")
	d.Buf = text.NewBuffer("line0\nline1\n")
	b := &git.Blame{
		Lines: []git.BlameLine{{Hash: "abc123"}, {Hash: "abc123"}},
		Commits: map[string]*git.BlameCommit{
			"abc123": {Hash: "abc123", Short: "abc123", Author: "Alice", Time: time.Now().Add(-5 * time.Minute), Summary: "fix\tbug"},
		},
	}
	BlameOf(d).Blame = b
	if in := inlineBlame(d); !strings.Contains(in.Text, "Alice") || strings.Contains(in.Text, "\t") {
		t.Fatalf("inlineBlame = %+v", in)
	}
	dropBlame(d)
	if in := inlineBlame(d); in.Text != "" {
		t.Fatalf("dropBlame 之后还有 %+v", in)
	}

	// 16b. PreviewPlace 计数准确且零分配
	s := &a.Ws.Search.SearchState
	s.Res.Matches = []search.Match{
		{Root: alpha.Root, Path: "a.txt", Line: 1, Col: 0},
		{Root: alpha.Root, Path: "a.txt", Line: 2, Col: 0},
		{Root: alpha.Root, Path: "a.txt", Line: 3, Col: 0},
	}
	s.dismissed = map[matchKey]int{keyOf(s.Res.Matches[1]): 1}
	pd := docs.NewReplacePreview(alpha.Root, "a.txt")
	if got, at, files := a.Search().PreviewPlace(pd); got != 2 || at != 1 || files != 1 {
		t.Fatalf("PreviewPlace = %d %d %d，要 2 1 1", got, at, files)
	}

	// 16c. ChangedIn 经 ChangeAt 查询
	r.Status = git.Status{Changes: []git.Change{{Kind: git.Unstaged, Path: "alpha.txt", Code: 'M'}}}
	if got := ChangedIn(r, "alpha.txt"); got != 'M' {
		t.Fatalf("ChangedIn = %q，要 'M'", got)
	}
	if got := ChangedIn(r, "missing.txt"); got != 0 {
		t.Fatalf("ChangedIn(missing) = %q，要 0", got)
	}
}
