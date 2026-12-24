package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// refactorPreview 开着一个重构预览：三个仓库（alpha 的 main.go 开着，beta/use.go、gamma/def.go 没开），假 gopls 把
// Shared 改名成 Common。改名直接走 app，不经过命令面板（按 F2 的见 TestRefactorPreviewUI）。返回 main.go、预览和三个文件的路径。
func refactorPreview(t *testing.T) (a *app.App, tt *uitest.Tester, wait func(string, func() bool), d, prev *docs.Doc, paths []string) {
	t.Helper()
	sp := lsptest.NewSpawner(lsptest.Config{})
	env := lsptest.Env(t, langserver.Gopls)
	keep := app.System.LSPOptions
	app.System.LSPOptions = func() lsp.Options {
		return lsp.Options{Spawner: sp, Env: env, Debounce: -1, StopTimeout: 200 * time.Millisecond, InitTimeout: 2 * time.Second}
	}
	t.Cleanup(func() { app.System.LSPOptions = keep })
	alpha, beta, gamma, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", refMain)
	beta.Write("use.go", refUse)
	gamma.Write("def.go", refDef)
	a, tt, wait = newUI(t, ws, "")
	for _, r := range uitest.Repos(a) {
		a.Repos().RefreshRepo(r, app.WhyManual)
	}
	wait("三个仓库的状态", uitest.AllLoaded(a))
	d = a.Ed().OpenFile(uitest.Repos(a)[0], "main.go", true)
	wait("读好", func() bool { return uitest.Ready(d) })
	uitest.Settings(a).LangServers = map[string]workspace.LangServer{langserver.Gopls: {On: true}}
	a.Prefs().SettingsChanged()
	t.Cleanup(func() { a.LSP().LSPManager().StopAll(time.Second) })
	paths = []string{filepath.Join(alpha.Root, "main.go"), filepath.Join(beta.Root, "use.go"), filepath.Join(gamma.Root, "def.go")}
	wait("main.go 交给了 gopls", func() bool {
		a.LSP().SyncLSP(d)
		if len(sp.Live()) == 0 {
			return false
		}
		_, _, ok := sp.Live()[0].Text(lsp.FileURI(paths[0]))
		return ok && a.LSP().RenameSymbolWhy(d) == ""
	})
	sp.Live()[0].Index(lsp.FileURI(paths[1]), refUse)
	sp.Live()[0].Index(lsp.FileURI(paths[2]), refDef)
	at := strings.Index(refMain, "Shared()") + 2
	uitest.Select(d, at, at)
	a.LSP().RenameSymbol(d)
	wait("问新名字", func() bool { return uitest.RenameBox(a) != nil })
	*uitest.RenameBox(a).Input() = "Common"
	a.LSP().AcceptRename(uitest.RenameBox(a))
	wait("预览标签", func() bool {
		prev = a.Ed().CurrentDoc()
		return prev != nil && uitest.Kind(prev) == docs.RefactorPreview && uitest.DiffModel(prev) != nil
	})
	tt.Frame()
	return a, tt, wait, d, prev, paths
}

