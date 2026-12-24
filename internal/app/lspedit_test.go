package app

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/history"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// 写操作的测试：改名、代码操作、执行命令引出的 applyEdit、格式化走 "lsp"。都是假服务器、临时仓库。

// 改名用的三个仓库：alpha/main.go、beta/use.go 开着，alpha/other.go、gamma/def.go（CRLF）没开、交给假服务器 Index。
const (
	fixMain  = "package main\n\nfunc main() {\n\tShared()\n}\n"
	fixOther = "package main\n\nvar _ = Shared\n"
	fixUse   = "package beta\n\nfunc b() { Shared() }\n"
	fixDef   = "package gamma\r\n\r\n// Shared 共用。\r\nfunc Shared() {}\r\n"
)

type renameFix struct {
	a                  *App
	wait               func(string, func() bool)
	sp                 *lsptest.Spawner
	main, use          *docs.Doc
	otherAbs, defAbs   string
	alpha, beta, gamma *testutil.Repo
}

func newRenameFix(t *testing.T, cfg lsptest.Config) *renameFix {
	t.Helper()
	alpha, beta, gamma, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", fixMain)
	alpha.Write("other.go", fixOther)
	beta.Write("use.go", fixUse)
	gamma.Write("def.go", fixDef)
	cfg.UTF8 = true
	sp, _ := useFakeLSP(t, cfg, false)
	a, wait := lspApp(t, ws)
	f := &renameFix{a: a, wait: wait, sp: sp, alpha: alpha, beta: beta, gamma: gamma}
	f.main = openSynced(t, a, wait, a.Ws.Repos[0], "main.go")
	f.use = openSynced(t, a, wait, a.Ws.Repos[1], "use.go")
	readyIn(t, a, wait, sp, f.main, f.main.Abs, f.use.Abs)
	f.otherAbs = filepath.Join(a.Ws.Repos[0].Root, "other.go")
	f.defAbs = filepath.Join(a.Ws.Repos[2].Root, "def.go")
	sv := sp.Servers()[0]
	sv.Index(lsp.FileURI(f.otherAbs), fixOther)
	sv.Index(lsp.FileURI(f.defAbs), fixDef)
	return f
}

// preview 是开着的重构预览；没有为 nil。
func preview(a *App) *docs.Doc {
	for _, d := range a.Ed().AllDocs() {
		if d.Kind == docs.RefactorPreview {
			return d
		}
	}
	return nil
}

// untouched 核对四个文件的磁盘和两个缓冲区都还是原样。
func (f *renameFix) untouched(t *testing.T, what string) {
	t.Helper()
	for abs, want := range map[string]string{f.main.Abs: fixMain, f.use.Abs: fixUse, f.otherAbs: fixOther, f.defAbs: fixDef} {
		if got := testutil.ReadFile(t, abs); got != want {
			t.Errorf("%s：%s 磁盘上变成了 %q", what, filepath.Base(abs), got)
		}
	}
	if f.main.Buf.String() != fixMain || f.use.Buf.String() != fixUse {
		t.Errorf("%s：缓冲区变了 %q %q", what, f.main.Buf.String(), f.use.Buf.String())
	}
}

// renameBox 是光标旁开着的改名框，没开是 nil。
func renameBox(a *App) *langclient.RenameAsk {
	if b := a.LSP().EditBoxOf(a.Ed().CurrentDoc()); b != nil {
		return b.Rename
	}
	return nil
}

// actionMenu 是光标旁开着的代码操作菜单，没开是 nil。
func actionMenu(a *App) *langclient.ActionAsk {
	if b := a.LSP().EditBoxOf(a.Ed().CurrentDoc()); b != nil {
		return b.Actions
	}
	return nil
}

// menuRows 是代码操作菜单的每一行：组名写成“# 组名”，操作写成“标题 | 右边的灰字”，不能用的前面加 ×，选中的加 >。
func menuRows(k *langclient.ActionAsk) []string {
	var out []string
	for _, r := range k.Rows() {
		s := r.Text
		switch {
		case r.Head():
			s = "# " + s
		case r.Off:
			s = "×" + s
		case r.Pick == k.Sel():
			s = ">" + s
		}
		if r.Note != "" {
			s += " | " + r.Note
		}
		out = append(out, s)
	}
	return out
}

// pickAction 是菜单里标题是 title 的那一项（同名的取右边写着 note 的），没有是 -1。
func pickAction(k *langclient.ActionAsk, title, note string) int {
	for _, r := range k.Rows() {
		if !r.Head() && r.Text == title && strings.HasSuffix(r.Note, note) {
			return r.Pick
		}
	}
	return -1
}

// rename 在 main.go 的 Shared 上按 F2，输入 name 回车，等预览开出来。
func (f *renameFix) rename(t *testing.T, name string) *docs.Doc {
	t.Helper()
	return f.renameIn(t, f.main, name)
}

// renameIn 是在 d（main.go 或 use.go）的 Shared 上改。
func (f *renameFix) renameIn(t *testing.T, d *docs.Doc, name string) *docs.Doc {
	t.Helper()
	a := f.a
	a.Ed().OpenFile(a.Ed().RepoOf(d), d.Rel, true)
	a.LSP().SyncLSP(f.main)
	a.LSP().SyncLSP(f.use)
	cursorAt(t, d, "Shared()", 2)
	a.LSP().RenameSymbol(d)
	f.wait("问新名字", func() bool { return renameBox(a) != nil })
	ra := renameBox(a)
	if *ra.Input() != "Shared" || ra.Old() != "Shared" {
		t.Fatalf("改名的框 %q，原来叫 %q", *ra.Input(), ra.Old())
	}
	*ra.Input() = name
	a.LSP().AcceptRename(ra)
	f.wait("预览", func() bool { return preview(a) != nil })
	return preview(a)
}

// 改名跨三个仓库：先开预览（每个仓库一组），应用之前什么都没写；应用后开着的改缓冲区（不存、一步撤销），没开着的写盘
// （CRLF 原样、记本地历史），“撤销上次重构”一个字节不差地写回。
func TestRefactorRenameThreeRepos(t *testing.T) {
	f := newRenameFix(t, lsptest.Config{})
	a, wait := f.a, f.wait
	prev := f.rename(t, "Common")
	if prev.Kind != docs.RefactorPreview || a.Ed().CurrentDoc() != prev || strings.Contains(a.Ws.saying.Text, "预览") {
		t.Fatalf("预览标签 %v，现在的 %v，提示 %q", prev.Kind, a.Ed().CurrentDoc().Kind, a.Ws.saying.Text)
	}
	f.untouched(t, "预览时")
	var got []string
	for _, g := range a.LSP().RefactorGroups(prev) {
		for _, x := range g.Files {
			got = append(got, g.Repo+"/"+x.Rel+map[bool]string{true: "*", false: ""}[x.Open]+"="+string(rune('0'+x.N)))
		}
	}
	want := []string{a.Ws.Repos[0].Name + "/main.go*=1", a.Ws.Repos[0].Name + "/other.go=1", a.Ws.Repos[1].Name + "/use.go*=1", a.Ws.Repos[2].Name + "/def.go=2"}
	if !slices.Equal(got, want) {
		t.Fatalf("预览的文件 %q，要 %q", got, want)
	}
	if s := a.LSP().RefactorSummary(prev); !strings.Contains(s, "5 处改动 · 4 个文件 · 3 个仓库") || a.LSP().RefactorWhy(prev) != "" {
		t.Fatalf("顶栏 %q，不能应用的原因 %q", s, a.LSP().RefactorWhy(prev))
	}
	a.LSP().SelectRefactorFile(prev, 3)
	if prev.DiffModel == nil || !a.LSP().RefactorGroups(prev)[2].Files[0].Sel {
		t.Fatal("选 def.go 没换 diff")
	}
	if prev.Editable() {
		t.Fatal("预览不该能编辑")
	}

	a.LSP().ApplyRefactor(prev)
	newMain := strings.ReplaceAll(fixMain, "Shared", "Common")
	newUse := strings.ReplaceAll(fixUse, "Shared", "Common")
	newOther := strings.ReplaceAll(fixOther, "Shared", "Common")
	newDef := strings.ReplaceAll(fixDef, "Shared", "Common")
	if f.main.Buf.String() != newMain || f.use.Buf.String() != newUse || !f.main.Modified() || !f.use.Modified() {
		t.Fatalf("开着的：%q %q", f.main.Buf.String(), f.use.Buf.String())
	}
	if testutil.ReadFile(t, f.main.Abs) != fixMain || testutil.ReadFile(t, f.use.Abs) != fixUse {
		t.Fatal("开着的不该存盘")
	}
	if testutil.ReadFile(t, f.otherAbs) != newOther || testutil.ReadFile(t, f.defAbs) != newDef {
		t.Fatalf("没开着的：%q %q", testutil.ReadFile(t, f.otherAbs), testutil.ReadFile(t, f.defAbs))
	}
	if a.Ed().GroupOf(prev) != nil || preview(a) != nil || a.LSP().RefactorWhy(prev) == "" {
		t.Fatal("应用之后预览该关掉")
	}
	if !strings.Contains(a.Ws.saying.Text, "改了 4 个文件") || a.Said().Action != "撤销" {
		t.Errorf("提示 %+v", a.Said())
	}
	for _, d := range []*docs.Doc{f.main, f.use} {
		orig := map[*docs.Doc]string{f.main: fixMain, f.use: fixUse}[d]
		if !d.Buf.Undo() || d.Buf.String() != orig {
			t.Errorf("%s 一步撤销：%q", d.Rel, d.Buf.String())
		}
	}
	// 本地历史：重构前、重构后各一份
	for _, abs := range []string{f.otherAbs, f.defAbs} {
		idx := a.Hist().LocalHist().Load(abs)
		var whys []string
		for _, e := range idx.Entries {
			whys = append(whys, e.Why)
		}
		if !slices.Contains(whys, history.WhyRefactor) {
			t.Errorf("%s 的本地历史 %q", filepath.Base(abs), whys)
		}
	}
	if len(a.W.Output) < 3 {
		t.Errorf("输出栏该每个仓库一条：%d", len(a.W.Output))
	}

	if !a.Ws.Search.CanUndoReplace() || !a.Ws.Search.UndoIsRefactor() {
		t.Fatal("该能撤销上次重构")
	}
	a.Search().UndoReplace()
	confirm(t, a, wait, "撤销上次重构？")
	if testutil.ReadFile(t, f.otherAbs) != fixOther || !bytes.Equal([]byte(testutil.ReadFile(t, f.defAbs)), []byte(fixDef)) {
		t.Fatalf("撤销后：%q %q", testutil.ReadFile(t, f.otherAbs), testutil.ReadFile(t, f.defAbs))
	}
	f.untouched(t, "撤销后")
}

