package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

const (
	planMain = "package alpha\n\nfunc Shared() {}\n\nfunc use() { Shared() }\n"
	planUse  = "package beta\n\nvar _ = Shared\n"
	planDef  = "package gamma\n\n// Shared\nfunc Shared() {}\n"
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
	alpha.Write("main.go", planMain)
	beta.Write("use.go", planUse)
	gamma.Write("def.go", planDef)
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
	sp.Live()[0].Index(lsp.FileURI(paths[1]), planUse)
	sp.Live()[0].Index(lsp.FileURI(paths[2]), planDef)
	at := strings.Index(planMain, "Shared()") + 2
	uitest.Select(d, at, at)
	a.LSP().RenameSymbol(d)
	wait("问新名字", func() bool { return uitest.PaletteOpen(a) && a.Ws.PaletteView().Mode() == app.PaletteRename })
	uitest.SetPaletteText(a, "Common")
	a.Palette().UpdatePalette()
	a.Palette().AcceptPalette(0)
	wait("预览标签", func() bool {
		prev = a.Ed().CurrentDoc()
		return prev != nil && uitest.Kind(prev) == docs.RefactorPreview && uitest.DiffModel(prev) != nil
	})
	tt.Frame()
	return a, tt, wait, d, prev, paths
}

func diskText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// 预览标签：三个仓库都列出来、写着按“应用”会怎样；点文件换 diff，按“应用”之前磁盘不动；应用后开着的改编辑器（不保存），
// 没开的写盘，预览关掉。
func TestRefactorApply(t *testing.T) {
	a, tt, wait, d, prev, paths := refactorPreview(t)
	for _, s := range []string{"alpha", "beta", "gamma", "main.go", "use.go", "def.go", "5 处改动 · 3 个文件 · 3 个仓库", "按“应用改动”后：1 个开着的文件改在编辑器里（不保存，⌘Z 撤销），2 个文件写进磁盘（记本地历史，能撤销）。在那之前什么都不改", "现在 ↔ 重构后"} {
		if !shows(tt, s) {
			t.Errorf("预览上没有 %q：%q", s, tt.Texts())
		}
	}
	accessCheck(t, tt, "重构预览")
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("没登记的读：%q", u)
	}
	sel := func() string { return uitest.RefactorShown(a.LSP().RefactorGroups(prev)) }
	mustClickRow(t, tt, "gamma/def.go，2 处改动，写盘")
	if sel() != "gamma/def.go" || uitest.DiffNew(prev).String() != strings.ReplaceAll(planDef, "Shared", "Common") {
		t.Fatalf("点了 def.go 现在是 %q 的 diff：%q", sel(), uitest.DiffNew(prev).String())
	}
	if diskText(t, paths[1]) != planUse || diskText(t, paths[2]) != planDef || uitest.Text(d) != planMain {
		t.Fatal("按“应用”之前就改了")
	}
	mustClick(t, tt, "应用改动")
	wait("应用了", func() bool { return a.Ed().CurrentDoc() != prev })
	if !strings.Contains(diskText(t, paths[1]), "var _ = Common") || !strings.Contains(diskText(t, paths[2]), "func Common() {}") {
		t.Fatal("没开的文件没写盘")
	}
	if !strings.Contains(uitest.Text(d), "func Common() {}") || !d.Modified() || diskText(t, paths[0]) != planMain {
		t.Fatalf("开着的该只改编辑器、不保存：%q", uitest.Text(d))
	}
}

// 取消：关掉预览，什么都不写。
func TestRefactorCancel(t *testing.T) {
	a, tt, wait, d, prev, paths := refactorPreview(t)
	mustClick(t, tt, "取消")
	wait("关掉预览", func() bool { return a.Ed().CurrentDoc() != prev })
	if uitest.Text(d) != planMain || diskText(t, paths[1]) != planUse || diskText(t, paths[2]) != planDef {
		t.Fatal("取消了还改")
	}
}