// 文件列表：开预览时键盘在列表上，↓ 换到下一个文件（标题行跳过）、回车把键盘给 diff；← → 收起 / 展开选中的文件的仓库，
// 点仓库标题也是；开着的文件之后又改了，顶栏换成“不能应用”和原因，列表里那一行标着，“应用”灰掉、点了也不写；点“重新算一遍”
// 按现在的文件换掉预览，能应用了。
func TestRefactorKeys(t *testing.T) {
	a, tt, wait, d, prev, paths := refactorPreview(t)
	sel := func() string { return uitest.RefactorShown(a.LSP().RefactorGroups(prev)) }
	if !tt.Focused("要改的文件") || sel() != "alpha/main.go" {
		t.Fatalf("开预览时键盘该在列表上：%v，选中 %q", tt.Focused("要改的文件"), sel())
	}
	for _, want := range []string{"beta/use.go", "gamma/def.go"} {
		tt.Key(0, wui.KeyDown)
		if sel() != want {
			t.Fatalf("↓ 该换到 %s，是 %q", want, sel())
		}
	}
	folded := func() (out []string) {
		for i, g := range a.LSP().RefactorGroups(prev) {
			if uitest.RefactorFolded(g) {
				out = append(out, []string{"alpha", "beta", "gamma"}[i])
			}
		}
		return out
	}
	tt.Key(0, wui.KeyLeft)
	if got := folded(); !slices.Equal(got, []string{"gamma"}) || shows(tt, "gamma/def.go，2 处改动，写盘") {
		t.Fatalf("← 该收起 gamma：%q", got)
	}
	tt.Key(0, wui.KeyRight)
	if got := folded(); len(got) != 0 || !shows(tt, "gamma/def.go，2 处改动，写盘") {
		t.Fatalf("→ 该展开 gamma：%q", got)
	}
	tt.Key(0, wui.KeyEnter)
	if !edViewOf(prev).diff.Focused() {
		t.Fatal("回车该把键盘给 diff")
	}

	head := "beta（仓库），1 处改动"
	mustClickRow(t, tt, head)
	if got := folded(); !slices.Equal(got, []string{"beta"}) || shows(tt, "beta/use.go，1 处改动，写盘") {
		t.Fatalf("点标题只该收起 beta：%q", got)
	}
	row, ok := tt.Visible(head)
	if !ok {
		t.Fatalf("预览里没有 %q", head)
	}
	tt.ClickAt(row.X+12, row.Y+row.H/2) // 箭头（文件树里也有一个叫“展开 beta”的，不按名字点）
	if got := folded(); len(got) != 0 {
		t.Fatalf("点箭头该展开：%q", got)
	}

	uitest.Buf(d).Edit(text.Edit{Start: 0, End: 0, Text: "// x\n"})
	tt.Frame()
	stale := "alpha/main.go，2 处改动，编辑器里，不保存，在预览之后改了"
	if !shows(tt, "不能应用") || !shows(tt, "alpha/main.go：在预览之后改了") || !shows(tt, stale) {
		t.Fatalf("没写不能应用：%q", tt.Texts())
	}
	mustClickRow(t, tt, "alpha（仓库），2 处改动，1 个文件在预览之后变了") // 收起了：标题上也标着
	if shows(tt, stale) {
		t.Fatal("alpha 没收起")
	}
	mustClickRow(t, tt, "alpha（仓库），2 处改动，1 个文件在预览之后变了")
	mustClick(t, tt, "应用改动")
	if a.Ed().CurrentDoc() != prev || testutil.ReadFile(t, paths[1]) != refUse {
		t.Fatal("不能应用时点“应用”不该做什么")
	}
	mustClick(t, tt, "重新算一遍")
	wait("重新算过", func() bool { tt.Frame(); return a.LSP().RefactorWhy(prev) == "" })
	if shows(tt, "不能应用") || shows(tt, "重新算一遍") || shows(tt, stale) || a.Ed().CurrentDoc() != prev {
		t.Fatalf("重新算过之后该和刚开的一样：%q", tt.Texts())
	}
	mustClick(t, tt, "应用改动")
	if got := testutil.ReadFile(t, paths[1]); !strings.Contains(got, "Common") || !strings.HasPrefix(uitest.Text(d), "// x\n") || !strings.Contains(uitest.Text(d), "Common()") {
		t.Fatalf("应用之后 %q %q", got, uitest.Text(d))
	}
}