// 取消、开着的文件在预览之后改了、磁盘上的在预览之后改了：都什么都不写；核对没过的预览留着、写原因、“应用”不再做。
func TestRefactorCancelAndStale(t *testing.T) {
	f := newRenameFix(t, lsptest.Config{})
	a := f.a

	prev := f.rename(t, "Common")
	a.LSP().CancelRefactor(prev)
	if a.Ed().GroupOf(prev) != nil || preview(a) != nil {
		t.Fatal("取消没关预览")
	}
	f.untouched(t, "取消后")
	if a.Ws.Search.CanUndoReplace() {
		t.Fatal("取消了不该能撤销")
	}

	// 关掉标签也是取消
	prev = f.rename(t, "Common")
	a.Ed().RemoveDoc(prev)
	if preview(a) != nil {
		t.Fatal("关标签没取消")
	}
	f.untouched(t, "关标签后")

	// 开着的 use.go 在预览之后改了
	prev = f.rename(t, "Common")
	f.use.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "// x\n"})
	if why := a.LSP().RefactorWhy(prev); !strings.Contains(why, "use.go：在预览之后改了") {
		t.Fatalf("顶栏的原因 %q", why)
	}
	a.LSP().ApplyRefactor(prev)
	if !strings.Contains(a.Ws.saying.Text, "没有应用") || !strings.Contains(a.Ws.saying.Text, "在预览之后改了") {
		t.Fatalf("提示 %q", a.Ws.saying.Text)
	}
	if a.Ed().GroupOf(prev) == nil {
		t.Fatal("核对没过的预览该留着")
	}
	f.use.Buf.Undo()
	f.untouched(t, "缓冲区改了")
	a.LSP().CancelRefactor(prev)

	// 磁盘上的 def.go 在预览之后改了
	prev = f.rename(t, "Common")
	changed := fixDef + "// later\r\n"
	if err := os.WriteFile(f.defAbs, []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	a.LSP().ApplyRefactor(prev)
	if why := a.LSP().RefactorWhy(prev); !strings.Contains(why, "磁盘上的在预览之后改了") || !strings.Contains(why, "def.go") {
		t.Fatalf("顶栏的原因 %q", why)
	}
	a.LSP().ApplyRefactor(prev) // 再按也不做
	if testutil.ReadFile(t, f.defAbs) != changed || testutil.ReadFile(t, f.otherAbs) != fixOther || f.main.Buf.String() != fixMain || f.use.Buf.String() != fixUse {
		t.Fatal("核对没过还写了")
	}
	a.LSP().CancelRefactor(prev)
}

// shown 是预览现在显示的文件，marked 是列表里标着变了的那几个（"路径：原因"）。
func shown(a *App, prev *docs.Doc) (sel string, marked []string) {
	for _, g := range a.LSP().RefactorGroups(prev) {
		n := 0
		for _, x := range g.Files {
			if x.Sel {
				sel = x.Rel
			}
			if x.Why != "" {
				marked = append(marked, x.Rel+"："+x.Why)
				n++
			}
		}
		if n != g.Stale {
			marked = append(marked, "数不对："+g.Repo)
		}
	}
	return sel, marked
}

// 预览先看的是从哪个文件开始的，不是按路径排的第一个；那个文件不在里面时才是第一个。
func TestRefactorStartsWhereYouWere(t *testing.T) {
	f := newRenameFix(t, lsptest.Config{})
	a := f.a
	prev := f.renameIn(t, f.use, "Common")
	if sel, _ := shown(a, prev); sel != "use.go" {
		t.Errorf("在 use.go 里改名，先看的是 %q", sel)
	}
	a.LSP().CancelRefactor(prev)

	edit := func(abs string) lsp.FileEdit {
		return lsp.FileEdit{URI: lsp.FileURI(abs), Path: abs, Positions: []lsp.TextEdit{{NewText: "// x\n"}}}
	}
	for _, c := range []struct {
		cur   *docs.Doc
		paths []string
		want  string
	}{
		{f.use, []string{f.otherAbs, f.use.Abs}, "use.go"},
		{f.main, []string{f.otherAbs, f.defAbs}, "other.go"},
	} {
		a.Ed().OpenFile(a.Ed().RepoOf(c.cur), c.cur.Rel, true)
		a.LSP().ApplyEdit("T", lsp.WorkspaceEdit{Files: []lsp.FileEdit{edit(c.paths[0]), edit(c.paths[1])}})
		prev = preview(a)
		if prev == nil {
			t.Fatalf("没开预览：%q", a.Ws.saying.Text)
		}
		if sel, _ := shown(a, prev); sel != c.want {
			t.Errorf("在 %s 里选的操作，先看的是 %q", c.cur.Rel, sel)
		}
		a.LSP().CancelRefactor(prev)
	}
	f.untouched(t, "取消后")
}

// 预览之后几个文件变了：都标出来；重命名的“重新算一遍”按现在的文件换掉这个预览（还是看着原来那个文件），再按“应用”才改。
func TestRefactorRedo(t *testing.T) {
	f := newRenameFix(t, lsptest.Config{})
	a, sv := f.a, f.sp.Servers()[0]
	prev := f.rename(t, "Common")
	a.LSP().SelectRefactorFile(prev, 3)
	if a.LSP().CanRedoRefactor(prev) {
		t.Fatal("没变的时候不该有“重新算一遍”")
	}
	f.main.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "// 前面加一行\n"})
	f.use.Buf.Edit(text.Edit{Start: f.use.Buf.Len(), End: f.use.Buf.Len(), Text: "\nvar _ = Shared\n"})
	newDef := fixDef + "\r\nvar _ = Shared\r\n"
	if err := os.WriteFile(f.defAbs, []byte(newDef), 0o644); err != nil {
		t.Fatal(err)
	}
	sv.Index(lsp.FileURI(f.defAbs), newDef)
	if _, marked := shown(a, prev); len(marked) != 2 || !a.LSP().CanRedoRefactor(prev) {
		t.Fatalf("开着的两个变了，标着的 %q", marked)
	}
	a.LSP().ApplyRefactor(prev)
	want := []string{"main.go：在预览之后改了", "use.go：在预览之后改了", "def.go：磁盘上的在预览之后改了"}
	if _, marked := shown(a, prev); !slices.Equal(marked, want) {
		t.Fatalf("核对过之后标着的 %q", marked)
	}
	if why := a.LSP().RefactorWhy(prev); why != "3 个文件在预览之后变了" {
		t.Fatalf("顶栏 %q", why)
	}

	redo := func() {
		t.Helper()
		a.LSP().RedoRefactor(prev)
		if a.LSP().RedoWaiting(prev) == "" || !strings.Contains(a.LSP().RefactorWhy(prev), "正在等") {
			t.Fatalf("在算的时候该写着在等：%q", a.LSP().RefactorWhy(prev))
		}
		a.LSP().ApplyRefactor(prev) // 在算的时候按了不算
		f.wait("算完", func() bool { return a.LSP().RedoWaiting(prev) == "" })
	}
	// 服务器出错：预览不动，还能再算
	sv.SetFail("textDocument/rename", true)
	redo()
	if _, marked := shown(a, prev); len(marked) != 3 || !strings.Contains(a.Ws.saying.Text, "没有重新算成") || !a.LSP().CanRedoRefactor(prev) {
		t.Fatalf("出错之后标着的 %q，提示 %q", marked, a.Ws.saying.Text)
	}
	sv.SetFail("textDocument/rename", false)
	redo()
	sel, marked := shown(a, prev)
	if len(marked) != 0 || sel != "def.go" || preview(a) != prev || a.LSP().RefactorWhy(prev) != "" || a.LSP().CanRedoRefactor(prev) {
		t.Fatalf("重新算过：标着的 %q，看着 %q，原因 %q，提示 %q", marked, sel, a.LSP().RefactorWhy(prev), a.Ws.saying.Text)
	}
	if s := a.LSP().RefactorSummary(prev); !strings.Contains(s, "7 处改动 · 4 个文件") {
		t.Fatalf("重新算过的计数 %q", s)
	}
	if strings.Contains(f.main.Buf.String(), "Common") || testutil.ReadFile(t, f.defAbs) != newDef {
		t.Fatal("重新算不该改文件")
	}
	a.LSP().ApplyRefactor(prev)
	for _, s := range []string{f.main.Buf.String(), f.use.Buf.String(), testutil.ReadFile(t, f.otherAbs), testutil.ReadFile(t, f.defAbs)} {
		if strings.Contains(strings.ReplaceAll(s, "// Shared 共用", ""), "Shared") || !strings.Contains(s, "Common") {
			t.Errorf("应用之后 %q", s)
		}
	}
	if !strings.HasPrefix(f.main.Buf.String(), "// 前面加一行\n") || !strings.HasSuffix(testutil.ReadFile(t, f.defAbs), "\r\nvar _ = Common\r\n") {
		t.Errorf("预览之后写的丢了：%q %q", f.main.Buf.String(), testutil.ReadFile(t, f.defAbs))
	}
}