// 文件列表：开预览时键盘在列表上，↓ 换到下一个文件（标题行跳过）、回车把键盘给 diff；← → 收起 / 展开选中的文件的仓库，
// 点仓库标题也是；开着的文件之后又改了，顶栏换成“不能应用”和原因，“应用”灰掉、点了也不写。
func TestRefactorKeys(t *testing.T) {
	a, tt, _, d, prev, paths := refactorPreview(t)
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
	if !shows(tt, "不能应用") || !shows(tt, "main.go 在预览之后改了") {
		t.Fatalf("没写不能应用：%q", tt.Texts())
	}
	mustClick(t, tt, "应用改动")
	if a.Ed().CurrentDoc() != prev || diskText(t, paths[1]) != planUse {
		t.Fatal("不能应用时点“应用”不该做什么")
	}
}

// 窄窗口里的预览：按钮挪到字下面，“取消”“应用改动”和计数都在窗口里、互不重叠；最窄时文件行只画标签图标，
// 文件名还在列表里。
func TestRefactorNarrow(t *testing.T) {
	_, tt, _, _, _, _ := refactorPreview(t)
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
	ready := lspStatusLabel(app.LSPServerInfo{Name: langserver.Gopls, State: lsp.Ready})
	wait("gopls 就绪", func() bool { tt.Frame(); return shown(tt, ready) })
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

func refDisk(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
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
		return uitest.PaletteOpen(a) && a.Ws.PaletteView().Mode() == app.PaletteRename
	})
	if uitest.PaletteText(a) != "Shared" || !tt.Focused("新名字") {
		t.Fatalf("改名的输入框：%q，焦点在新名字 %v", uitest.PaletteText(a), tt.Focused("新名字"))
	}
	tt.Key(wui.Cmd, wui.KeyA)
	tt.Type("Common")
	tt.Frame()
	mustText(t, tt, "重命名为 Common")
	tt.Key(0, wui.KeyEnter)
	wait("预览标签", func() bool {
		tt.Frame()
		return a.Ed().CurrentDoc() != nil && uitest.Kind(a.Ed().CurrentDoc()) == docs.RefactorPreview
	})
	prev := a.Ed().CurrentDoc()
	for _, s := range []string{"alpha", "beta", "gamma", "main.go", "use.go", "def.go", "5 处改动 · 3 个文件 · 3 个仓库", "按“应用改动”后：1 个开着的文件改在编辑器里（不保存，⌘Z 撤销），2 个文件写进磁盘（记本地历史，能撤销）。在那之前什么都不改", "应用改动", "取消"} {
		wait("预览上有 "+s, func() bool { tt.Frame(); return shown(tt, s) })
	}
	sel := func() string { return uitest.RefactorShown(a.LSP().RefactorGroups(prev)) }
	wait("第一个文件的 diff", func() bool { tt.Frame(); return uitest.DiffModel(prev) != nil && shown(tt, "现在 ↔ 重构后") })
	if sel() != "alpha/main.go" || !shown(tt, "第 1 / 2 处改动") {
		t.Errorf("一开始该是 alpha/main.go 的 diff：%q", sel())
	}
	mustClick(t, tt, "gamma/def.go，2 处改动，写盘")
	wait("换成 def.go 的 diff", func() bool { tt.Frame(); return sel() == "gamma/def.go" && shown(tt, "第 1 / 1 处改动") })
	if refDisk(t, paths[1]) != refUse || refDisk(t, paths[2]) != refDef || uitest.Text(d) != refMain {
		t.Fatal("按“应用”之前就改了")
	}
	mustClick(t, tt, "应用改动")
	wait("应用了", func() bool { tt.Frame(); return a.Ed().CurrentDoc() != prev })
	if !strings.Contains(refDisk(t, paths[1]), "var _ = Common") || !strings.Contains(refDisk(t, paths[2]), "func Common() {}") {
		t.Fatal("没开的文件没写盘")
	}
	if !strings.Contains(uitest.Text(d), "func Common() {}") || !d.Modified() || refDisk(t, paths[0]) != refMain {
		t.Fatalf("开着的该只改编辑器、不保存：%q", uitest.Text(d))
	}

	// 再改一次，用“取消”关掉：什么都不写
	sv.Index(lsp.FileURI(paths[1]), refDisk(t, paths[1]))
	sv.Index(lsp.FileURI(paths[2]), refDisk(t, paths[2]))
	a.Win().RequestFocus(app.FocusEditor)
	wait("键盘回到编辑器", func() bool { tt.Frame(); return a.Ed().CurrentDoc() == d && edViewOf(d).ed.Focused() })
	at = strings.Index(uitest.Text(d), "Common()") + 2
	uitest.Select(d, at, at)
	tt.Frame()
	tt.Key(0, wui.KeyF2)
	wait("问新名字", func() bool {
		tt.Frame()
		return uitest.PaletteOpen(a) && a.Ws.PaletteView().Mode() == app.PaletteRename
	})
	tt.Key(wui.Cmd, wui.KeyA)
	tt.Type("Other")
	tt.Key(0, wui.KeyEnter)
	wait("预览标签", func() bool {
		tt.Frame()
		return a.Ed().CurrentDoc() != nil && uitest.Kind(a.Ed().CurrentDoc()) == docs.RefactorPreview
	})
	prev, buf, use := a.Ed().CurrentDoc(), uitest.Text(d), refDisk(t, paths[1])
	wait("取消按钮", func() bool { tt.Frame(); return shown(tt, "取消") })
	mustClick(t, tt, "取消")
	wait("关掉预览", func() bool { tt.Frame(); return a.Ed().CurrentDoc() != prev })
	if uitest.Text(d) != buf || refDisk(t, paths[1]) != use {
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
		return uitest.PaletteOpen(a) && a.Ws.PaletteView().Mode() == app.PaletteCodeAction && len(uitest.PaletteItems(a)) > 0
	})
	if !tt.Focused("代码操作") {
		t.Error("焦点不在代码操作的筛选框")
	}
	if uitest.ItemText(uitest.PaletteItems(a)[0]) != lsptest.TitleFixBad {
		t.Fatalf("推荐的没在最前：%+v", uitest.PaletteItems(a))
	}
	if !tt.Focused("代码操作") || !shown(tt, "代码操作 · gopls") {
		t.Error("代码操作模式该有标题“代码操作 · gopls”")
	}
	for _, s := range []string{lsptest.TitleFixBad, "推荐", "快速修复", lsptest.TitleDisabled, lsptest.DisabledReason,
		"代码操作 " + lsptest.TitleFixBad + "，推荐，快速修复", lsptest.TitleDisabled + "，不能用：" + lsptest.DisabledReason} {
		wait("列表上有 "+s, func() bool { tt.Frame(); return shown(tt, s) })
	}
	if shown(tt, lsptest.TitleRunTool) || shown(tt, lsptest.TitleExtract) {
		t.Error("不在白名单的命令不该列出来")
	}
	tt.Key(0, wui.KeyEnter)
	wait("改了", func() bool {
		tt.Frame()
		return !uitest.PaletteOpen(a) && strings.Contains(uitest.Text(d), "var x = GOOD")
	})
	if a.Ed().CurrentDoc() != d || !d.Modified() || refDisk(t, paths[0]) != refMain || !toastLike(a, tt, lsptest.TitleFixBad+"：改了 1 处") {
		t.Fatalf("单个开着的文件该直接改、不保存：当前 %v，提示 %q", uitest.Title(a.Ed().CurrentDoc()), uitest.Toast(a))
	}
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

