package app

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/testutil"
)

// 替换预览都在临时仓库上测：不写盘，旧的一边是现在的文字（开着改了没存的用缓冲区），新的一边是换好的。

func TestReplacePreviewText(t *testing.T) {
	one, _, ws := replaceRepos(t)
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	s := &a.Ws.Search.SearchState
	dirty, _ := openReplaceDocs(t, a, wait, one)
	searchFor(t, a, wait, search.Query{Text: "foo"})
	s.Replace = "bar"

	// 没开着的：读盘解码，CRLF 原样留在 Raw 里；磁盘不动
	a.Search().PreviewReplace(matchAt(t, s, "disk.txt", 2, 2), false)
	d := a.Ed().CurrentDoc()
	if d.Kind != docs.ReplacePreview || d.FullTitle() != "disk.txt · 替换预览" || d.DiffModel == nil || d.DiffModel.Editable {
		t.Fatalf("标签 kind=%v title=%q diff=%v", d.Kind, d.Title, d.DiffModel)
	}
	if string(d.Raw[0]) != "x foo\r\ny foo\r\n" || string(d.Raw[1]) != "x bar\r\ny bar\r\n" {
		t.Fatalf("两边 %q → %q", d.Raw[0], d.Raw[1])
	}
	if d.DiffModel.Old.String() != "x foo\ny foo\n" || d.DiffModel.New.String() != "x bar\ny bar\n" {
		t.Errorf("diff 视图 %q → %q", d.DiffModel.Old.String(), d.DiffModel.New.String())
	}
	if got := testutil.ReadFile(t, filepath.Join(one.Root, "disk.txt")); got != "x foo\r\ny foo\r\n" {
		t.Fatalf("预览写了盘：%q", got)
	}
	if _, ok := sessionTab(d); ok {
		t.Error("替换预览记进了会话")
	}

	// 开着、改了没存：旧的一边是缓冲区（多出来的第 3 行不在结果里，不换），缓冲区不动
	a.Search().PreviewReplace(matchAt(t, s, "dirty.go", 1, 0), false)
	d = a.Ed().CurrentDoc()
	if string(d.Raw[0]) != "foo 1\nfoo 2\nfoo 3\n" || string(d.Raw[1]) != "bar 1\nbar 2\nfoo 3\n" {
		t.Fatalf("dirty.go 两边 %q → %q", d.Raw[0], d.Raw[1])
	}
	if dirty.Buf.String() != "foo 1\nfoo 2\nfoo 3\n" || !dirty.Modified() {
		t.Errorf("缓冲区被改了：%q", dirty.Buf.String())
	}

	// 一个窗口一个预览标签；关掉不进 ⇧⌘T
	n := len(a.Ed().AllDocs())
	a.Search().PreviewReplaceSelected() // 第一个有结果的是 clean.go
	if d = a.Ed().CurrentDoc(); d.Rel != "clean.go" || string(d.Raw[1]) != "bar bar\n" {
		t.Fatalf("“预览”开了 %s：%q", d.Rel, d.Raw[1])
	}
	a.Search().PreviewReplace(matchAt(t, s, "clean.go", 1, 4), true)
	if len(a.Ed().AllDocs()) != n || a.Ed().CurrentDoc() != d {
		t.Errorf("又开了一个标签：%d → %d", n, len(a.Ed().AllDocs()))
	}
	a.Ed().RemoveDoc(d)
	if a.Ed().CanReopen() {
		t.Error("关掉的替换预览进了 ⇧⌘T")
	}
}

// 正则的 $1 照搜索页一样展开；从一处进来记下它那块改动（界面滚过去）。
func TestReplacePreviewRegexp(t *testing.T) {
	p := testutil.NewRepo(t, "p")
	lines := make([]string, 30)
	for i := range lines {
		lines[i] = "line"
	}
	lines[1], lines[25] = "a foo b", "c fooo d"
	p.Write("far.txt", strings.Join(lines, "\n")+"\n")
	p.Commit("初始")
	a, wait := newTestApp(t, testutil.Workspace(t, p.Root))
	t.Cleanup(a.Close)
	s := &a.Ws.Search.SearchState
	searchFor(t, a, wait, search.Query{Text: `f(o+)`, Regexp: true})
	s.Replace = "<$1>"
	a.Search().PreviewReplace(matchAt(t, s, "far.txt", 26, 2), true)
	d := a.Ed().CurrentDoc()
	want := strings.Replace(strings.Replace(string(d.Raw[0]), "a foo b", "a <oo> b", 1), "c fooo d", "c <ooo> d", 1)
	if string(d.Raw[1]) != want {
		t.Fatalf("新的一边 %q", d.Raw[1])
	}
	if hs := d.DiffModel.Hunks(); len(hs) != 2 || d.Replace.Hunk != 2 {
		t.Errorf("%d 块改动，要滚到第 %d 块", len(hs), d.Replace.Hunk)
	}
}