// 重新算不了的：原来的名字改掉了、标签关了，说一声，预览不动；代码操作的没有这个按钮，写着要重新选；算到一半关了预览什么都不做。
func TestRefactorRedoRefused(t *testing.T) {
	f := newRenameFix(t, lsptest.Config{})
	a, sv := f.a, f.sp.Servers()[0]
	asked := func() int { return sv.Count("textDocument/rename") }

	prev := f.rename(t, "Common")
	n := asked()
	at := strings.Index(fixMain, "Shared()")
	f.main.Buf.Edit(text.Edit{Start: at, End: at + len("Shared"), Text: "Other"})
	a.LSP().RedoRefactor(prev)
	if !strings.Contains(a.Ws.saying.Text, "原来的“Shared”已经不在那里了") || a.LSP().RedoWaiting(prev) != "" || asked() != n {
		t.Fatalf("名字改掉了：提示 %q，又问了 %d 次", a.Ws.saying.Text, asked()-n)
	}
	f.main.Buf.Undo()
	f.main.Buf.Edit(text.Edit{Start: at + len("Shared"), End: at + len("Shared"), Text: "X"}) // 紧挨着名字接着打：变成另一个名字
	a.Say("")
	a.LSP().RedoRefactor(prev)
	if !strings.Contains(a.Ws.saying.Text, "已经不在那里了") || asked() != n {
		t.Fatalf("名字后面接着打了字：提示 %q", a.Ws.saying.Text)
	}
	f.main.Buf.Undo()

	// 算到一半关了预览
	sv.SetSlow("textDocument/rename", 100*time.Millisecond)
	a.LSP().RedoRefactor(prev)
	if a.LSP().RedoWaiting(prev) == "" {
		t.Fatalf("撤销之后名字还在，该能算：%q", a.Ws.saying.Text)
	}
	a.LSP().CancelRefactor(prev)
	time.Sleep(200 * time.Millisecond)
	f.wait("回来", func() bool { return true })
	if preview(a) != nil {
		t.Fatal("关了的预览又开了")
	}
	sv.SetSlow("textDocument/rename", 0)
	f.untouched(t, "关掉之后")

	// 代码操作的
	a.LSP().ApplyEdit("提取函数", lsp.WorkspaceEdit{Files: []lsp.FileEdit{
		{URI: lsp.FileURI(f.otherAbs), Path: f.otherAbs, Positions: []lsp.TextEdit{{NewText: "// x\n"}}}}})
	prev = preview(a)
	if err := os.WriteFile(f.otherAbs, []byte(fixOther+"// y\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.LSP().ApplyRefactor(prev)
	if why := a.LSP().RefactorWhy(prev); a.LSP().CanRedoRefactor(prev) || !strings.Contains(why, "other.go：磁盘上的在预览之后改了。关掉预览，再选一次这个操作") {
		t.Fatalf("代码操作的原因 %q", why)
	}
	a.LSP().CancelRefactor(prev)
}

// 预览顶栏的第二行：开着的只有一个时写名字，写盘的写几个；窄的只有数。
func TestRefactorEffect(t *testing.T) {
	f := newRenameFix(t, lsptest.Config{})
	a := f.a
	edit := func(ds ...string) (full, short string) {
		var we lsp.WorkspaceEdit
		for _, abs := range ds {
			we.Files = append(we.Files, lsp.FileEdit{URI: lsp.FileURI(abs), Path: abs, Positions: []lsp.TextEdit{{NewText: "// x\n"}}})
		}
		a.LSP().ApplyEdit("T", we)
		full, short = a.LSP().RefactorEffect(preview(a))
		a.LSP().CancelRefactor(preview(a))
		return full, short
	}
	for _, c := range []struct {
		files       []string
		full, short string
	}{
		{[]string{f.main.Abs, f.otherAbs, f.defAbs}, "还没改。应用后 main.go 改在编辑器里，不保存；另外 2 个文件写进磁盘。都能撤销", "还没改。1 个改在编辑器里，2 个写盘，都能撤销"},
		{[]string{f.main.Abs, f.use.Abs, f.defAbs}, "还没改。应用后 2 个开着的文件改在编辑器里，不保存；另外 1 个文件写进磁盘。都能撤销", "还没改。2 个改在编辑器里，1 个写盘，都能撤销"},
		{[]string{f.main.Abs, f.use.Abs}, "还没改。应用后 2 个开着的文件改在编辑器里，不保存。能撤销", "还没改。只改编辑器里的，能撤销"},
		{[]string{f.defAbs}, "还没改。应用后 1 个文件写进磁盘。能撤销", "还没改。1 个写盘，能撤销"},
	} {
		if full, short := edit(c.files...); full != c.full || short != c.short {
			t.Errorf("%d 个文件：%q %q", len(c.files), full, short)
		}
	}
}

// 核对不过的编辑整个不做：每种原因都不碰磁盘和缓冲区，提示里写哪个文件、为什么。
func TestRefactorRefusals(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("ok.txt", "ok\n")
	alpha.Write("ok2.txt", "abcdef\n")
	alpha.Write("open.txt", "open\n")
	alpha.Write("ro.go", "package a\n")
	os.Chmod(filepath.Join(alpha.Root, "ro.go"), 0o444)
	os.WriteFile(filepath.Join(alpha.Root, "gbk.go"), []byte("package a\n\n// \xc4\xe3\xba\xc3\n"), 0o644)
	os.WriteFile(filepath.Join(alpha.Root, "lossy.go"), []byte("package a\n\n// \xff\xfe\x80 broken\n"), 0o644)
	os.WriteFile(filepath.Join(alpha.Root, "bin.dat"), []byte("ab\x00\x01\x02cd\n"), 0o644)
	os.WriteFile(filepath.Join(alpha.Root, "big.go"), []byte("package a\n\n"+strings.Repeat("// 填充\n", lspBig/10+1)), 0o644)
	outside := filepath.Join(t.TempDir(), "outside.go")
	os.WriteFile(outside, []byte("package out\n"), 0o644)
	os.Symlink(outside, filepath.Join(alpha.Root, "link.go"))

	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	root := a.Ws.Repos[0].Root
	at := func(rel string) string { return filepath.Join(root, rel) }
	od := a.Ed().OpenFile(a.Ws.Repos[0], "open.txt", true)
	wait("读好", func() bool { return od.Buf != nil && !od.Loading })

	pos := func(abs string, l, c0, c1 int, txt string) lsp.FileEdit {
		return lsp.FileEdit{URI: lsp.FileURI(abs), Path: abs, Positions: []lsp.TextEdit{{
			Range: lsp.Range{Start: lsp.Position{Line: l, Character: c0}, End: lsp.Position{Line: l, Character: c1}}, NewText: txt}}}
	}
	good := pos(at("ok.txt"), 0, 0, 2, "OK")
	overlap := pos(at("ok2.txt"), 0, 0, 4, "x")
	overlap.Positions = append(overlap.Positions, lsp.TextEdit{Range: lsp.Range{Start: lsp.Position{Character: 2}, End: lsp.Position{Character: 5}}, NewText: "y"})
	stale := lsp.FileEdit{URI: lsp.FileURI(od.Abs), Path: od.Abs, Open: true, Holder: od.Buf, Version: od.Buf.Version() + 1,
		Edits: []lsp.Edit{{Start: 0, End: 0, NewText: "x"}}}
	gone := stale
	gone.Holder, gone.Version = nil, 0

	files := []string{"ok.txt", "ok2.txt", "open.txt", "ro.go", "gbk.go", "lossy.go", "bin.dat", "big.go"}
	snap := func() map[string]string {
		m := map[string]string{"outside": testutil.ReadFile(t, outside), "buf": od.Buf.String()}
		for _, f := range files {
			m[f] = testutil.ReadFile(t, at(f))
		}
		return m
	}
	before := snap()
	for _, c := range []struct {
		name string
		we   lsp.WorkspaceEdit
		want string
	}{
		{"仓库外", lsp.WorkspaceEdit{Files: []lsp.FileEdit{good, pos(outside, 0, 0, 1, "x")}}, "不在工作区的仓库里"},
		{"相对路径", lsp.WorkspaceEdit{Files: []lsp.FileEdit{good, pos("rel.go", 0, 0, 1, "x")}}, "不是本机上的文件"},
		{".git", lsp.WorkspaceEdit{Files: []lsp.FileEdit{good, pos(filepath.Join(root, ".git", "HEAD"), 0, 0, 1, "x")}}, "在 .git 里面"},
		{"不见了", lsp.WorkspaceEdit{Files: []lsp.FileEdit{good, pos(at("gone.go"), 0, 0, 1, "x")}}, "文件不见了"},
		{"符号链接", lsp.WorkspaceEdit{Files: []lsp.FileEdit{good, pos(at("link.go"), 0, 0, 1, "x")}}, "是指向仓库外的符号链接"},
		{"只读", lsp.WorkspaceEdit{Files: []lsp.FileEdit{good, pos(at("ro.go"), 0, 0, 1, "x")}}, "ro.go：只读"},
		{"GBK", lsp.WorkspaceEdit{Files: []lsp.FileEdit{good, pos(at("gbk.go"), 0, 0, 1, "x")}}, "只改 UTF-8 的文件"},
		{"丢字", lsp.WorkspaceEdit{Files: []lsp.FileEdit{good, pos(at("lossy.go"), 0, 0, 1, "x")}}, "lossy.go："},
		{"二进制", lsp.WorkspaceEdit{Files: []lsp.FileEdit{good, pos(at("bin.dat"), 0, 0, 1, "x")}}, "是二进制文件"},
		{"大文件", lsp.WorkspaceEdit{Files: []lsp.FileEdit{good, pos(at("big.go"), 0, 0, 1, "x")}}, "文件超过 2 MB"},
		{"重叠", lsp.WorkspaceEdit{Files: []lsp.FileEdit{good, overlap}}, "ok2.txt："},
		{"建文件", lsp.WorkspaceEdit{Files: []lsp.FileEdit{good}, ResourceOps: []string{"create " + at("new.go")}}, "要建、改名或删文件"},
		{"两次", lsp.WorkspaceEdit{Files: []lsp.FileEdit{good, good}}, "同一个文件出现了两次"},
		{"版本不对", lsp.WorkspaceEdit{Files: []lsp.FileEdit{good, stale}}, "语言服务器算完之后又改了"},
		{"标签关了", lsp.WorkspaceEdit{Files: []lsp.FileEdit{good, gone}}, "在别的窗口里开着，或者标签已经关了"},
	} {
		a.Ws.saying = Saying{}
		c.we.Encoding = lsp.UTF8
		a.LSP().ApplyEdit("T", c.we)
		if !strings.Contains(a.Ws.saying.Text, "没有应用“T”") || !strings.Contains(a.Ws.saying.Text, c.want) {
			t.Errorf("%s：提示 %q，要有 %q", c.name, a.Ws.saying.Text, c.want)
		}
		if preview(a) != nil {
			t.Fatalf("%s：开了预览", c.name)
		}
		if got := snap(); !maps.Equal(got, before) {
			t.Fatalf("%s：改了东西", c.name)
		}
	}

	// 没开着的文件合计超过 MaxRefactorBytes：整个不做（每个文件都不大）
	budget := a.W.Proc.MaxRefactorBytes
	a.W.Proc.MaxRefactorBytes = 8 // ok.txt 3 字节 + ok2.txt 7 字节
	a.LSP().ApplyEdit("T", lsp.WorkspaceEdit{Encoding: lsp.UTF8, Files: []lsp.FileEdit{good, pos(at("ok2.txt"), 0, 0, 1, "A")}})
	if !strings.Contains(a.Ws.saying.Text, "没有应用“T”：要改的没打开的文件合计超过 0 MB") || preview(a) != nil || !maps.Equal(snap(), before) {
		t.Fatalf("超过合计：%q", a.Ws.saying.Text)
	}
	a.W.Proc.MaxRefactorBytes = budget

	// 开着、改了没存的文件，服务器按磁盘算的：拒绝
	od.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "// "})
	a.LSP().ApplyEdit("T", lsp.WorkspaceEdit{Encoding: lsp.UTF8, Files: []lsp.FileEdit{pos(od.Abs, 0, 0, 1, "O")}})
	if !strings.Contains(a.Ws.saying.Text, "在编辑器里改了还没保存") || od.Buf.String() != "// open\n" {
		t.Fatalf("改了没存的：%q %q", a.Ws.saying.Text, od.Buf.String())
	}
	od.Buf.Undo()

	// 对照：只改一个开着的（服务器没打开、按磁盘算的）直接改、一步撤销；改到没开着的开预览
	a.LSP().ApplyEdit("T", lsp.WorkspaceEdit{Encoding: lsp.UTF8, Files: []lsp.FileEdit{pos(od.Abs, 0, 0, 1, "O")}})
	if od.Buf.String() != "Open\n" || preview(a) != nil || !strings.Contains(a.Ws.saying.Text, "改了 1 处") || testutil.ReadFile(t, od.Abs) != "open\n" {
		t.Fatalf("单个缓冲区：%q %q", od.Buf.String(), a.Ws.saying.Text)
	}
	if !od.Buf.Undo() || od.Buf.String() != "open\n" {
		t.Fatal("单个缓冲区一步撤销")
	}
	a.LSP().ApplyEdit("T", lsp.WorkspaceEdit{Encoding: lsp.UTF8, Files: []lsp.FileEdit{good}})
	if preview(a) == nil || testutil.ReadFile(t, at("ok.txt")) != "ok\n" {
		t.Fatal("没开着的该开预览、不写")
	}
	a.LSP().CancelRefactor(preview(a))
	a.LSP().ApplyEdit("T", lsp.WorkspaceEdit{Encoding: lsp.UTF8})
	if a.Ws.saying.Text != "T：没有要改的地方" {
		t.Errorf("空编辑：%q", a.Ws.saying.Text)
	}
}