// 预览的文件列表：开预览时键盘在列表上，↓ 换到下一个文件（标题行跳过）、回车把键盘给 diff；点仓库标题收起它的文件，
// 再点展开；顶栏写按“应用”会怎样；不能应用时换成“不能应用”和原因，“应用”灰掉。
func TestRefactorPreviewKeys(t *testing.T) {
	a, tt, wait, d, paths, _ := refactorUI(t)
	at := strings.Index(refMain, "Shared()") + 2
	uitest.Select(d, at, at)
	tt.Frame()
	tt.Key(0, wui.KeyF2)
	wait("问新名字", func() bool {
		tt.Frame()
		return uitest.PaletteOpen(a) && a.Ws.PaletteView().Mode() == app.PaletteRename
	})
	tt.Key(wui.Cmd, wui.KeyA)
	tt.Type("Common")
	tt.Frame()
	tt.Key(0, wui.KeyEnter)
	wait("预览标签", func() bool {
		tt.Frame()
		return a.Ed().CurrentDoc() != nil && uitest.Kind(a.Ed().CurrentDoc()) == docs.RefactorPreview
	})
	prev := a.Ed().CurrentDoc()
	sel := func() string { return uitest.RefactorShown(a.LSP().RefactorGroups(prev)) }
	wait("键盘在文件列表上", func() bool { tt.Frame(); return tt.Focused("要改的文件") })
	tt.Key(0, wui.KeyDown)
	wait("↓ 换到 beta/use.go", func() bool { tt.Frame(); return sel() == "beta/use.go" })
	tt.Key(0, wui.KeyDown)
	wait("↓ 换到 gamma/def.go", func() bool { tt.Frame(); return sel() == "gamma/def.go" })
	tt.Key(0, wui.KeyEnter)
	wait("回车把键盘给 diff", func() bool { tt.Frame(); return edViewOf(prev).diff != nil && edViewOf(prev).diff.Focused() })

	head := "beta（仓库），1 处改动"
	mustClickRow(t, tt, head)
	wait("收起 beta", func() bool { tt.Frame(); return !shown(tt, "beta/use.go，1 处改动，写盘") })
	if gs := a.LSP().RefactorGroups(prev); !uitest.RefactorFolded(gs[1]) || uitest.RefactorFolded(gs[0]) || uitest.RefactorFolded(gs[2]) {
		t.Fatalf("只该收起 beta：%+v", gs)
	}
	mustClickRow(t, tt, head)
	wait("展开 beta", func() bool { tt.Frame(); return shown(tt, "beta/use.go，1 处改动，写盘") })

	// 开着的 main.go 在预览之后又改了：顶栏换成“不能应用”和原因，“应用”灰掉、点了也不写
	uitest.Buf(d).Edit(text.Edit{Start: 0, End: 0, Text: "// x\n"})
	wait("不能应用", func() bool {
		tt.Frame()
		return shown(tt, "不能应用") && shown(tt, "main.go 在预览之后改了")
	})
	mustClick(t, tt, "应用改动")
	if a.Ed().CurrentDoc() != prev || refDisk(t, paths[1]) != refUse {
		t.Fatal("不能应用时点“应用”不该做什么")
	}
}

