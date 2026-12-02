package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/watch"
)

// 检查命令报过问题的文件删了、改了名（终端里、Finder 里、切分支）：监听报来变化以后，这些文件的行拿掉。文件级的检查
// （eslint {file}）不会再跑那个文件，以前这些行一直留到“清除问题”。还在的文件的、语言服务器报的不动（服务器自己清）。
func TestLintRowsDropGoneFiles(t *testing.T) {
	repo := testutil.NewRepo(t, "lint")
	repo.Write("web/a.js", "a\n")
	repo.Write("web/b.js", "b\n")
	repo.Write("top.js", "t\n")
	repo.Commit("base")
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]
	row := func(rel string) problems.Problem {
		return problems.Problem{Root: r.Root, Rel: rel, Line: 1, Col: 1, Msg: "bad " + rel, Source: "eslint"}
	}
	a.Probs().SetLint(r.Root, "JavaScript", []problems.Problem{row("web/a.js"), row("web/b.js"), row("top.js")})
	a.Probs().LSPReplace("tsls", filepath.Join(r.Root, "web/a.js"), r.Root, "web/a.js", []problems.Problem{{Line: 1, Col: 1, Msg: "lsp", Source: "tsls"}})
	rels := func() []string {
		var out []string
		list, _, _ := a.Probs().ProblemList()
		for _, q := range list {
			out = append(out, q.Source+":"+q.Rel)
		}
		return out
	}

	// web/a.js 删了：监听报 web 变了
	if err := os.Remove(filepath.Join(r.Root, "web/a.js")); err != nil {
		t.Fatal(err)
	}
	a.Repos().watchChanged(r, watch.Change{Files: true, Dirs: []string{"web"}})
	want := []string{"eslint:top.js", "tsls:web/a.js", "eslint:web/b.js"}
	wait("删了的文件的行拿掉", func() bool { return slices.Equal(rels(), want) })

	// 根下的 top.js 改了名：系统只说根下变了（Full）
	if err := os.Rename(filepath.Join(r.Root, "top.js"), filepath.Join(r.Root, "top2.js")); err != nil {
		t.Fatal(err)
	}
	a.Repos().watchChanged(r, watch.Change{Files: true, Full: true})
	want = []string{"tsls:web/a.js", "eslint:web/b.js"}
	wait("改了名的文件的行拿掉", func() bool { return slices.Equal(rels(), want) })
}