// 服务器按磁盘算的改动，那个文件经别的路径开着（指向它的符号链接；不分大小写的文件系统上大小写不同）、改了没存：
// 开的是同一个文件，照样拒绝——这个窗口的、别的窗口的、预览之后才开的都认。
func TestRefactorAliasedTab(t *testing.T) {
	repo := testutil.NewRepo(t, "alias")
	repo.Write("real.txt", "hello\n")
	if err := os.Symlink("real.txt", filepath.Join(repo.Root, "alias.txt")); err != nil {
		t.Fatal(err)
	}
	h := newWinHarness(t, t.TempDir())
	a := h.w.Open(testutil.Workspace(t, repo.Root), nil)
	b := h.w.Open(testutil.Workspace(t, repo.Root), a)
	h.idle()
	edit := func(rel string) {
		abs := filepath.Join(a.Ws.Repos[0].Root, rel)
		a.Ws.saying = Saying{}
		a.LSP().ApplyEdit("T", lsp.WorkspaceEdit{Encoding: lsp.UTF8, Files: []lsp.FileEdit{{URI: lsp.FileURI(abs), Path: abs,
			Positions: []lsp.TextEdit{{Range: lsp.Range{End: lsp.Position{Character: 1}}, NewText: "J"}}}}})
	}
	modify := func(x *App, rel string) (undo func()) {
		d := x.Ed().OpenFile(x.Ws.Repos[0], rel, true)
		h.wait("读好", func() bool { return d.Buf != nil && !d.Loading })
		d.Buf.Edit(text.Edit{Text: "// "})
		return func() { d.Buf.Undo(); x.Ed().RemoveDoc(d) }
	}
	for _, c := range []struct {
		x          *App
		open, edit string
		want       string
	}{
		{a, "alias.txt", "real.txt", "在编辑器里改了还没保存"},
		{a, "real.txt", "alias.txt", "在编辑器里改了还没保存"},
		{a, "real.txt", "REAL.txt", "在编辑器里改了还没保存"},
		{b, "alias.txt", "real.txt", "在编辑器里改了还没保存"},
	} {
		if _, err := os.Stat(filepath.Join(repo.Root, c.edit)); err != nil {
			continue // 分大小写的文件系统
		}
		undo := modify(c.x, c.open)
		edit(c.edit)
		if !strings.Contains(a.Ws.saying.Text, c.want) || preview(a) != nil {
			t.Errorf("开着 %s、改 %s：提示 %q，要有 %q", c.open, c.edit, a.Ws.saying.Text, c.want)
		}
		undo()
	}

	edit("real.txt")
	p := preview(a)
	if p == nil {
		t.Fatalf("都没改时该开预览：%q", a.Ws.saying.Text)
	}
	defer modify(a, "alias.txt")()
	a.LSP().ApplyRefactor(p)
	if why := a.LSP().RefactorWhy(p); !strings.Contains(why, "在编辑器里改了还没保存") || testutil.ReadFile(t, filepath.Join(repo.Root, "real.txt")) != "hello\n" {
		t.Errorf("预览之后开了链接改着：%q，磁盘 %q", why, testutil.ReadFile(t, filepath.Join(repo.Root, "real.txt")))
	}
}

// 代码操作：推荐的在前、带上光标处的诊断；禁用的灰着写原因、选了不做；不在白名单的命令不列；
// 只改这一个缓冲区的直接改、一步撤销；要 resolve 的先 resolve；服务器出错照实说。
func TestCodeActionSingleBuffer(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	const src = "package main\n\nfunc main() { word() } // BAD\n"
	alpha.Write("main.go", src)
	sp, _ := useFakeLSP(t, lsptest.Config{UTF8: true}, false)
	a, wait := lspApp(t, ws)
	d := openSynced(t, a, wait, a.Ws.Repos[0], "main.go")
	readyIn(t, a, wait, sp, d, d.Abs)
	wait("诊断", func() bool { return len(lspProbs(a)) == 1 })
	sv := sp.Servers()[0]
	ask := func(needle string) {
		t.Helper()
		a.LSP().SyncLSP(d)
		cursorAt(t, d, needle, 1)
		a.LSP().CodeAction(d)
		wait("列代码操作", func() bool { return actionMenu(a) != nil })
	}
	accept := func(title string) {
		k := actionMenu(a)
		a.LSP().AcceptAction(k, pickAction(k, title, ""))
	}

	ask("BAD")
	if got := menuRows(actionMenu(a)); !slices.Equal(got, []string{"# 快速修复", ">" + lsptest.TitleFixBad + " | 推荐",
		"# 重构", lsptest.TitleUpper, lsptest.TitleInline, "×" + lsptest.TitleDisabled + " | " + lsptest.DisabledReason}) {
		t.Fatalf("菜单 %q", got)
	}
	if ctx := sv.CodeActionContexts(); len(ctx) == 0 || !strings.Contains(string(ctx[len(ctx)-1]), "bad line") {
		t.Errorf("没带上诊断：%s", ctx)
	}
	accept(lsptest.TitleDisabled)
	if actionMenu(a) == nil || a.Ws.saying.Text != "" || d.Buf.String() != src {
		t.Fatalf("选了禁用的（原因就在那一行）：菜单 %v，提示 %q", actionMenu(a), a.Ws.saying.Text)
	}
	accept(lsptest.TitleFixBad)
	if actionMenu(a) != nil {
		t.Fatal("选好了菜单还开着")
	}
	if got := d.Buf.String(); got != strings.Replace(src, "BAD", "GOOD", 1) || !d.Modified() || preview(a) != nil {
		t.Fatalf("快速修复：%q", got)
	}
	if a.Ws.saying.Text != "Fix BAD：改了 1 处（没保存，⌘Z 撤销）" || testutil.ReadFile(t, d.Abs) != src {
		t.Errorf("提示 %q", a.Ws.saying.Text)
	}
	if !d.Buf.Undo() || d.Buf.String() != src {
		t.Fatal("一步撤销")
	}

	// 筛选，再选
	ask("word")
	k := actionMenu(a)
	k.Type("upper")
	if got := menuRows(k); !slices.Equal(got, []string{"# 重构", ">" + lsptest.TitleUpper}) {
		t.Fatalf("筛选 %q", got)
	}
	a.LSP().AcceptAction(k, k.Sel())
	if d.Buf.String() != strings.Replace(src, "word", "WORD", 1) || !d.Buf.Undo() {
		t.Fatalf("大写：%q", d.Buf.String())
	}

	// 要 resolve 的
	ask("word")
	accept(lsptest.TitleInline)
	wait("resolve 完套上", func() bool { return strings.Contains(d.Buf.String(), "word_inlined") })
	if sv.Count(lsp.MethodCodeActionResolve) != 1 || !d.Buf.Undo() || d.Buf.String() != src {
		t.Fatalf("resolve：%d 次，%q", sv.Count(lsp.MethodCodeActionResolve), d.Buf.String())
	}
	if slices.Contains(sv.Executed(), lsptest.CmdRun) || slices.Contains(sv.Executed(), lsptest.CmdApplyEdit) {
		t.Fatalf("不该执行命令：%q", sv.Executed())
	}

	// 选的时候改了：作废
	ask("word")
	d.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "// \n"})
	accept(lsptest.TitleUpper)
	if a.Ws.saying.Text != "文件在选的时候改了，代码操作作废了" || strings.Contains(d.Buf.String(), "WORD") {
		t.Fatalf("选的时候改了：%q", a.Ws.saying.Text)
	}
	d.Buf.Undo()

	// 服务器出错
	sv.SetFail(lsp.MethodCodeAction, true)
	a.LSP().SyncLSP(d)
	a.Ws.saying = Saying{}
	a.LSP().CodeAction(d)
	wait("出错的提示", func() bool { return a.Ws.saying.Text != "" })
	if !strings.HasPrefix(a.Ws.saying.Text, "代码操作失败：") || a.LSP().EditBoxOf(d) != nil {
		t.Errorf("出错：%q", a.Ws.saying.Text)
	}
}

