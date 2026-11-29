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
)

const (
	refMain = "package alpha\n\nfunc Shared() {}\n\nfunc use() { Shared() }\n\nvar x = BAD\n"
	refUse  = "package beta\n\nvar _ = Shared\n"
	refDef  = "package gamma\n\n// Shared\nfunc Shared() {}\n"
)

// refactorUI：三个仓库（alpha 的 main.go 开在 ged 里、键盘在它上面；beta/use.go、gamma/def.go 没开，假 gopls 认得它们），
// gopls 就绪。
func refactorUI(t *testing.T) (*app.App, *wui.Tester, func(string, func() bool), *docs.Doc, []string, *lsptest.Server) {
	t.Helper()
	return refactorUICfg(t, lsptest.Config{})
}

// refactorUICfg 是 refactorUI，假 gopls 按 cfg 跑（slow：每个请求晚一会儿回）。
func refactorUICfg(t *testing.T, cfg lsptest.Config) (*app.App, *wui.Tester, func(string, func() bool), *docs.Doc, []string, *lsptest.Server) {
	t.Helper()
	sp := uiFakeLSP(t, cfg, langserver.Gopls)
	alpha, beta, gamma, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", refMain)
	beta.Write("use.go", refUse)
	gamma.Write("def.go", refDef)
	a, tt, wait := newUI(t, ws, "")
	lspLoaded(a, wait)
	d := a.Ed().OpenFile(uitest.Repos(a)[0], "main.go", true)
	wait("ged 的编辑器", func() bool { tt.Frame(); return uitest.Ready(d) && d.UsingEd() && viewOf(d).ed.Bounds().H > 0 })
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
	wait("键盘给编辑器", func() bool { tt.Frame(); return viewOf(d).ed.Focused() })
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
	sel := func() string {
		for _, g := range a.LSP().RefactorGroups(prev) {
			for _, f := range g.Files {
				if f.Sel {
					return g.Repo + "/" + f.Rel
				}
			}
		}
		return ""
	}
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
	wait("键盘回到编辑器", func() bool { tt.Frame(); return a.Ed().CurrentDoc() == d && viewOf(d).ed.Focused() })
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
			if q.Source == langserver.Gopls {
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
	if uitest.PaletteItems(a)[0].Text != lsptest.TitleFixBad {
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
func toastLike(a *app.App, tt *wui.Tester, prefix string) bool {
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
	sel := func() string {
		for _, g := range a.LSP().RefactorGroups(prev) {
			for _, f := range g.Files {
				if f.Sel {
					return g.Repo + "/" + f.Rel
				}
			}
		}
		return ""
	}
	wait("键盘在文件列表上", func() bool { tt.Frame(); return tt.Focused("要改的文件") })
	tt.Key(0, wui.KeyDown)
	wait("↓ 换到 beta/use.go", func() bool { tt.Frame(); return sel() == "beta/use.go" })
	tt.Key(0, wui.KeyDown)
	wait("↓ 换到 gamma/def.go", func() bool { tt.Frame(); return sel() == "gamma/def.go" })
	tt.Key(0, wui.KeyEnter)
	wait("回车把键盘给 diff", func() bool { tt.Frame(); return viewOf(prev).diff != nil && viewOf(prev).diff.Focused() })

	head := "beta（仓库），1 处改动"
	mustClickRow(t, tt, head)
	wait("收起 beta", func() bool { tt.Frame(); return !shown(tt, "beta/use.go，1 处改动，写盘") })
	if gs := a.LSP().RefactorGroups(prev); !gs[1].Folded || gs[0].Folded || gs[2].Folded {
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
			return len(uitest.PaletteItems(a)) > 0 && uitest.PaletteItems(a)[0].Text == lsptest.TitleInline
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
		r := viewOf(d).ed.Bounds()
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