// 结果变了（改了替换词、开关、排除了几处、重搜、清空了搜索框）预览自己跟着变，画之前同步；两边没变的不动画着的那份。
func TestReplacePreviewFollows(t *testing.T) {
	_, _, ws := replaceRepos(t)
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	s, m := &a.Ws.Search.SearchState, a.Search()
	searchFor(t, a, wait, search.Query{Text: "foo"})
	s.Replace = "bar"
	m.PreviewReplace(matchAt(t, s, "disk.txt", 1, 2), true)
	d := a.Ed().CurrentDoc()
	want := func(step, right string, n, at, files int) {
		t.Helper()
		d.ToHunk = false
		m.SyncPreview(d)
		if gn, ga, gf := m.PreviewPlace(d); string(d.Raw[1]) != right || gn != n || ga != at || gf != files {
			t.Fatalf("%s：%q %d 处，第 %d 个共 %d 个", step, d.Raw[1], gn, ga, gf)
		}
		if d.ToHunk || m.previewStale(d) {
			t.Errorf("%s：滚走了 %v，还旧着 %v", step, d.ToHunk, m.previewStale(d))
		}
	}
	want("刚生成", "x bar\r\ny bar\r\n", 2, 3, 4)
	s.Replace = "baz"
	want("改了替换词", "x baz\r\ny baz\r\n", 2, 3, 4)
	was := d.DiffModel
	m.SetKeepCase(true) // 小写的换成小写：两边一样，不重做
	want("开了保留大小写", "x baz\r\ny baz\r\n", 2, 3, 4)
	dismissHit(s, matchAt(t, s, "clean.go", 1, 0))
	want("排除了别的文件里的", "x baz\r\ny baz\r\n", 2, 3, 4)
	if d.DiffModel != was {
		t.Error("两边没变还重做了 diff")
	}
	m.DismissLine(matchAt(t, s, "disk.txt", 1, 2))
	want("排除了一处", "x foo\r\ny baz\r\n", 1, 3, 4)

	// 正在搜：等它完再说
	s.Query.Text = "x"
	m.SearchNow()
	m.SyncPreview(d)
	if string(d.Raw[1]) != "x foo\r\ny baz\r\n" {
		t.Errorf("搜着就变了：%q", d.Raw[1])
	}
	wait("搜完", func() bool { return s.Done && !s.Running })
	want("换了搜索词", "baz foo\r\ny foo\r\n", 1, 1, 1)
	s.Query.Text = ""
	m.SearchNow()
	want("清空了", "x foo\r\ny foo\r\n", 0, 0, 0)
}

// 一个窗口一个预览：看另一个文件的就地换过去；↑ ↓ 走到上一个、下一个有得换的，到头说一声；
// 换掉这个文件里的接着是下一个文件，最后一个换完关掉。
func TestReplacePreviewWalk(t *testing.T) {
	one, _, ws := replaceRepos(t)
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	s, m := &a.Ws.Search.SearchState, a.Search()
	a.Ed().OpenFile(a.Ws.Repos[0], "disk.txt", true)
	searchFor(t, a, wait, search.Query{Text: "foo"})
	s.Replace = "bar"
	rels := func() string {
		var out []string
		for _, d := range a.Ed().AllDocs() {
			if d.Kind == docs.ReplacePreview {
				out = append(out, d.Rel)
			}
		}
		return strings.Join(out, " ")
	}
	at := func(step, rel string) *docs.Doc {
		t.Helper()
		if d := a.Ed().CurrentDoc(); rels() != rel || d.Rel != rel {
			t.Fatalf("%s：开着 %q，当前 %s", step, rels(), d.Rel)
		}
		return a.Ed().CurrentDoc()
	}
	m.PreviewReplaceSelected()
	m.PreviewStep(at("没选是第一个", "clean.go"), -1)
	if n := a.TakeSaid(); n.Text != "已经是第一个文件" {
		t.Errorf("到头了说 %q", n.Text)
	}
	m.PreviewStep(at("到头不动", "clean.go"), 1)
	at("下一个", "dirty.go")
	s.pickRow(slices.IndexFunc(s.Rows, func(r SearchRow) bool { return !r.File && s.Res.Matches[r.Match].Path == "disk.txt" }))
	m.PreviewReplaceSelected()
	d := at("选中的那个", "disk.txt")
	if d.Replace.Hunk != 1 || !d.ToHunk {
		t.Errorf("要滚到第 %d 块（%v）", d.Replace.Hunk, d.ToHunk)
	}
	m.DismissFile(matchAt(t, s, "disk.txt", 1, 2)) // 不在有得换的里面了，前后照样走得到
	m.PreviewStep(d, 1)
	m.PreviewStep(at("排除了的后面一个", "t.txt"), -1)
	d = at("跳过排除了的", "dirty.go")

	m.ReplaceFromPreview(d)
	d = at("换完接着是下一个", "t.txt")
	waitReplace(wait, a)
	if got := testutil.ReadFile(t, filepath.Join(one.Root, "dirty.go")); got != "bar 1\nbar 2\n" {
		t.Fatalf("dirty.go 换成 %q", got)
	}
	m.SyncPreview(d)
	m.PreviewStep(d, 1) // dirty.go 不在结果里了，t.txt 还是最后一个
	m.ReplaceFromPreview(at("最后一个", "t.txt"))
	waitReplace(wait, a)
	if rels() != "" {
		t.Errorf("最后一个换完还开着 %q", rels())
	}
	if n := len(a.Ed().AllDocs()); n != 1 {
		t.Errorf("还有 %d 个标签", n)
	}
}