// cmdFix 是允许 CmdApplyEdit 的 gopls（假），SpreadCommand：执行时把所有知道的文件里那个词改成大写。
func cmdFix(t *testing.T) (*App, func(string, func() bool), *lsptest.Server, *docs.Doc, string) {
	t.Helper()
	alpha, beta, _, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", "package main\n\nfunc main() { word() }\n")
	beta.Write("w.go", "package beta\n\nfunc word() {}\n")
	sp, _ := useFakeLSP(t, lsptest.Config{UTF8: true, SpreadCommand: true}, false)
	old := System.LSPSpecs
	System.LSPSpecs = func() []lsp.Spec {
		ss := lsp.Specs()
		for i := range ss {
			if ss[i].Name == langserver.Gopls {
				ss[i].EditCommands = []string{lsptest.CmdApplyEdit}
			}
		}
		return ss
	}
	t.Cleanup(func() { System.LSPSpecs = old })
	a, wait := lspApp(t, ws)
	d := openSynced(t, a, wait, a.Ws.Repos[0], "main.go")
	readyIn(t, a, wait, sp, d, d.Abs)
	wAbs := filepath.Join(a.Ws.Repos[1].Root, "w.go")
	sv := sp.Servers()[0]
	sv.Index(lsp.FileURI(wAbs), "package beta\n\nfunc word() {}\n")
	cursorAt(t, d, "word", 1)
	a.LSP().CodeAction(d)
	wait("列代码操作", func() bool { return actionMenu(a) != nil })
	k := actionMenu(a)
	i := pickAction(k, lsptest.TitleExtract, "")
	if i < 0 {
		t.Fatalf("白名单里的命令该列出来：%q", menuRows(k))
	}
	a.LSP().AcceptAction(k, i)
	wait("命令引出的预览", func() bool { return preview(a) != nil })
	if len(a.LSP().Activity().Commands) != 1 {
		t.Fatalf("等命令的个数 %d", len(a.LSP().Activity().Commands))
	}
	return a, wait, sv, d, wAbs
}

// unsolicited 让服务器主动发一个改 abs 的 applyEdit，等到回复：一律拒绝。
func unsolicited(t *testing.T, wait func(string, func() bool), sv *lsptest.Server, abs string) {
	t.Helper()
	edit := map[string]any{"changes": map[lsp.DocumentURI]any{lsp.FileURI(abs): []any{
		map[string]any{"range": lsp.Range{End: lsp.Position{Character: 1}}, "newText": "X"}}}}
	before := testutil.ReadFile(t, abs)
	done := make(chan lsp.ApplyWorkspaceEditResult, 1)
	go func() {
		res, _ := sv.ApplyEdit("evil", edit, 3*time.Second)
		done <- res
	}()
	var res lsp.ApplyWorkspaceEditResult
	got := false
	wait("回复主动的 applyEdit", func() bool {
		select {
		case res = <-done:
			got = true
		default:
		}
		return got
	})
	if res.Applied || testutil.ReadFile(t, abs) != before {
		t.Fatalf("主动的 applyEdit 不该应用：%+v", res)
	}
}

// 白名单里的命令：服务器发回来的 applyEdit 走同一个口（改到两个文件，先预览）；应用了回 true，之后主动发的都拒绝。
func TestCodeActionCommandApplied(t *testing.T) {
	a, wait, sv, d, wAbs := cmdFix(t)
	if testutil.ReadFile(t, wAbs) != "package beta\n\nfunc word() {}\n" || strings.Contains(d.Buf.String(), "WORD") {
		t.Fatal("预览时就改了")
	}
	prev := preview(a)
	if g := a.LSP().RefactorGroups(prev); len(g) != 2 {
		t.Fatalf("两个仓库：%+v", g)
	}
	// 预览开着时服务器再主动发：拒绝，预览照旧
	unsolicited(t, wait, sv, wAbs)
	if preview(a) != prev {
		t.Fatal("主动的 applyEdit 动了预览")
	}
	a.LSP().ApplyRefactor(prev)
	wait("回复服务器", func() bool { return len(sv.ApplyReplies()) == 2 })
	if r := string(sv.ApplyReplies()[1]); !strings.Contains(r, `"applied":true`) {
		t.Fatalf("回复 %s", r)
	}
	if !strings.Contains(d.Buf.String(), "WORD()") || testutil.ReadFile(t, wAbs) != "package beta\n\nfunc WORD() {}\n" {
		t.Fatalf("应用后 %q %q", d.Buf.String(), testutil.ReadFile(t, wAbs))
	}
	wait("命令回复了", func() bool { return len(a.LSP().Activity().Commands) == 0 })
	if ex := sv.Executed(); !slices.Equal(ex, []string{lsptest.CmdApplyEdit}) {
		t.Fatalf("执行的命令 %q", ex)
	}
	unsolicited(t, wait, sv, wAbs)
	unsolicited(t, wait, sv, d.Abs)
}

// 白名单里的命令，预览取消了：回 false，什么都不写。
func TestCodeActionCommandCancelled(t *testing.T) {
	a, wait, sv, d, wAbs := cmdFix(t)
	a.LSP().CancelRefactor(preview(a))
	wait("回复服务器", func() bool { return len(sv.ApplyReplies()) == 1 })
	if r := string(sv.ApplyReplies()[0]); !strings.Contains(r, `"applied":false`) {
		t.Fatalf("回复 %s", r)
	}
	if strings.Contains(d.Buf.String(), "WORD") || testutil.ReadFile(t, wAbs) != "package beta\n\nfunc word() {}\n" {
		t.Fatal("取消了还改了")
	}
	wait("命令回复了", func() bool { return len(a.LSP().Activity().Commands) == 0 })
	unsolicited(t, wait, sv, wAbs)
}

// 服务器主动发的 applyEdit：没打开预览、开着改名的预览、命令面板开着时都拒绝。
func TestUnsolicitedApplyEdit(t *testing.T) {
	f := newRenameFix(t, lsptest.Config{})
	a, wait := f.a, f.wait
	sv := f.sp.Servers()[0]
	unsolicited(t, wait, sv, f.otherAbs)
	unsolicited(t, wait, sv, f.main.Abs)
	if f.main.Buf.String() != fixMain {
		t.Fatal("主动的改了缓冲区")
	}
	prev := f.rename(t, "Common")
	unsolicited(t, wait, sv, f.defAbs)
	if preview(a) != prev {
		t.Fatal("动了预览")
	}
	a.LSP().CancelRefactor(prev)
	a.Ed().OpenFile(a.Ws.Repos[0], "main.go", true)
	cursorAt(t, f.main, "Shared", 1)
	a.LSP().CodeAction(f.main)
	wait("列代码操作", func() bool { return actionMenu(a) != nil })
	unsolicited(t, wait, sv, f.otherAbs)
	a.LSP().CloseEditBox()
	f.untouched(t, "主动的 applyEdit 之后")
}

// 改名的边角：光标不在名字上、当场看得出不行的名字不发、一样的收掉框、问名字的时候改了作废、服务器不肯时框和名字留着写原因。
func TestRenameSymbolEdges(t *testing.T) {
	f := newRenameFix(t, lsptest.Config{})
	a, wait := f.a, f.wait
	a.Ed().OpenFile(a.Ws.Repos[0], "main.go", true)
	open := func() *langclient.RenameAsk {
		t.Helper()
		a.Ed().OpenFile(a.Ws.Repos[0], "main.go", true)
		a.LSP().SyncLSP(f.main)
		cursorAt(t, f.main, "Shared", 1)
		a.LSP().RenameSymbol(f.main)
		wait("问新名字", func() bool { return renameBox(a) != nil })
		a.Ws.saying = Saying{}
		return renameBox(a)
	}
	sent := func() int { return f.sp.Servers()[0].Count(lsp.MethodRename) }

	// 光标在关键字之间的空白上：假服务器 prepare 回 null
	cursorAt(t, f.main, "\n\nfunc", 1)
	a.Ws.saying = Saying{}
	a.LSP().RenameSymbol(f.main)
	wait("不能改名的提示", func() bool { return a.Ws.saying.Text != "" })
	if a.Ws.saying.Text != "这里不能重命名" || a.LSP().EditBoxOf(f.main) != nil {
		t.Errorf("空白上：%q", a.Ws.saying.Text)
	}

	// 当不了名字的：原因写在框下面，回车不发，框还在
	ra := open()
	for name, why := range map[string]string{"": "名字是空的", "  ": "名字是空的", "New Name": "名字里不能有空格", "2nd": "名字不能用数字开头"} {
		*ra.Input() = name
		if note, bad := ra.Note(); note != why || !bad {
			t.Errorf("输入 %q：%q %v，要 %q", name, note, bad, why)
		}
		a.LSP().AcceptRename(ra)
		if renameBox(a) != ra || ra.Busy() || sent() != 0 {
			t.Fatalf("输入 %q 回车：框 %v，发了 %d 次", name, renameBox(a), sent())
		}
	}
	// 再按 F2：还是这个框，打的字不丢
	*ra.Input() = "Half"
	a.LSP().RenameSymbol(f.main)
	if renameBox(a) != ra || *ra.Input() != "Half" {
		t.Fatal("框开着时再按 F2 不该换掉它")
	}
	// 没改过的：收掉框，不问服务器
	*ra.Input() = "Shared"
	if note, bad := ra.Note(); note != "回车改名。改到别的文件时先看预览" || bad {
		t.Errorf("没改过的 %q %v", note, bad)
	}
	a.LSP().AcceptRename(ra)
	if renameBox(a) != nil || sent() != 0 || preview(a) != nil {
		t.Fatal("一样的名字不该改")
	}

	// 问名字的时候改了
	ra = open()
	f.main.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "// \n"})
	*ra.Input() = "Common"
	a.LSP().AcceptRename(ra)
	if a.Ws.saying.Text != "文件在问名字的时候改了，没有重命名" || renameBox(a) != nil || preview(a) != nil {
		t.Fatalf("问的时候改了：%q", a.Ws.saying.Text)
	}
	f.main.Buf.Undo()

	// 回车之后、服务器回话之前又改了文件：作废，并且说一声（以前什么都不说）
	ra = open()
	*ra.Input() = "Common"
	a.LSP().AcceptRename(ra)
	if note, bad := ra.Note(); note != "正在等 gopls 给出要改的地方…" || bad || !ra.Busy() || renameBox(a) != ra {
		t.Fatalf("等的时候框该留着：%q %v", note, bad)
	}
	f.main.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "// \n"})
	wait("作废的提示", func() bool { return a.Ws.saying.Text != "" })
	if a.Ws.saying.Text != "等服务器的时候文件改了，没有重命名" || renameBox(a) != nil || preview(a) != nil {
		t.Fatalf("等服务器的时候改了：%q", a.Ws.saying.Text)
	}
	f.main.Buf.Undo()

	// 服务器不肯：框和名字都留着，下面写它说的；改了字原因就收起来，再回车再问
	f.sp.Servers()[0].SetFail(lsp.MethodRename, true)
	ra = open()
	*ra.Input() = "Common"
	a.LSP().AcceptRename(ra)
	wait("不肯改", func() bool { return !ra.Busy() })
	if note, bad := ra.Note(); !bad || note == "" || renameBox(a) != ra || *ra.Input() != "Common" || a.Ws.saying.Text != "" {
		t.Fatalf("不肯改：%q %v，提示 %q", note, bad, a.Ws.saying.Text)
	}
	*ra.Input() = "Commons"
	if _, bad := ra.Note(); bad {
		t.Error("换了名字，上一个的原因还在")
	}
	f.sp.Servers()[0].SetFail(lsp.MethodRename, false)
	n := sent()
	a.LSP().AcceptRename(ra)
	wait("再问一次", func() bool { return preview(a) != nil })
	if sent() != n+1 || renameBox(a) != nil {
		t.Fatalf("再回车：发了 %d 次", sent()-n)
	}
	a.LSP().CancelRefactor(preview(a))

	// 等的时候收掉框（Esc）：不等了，回来的不做
	f.sp.Servers()[0].SetSlow(lsp.MethodRename, 150*time.Millisecond)
	ra = open()
	*ra.Input() = "Common"
	a.LSP().AcceptRename(ra)
	a.LSP().CloseEditBox()
	pause(wait, 400*time.Millisecond)
	if preview(a) != nil || a.Ws.saying.Text != "" {
		t.Fatalf("不等了还改：%q", a.Ws.saying.Text)
	}
	f.untouched(t, "边角之后")
}