// 改到很多文件时，列表一开始就滚到从哪开始的那个文件（按路径排在很后面）。
func TestRefactorLongList(t *testing.T) {
	a, tt, wait, _, paths, _ := refactorUI(t)
	dir := filepath.Dir(paths[0])
	var we lsp.WorkspaceEdit
	add := func(abs string) {
		we.Files = append(we.Files, lsp.FileEdit{URI: lsp.FileURI(abs), Path: abs, Positions: []lsp.TextEdit{{NewText: "// x\n"}}})
	}
	for i := range 60 {
		abs := filepath.Join(dir, fmt.Sprintf("a%02d.go", i))
		if err := os.WriteFile(abs, []byte("package alpha\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		add(abs)
	}
	add(paths[0])
	a.LSP().ApplyEdit("T", we)
	wait("预览", func() bool {
		tt.Frame()
		return uitest.Kind(a.Ed().CurrentDoc()) == docs.RefactorPreview && uitest.DiffModel(a.Ed().CurrentDoc()) != nil
	})
	tt.Frame()
	if got := uitest.RefactorShown(a.LSP().RefactorGroups(a.Ed().CurrentDoc())); got != "alpha/main.go" {
		t.Fatalf("先看的是 %q", got)
	}
	if !shows(tt, "alpha/main.go，1 处改动，编辑器里，不保存") || shows(tt, "alpha/a00.go，1 处改动，写盘") {
		t.Fatalf("列表没滚到 main.go：%q", tt.Texts())
	}
}

// 窄窗口里的预览：按钮挪到字下面，“取消”“应用改动”和计数都在窗口里、互不重叠；上面那一条只有两行字，说明换成只有数的短句；
// 最窄时文件行只画标签图标，文件名还在列表里。
func TestRefactorNarrow(t *testing.T) {
	_, tt, _, _, _, _ := refactorPreview(t)
	full, short := "还没改。应用后 main.go 改在编辑器里，不保存；另外 2 个文件写进磁盘。都能撤销", "还没改。1 个改在编辑器里，2 个写盘，都能撤销"
	tt.SetSize(1700, 900)
	tt.Frame()
	tt.Frame()
	if !shows(tt, full) {
		t.Fatalf("宽的时候该写整句：%q", tt.Texts())
	}
	for _, sz := range [][2]int{{1000, 700}, {760, 620}} {
		tt.SetSize(sz[0], sz[1])
		tt.Frame()
		tt.Frame()
		w, h := float32(sz[0]), float32(sz[1])
		var boxes []wui.Rect
		for _, s := range []string{"取消", "应用改动", "5 处改动 · 3 个文件 · 3 个仓库"} {
			r, ok := tt.Find(s)
			if !ok || r.W <= 0 || r.X < 0 || r.Y < 0 || r.X+r.W > w+0.5 || r.Y+r.H > h+0.5 {
				t.Fatalf("%v 宽时 %q 的框 %+v（%v）跑出窗口或没画", sz, s, r, ok)
			}
			boxes = append(boxes, r)
		}
		for i := range boxes {
			for j := i + 1; j < len(boxes); j++ {
				p, q := boxes[i], boxes[j]
				if p.X < q.X+q.W && q.X < p.X+p.W && p.Y < q.Y+q.H && q.Y < p.Y+p.H {
					t.Fatalf("%v 宽时 %+v 和 %+v 重叠", sz, p, q)
				}
			}
		}
		title, _ := tt.Find("重命名 Shared → Common")
		line, ok := tt.Find(short)
		if !ok || line.H > 20 || line.Y < title.Y+title.H-1 || boxes[2].Y+boxes[2].H > line.Y+1 {
			t.Fatalf("%v 宽时该是两行字：标题 %+v，计数 %+v，说明 %+v（%v）", sz, title, boxes[2], line, ok)
		}
		if !shows(tt, "def.go") {
			t.Fatalf("%v 宽时列表里没有 def.go", sz)
		}
	}
}

const (
	refMain = "package alpha\n\nfunc Shared() {}\n\nfunc use() { Shared() }\n\nvar x = BAD\n"
	refUse  = "package beta\n\nvar _ = Shared\n"
	refDef  = "package gamma\n\n// Shared\nfunc Shared() {}\n"
)

// refactorUI：三个仓库（alpha 的 main.go 开在 ged 里、键盘在它上面；beta/use.go、gamma/def.go 没开，假 gopls 认得它们），
// gopls 就绪。
func refactorUI(t *testing.T) (*app.App, *uitest.Tester, func(string, func() bool), *docs.Doc, []string, *lsptest.Server) {
	t.Helper()
	return refactorUICfg(t, lsptest.Config{})
}

// refactorUICfg 是 refactorUI，假 gopls 按 cfg 跑（slow：每个请求晚一会儿回）。
func refactorUICfg(t *testing.T, cfg lsptest.Config) (*app.App, *uitest.Tester, func(string, func() bool), *docs.Doc, []string, *lsptest.Server) {
	t.Helper()
	sp := uiFakeLSP(t, cfg, langserver.Gopls)
	alpha, beta, gamma, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", refMain)
	beta.Write("use.go", refUse)
	gamma.Write("def.go", refDef)
	a, tt, wait := newUI(t, ws, "")
	lspLoaded(a, wait)
	d := a.Ed().OpenFile(uitest.Repos(a)[0], "main.go", true)
	wait("ged 的编辑器", func() bool { tt.Frame(); return uitest.Ready(d) && d.UsingEd() && edViewOf(d).ed.Bounds().H > 0 })
	lspOn(t, a, langserver.Gopls)
	ready := lspStatusLabel(langclient.LSPServerInfo{Name: langserver.Gopls, State: lsp.Ready})
	wait("gopls 就绪", func() bool { tt.Frame(); return shows(tt, ready) })
	sv := sp.Live()[0]
	paths := []string{filepath.Join(alpha.Root, "main.go"), filepath.Join(beta.Root, "use.go"), filepath.Join(gamma.Root, "def.go")}
	sv.Index(lsp.FileURI(paths[1]), refUse)
	sv.Index(lsp.FileURI(paths[2]), refDef)
	wait("main.go 交给了 gopls", func() bool {
		tt.Frame()
		_, _, ok := sv.Text(lsp.FileURI(paths[0]))
		return ok
	})
	a.Win().RequestFocus(app.FocusEditor)
	wait("键盘给编辑器", func() bool { tt.Frame(); return edViewOf(d).ed.Focused() })
	return a, tt, wait, d, paths, sv
}

// 按 F2 改名改到三个仓库：面板换成问新名字（带着旧名字），回车开预览标签：涉及的仓库都列出来、点文件换 diff，按“应用”之前
// 磁盘不动；“应用”后开着的改编辑器（不保存），没开的写盘。另一次改名用“取消”关掉，什么都不写。
func TestRefactorPreviewUI(t *testing.T) {
	a, tt, wait, d, paths, sv := refactorUI(t)
	at := strings.Index(refMain, "Shared()") + 2
	uitest.Select(d, at, at)
	tt.Frame()
	tt.Key(0, wui.KeyF2)
	tt.Frame()
	wait("问新名字", func() bool {
		tt.Frame()
		return uitest.RenameBox(a) != nil
	})
	wait("键盘在框里", func() bool { tt.Frame(); return tt.Focused("新名字") })
	tt.Key(wui.Cmd, wui.KeyA)
	tt.Type("Common")
	tt.Frame()
	mustText(t, tt, "回车改名。改到别的文件时先看预览")
	tt.Key(0, wui.KeyEnter)
	wait("预览标签", func() bool {
		tt.Frame()
		return a.Ed().CurrentDoc() != nil && uitest.Kind(a.Ed().CurrentDoc()) == docs.RefactorPreview
	})
	prev := a.Ed().CurrentDoc()
	for _, s := range []string{"alpha", "beta", "gamma", "main.go", "use.go", "def.go", "5 处改动 · 3 个文件 · 3 个仓库", "还没改。应用后 main.go 改在编辑器里，不保存；另外 2 个文件写进磁盘。都能撤销", "应用改动", "取消"} {
		wait("预览上有 "+s, func() bool { tt.Frame(); return shows(tt, s) })
	}
	sel := func() string { return uitest.RefactorShown(a.LSP().RefactorGroups(prev)) }
	wait("第一个文件的 diff", func() bool { tt.Frame(); return uitest.DiffModel(prev) != nil && shows(tt, "现在 ↔ 重构后") })
	if sel() != "alpha/main.go" || !shows(tt, "第 1 / 2 处改动") {
		t.Errorf("一开始该是 alpha/main.go 的 diff：%q", sel())
	}
	accessCheck(t, tt, "重构预览")
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("没登记的读：%q", u)
	}
	mustClick(t, tt, "gamma/def.go，2 处改动，写盘")
	wait("换成 def.go 的 diff", func() bool { tt.Frame(); return sel() == "gamma/def.go" && shows(tt, "第 1 / 1 处改动") })
	if got := uitest.DiffNew(prev).String(); got != strings.ReplaceAll(refDef, "Shared", "Common") {
		t.Errorf("def.go 重构后的一边：%q", got)
	}
	if testutil.ReadFile(t, paths[1]) != refUse || testutil.ReadFile(t, paths[2]) != refDef || uitest.Text(d) != refMain {
		t.Fatal("按“应用”之前就改了")
	}
	mustClick(t, tt, "应用改动")
	wait("应用了", func() bool { tt.Frame(); return a.Ed().CurrentDoc() != prev })
	if !strings.Contains(testutil.ReadFile(t, paths[1]), "var _ = Common") || !strings.Contains(testutil.ReadFile(t, paths[2]), "func Common() {}") {
		t.Fatal("没开的文件没写盘")
	}
	if !strings.Contains(uitest.Text(d), "func Common() {}") || !d.Modified() || testutil.ReadFile(t, paths[0]) != refMain {
		t.Fatalf("开着的该只改编辑器、不保存：%q", uitest.Text(d))
	}

	// 再改一次，用“取消”关掉：什么都不写
	sv.Index(lsp.FileURI(paths[1]), testutil.ReadFile(t, paths[1]))
	sv.Index(lsp.FileURI(paths[2]), testutil.ReadFile(t, paths[2]))
	a.Win().RequestFocus(app.FocusEditor)
	wait("键盘回到编辑器", func() bool { tt.Frame(); return a.Ed().CurrentDoc() == d && edViewOf(d).ed.Focused() })
	at = strings.Index(uitest.Text(d), "Common()") + 2
	uitest.Select(d, at, at)
	tt.Frame()
	tt.Key(0, wui.KeyF2)
	wait("问新名字", func() bool {
		tt.Frame()
		return uitest.RenameBox(a) != nil
	})
	tt.Key(wui.Cmd, wui.KeyA)
	tt.Type("Other")
	tt.Key(0, wui.KeyEnter)
	wait("预览标签", func() bool {
		tt.Frame()
		return a.Ed().CurrentDoc() != nil && uitest.Kind(a.Ed().CurrentDoc()) == docs.RefactorPreview
	})
	prev, buf, use, def := a.Ed().CurrentDoc(), uitest.Text(d), testutil.ReadFile(t, paths[1]), testutil.ReadFile(t, paths[2])
	wait("取消按钮", func() bool { tt.Frame(); return shows(tt, "取消") })
	mustClick(t, tt, "取消")
	wait("关掉预览", func() bool { tt.Frame(); return a.Ed().CurrentDoc() != prev })
	if uitest.Text(d) != buf || testutil.ReadFile(t, paths[1]) != use || testutil.ReadFile(t, paths[2]) != def {
		t.Fatal("取消了还改")
	}
}

// ⌘. 开代码操作：推荐的快速修复在最前，禁用的灰着写原因；回车执行推荐的，只改这一个开着的文件，直接改（不开预览）、不保存。
func TestCodeActionUI(t *testing.T) {
	a, tt, wait, d, paths, _ := refactorUI(t)
	at := strings.Index(refMain, "BAD") + 1
	uitest.Select(d, at, at)
	wait("BAD 的诊断", func() bool {
		tt.Frame()
		list, _, _ := a.Probs().ProblemList()
		for _, q := range list {
			if uitest.ProblemSource(q) == langserver.Gopls {
				return true
			}
		}
		return false
	})
	tt.Key(wui.Cmd, wui.KeyPeriod)
	wait("代码操作列表", func() bool {
		tt.Frame()
		return uitest.ActionMenu(a) != nil
	})
	if !edViewOf(d).ed.Focused() {
		t.Error("菜单开着时键盘该还在编辑器里")
	}
	for _, s := range []string{"快速修复", lsptest.TitleFixBad, "推荐", "重构", lsptest.TitleUpper, lsptest.TitleDisabled, lsptest.DisabledReason,
		lsptest.TitleFixBad + "，推荐", lsptest.TitleDisabled + "，不能用：" + lsptest.DisabledReason} {
		wait("菜单上有 "+s, func() bool { tt.Frame(); return shows(tt, s) })
	}
	if shows(tt, lsptest.TitleRunTool) || shows(tt, lsptest.TitleExtract) {
		t.Error("不在白名单的命令不该列出来")
	}
	tt.Key(0, wui.KeyEnter)
	wait("改了", func() bool {
		tt.Frame()
		return uitest.ActionMenu(a) == nil && strings.Contains(uitest.Text(d), "var x = GOOD")
	})
	if a.Ed().CurrentDoc() != d || !d.Modified() || testutil.ReadFile(t, paths[0]) != refMain || !toastLike(a, tt, lsptest.TitleFixBad+"：改了 1 处") {
		t.Fatalf("单个开着的文件该直接改、不保存：当前 %v，提示 %q", uitest.Title(a.Ed().CurrentDoc()), uitest.Toast(a))
	}
}

// 悬停在诊断上：提示里有“快速修复…”，点了问的是那个诊断的位置，光标在别处也一样；没有语言服务器能问时没有这个按钮。
func TestHoverQuickFix(t *testing.T) {
	a, tt, wait, d, _, _ := refactorUI(t)
	at := strings.Index(refMain, "BAD") + 1
	uitest.Select(d, 0, 0)
	hover := func() {
		tt.Frame()
		edHover(a.W.Settings(), a.LSP(), d, at)
		tt.Frame()
	}
	wait("提示里有快速修复", func() bool { hover(); return shows(tt, "快速修复…") })
	mustClick(t, tt, "快速修复…")
	wait("代码操作列表", func() bool {
		tt.Frame()
		return uitest.ActionMenu(a) != nil
	})
	mustText(t, tt, lsptest.TitleFixBad)
	if shows(tt, "快速修复…") {
		t.Error("列表开了，提示还在")
	}
	tt.Key(0, wui.KeyEnter)
	wait("改了", func() bool { tt.Frame(); return strings.Contains(uitest.Text(d), "var x = GOOD") })
}

// toastLike 是提示（还在 a.Toast 里，或已经画出来了）以 prefix 开头。
func toastLike(a *app.App, tt *uitest.Tester, prefix string) bool {
	if strings.HasPrefix(uitest.Toast(a), prefix) {
		return true
	}
	for _, s := range tt.Texts() {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

// F2 的框：就在名字下面，不盖住它，字和编辑器一样，旧名字选着（打字就换掉）；名字不行的当场说，回车不发；没改过的收掉框，
// 键盘回到编辑器；服务器不肯时框和名字都留着，原因写在下面；点到别处就收掉。
func TestRenameBoxUI(t *testing.T) {
	a, tt, wait, d, _, sv := refactorUI(t)
	at := strings.Index(refMain, "Shared()") + 2
	open := func() {
		t.Helper()
		edViewOf(d).ed.Focus()
		uitest.Select(d, at, at)
		tt.Frame()
		tt.Key(0, wui.KeyF2)
		wait("问新名字", func() bool { tt.Frame(); return uitest.RenameBox(a) != nil && tt.Focused("新名字") })
	}
	text := func() string { return *uitest.RenameBox(a).Input() }
	inEditor := func() bool { tt.Frame(); return uitest.RenameBox(a) == nil && edViewOf(d).ed.Focused() }
	open()
	pos := uitest.Buf(d).Pos(at - 2)
	name, ok := edViewOf(d).ed.CharBox(pos.Line, pos.Col)
	org := edViewOf(d).ed.Bounds()
	name.X, name.Y = name.X+org.X, name.Y+org.Y
	card, field := cardRect(t, tt, "重命名 Shared"), cardRect(t, tt, "新名字")
	if !ok || card.Y < name.Y+name.H || card.Y > name.Y+name.H+8 {
		t.Errorf("框该贴在名字下面：名字 %v，框 %v", name, card)
	}
	if x := field.X + fieldPadX; x < name.X-3 || x > name.X+3 {
		t.Errorf("框里的字从 %v 开始，名字在 %v", x, name.X)
	}
	mustText(t, tt, "回车改名。改到别的文件时先看预览")
	tt.Key(0, wui.KeyEnter)
	wait("没改过的收掉，键盘回来", inEditor)

	open()
	tt.Type("N") // 旧名字选着：换成 N
	wait("打字换掉旧名字", func() bool { tt.Frame(); return text() == "N" })
	tt.Key(0, wui.KeyBackspace)
	for _, c := range []struct{ add, why string }{{"", "名字是空的"}, {"1", "名字不能用数字开头"}, {" x", "名字里不能有空格"}} {
		if c.add != "" {
			tt.Type(c.add)
		}
		wait(c.why, func() bool { tt.Frame(); return shows(tt, c.why) })
		tt.Key(0, wui.KeyEnter)
		tt.Frame()
		if uitest.RenameBox(a) == nil || uitest.RenameBox(a).Busy() {
			t.Fatalf("%q 回车不该发", text())
		}
	}
	tt.Key(0, wui.KeyEscape)
	wait("Esc 收掉，键盘回来", inEditor)
	if uitest.Text(d) != refMain {
		t.Fatalf("收掉了还改：%q", uitest.Text(d))
	}

	// 服务器不肯
	sv.SetFail(lsp.MethodRename, true)
	sv.SetSlow(lsp.MethodRename, testutil.Budget(300*time.Millisecond))
	open()
	tt.Type("Common")
	tt.Key(0, wui.KeyEnter)
	wait("转着圈等", func() bool { tt.Frame(); return shows(tt, "正在等 gopls 给出要改的地方…") })
	tt.Type("x") // 等的时候框里的字先不能改
	wait("不肯", func() bool { tt.Frame(); return !uitest.RenameBox(a).Busy() })
	tt.Frame()
	if text() != "Common" || !tt.Focused("新名字") || shows(tt, "回车改名。改到别的文件时先看预览") || shows(tt, "正在等 gopls 给出要改的地方…") {
		t.Fatalf("不肯之后该留着名字、写着原因：%q，%q", text(), tt.Texts())
	}
	tt.Type("s")
	wait("改了字就不写了", func() bool { tt.Frame(); return shows(tt, "回车改名。改到别的文件时先看预览") })

	// 点编辑器里别的地方
	tt.ClickAt(org.X+org.W-40, org.Y+org.H-40)
	wait("点了别处收掉", inEditor)
}

// 要 resolve 的代码操作：回车后菜单留着、那一行转圈，服务器给了改动才关掉改；等的时候 Esc 就不改了。
func TestCodeActionBusyUI(t *testing.T) {
	// 服务器拖的时间要比一帧长得多才看得到转圈：-race 下一帧就要几百毫秒，跟着预算放宽
	delay := testutil.Budget(400 * time.Millisecond)
	a, tt, wait, d, _, _ := refactorUICfg(t, lsptest.Config{Mode: lsptest.Slow, Delay: delay})
	at := strings.Index(refMain, "use()")
	open := func() {
		t.Helper()
		uitest.Select(d, at, at)
		tt.Frame()
		tt.Key(wui.Cmd, wui.KeyPeriod)
		wait("等着的时候写在等谁", func() bool { tt.Frame(); return shows(tt, "正在问 gopls 有哪些代码操作…") })
		wait("代码操作菜单", func() bool { tt.Frame(); return uitest.ActionMenu(a) != nil })
		tt.Type("Inline")
		wait("筛出 Inline word", func() bool {
			tt.Frame()
			return shows(tt, lsptest.TitleInline) && !shows(tt, lsptest.TitleUpper) && shows(tt, "Inline")
		})
	}
	open()
	tt.Key(0, wui.KeyEnter)
	resolving := func() bool { tt.Frame(); k := uitest.ActionMenu(a); return k != nil && k.Resolving() >= 0 }
	wait("转圈", resolving)
	wait("改了", func() bool {
		tt.Frame()
		return uitest.ActionMenu(a) == nil && strings.Contains(uitest.Text(d), "use_inlined")
	})

	uitest.Buf(d).Edit(text.Edit{Start: 0, End: len(uitest.Text(d)), Text: refMain})
	tt.Frame()
	open()
	tt.Key(0, wui.KeyEnter)
	wait("转圈", resolving)
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	if uitest.ActionMenu(a) != nil {
		t.Fatal("Esc 该关掉菜单")
	}
	// 还没列出来就 Esc：也不等了
	tt.Key(wui.Cmd, wui.KeyPeriod)
	wait("等着", func() bool { tt.Frame(); return shows(tt, "正在问 gopls 有哪些代码操作…") })
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	if shows(tt, "正在问 gopls 有哪些代码操作…") {
		t.Fatal("Esc 之后还转着圈")
	}
	time.Sleep(delay + 600*time.Millisecond) // 等服务器的回复回来
	for range 5 {
		tt.Frame()
	}
	if strings.Contains(uitest.Text(d), "use_inlined") || uitest.ActionMenu(a) != nil {
		t.Fatal("不等了，回来的改动不该做、菜单不该开")
	}
}

// 代码操作菜单的键盘和鼠标：打字筛、⌫ 删、↑ ↓ 只走能用的、点灰着的不做、点能用的就做；左右键收掉菜单，光标照走；
// 打的字没有一个进文件。
func TestActionMenuKeys(t *testing.T) {
	a, tt, wait, d, _, _ := refactorUI(t)
	at := strings.Index(refMain, "BAD") + 1
	sel := func() string { return uitest.ActionPicked(a) }
	open := func() {
		t.Helper()
		uitest.Select(d, at, at)
		tt.Frame()
		tt.Key(wui.Cmd, wui.KeyPeriod)
		wait("代码操作菜单", func() bool { tt.Frame(); return uitest.ActionMenu(a) != nil && shows(tt, lsptest.TitleDisabled) })
	}
	open()
	if sel() != lsptest.TitleFixBad {
		t.Errorf("一开始该选着推荐的，不是 %q", sel())
	}
	tt.Key(0, wui.KeyUp) // 绕到最后一项能用的，灰着的跳过
	if sel() != lsptest.TitleInline {
		t.Errorf("↑ 到了 %q", sel())
	}
	tt.Key(0, wui.KeyDown)
	tt.Key(0, wui.KeyDown)
	if sel() != lsptest.TitleUpper {
		t.Errorf("↓ ↓ 到了 %q", sel())
	}
	tt.Type("zz")
	wait("没有对得上的", func() bool { tt.Frame(); return shows(tt, "没有匹配的代码操作") && shows(tt, "zz") })
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	if uitest.ActionMenu(a) == nil {
		t.Fatal("一项都没有时回车不该收掉菜单")
	}
	tt.Key(0, wui.KeyBackspace)
	tt.Key(0, wui.KeyBackspace)
	wait("都回来了", func() bool {
		tt.Frame()
		return shows(tt, lsptest.TitleDisabled) && !shows(tt, "没有匹配的代码操作")
	})
	tt.Click(lsptest.TitleDisabled + "，不能用：" + lsptest.DisabledReason)
	tt.Frame()
	if uitest.ActionMenu(a) == nil || uitest.Text(d) != refMain || !edViewOf(d).ed.Focused() {
		t.Fatal("点灰着的不该做什么")
	}
	tt.Key(0, wui.KeyLeft)
	tt.Frame()
	if uitest.ActionMenu(a) != nil || d.Caret() != at-1 {
		t.Fatalf("← 该收掉菜单、光标往左：%v，光标 %d", uitest.ActionMenu(a), d.Caret())
	}
	if uitest.Text(d) != refMain {
		t.Fatalf("筛的字进了文件：%q", uitest.Text(d))
	}
	open()
	tt.Click(lsptest.TitleFixBad + "，推荐")
	wait("改了", func() bool { tt.Frame(); return strings.Contains(uitest.Text(d), "var x = GOOD") })
	if uitest.ActionMenu(a) != nil || !edViewOf(d).ed.Focused() {
		t.Fatal("做完了菜单该没了，键盘在编辑器里")
	}
}

// 光标旁的卡放在哪：底下放得下放底下；放不下、上面空得多放上面；都不够高就矮一些；靠右边时往左挪。哪种都不盖住那一行。
func TestBesideLine(t *testing.T) {
	area := wui.Rect{W: 600, H: 400}
	for _, c := range []struct {
		what     string
		at       wui.Rect
		w, h     float32
		up, less bool
	}{
		{"底下放得下", wui.Rect{X: 100, Y: 40, W: 8, H: 20}, 280, 80, false, false},
		{"靠底边", wui.Rect{X: 100, Y: 370, W: 8, H: 20}, 280, 80, true, false},
		{"靠右边", wui.Rect{X: 580, Y: 40, W: 8, H: 20}, 280, 80, false, false},
		{"底下不够高、上面更少", wui.Rect{X: 100, Y: 100, W: 8, H: 20}, 340, 500, false, true},
		{"上面多但也不够", wui.Rect{X: 100, Y: 300, W: 8, H: 20}, 340, 500, true, true},
	} {
		r := besideLine(c.at, area, c.w, c.h)
		if r.X < 0 || r.X+r.W > area.W || r.Y < 0 || r.Y+r.H > area.H || r.W != c.w {
			t.Errorf("%s：出了编辑器 %v", c.what, r)
		}
		if up := r.Y+r.H <= c.at.Y; up != c.up || !up && r.Y < c.at.Y+c.at.H {
			t.Errorf("%s：%v 盖住了 %v，或者放错了边", c.what, r, c.at)
		}
		if less := r.H < c.h; less != c.less {
			t.Errorf("%s：高 %v，要 %v", c.what, r.H, c.h)
		}
	}
}

// 编辑器的右键菜单：开着语言服务器时查找引用后面有重命名符号、代码操作（选了和 F2 一样开输入框）；语言服务器都关了就没有这两项。
func TestLSPWriteMenu(t *testing.T) {
	a, tt, wait, d, _, _ := refactorUI(t)
	at := strings.Index(refMain, "Shared()") + 2
	uitest.Select(d, at, at)
	tt.Frame()
	menuAt := func() []string {
		t.Helper()
		r := edViewOf(d).ed.Bounds()
		tt.RightClickAt(r.X+r.W/2, r.Y+r.H-20)
		tt.Frame()
		return shownMenu(t, tt)
	}
	got := menuAt()
	i := slices.Index(got, "查找引用")
	if i < 0 || i+2 >= len(got) || got[i+1] != "重命名符号…" || got[i+2] != "代码操作…" {
		t.Fatalf("查找引用后面该是重命名符号、代码操作：%q", got)
	}
	uitest.Select(d, at, at)
	if err := chooseMenu(t, tt, "重命名符号…"); err != nil {
		t.Fatal(err)
	}
	wait("问新名字", func() bool {
		tt.Frame()
		return uitest.RenameBox(a) != nil
	})
	a.LSP().CloseEditBox()
	tt.Frame()

	uitest.Settings(a).LangServers = nil
	a.Prefs().SettingsChanged()
	tt.Frame()
	got = menuAt()
	if slices.Contains(got, "重命名符号…") || slices.Contains(got, "代码操作…") || !slices.Contains(got, "查找引用") {
		t.Fatalf("语言服务器关着时菜单不该有写操作：%q", got)
	}
}
