package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
)

// 两个根套着（仓库和它里面的工作树）、每个根一个进程的服务器：里面那个根的进程报的问题按它自己的根存
// （以前按第一个包住文件的仓库存，成了外面那个），这个进程停了、这个根移出列表时都清得掉。
func TestLSPNestedRootProblems(t *testing.T) {
	outer := testutil.NewRepo(t, "outer")
	outer.Write("o.go", "package o\n")
	outer.Commit("init")
	inner := outer.In(filepath.Join(outer.Root, "wt"))
	outer.Git("worktree", "add", "-q", "-b", "side", inner.Root)
	inner.Write("s.go", "package s\n\nvar x = 1 // BAD\n")
	sp, _ := useFakeLSP(t, lsptest.Config{}, true)
	a, wait := lspApp(t, testutil.Workspace(t, outer.Root, inner.Root))
	if len(a.Ws.Repos) != 2 || a.Ws.Repos[1].Root != inner.Root {
		t.Fatalf("工作区应有套着的两个根：%d 个", len(a.Ws.Repos))
	}
	d := openSynced(t, a, wait, a.Ws.Repos[1], "s.go")
	readyIn(t, a, wait, sp, d, d.Abs)
	wait("一条问题", func() bool { return len(lspProbs(a)) == 1 })
	if q := lspProbs(a)[0]; q.Root != inner.Root || q.Rel != "s.go" {
		t.Errorf("问题该记在报它的进程那个根上：%q %q", q.Root, q.Rel)
	}

	// 标签还开着就把里面那个根移出列表：它的问题跟着拿掉，不留在外面那个仓库名下
	// （这个根的进程停了清掉它的：langclient 的 TestLSPClearRootless）
	a.Repos().removeRepo(a.Ws.Repos[1])
	wait("移出后清掉", func() bool { return len(lspProbs(a)) == 0 })
}

// 补全列表里合并着服务器的项时，打字以外的改动（别处改了一处：保存时格式化、另一个标签里打字）让那批项作废，
// 列表也要跟着关：留着的话接一项走的是通用的“换掉起点到光标”，服务器的 additionalTextEdits（加 import）、片段会话就丢了。
func TestLSPCompletionNonTypingClosesList(t *testing.T) {
	src := "package main\n\nfunc main() {\n\tPri\n}\n\nvar Printer int\n"
	a, wait, d, srv := featApp(t, lsptest.Config{Completions: []lsptest.Completion{{Label: "Println", Import: "fmt"}}}, src)
	cursorAt(t, d, "\tPri\n", 4)
	a.LSP().LSPTick(d)
	a.LSP().Complete(d, complReq(d, "Pri"))
	wait("服务器的补全", func() bool {
		got, _ := a.LSP().LSPCompletions(d)
		return got != nil && langclient.PopupsOf(d).Compl != nil
	})

	// 别处（文件末尾）改了一处，光标没动
	d.Buf.Edit(text.Edit{Start: d.Buf.Len(), End: d.Buf.Len(), Text: "// tail\n"})
	a.LSP().LSPTick(d)
	if got, _ := a.LSP().LSPCompletions(d); got != nil {
		t.Fatal("打字以外的改动应让合并的那批作废")
	}
	if cl := langclient.PopupsOf(d).Compl; cl != nil {
		t.Errorf("列表还开着（%d 项）：接一项会丢掉服务器的改动", len(cl.Items))
	}

	// 只有片段和词的列表（服务器的还没合并进来）不关：它们本来就走通用的插入
	srv.SetSlow(lsp.MethodCompletion, 3*time.Second)
	a.LSP().Complete(d, complReq(d, "Pri"))
	if langclient.PopupsOf(d).Compl == nil || !a.LSP().Activity().Completing {
		t.Fatal("词该先给、服务器在等")
	}
	d.Buf.Edit(text.Edit{Start: d.Buf.Len(), End: d.Buf.Len(), Text: "// tail\n"})
	a.LSP().LSPTick(d)
	if langclient.PopupsOf(d).Compl == nil {
		t.Error("没有服务器的项的列表不该关")
	}
}

// 改名换了语言（a.go → a.py）：缓冲区的版本没变，之前 gopls 给的悬停不能接着用，要问新的服务器。
func TestLSPHoverAfterLanguageChange(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", "package main\n\nfunc main() {\n\thelper()\n}\n\nfunc helper() {}\n")
	sp, _ := useFakeLSP(t, lsptest.Config{}, false, langserver.Gopls, "pyls-fake")
	a, wait := lspApp(t, ws)
	if err := a.LSP().LSPAddCustom(langserver.Custom{Name: "pyls", Command: "pyls-fake", Exts: []string{".py"}}, true); err != nil {
		t.Fatal(err)
	}
	d := openSynced(t, a, wait, a.Ws.Repos[0], "main.go")
	readyIn(t, a, wait, sp, d)
	off := cursorAt(t, d, "helper()", 2)
	hover := func(want string) {
		t.Helper()
		var got *langclient.Hover
		if h := a.LSP().LSPHover(d, off, func(h *langclient.Hover) { got = h }); h != nil {
			t.Fatalf("该问 %s，用了缓存里 %s 给的", want, h.Source)
		}
		wait("悬停回来", func() bool { return got != nil })
		if got.Source != want || got.Code != "func helper()" {
			t.Errorf("悬停：%+v，要 %s 给的", got, want)
		}
	}
	hover(langserver.Gopls)

	d.Moved("main.py")
	readyIn(t, a, wait, sp, d)
	if got := regNames(a, d); !slices.Equal(got, []string{"pyls"}) {
		t.Fatalf("改名以后该交给 pyls：%q", got)
	}
	hover("pyls")
}