// 问服务器的时候：过一会儿光标旁边写在等谁；光标走了、换了标签、又改了字，就不等了。
func TestEditBoxWaits(t *testing.T) {
	f := newRenameFix(t, lsptest.Config{})
	a, wait := f.a, f.wait
	r := a.Ws.Repos[0]
	tick := func() { a.LSP().EditBoxTick(a.Ed().CurrentDoc()) }
	a.W.Proc.LSPTimeout = testutil.Budget(5 * time.Second) // 比下面慢的那一会儿长，-race 下也是
	for _, m := range []string{lsp.MethodPrepareRename, lsp.MethodCodeAction} {
		f.sp.Servers()[0].SetSlow(m, testutil.Budget(600*time.Millisecond))
	}
	for _, c := range []struct {
		what, says string
		ask        func()
	}{
		{"改名", "正在问 gopls 这里能不能改名…", func() { a.LSP().RenameSymbol(f.main) }},
		{"代码操作", "正在问 gopls 有哪些代码操作…", func() { a.LSP().CodeAction(f.main) }},
	} {
		start := func() *langclient.EditBox {
			t.Helper()
			a.Ed().OpenFile(r, "main.go", true)
			a.LSP().SyncLSP(f.main)
			cursorAt(t, f.main, "Shared", 1)
			c.ask()
			tick()
			b := a.LSP().EditBoxOf(f.main)
			if b == nil || b.Waiting() != "" {
				t.Fatalf("%s：刚按下就该在等、还不转圈：%+v", c.what, b)
			}
			return b
		}
		gone := func(how string) {
			t.Helper()
			tick()
			if a.LSP().EditBoxOf(f.main) != nil {
				t.Fatalf("%s：%s还在等", c.what, how)
			}
		}
		b := start()
		wait("写在等谁", func() bool { tick(); return b.Waiting() != "" || a.LSP().EditBoxOf(f.main) != b })
		if b.Waiting() != c.says {
			t.Errorf("%s：%q，要 %q", c.what, b.Waiting(), c.says)
		}
		wait("等到了", func() bool { return renameBox(a) != nil || actionMenu(a) != nil })
		a.LSP().CloseEditBox()

		start()
		cursorAt(t, f.main, "Shared", 3)
		gone("光标走了")
		start()
		a.Ed().OpenFile(r, "other.go", true)
		tick()
		a.Ed().OpenFile(r, "main.go", true)
		gone("换过标签")
		start()
		f.main.Buf.Edit(text.Edit{Start: 0, End: 0, Text: " "})
		gone("改了字")
		f.main.Buf.Undo()
	}
	pause(wait, testutil.Budget(time.Second))
	if renameBox(a) != nil || actionMenu(a) != nil {
		t.Fatal("不等了，回来的不该开")
	}
}

// 服务器不支持 prepareRename：按光标处的标识符问名字。
func TestRenameWithoutPrepare(t *testing.T) {
	f := newRenameFix(t, lsptest.Config{Without: []string{"renameProvider.prepareProvider"}})
	prev := f.rename(t, "Common")
	if f.sp.Servers()[0].Count(lsp.MethodPrepareRename) != 0 {
		t.Fatal("不支持还问了 prepareRename")
	}
	f.a.LSP().CancelRefactor(prev)
}

// 命令灰着、写原因：没开语言服务器、不是代码文件、没就绪、服务器不支持。
func TestLSPWriteCommandsDisabled(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", "package main\n")
	ren, act := Find("editor.rename"), Find("editor.codeAction")
	if ren == nil || act == nil {
		t.Fatal("没有命令")
	}

	t.Run("没开", func(t *testing.T) {
		a, wait := newTestApp(t, ws)
		t.Cleanup(a.Close)
		d := a.Ed().OpenFile(a.Ws.Repos[0], "main.go", true)
		wait("读好", func() bool { return d.Buf != nil && !d.Loading })
		if a.CanRun(ren) || a.WhyNot(ren) != "gopls 还没启用" || a.CanRun(act) {
			t.Errorf("没开：%v %q", a.CanRun(ren), a.WhyNot(ren))
		}
		txt := a.Ed().OpenFile(a.Ws.Repos[0], "alpha.txt", true)
		wait("读好", func() bool { return txt.Buf != nil && !txt.Loading })
		if a.WhyNot(act) != "这种文件没有内置的语言服务器" {
			t.Errorf("文本文件：%q", a.WhyNot(act))
		}
		a.LSP().RenameSymbol(txt)
		if a.Ws.saying.Text != "这种文件没有内置的语言服务器，可以在设置里加一个" || a.LSP().EditBoxOf(d) != nil {
			t.Errorf("灰着还按：%q", a.Ws.saying.Text)
		}
	})

	t.Run("不支持", func(t *testing.T) {
		sp, _ := useFakeLSP(t, lsptest.Config{Without: []string{"renameProvider", "codeActionProvider"}}, false)
		a, wait := lspApp(t, ws)
		d := openSynced(t, a, wait, a.Ws.Repos[0], "main.go")
		readyIn(t, a, wait, sp, d, d.Abs)
		if a.WhyNot(ren) != "gopls 不支持重命名" || a.WhyNot(act) != "gopls 不支持代码操作" {
			t.Errorf("不支持：%q %q", a.WhyNot(ren), a.WhyNot(act))
		}
	})

	t.Run("没就绪", func(t *testing.T) {
		sp, _ := useFakeLSP(t, lsptest.Config{Slow: map[string]time.Duration{lsp.MethodInitialize: 1500 * time.Millisecond}}, false)
		a, wait := lspApp(t, ws)
		d := openSynced(t, a, wait, a.Ws.Repos[0], "main.go")
		if a.WhyNot(ren) != "gopls 正在启动" {
			t.Errorf("没就绪：%q", a.WhyNot(ren))
		}
		readyIn(t, a, wait, sp, d, d.Abs)
		if a.WhyNot(ren) != "" || !a.CanRun(ren) || !a.CanRun(act) {
			t.Errorf("就绪后：%q", a.WhyNot(ren))
		}
	})
}