// F2 的输入框：上面一行“重命名 Shared · gopls”，旧名字选着（打字就换掉）；新名字空的、和原来一样时那一项灰着写原因，回车不做什么。
func TestRenameInputUI(t *testing.T) {
	a, tt, wait, d, _, _ := refactorUI(t)
	at := strings.Index(refMain, "Shared()") + 2
	uitest.Select(d, at, at)
	tt.Frame()
	tt.Key(0, wui.KeyF2)
	wait("问新名字", func() bool {
		tt.Frame()
		return uitest.PaletteOpen(a) && a.Ws.PaletteView().Mode() == app.PaletteRename && tt.Focused("新名字")
	})
	tt.Frame()
	if !shown(tt, "重命名 Shared · gopls") {
		t.Errorf("没有标题行：%q", tt.Texts())
	}
	mustText(t, tt, "和原来的名字一样")
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	if !uitest.PaletteOpen(a) || a.Ws.PaletteView().Mode() != app.PaletteRename {
		t.Fatal("名字没改时回车不该做什么")
	}
	tt.Type("N") // 旧名字选着：换成 N
	wait("打字换掉旧名字", func() bool { tt.Frame(); return uitest.PaletteText(a) == "N" && shown(tt, "重命名为 N") })
	tt.Key(0, wui.KeyBackspace)
	wait("名字空了", func() bool { tt.Frame(); return uitest.PaletteText(a) == "" && shown(tt, "新名字是空的") })
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	if !uitest.PaletteOpen(a) {
		t.Fatal("名字空着回车不该关面板")
	}
}