// 悬停的缓存只在服务器知道的没变时算数：改了声明所在的另一个文件、服务器干完一段活（索引建完了）之后，
// 这个文件没动过也要再问，不能还给原来那句声明。
func TestLSPHoverAfterOtherFile(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", "package main\n\nfunc main() {\n\thelper()\n}\n")
	alpha.Write("lib.go", "package main\n\nfunc helper() {}\n")
	sp, _ := useFakeLSP(t, lsptest.Config{}, false)
	a, wait := lspApp(t, ws)
	d := openSynced(t, a, wait, a.Ws.Repos[0], "main.go")
	lib := openSynced(t, a, wait, a.Ws.Repos[0], "lib.go")
	readyIn(t, a, wait, sp, d, d.Abs, lib.Abs)
	off := cursorAt(t, d, "helper()", 2)
	ask := func(what, want string) {
		t.Helper()
		var got *langclient.Hover
		if h := a.LSP().LSPHover(d, off, func(h *langclient.Hover) { got = h }); h != nil {
			t.Fatalf("%s：该再问，用了缓存里的 %q", what, h.Code)
		}
		wait("悬停回来", func() bool { return got != nil })
		if got.Code != want {
			t.Fatalf("%s：%q，要 %q", what, got.Code, want)
		}
		if h := a.LSP().LSPHover(d, off, nil); h == nil || h.Code != want {
			t.Fatalf("%s：什么都没变，该用缓存", what)
		}
	}
	ask("第一次", "func helper()")

	at := strings.Index(lib.Buf.String(), "()") + 1
	lib.Buf.Edit(text.Edit{Start: at, End: at, Text: "n int"})
	a.LSP().SyncLSP(lib)
	ask("改了声明", "func helper(n int)")

	sv := sp.Servers()[0]
	if err := sv.CreateProgress("ix"); err != nil {
		t.Fatal(err)
	}
	n := sv.Count(lsp.MethodHover)
	sv.Progress("ix", lsp.WorkDoneProgress{Kind: "begin", Title: "Indexing"})
	sv.Progress("ix", lsp.WorkDoneProgress{Kind: "end"})
	wait("进度完了就再问", func() bool { a.LSP().LSPHover(d, off, nil); return sv.Count(lsp.MethodHover) > n })
}

// 没有服务器管的文件改名成有服务器管的扩展名（x.txt → x.zz，两个都没有编辑器语言、内容也没动）：马上交给它，不等下一次编辑。
func TestLSPAttachAfterRename(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("x.txt", "BAD\n")
	sp, _ := useFakeLSP(t, lsptest.Config{}, false, "zzls")
	a, wait := lspTestApp(t, ws)
	if err := a.LSP().LSPAddCustom(langserver.Custom{Name: "zz", Command: "zzls", Exts: []string{".zz"}}, true); err != nil {
		t.Fatal(err)
	}
	d := openSynced(t, a, wait, a.Ws.Repos[0], "x.txt")
	if len(a.LSP().ServersOf(d)) != 0 {
		t.Fatal(".txt 没有服务器管")
	}
	d.Moved("x.zz")
	a.LSP().SyncLSP(d)
	if got := regNames(a, d); !slices.Equal(got, []string{"zz"}) {
		t.Fatalf("改名以后该交给 zz：%q", got)
	}
	readyIn(t, a, wait, sp, d, d.Abs)
}

// 仓库外开着的文件（登记时根为空）的诊断照收（移除的仓库的不收：langclient 的 TestLSPDiagnosticsAfterRepoRemoved）。
func TestLSPDiagnosticsOutsideRepos(t *testing.T) {
	_, _, _, ws := testutil.ThreeRepos(t)
	sp, _ := useFakeLSP(t, lsptest.Config{}, false)
	a, wait := lspApp(t, ws)
	ext := filepath.Join(t.TempDir(), "outside.go")
	if err := os.WriteFile(ext, []byte("package ext\n\n// BAD\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := a.Ed().OpenPath(ext)
	wait("读好仓库外的", func() bool { return e.Buf != nil && !e.Loading })
	a.LSP().SyncLSP(e)
	readyIn(t, a, wait, sp, e, ext)
	wait("仓库外的文件的问题", func() bool { return len(lspProbs(a)) == 1 })
	if q := lspProbs(a)[0]; q.Root != "" || q.Abs() != ext {
		t.Errorf("仓库外的文件：%+v", q)
	}
}