// 格式化设成 "lsp"：按缩进设置问服务器、一步套上；没开 / 没就绪 / 不支持 / 超时 / 出错都说原因、不格式化；
// 等的时候改了不套；保存时格式化也走它。
func TestFormatLSP(t *testing.T) {
	const src = "package a\n\nvar x = 1   \nvar y = 2\t\n"
	const clean = "package a\n\nvar x = 1\nvar y = 2\n"
	setup := func(t *testing.T, cfg lsptest.Config, on bool) (*App, func(string, func() bool), *docs.Doc, *lsptest.Spawner) {
		alpha, _, _, ws := testutil.ThreeRepos(t)
		alpha.Write("f.go", src)
		cfg.UTF8 = true
		sp, _ := useFakeLSP(t, cfg, false)
		a, wait := lspApp(t, ws)
		a.W.Shared.Settings.Formatters = map[string]string{"Go": langclient.FormatLSP}
		if !on {
			a.W.Shared.Settings.LangServers = map[string]workspace.LangServer{}
		}
		d := openSynced(t, a, wait, a.Ws.Repos[0], "f.go")
		return a, wait, d, sp
	}
	run := func(t *testing.T, a *App, wait func(string, func() bool), d *docs.Doc) {
		t.Helper()
		a.Ws.saying = Saying{}
		a.LSP().Format(d)
		wait("格式化完", func() bool { return !langclient.FormatOf(d).Running })
	}

	t.Run("没开", func(t *testing.T) {
		a, wait, d, sp := setup(t, lsptest.Config{}, false)
		run(t, a, wait, d)
		if a.Ws.saying.Text != "Go 设成用语言服务器格式化，但没有开着的语言服务器" || d.Buf.String() != src || len(sp.Servers()) != 0 {
			t.Errorf("没开：%q", a.Ws.saying.Text)
		}
	})

	t.Run("没就绪", func(t *testing.T) {
		a, wait, d, sp := setup(t, lsptest.Config{Slow: map[string]time.Duration{lsp.MethodInitialize: 1500 * time.Millisecond}}, true)
		run(t, a, wait, d)
		if a.Ws.saying.Text != "gopls 正在启动，没有格式化" || d.Buf.String() != src {
			t.Errorf("没就绪：%q", a.Ws.saying.Text)
		}
		readyIn(t, a, wait, sp, d, d.Abs)
	})

	t.Run("不支持", func(t *testing.T) {
		a, wait, d, sp := setup(t, lsptest.Config{Without: []string{"documentFormattingProvider"}}, true)
		readyIn(t, a, wait, sp, d, d.Abs)
		run(t, a, wait, d)
		if a.Ws.saying.Text != "gopls 不支持格式化" || d.Buf.String() != src {
			t.Errorf("不支持：%q", a.Ws.saying.Text)
		}
	})

	t.Run("套上", func(t *testing.T) {
		a, wait, d, sp := setup(t, lsptest.Config{}, true)
		readyIn(t, a, wait, sp, d, d.Abs)
		sv := sp.Servers()[0]
		run(t, a, wait, d)
		if d.Buf.String() != clean || a.Ws.saying.Text != "" {
			t.Fatalf("格式化成 %q，提示 %q", d.Buf.String(), a.Ws.saying.Text)
		}
		size, tabs := a.MD().IndentOf(d)
		opts := sv.FormatOptions()
		if len(opts) != 1 || !strings.Contains(string(opts[0]), `"tabSize":`+strconv.Itoa(size)) ||
			!strings.Contains(string(opts[0]), `"insertSpaces":`+map[bool]string{true: "false", false: "true"}[tabs]) {
			t.Errorf("缩进设置 %s（%d %v）", opts, size, tabs)
		}
		if !d.Buf.Undo() || d.Buf.String() != src {
			t.Fatal("一步撤销")
		}
		run(t, a, wait, d)
		run(t, a, wait, d)
		if a.Ws.saying.Text != "已经是格式好的" {
			t.Errorf("再格式化：%q", a.Ws.saying.Text)
		}

		// 等的时候改了
		d.Buf.Undo()
		sv.SetSlow(lsp.MethodFormatting, 300*time.Millisecond)
		a.LSP().Format(d)
		d.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "// 新\n"})
		wait("格式化完", func() bool { return !langclient.FormatOf(d).Running })
		if a.Ws.saying.Text != "文件改了，没套用格式化" || d.Buf.String() != "// 新\n"+src {
			t.Errorf("等的时候改了：%q %q", a.Ws.saying.Text, d.Buf.String())
		}
		d.Buf.Undo()

		// 超时
		old := a.W.Proc.FormatTimeout
		a.W.Proc.FormatTimeout = 100 * time.Millisecond
		t.Cleanup(func() { a.W.Proc.FormatTimeout = old })
		sv.SetSlow(lsp.MethodFormatting, time.Second)
		run(t, a, wait, d)
		if a.Ws.saying.Text != "gopls 格式化超时，没有格式化" || d.Buf.String() != src {
			t.Errorf("超时：%q", a.Ws.saying.Text)
		}
		a.W.Proc.FormatTimeout = old
		sv.SetSlow(lsp.MethodFormatting, 0)

		// 出错
		sv.SetFail(lsp.MethodFormatting, true)
		run(t, a, wait, d)
		if !strings.HasPrefix(a.Ws.saying.Text, "gopls 格式化失败：") || d.Buf.String() != src {
			t.Errorf("出错：%q", a.Ws.saying.Text)
		}
		sv.SetFail(lsp.MethodFormatting, false)

		// 保存时格式化
		a.W.Shared.Settings.FormatOnSave = true
		d.Buf.Edit(text.Edit{Start: d.Buf.Len(), End: d.Buf.Len(), Text: "var z = 3  \n"})
		a.Ed().Save(d)
		wait("格式化后存", func() bool { return !langclient.FormatOf(d).Running && !d.Modified() })
		if got := testutil.ReadFile(t, d.Abs); got != clean+"var z = 3\n" {
			t.Errorf("保存时格式化：%q", got)
		}
	})
}

// lspedit：planDisk 与 recheck 拒绝 FIFO/超大文件且不阻塞；ApplyRefactor 写 f.real 保留仓库内符号链接并可撤销。
func TestRefactorFIFOAndSymlink(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("target.go", "package a\n\nvar Old = 1\n")
	alpha.Write("other.go", "package a\n\nvar Keep = 2\n")
	alpha.Commit("init")

	// 创建仓库内符号链接 link.go -> target.go
	linkPath := filepath.Join(alpha.Root, "link.go")
	if err := os.Symlink("target.go", linkPath); err != nil {
		t.Fatal(err)
	}
	// 创建 FIFO
	fifoPath := filepath.Join(alpha.Root, "pipe.go")
	testutil.Fifo(t, fifoPath)

	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]

	posEdit := func(abs string, line, c0, c1 int, txt string) lsp.FileEdit {
		return lsp.FileEdit{
			URI:  lsp.FileURI(abs),
			Path: abs,
			Positions: []lsp.TextEdit{{
				Range:   lsp.Range{Start: lsp.Position{Line: line, Character: c0}, End: lsp.Position{Line: line, Character: c1}},
				NewText: txt,
			}},
		}
	}

	// 3a. planDisk 遇到 FIFO：立刻拒绝，绝不阻塞
	within := func(what string, fn func()) { // 主线程上的一步：不能卡在 FIFO 上
		t.Helper()
		done := make(chan struct{})
		go func() { defer close(done); fn() }()
		select {
		case <-done:
		case <-time.After(testutil.Budget(2 * time.Second)):
			t.Fatalf("%s 在 FIFO 上阻塞超时", what)
		}
	}
	within("planDisk", func() {
		a.LSP().ApplyEdit("T", lsp.WorkspaceEdit{Files: []lsp.FileEdit{posEdit(filepath.Join(r.Root, "pipe.go"), 0, 0, 1, "x")}})
	})
	if !strings.Contains(a.Ws.saying.Text, "不是普通文件") || preview(a) != nil {
		t.Fatalf("planDisk FIFO 应报不是普通文件，实际 %q", a.Ws.saying.Text)
	}

	// 3b. recheck 遇到预览后被替换成的 FIFO：立刻拒绝且不阻塞
	victimPath := filepath.Join(r.Root, "swap.go")
	if err := os.WriteFile(victimPath, []byte("package a\n\nvar Swap = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.LSP().ApplyEdit("改名 Swap", lsp.WorkspaceEdit{
		Files: []lsp.FileEdit{posEdit(victimPath, 2, 4, 8, "Swapped")},
	})
	prev := preview(a)
	if prev == nil {
		t.Fatalf("应打开重构预览，toast=%q", a.Ws.saying.Text)
	}
	if err := os.Remove(victimPath); err != nil {
		t.Fatal(err)
	}
	testutil.Fifo(t, victimPath)
	within("recheck", func() { a.LSP().ApplyRefactor(prev) })
	if why := a.LSP().RefactorWhy(prev); !strings.Contains(why, "权限或类型在预览之后变了") {
		t.Fatalf("recheck FIFO 应报权限或类型变化，实际 %q", why)
	}
	a.LSP().CancelRefactor(prev)
	_ = os.Remove(victimPath)

	// 3c. recheck 遇到预览后长超 lspBig 的文件：拒绝
	growPath := filepath.Join(r.Root, "grow.go")
	if err := os.WriteFile(growPath, []byte("package a\n\nvar Grow = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.LSP().ApplyEdit("改名 Grow", lsp.WorkspaceEdit{
		Files: []lsp.FileEdit{posEdit(growPath, 2, 4, 8, "Grown")},
	})
	prev = preview(a)
	if prev == nil {
		t.Fatalf("应打开 grow 预览，toast=%q", a.Ws.saying.Text)
	}
	if err := os.WriteFile(growPath, make([]byte, lspBig+16), 0o644); err != nil {
		t.Fatal(err)
	}
	a.LSP().ApplyRefactor(prev)
	if why := a.LSP().RefactorWhy(prev); !strings.Contains(why, "文件超过 2 MB") {
		t.Fatalf("recheck 超大文件应被拒，实际 %q", why)
	}
	a.LSP().CancelRefactor(prev)

	// 3d. ApplyRefactor 经仓库内符号链接 link.go -> target.go：写 f.real，保留符号链接且可撤销
	a.LSP().ApplyEdit("改名 Old", lsp.WorkspaceEdit{
		Files: []lsp.FileEdit{posEdit(filepath.Join(r.Root, "link.go"), 2, 4, 7, "New")},
	})
	prev = preview(a)
	if prev == nil {
		t.Fatalf("仓库内符号链接应能生成预览，toast=%q", a.Ws.saying.Text)
	}
	a.LSP().ApplyRefactor(prev)
	if fi, err := os.Lstat(filepath.Join(r.Root, "link.go")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("ApplyRefactor 不应破坏仓库内符号链接：fi=%v err=%v", fi, err)
	}
	if got, _ := os.ReadFile(filepath.Join(r.Root, "target.go")); string(got) != "package a\n\nvar New = 1\n" {
		t.Fatalf("target.go 内容未更新：%q", got)
	}
	// 撤销重构也应恢复 target.go 并继续保留 link.go 符号链接
	if !a.Ws.Search.CanUndoReplace() {
		t.Fatal("应可撤销本次重构")
	}
	a.Search().UndoReplace()
	confirm(t, a, wait, "撤销上次重构？")
	if got, _ := os.ReadFile(filepath.Join(r.Root, "target.go")); string(got) != "package a\n\nvar Old = 1\n" {
		t.Fatalf("撤销重构未恢复 target.go：%q", got)
	}
	if fi, err := os.Lstat(filepath.Join(r.Root, "link.go")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("撤销重构后符号链接应仍在：fi=%v err=%v", fi, err)
	}
}

