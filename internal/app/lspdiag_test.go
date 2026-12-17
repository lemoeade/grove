package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/app/problems"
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

	// 这个根的进程停了（清诊断的事件没送到时靠这一步）：清掉
	a.LSP().lspChanged(lsp.Status{Name: langserver.Gopls, Root: inner.Root, State: lsp.Stopped})
	if n := len(lspProbs(a)); n != 0 {
		t.Errorf("里面那个根的进程停了，问题还剩 %d 条", n)
	}

	// 又报了一次；标签还开着就把里面那个根移出列表：它的问题跟着拿掉，不留在外面那个仓库名下
	a.LSP().lspDiagnostics(lsp.Diagnostics{Server: langserver.Gopls, Path: d.Abs, Root: inner.Root},
		[]problems.Problem{{Line: 3, Col: 14, Msg: "bad line", Source: langserver.Gopls}}, nil)
	if n := len(lspProbs(a)); n != 1 {
		t.Fatalf("再报一次应有 1 条：%d", n)
	}
	a.Repos().removeRepo(a.Ws.Repos[1])
	wait("移出后清掉", func() bool { return len(lspProbs(a)) == 0 })
}

// 仓库移出列表之后才到的诊断（移除前已经排在主线程队列里）不写回来：以前按“不在仓库里的文件”存成 Root 为空的行，
// 之后没有谁再清它。仓库外开着的文件（登记时根为空）的诊断照收。
func TestLSPDiagnosticsAfterRepoRemoved(t *testing.T) {
	_, beta, _, ws := testutil.ThreeRepos(t)
	a, wait := lspApp(t, ws)
	a.W.Shared.Settings.LangServers[langserver.Clangd] = a.W.Shared.Settings.LangServers[langserver.Gopls]
	bad := []problems.Problem{{Line: 1, Col: 1, Msg: "bad", Source: "x"}}
	count := func() int {
		list, _, _ := a.Probs().ProblemList()
		return len(list)
	}
	a.Repos().removeRepo(a.Ws.Repos[1])
	// 所有根共用一个进程的（gopls）
	a.LSP().lspDiagnostics(lsp.Diagnostics{Server: langserver.Gopls, Path: filepath.Join(beta.Root, "beta.go"), Shared: true}, bad, nil)
	// 每个根一个进程的（clangd）：报它的进程的根已经不在列表里
	a.LSP().lspDiagnostics(lsp.Diagnostics{Server: langserver.Clangd, Path: filepath.Join(beta.Root, "b.c"), Root: beta.Root}, bad, nil)
	if n := count(); n != 0 {
		list, _, _ := a.Probs().ProblemList()
		t.Errorf("移除的仓库的诊断不该写回来：%+v", list)
	}

	// 仓库外开着的文件：照收
	sp, _ := useFakeLSP(t, lsptest.Config{}, false)
	b, waitB := lspApp(t, ws)
	ext := filepath.Join(t.TempDir(), "outside.go")
	if err := os.WriteFile(ext, []byte("package ext\n\n// BAD\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := b.Ed().OpenPath(ext)
	waitB("读好仓库外的", func() bool { return e.Buf != nil && !e.Loading })
	b.LSP().SyncLSP(e)
	readyIn(t, b, waitB, sp, e, ext)
	waitB("仓库外的文件的问题", func() bool { return len(lspProbs(b)) == 1 })
	if q := lspProbs(b)[0]; q.Root != "" || q.Abs() != ext {
		t.Errorf("仓库外的文件：%+v", q)
	}
	_ = wait
}

// 补全列表里合并着服务器的项时，打字以外的改动（别处改了一处：保存时格式化、另一个标签里打字）让那批项作废，
// 列表也要跟着关：留着的话接一项走的是通用的“换掉起点到光标”，服务器的 additionalTextEdits（加 import）、片段会话就丢了。
func TestLSPCompletionNonTypingClosesList(t *testing.T) {
	src := "package main\n\nfunc main() {\n\tPri\n}\n"
	a, wait, d, _ := featApp(t, lsptest.Config{Completions: []lsptest.Completion{{Label: "Println", Import: "fmt"}}}, src)
	useGed(d)
	cursorAt(t, d, "\tPri\n", 4)
	a.LSP().LSPTick(d)
	a.LSP().Complete(d, complReq(d, "Pri"))
	wait("服务器的补全", func() bool { got, _ := a.LSP().LSPCompletions(d); return got != nil && PopupsOf(d).Compl != nil })

	// 别处（文件末尾）改了一处，光标没动
	d.Buf.Edit(text.Edit{Start: d.Buf.Len(), End: d.Buf.Len(), Text: "// tail\n"})
	a.LSP().LSPTick(d)
	if got, _ := a.LSP().LSPCompletions(d); got != nil {
		t.Fatal("打字以外的改动应让合并的那批作废")
	}
	if cl := PopupsOf(d).Compl; cl != nil {
		t.Errorf("列表还开着（%d 项）：接一项会丢掉服务器的改动", len(cl.Items))
	}

	// 只有片段和词的列表（服务器的还没合并进来）不关：它们本来就走通用的插入
	c := &a.Ws.lsps.compl
	showCompletions(d, d.Caret()-3, []text.Completion{{Label: "Print"}})
	c.d, c.buf, c.start = d, d.Buf, d.Caret()-3
	d.Buf.Edit(text.Edit{Start: d.Buf.Len(), End: d.Buf.Len(), Text: "// tail\n"})
	a.LSP().LSPTick(d)
	if PopupsOf(d).Compl == nil {
		t.Error("没有服务器的项的列表不该关")
	}
}

// 服务器每次改动后都把诊断重报一遍（gopls、tsc），多数时候和上次一样：面板的列表不重排（千级问题时每次按键都重新去重、
// 排序整个列表）。编辑器里那个文件照样按这一版的位置画：锚点换成新的一版。
func TestLSPSameDiagnosticsKeepList(t *testing.T) {
	src := "package main\n\nvar x = 1 // BAD\n"
	a, wait, d, _ := featApp(t, lsptest.Config{}, src)
	wait("服务器报的问题", func() bool { return len(lspProbs(a)) == 1 })
	at := strings.Index(src, "BAD")
	publish := func() {
		t.Helper()
		ev := lsp.Diagnostics{Server: langserver.Gopls, Path: d.Abs, Shared: true, Holder: d.Buf, Text: d.Buf.Snapshot(),
			Encoding: lsp.UTF8, Items: []lsp.Diagnostic{{Severity: 1, Message: "bad word",
				Range: lsp.Range{Start: lsp.Position{Line: 2, Character: at - 14}, End: lsp.Position{Line: 2, Character: at - 11}}}}}
		ps, ds := problems.FromLSP(ev)
		a.LSP().lspDiagnostics(ev, ps, ds)
		a.Probs().SyncProblems(d)
	}
	publish()
	list, _, _ := a.Probs().ProblemList()
	ver := a.Ws.Probs.Ver
	if len(list) != 1 || list[0].Msg != "bad word" {
		t.Fatalf("问题：%+v", list)
	}

	// 一字不差地又报了一遍：列表还是那一份
	publish()
	if again, _, _ := a.Probs().ProblemList(); a.Ws.Probs.Ver != ver || &again[0] != &list[0] {
		t.Errorf("一样的诊断又报一遍，面板的列表重排了（Ver %d → %d）", ver, a.Ws.Probs.Ver)
	}

	// 在 BAD 前面插一个字：上一版的锚点跟着挪是 QBAD 或 BAD；服务器按这一版报的还是同样的行列（第 14–17 列，QBA），
	// 编辑器要画在这一版的那几列上
	d.Buf.Edit(text.Edit{Start: at, End: at, Text: "Q"})
	a.Probs().SyncProblems(d)
	publish()
	if ds := d.Diagnostics(); len(ds) != 1 || ds[0].Start != at || ds[0].End != at+3 {
		t.Errorf("编辑器里的诊断该按这一版的位置画：%+v（要 %d–%d）", ds, at, at+3)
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
		var got *Hover
		if h := a.LSP().LSPHover(d, off, func(h *Hover) { got = h }); h != nil {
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
	if reg := a.Ws.lsps.docs[d.Buf]; reg.spec.Name != "pyls" {
		t.Fatalf("改名以后该交给 pyls：%s", reg.spec.Name)
	}
	hover("pyls")
}

// 没有服务器管的文件改名成有服务器管的扩展名（x.txt → x.zz，两个都没有编辑器语言、内容也没动）：马上交给它，不等下一次编辑。
func TestLSPAttachAfterRename(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("x.txt", "BAD\n")
	useFakeLSP(t, lsptest.Config{}, false, "zzls")
	a, wait := lspTestApp(t, ws)
	if err := a.LSP().LSPAddCustom(langserver.Custom{Name: "zz", Command: "zzls", Exts: []string{".zz"}}, true); err != nil {
		t.Fatal(err)
	}
	d := openSynced(t, a, wait, a.Ws.Repos[0], "x.txt")
	if a.Ws.lsps.docs[d.Buf].attached() {
		t.Fatal(".txt 没有服务器管")
	}
	d.Moved("x.zz")
	a.LSP().SyncLSP(d)
	if reg := a.Ws.lsps.docs[d.Buf]; reg.spec.Name != "zz" || reg.path != d.Abs {
		t.Fatalf("改名以后该交给 zz：%q %s", reg.spec.Name, reg.path)
	}
}