// 要 resolve 的代码操作：回车后面板留着、那一行转圈、下面写在等谁，服务器给了改动才关面板改；等的时候 Esc 关掉就不改了。
func TestCodeActionBusyUI(t *testing.T) {
	// 服务器拖的时间要比一帧长得多才看得到转圈：-race 下一帧就要几百毫秒，跟着预算放宽
	delay := testutil.Budget(400 * time.Millisecond)
	a, tt, wait, d, _, _ := refactorUICfg(t, lsptest.Config{Mode: lsptest.Slow, Delay: delay})
	at := strings.Index(refMain, "use()")
	open := func() {
		uitest.Select(d, at, at)
		tt.Frame()
		tt.Key(wui.Cmd, wui.KeyPeriod)
		wait("代码操作列表", func() bool {
			tt.Frame()
			return uitest.PaletteOpen(a) && a.Ws.PaletteView().Mode() == app.PaletteCodeAction && len(uitest.PaletteItems(a)) > 0
		})
		tt.Type("Inline")
		wait("筛出 Inline word", func() bool {
			tt.Frame()
			return len(uitest.PaletteItems(a)) > 0 && uitest.ItemText(uitest.PaletteItems(a)[0]) == lsptest.TitleInline
		})
	}
	open()
	tt.Key(0, wui.KeyEnter)
	busy := "正在向 gopls 要“" + lsptest.TitleInline + "”的改动…"
	wait("转圈", func() bool { tt.Frame(); return uitest.PaletteOpen(a) && shown(tt, busy) })
	wait("改了", func() bool {
		tt.Frame()
		return !uitest.PaletteOpen(a) && strings.Contains(uitest.Text(d), "use_inlined")
	})

	uitest.Buf(d).Edit(text.Edit{Start: 0, End: len(uitest.Text(d)), Text: refMain})
	tt.Frame()
	open()
	tt.Key(0, wui.KeyEnter)
	wait("转圈", func() bool { tt.Frame(); return uitest.PaletteOpen(a) && shown(tt, busy) })
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	if uitest.PaletteOpen(a) {
		t.Fatal("Esc 该关掉面板")
	}
	time.Sleep(delay + 600*time.Millisecond) // 等服务器的回复回来
	for range 5 {
		tt.Frame()
	}
	if strings.Contains(uitest.Text(d), "use_inlined") {
		t.Fatal("等的时候关了面板，回来的改动不该做")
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
		return uitest.PaletteOpen(a) && a.Ws.PaletteView().Mode() == app.PaletteRename
	})
	a.Palette().ClosePalette()
	tt.Frame()

	uitest.Settings(a).LangServers = nil
	a.Prefs().SettingsChanged()
	tt.Frame()
	got = menuAt()
	if slices.Contains(got, "重命名符号…") || slices.Contains(got, "代码操作…") || !slices.Contains(got, "查找引用") {
		t.Fatalf("语言服务器关着时菜单不该有写操作：%q", got)
	}
}

// 窄窗口里的预览：按钮挪到字下面，“取消”“应用改动”和计数都在窗口里、互不重叠；最窄时文件行只画标签图标，
// 文件名还在列表里。
func TestRefactorPreviewNarrow(t *testing.T) {
	a, tt, wait, d, _, _ := refactorUI(t)
	at := strings.Index(refMain, "Shared()") + 2
	uitest.Select(d, at, at)
	tt.Frame()
	tt.Key(0, wui.KeyF2)
	wait("问新名字", func() bool {
		tt.Frame()
		return uitest.PaletteOpen(a) && a.Ws.PaletteView().Mode() == app.PaletteRename
	})
	tt.Key(wui.Cmd, wui.KeyA)
	tt.Type("Common")
	tt.Frame()
	tt.Key(0, wui.KeyEnter)
	wait("预览", func() bool { tt.Frame(); return shown(tt, "应用改动") })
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
		if !shown(tt, "def.go") {
			t.Fatalf("%v 宽时列表里没有 def.go", sz)
		}
	}
}