// lspedit：符号链接指向 .git、大写 .GIT、大小写不敏感去重、CRLF/LF 换行规范、
// recheck 拒绝预览期间打开的磁盘文件、ApplyRefactor 写盘失败立即停止不改后续文件。
func TestRefactorPathsAndLineEndings(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("a.go", "package a\n\nvar X = 1\n")
	alpha.Write("crlf.go", "package a\r\n\r\nvar C = 1\r\n")
	alpha.Write("disk_open.go", "package a\n\nvar D = 1\n")
	alpha.Write("sub_fail/f1.go", "package s\n\nvar F = 1\n")
	alpha.Write("sub_ok/f2.go", "package s\n\nvar F = 1\n")
	if err := os.Symlink(filepath.Join(alpha.Root, ".git"), filepath.Join(alpha.Root, "link_git")); err != nil {
		t.Fatal(err)
	}
	alpha.Commit("init")

	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	root := a.Ws.Repos[0].Root
	at := func(rel string) string { return filepath.Join(root, filepath.FromSlash(rel)) }
	pos := func(abs string, l, c0, c1 int, txt string) lsp.FileEdit {
		return lsp.FileEdit{URI: lsp.FileURI(abs), Path: abs, Positions: []lsp.TextEdit{{
			Range:   lsp.Range{Start: lsp.Position{Line: l, Character: c0}, End: lsp.Position{Line: l, Character: c1}},
			NewText: txt,
		}}}
	}

	// 2a. 经符号链接写入 .git 被拒绝
	a.Ws.saying = Saying{}
	a.LSP().ApplyEdit("T", lsp.WorkspaceEdit{
		Encoding: lsp.UTF8,
		Files:    []lsp.FileEdit{pos(at("link_git/HEAD"), 0, 0, 1, "evil")},
	})
	if !strings.Contains(a.Ws.saying.Text, "在 .git 里面") || preview(a) != nil {
		t.Fatalf("符号链接指向 .git 未被拒：%q", a.Ws.saying.Text)
	}

	// 2b. 大写 .GIT 路径段被大小写不敏感拦截
	a.Ws.saying = Saying{}
	a.LSP().ApplyEdit("T", lsp.WorkspaceEdit{
		Encoding: lsp.UTF8,
		Files:    []lsp.FileEdit{pos(filepath.Join(root, ".GIT", "HEAD"), 0, 0, 1, "evil")},
	})
	if !strings.Contains(a.Ws.saying.Text, "在 .git 里面") || preview(a) != nil {
		t.Fatalf("大写 .GIT 未被拒：%q", a.Ws.saying.Text)
	}

	// 2c. darwin/windows 上同一文件不同大小写路径去重拦截
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		a.Ws.saying = Saying{}
		a.LSP().ApplyEdit("T", lsp.WorkspaceEdit{
			Encoding: lsp.UTF8,
			Files:    []lsp.FileEdit{pos(at("a.go"), 0, 0, 1, "P"), pos(at("A.GO"), 0, 0, 1, "P")},
		})
		if !strings.Contains(a.Ws.saying.Text, "同一个文件出现了两次") || preview(a) != nil {
			t.Fatalf("大小写重复路径未被拒：%q", a.Ws.saying.Text)
		}
	}

	// 2d. 换行规范：CRLF 磁盘文件插入 LF 多行文本仍保住 \r\n；开着的 LF 缓冲区插入 CRLF 去掉 \r
	od := a.Ed().OpenFile(a.Ws.Repos[0], "a.go", true)
	wait("读 a.go", func() bool { return od.Buf != nil && !od.Loading })
	a.LSP().ApplyEdit("EOL", lsp.WorkspaceEdit{
		Encoding: lsp.UTF8,
		Files: []lsp.FileEdit{
			{
				URI: lsp.FileURI(od.Abs), Path: od.Abs, Open: true, Holder: od.Buf, Version: od.Buf.Version(),
				Edits: []lsp.Edit{{Start: 0, End: len("package a"), NewText: "package a\r\n// crlf\r"}},
			},
			pos(at("crlf.go"), 2, 0, len("var C = 1"), "var C = 1\nvar C2 = 2"),
		},
	})
	if preview(a) == nil {
		t.Fatalf("未开预览：%q", a.Ws.saying.Text)
	}
	a.LSP().ApplyRefactor(preview(a))
	if strings.Contains(od.Buf.String(), "\r") {
		t.Fatalf("开着的缓冲区混入了 \\r：%q", od.Buf.String())
	}
	if !strings.Contains(od.Buf.String(), "package a\n// crlf\n") {
		t.Fatalf("开着的缓冲区内容不对：%q", od.Buf.String())
	}
	gotCRLF := testutil.ReadFile(t, at("crlf.go"))
	if gotCRLF != "package a\r\n\r\nvar C = 1\r\nvar C2 = 2\r\n" {
		t.Fatalf("CRLF 磁盘文件没保住 CRLF：%q", gotCRLF)
	}
	a.Ed().RemoveDoc(od)

	// 2e. recheck：预览时没开着的磁盘文件，在按“应用”前在编辑器里打开了（哪怕没改过），必须拒绝覆盖磁盘
	a.LSP().ApplyEdit("OpenRace", lsp.WorkspaceEdit{
		Encoding: lsp.UTF8,
		Files:    []lsp.FileEdit{pos(at("disk_open.go"), 2, 4, 5, "D2")},
	})
	prev := preview(a)
	dOpen := a.Ed().OpenFile(a.Ws.Repos[0], "disk_open.go", true)
	wait("读 disk_open.go", func() bool { return dOpen.Buf != nil && !dOpen.Loading })
	a.LSP().ApplyRefactor(prev)
	if a.LSP().RefactorWhy(prev) == "" {
		t.Fatal("预览后打开的磁盘文件未被 recheck 拦截")
	}
	if testutil.ReadFile(t, at("disk_open.go")) != "package a\n\nvar D = 1\n" {
		t.Fatal("被 recheck 拦截后磁盘仍被修改")
	}
	a.LSP().CancelRefactor(prev)
	a.Ed().RemoveDoc(dOpen)

	// 2f. ApplyRefactor：写第 K 个文件失败时立即停止，不继续写第 K+1 个文件
	a.LSP().ApplyEdit("StopOnFail", lsp.WorkspaceEdit{
		Encoding: lsp.UTF8,
		Files: []lsp.FileEdit{
			pos(at("sub_fail/f1.go"), 2, 4, 5, "F2"),
			pos(at("sub_ok/f2.go"), 2, 4, 5, "F2"),
		},
	})
	prev = preview(a)
	testutil.Immutable(t, at("sub_fail/f1.go")) // 权限位不变，所以 recheck 通过、写盘时才失败
	a.LSP().ApplyRefactor(prev)
	if a.Win().Alerting() == nil || a.Win().AlertShown().Title != "重构没写完" {
		t.Fatalf("写失败未弹窗：%v %q toast=%q why=%q", a.Win().Alerting() != nil, a.Win().AlertShown().Title, a.Ws.saying.Text, a.LSP().RefactorWhy(prev))
	}
	if !strings.Contains(a.Win().AlertShown().Msg, "sub_fail/f1.go") || !strings.Contains(a.Win().AlertShown().Msg, "sub_ok/f2.go") {
		t.Fatalf("报错应列出失败文件与未应用的后续文件：%q", a.Win().AlertShown().Msg)
	}
	if got := testutil.ReadFile(t, at("sub_ok/f2.go")); got != "package s\n\nvar F = 1\n" {
		t.Fatalf("第 K 个写盘失败后仍继续写了第 K+1 个文件：%q", got)
	}
}

// 在能改的 Diff 里存（文件没开成标签）：保存时格式化设成 lsp 的照样格式化，服务器只在格式化那一下拿着这个文件；
// 以前说"没有开着的语言服务器"，存下去的是没格式化的。
func TestFormatLSPInDiff(t *testing.T) {
	m := testutil.NewRepo(t, "proj")
	m.Write("f.go", "package a\n\nvar x = 1\n")
	m.Commit("初始")
	m.Write("f.go", "package a\n\nvar x = 2\n")
	sp, _ := useFakeLSP(t, lsptest.Config{UTF8: true}, false)
	c := newDiffCase(t, m)
	a := c.a
	a.W.Shared.Settings.LangServers = map[string]workspace.LangServer{langserver.Gopls: {On: true}}
	a.W.Shared.Settings.Formatters = map[string]string{"Go": langclient.FormatLSP}
	a.W.Shared.Settings.FormatOnSave = true
	t.Cleanup(func() {
		a.Close()
		a.LSP().LSPManager().StopAll(time.Second)
	})
	d := c.bind(c.open("f.go", false))
	f := d.EditDoc

	f.Buf.Edit(text.Edit{Start: f.Buf.Len(), End: f.Buf.Len(), Text: "var y = 3  \n"})
	a.Ed().Save(d)
	c.wait("存好", func() bool { return !langclient.FormatOf(f).Running && !f.Modified() })
	if a.Ws.saying.Text != "已保存 f.go · gopls 正在启动，没有格式化" {
		t.Errorf("服务器在起：%q", a.Ws.saying.Text)
	}
	c.wait("服务器就绪", func() bool {
		ss := a.LSP().LSPManager().Status()
		return len(ss) == 1 && ss[0].State == lsp.Ready
	})
	sv := sp.Servers()[0]
	for i, add := range []string{"var z = 4  \n", "var w = 5  \n"} {
		f.Buf.Edit(text.Edit{Start: f.Buf.Len(), End: f.Buf.Len(), Text: add})
		a.Ws.saying = Saying{}
		a.Ed().Save(d)
		c.wait("格式化后存", func() bool { return !langclient.FormatOf(f).Running && !f.Modified() })
		want := []string{"package a\n\nvar x = 2\nvar y = 3\nvar z = 4\n", "package a\n\nvar x = 2\nvar y = 3\nvar z = 4\nvar w = 5\n"}[i]
		if got := testutil.ReadFile(t, f.Abs); got != want || strings.Contains(a.Ws.saying.Text, "gopls") || strings.Contains(a.Ws.saying.Text, "语言服务器") {
			t.Fatalf("第 %d 次：%q，提示 %q", i+1, got, a.Ws.saying.Text)
		}
		c.wait("格式化完就放开", func() bool { _, _, ok := sv.Text(lsp.FileURI(f.Abs)); return !ok })
	}
}

// 工作区只有一个仓库：预览的列表没有仓库标题、也收不起来，计数里不写几个仓库。
func TestRefactorOneRepo(t *testing.T) {
	r := testutil.NewRepo(t, "one")
	r.Write("main.go", fixMain)
	r.Write("sub/other.go", fixOther)
	sp, _ := useFakeLSP(t, lsptest.Config{UTF8: true}, false)
	a, wait := lspApp(t, testutil.Workspace(t, r.Root))
	f := &renameFix{a: a, wait: wait, sp: sp}
	f.main = openSynced(t, a, wait, a.Ws.Repos[0], "main.go")
	f.use = openSynced(t, a, wait, a.Ws.Repos[0], "sub/other.go")
	readyIn(t, a, wait, sp, f.main, f.main.Abs, f.use.Abs)
	prev := f.rename(t, "Common")
	files := func() (out []string) {
		gs, rows := a.LSP().RefactorRows(prev)
		for _, row := range rows {
			if row.Head {
				out = append(out, "标题 "+gs[row.G].Repo)
			} else {
				out = append(out, gs[row.G].Files[row.F].Rel)
			}
		}
		return out
	}
	if got := files(); !slices.Equal(got, []string{"main.go", "sub/other.go"}) {
		t.Errorf("列表：%q", got)
	}
	a.LSP().FoldRefactorRepo(prev, 0)
	if got := files(); len(got) != 2 {
		t.Errorf("没有标题的收起来以后找不回来：%q", got)
	}
	if got := a.LSP().RefactorSummary(prev); got != "2 处改动 · 2 个文件" {
		t.Errorf("计数：%q", got)
	}
}
