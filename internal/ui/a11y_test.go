package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
	"golang.org/x/text/encoding/simplifiedchinese"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 先核对检查的办法本身：一个有字的按钮、一个只有 Tooltip 的图标按钮、一个只有图标、什么名字都没有的可点的 Box。
func TestAccessProbe(t *testing.T) {
	tt := newTester(t, func() {
		wui.Column().Children(func() {
			wui.Button("探针")
			iconButton(iconClose, "关闭探针", func() {})
			wui.Box().Style(style.Padding(4)).OnClick(func() {}).Children(func() { wui.Icon(iconClose) })
		})
	}, 300, 200)
	if _, ok := tt.AccessByRole(wui.RoleButton, "探针"); !ok {
		t.Fatalf("没找到叫“探针”的按钮：%+v", accessTree(t, tt))
	}
	if bad := unnamed(accessTree(t, tt)); len(bad) != 1 {
		t.Fatalf("探针里应该正好一个没名字的图标按钮，查出 %q", bad)
	}
}

// TestAccessLabels 把主窗口和设置窗口走一遍常见的样子，每一步都查一遍没有名字的按钮：
// 空的主区、文件树 + 编辑器 + Markdown 预览 + 历史、终端（两个标签、分屏、查找条、退出条）、输出、
// Git 栏 + Diff + 贮藏（和贮藏、挑一条弹出的框）、git 队列和全部抓取的进度、退出前的确认、展开的提交、所有仓库的历史、搜索结果、快速打开 / 命令面板、确认框和新建分支框、大纲和编码只读条、设置的每一页。
// 都在临时仓库里；终端用 /bin/sh。
func TestAccessLabels(t *testing.T) {
	work := testutil.NewRepo(t, "work")
	work.Write("README.md", "# 说明\n\n- 一\n- 二\n")
	work.Write("src/a.go", "package src\n\n// TODO 以后再说\nfunc A() {}\n")
	work.Commit("初始提交")
	work.Write("src/a.go", "package src\n\n// TODO 以后再说\nfunc A() int { return 1 }\n")
	work.Commit("A 返回 1")
	work.Write("README.md", "# 说明\n\n- 一\n- 二\n- 三\n")
	work.Git("stash", "-q")
	work.Write("README.md", "# 说明\n\n改了\n")
	work.Write("src/b.go", "package src\n")
	work.Git("add", "src/b.go")
	work.Write("notes.txt", "没跟踪\n")
	clean := testutil.NewRepo(t, "clean")
	clean.Write("a.txt", "一\n")
	clean.Commit("初始提交")

	sp := uiFakeLSP(t, lsptest.Config{Completions: lspViewCompls, Overloads: true}, langserver.Gopls, langserver.TyServer, langserver.Ruff) // 语言服务器那几样（状态栏、菜单、补全、签名帮助、设置页）用假的 gopls；Python 文件用假的 ty + ruff
	a, tt, wait := termUI(t, testutil.Workspace(t, work.Root, clean.Root), termState(t, true))
	showGroups(a) // 贮藏组要画出来才查得到
	wait("两个仓库的状态", uitest.AllLoaded(a))
	r := uitest.Repos(a)[0]
	a.UseRepo(r)
	wait("历史", func() bool { return uitest.HistLoaded(app.HistOf(r)) })
	accessCheck(t, tt, "刚打开（主区没有标签）")

	a.Ed().ShowSidebar(workspace.ModeFiles)
	a.Tree().EnsureFiles(r)
	wait("文件树", func() bool { return uitest.Files(r).Loaded })
	a.Tree().ToggleDir(r, "src")
	d := a.Ed().OpenFile(r, "README.md", true)
	wait("读 README.md", func() bool { return !uitest.Loading(d) })
	a.Exec("view.markdownPreview")
	p := readyPane(t, a, tt)
	accessCheck(t, tt, "文件树 + 编辑器 + Markdown 预览 + 历史 + 终端")

	tab := a.Term().CurTermTab(r)
	tt.Key(wui.Cmd, wui.KeyD)
	wait("向右拆分", func() bool { return len(tab.Panes()) == 2 })
	readyPane(t, a, tt)
	tt.Key(wui.Cmd, wui.KeyF)
	tt.Frame()
	a.Exec("term.new")
	readyPane(t, a, tt)
	accessCheck(t, tt, "终端：两个标签、分屏、查找条")
	a.Exec("term.prevTab")
	tt.Frame()
	typeLine(t, tt, p, "exit 3", "")
	wait("退出条", func() bool { return tt.HasText("重新启动") })
	accessCheck(t, tt, "终端退出条")
	uitest.SetBottomTab(a, app.BottomOutput)
	a.Log(r, "$ git fetch", "完成", false)
	if at, ok := tt.Visible("$ git fetch"); ok { // 指针在上面才有复制按钮
		tt.Move(at.X+2, at.Y+2)
		tt.Frame()
	}
	accessCheck(t, tt, "输出")
	uitest.SetBottomTab(a, app.BottomProblems)
	accessCheck(t, tt, "没有问题")

	a.Exec("view.git")
	ch := uitest.Status(r).Changes[0]
	dd := a.Ed().OpenDiff(r, ch, true)
	wait("diff", func() bool { return !uitest.Loading(dd) })
	accessCheck(t, tt, "Git 栏 + Diff + 贮藏")
	a.Git().Stash(r)
	tt.Frame()
	mustText(t, tt, "说明")
	accessCheck(t, tt, "贮藏改动的框")
	tt.Key(0, wui.KeyEscape)
	work.Write("notes.txt", "没跟踪\n贮藏的\n")
	work.Git("stash", "push", "-q", "-u", "-m", "第二条", "--", "notes.txt") // 弹出时有两条才要挑
	work.Write("notes.txt", "没跟踪\n")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("两条贮藏", func() bool { return uitest.Idle(r)() && len(uitest.Extra(r).Stashes) == 2 })
	a.Git().StashPop(r)
	tt.Frame()
	mustText(t, tt, "弹出哪条贮藏？")
	accessCheck(t, tt, "挑一条贮藏弹出")
	tt.Key(0, wui.KeyEscape)
	was := ch
	was.Path = "提交掉了.txt"
	a.Ed().OpenDiff(r, was, false)
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("改动不在了的那页", func() bool { tt.Frame(); return uitest.Idle(r)() && tt.HasText("这个文件没有改动了") })
	accessCheck(t, tt, "改动不在了的 Diff")
	a.Ed().OpenDiff(r, ch, true)

	tt.HoldModifiers(wui.Ctrl)
	tt.Key(wui.Ctrl, wui.KeyTab)
	tt.Advance(2 * tabPickDelay)
	accessCheck(t, tt, "按住 ⌃ 挑标签")
	tt.Key(wui.Ctrl, wui.KeyEscape)
	tt.HoldModifiers(0)

	slowOp(a, r)
	a.Ops().FetchAll() // 排在慢命令后面
	accessCheck(t, tt, "git 队列：队列按钮、全部抓取的进度和停止")
	a.Space().RequestLeave("")
	accessCheck(t, tt, "退出前问在跑的 git 命令")
	a.Space().LeaveAnswer(0)
	a.Ops().StopBatch()
	a.Ops().CancelOp(r)
	wait("取消", uitest.Idle(r))

	mustClickRow(t, tt, "A 返回 1") // 提交行装了 Grove 的右键菜单（ctxMenu），点它按坐标
	wait("展开的提交", func() bool { return uitest.CommitsRead(app.HistOf(r)) })
	accessCheck(t, tt, "展开的提交")
	// 头部的图标开关是切换按钮（按下 = 开）；提交图、所有分支、只看 agent 写的收在"显示"的菜单里
	if !slices.ContainsFunc(accessTree(t, tt), func(n wui.AccessInfo) bool { return n.Name == "显示" }) {
		t.Error("历史头部没有叫显示的按钮")
	}
	for _, name := range []string{"搜索历史", "所有仓库"} {
		if !slices.ContainsFunc(accessTree(t, tt), func(n wui.AccessInfo) bool { return n.Role == wui.RoleToggleButton && n.Name == name }) {
			t.Errorf("历史头部没有叫 %q 的开关", name)
		}
	}
	a.Hist().SetHistAll(true)
	wait("所有仓库的历史", func() bool { return a.Hist().AllHistDone() && !a.Hist().AllHistLoading() })
	accessCheck(t, tt, "所有仓库的历史")

	a.Exec("view.search")
	uitest.SetSearchText(a, "TODO")
	a.Search().SearchNow()
	wait("搜索结果", func() bool {
		txt, _ := a.Search().SearchSummary()
		return !uitest.SearchRunning(a) && strings.Contains(txt, "1")
	})
	accessCheck(t, tt, "搜索结果")
	src := a.Ed().OpenFile(r, "src/a.go", false)
	wait("读好 a.go", func() bool { return uitest.Buf(src) != nil })
	a.LSP().FindReferences(src, strings.Index(uitest.Text(src), "A()"))
	wait("找到的引用", func() bool { return uitest.PlacesDone(a) })
	accessCheck(t, tt, "找到的引用")
	a.Search().BackToSearch()
	a.Ed().CloseDoc(src)

	a.Palette().OpenPalette("")
	tt.Frame()
	accessCheck(t, tt, "快速打开")
	a.Palette().OpenPalette("?")
	tt.Frame()
	accessCheck(t, tt, "全部找法")
	a.Palette().OpenPalette(">")
	tt.Frame()
	accessCheck(t, tt, "命令面板")
	a.Palette().ClosePalette()

	a.Ask("丢弃改动？", "README.md 的改动会丢掉。", "丢弃", func() {})
	accessCheck(t, tt, "确认框")
	a.Win().Cancel()
	a.Exec("git.newBranch")
	accessCheck(t, tt, "新建分支框")
	a.Win().Dismiss(a.Ops().RefDlg())

	// 侧栏的大纲、编不回原样的 GB18030 文件的只读条（Big5 能编辑，没有条了）
	a.UseRepo(r)
	md := a.Ed().OpenFile(r, "README.md", true)
	wait("读 README.md", func() bool { return uitest.Buf(md) != nil })
	a.Ed().ShowSidebar(workspace.ModeOutline)
	wait("大纲", func() bool { return tt.HasText("说明") })
	accessCheck(t, tt, "大纲")
	gb, _ := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte("中文"))
	os.WriteFile(filepath.Join(work.Root, "lossy.txt"), append(gb, 0x80, '\n'), 0o644)
	gd := a.Ed().OpenFile(r, "lossy.txt", true)
	wait("读 lossy.txt", func() bool {
		return uitest.Buf(gd) != nil && tt.HasText(i18n.T("转成 UTF-8…")) && tt.HasText(i18n.T("换编码…"))
	})
	accessCheck(t, tt, "编码只读条")

	// 并排的 Markdown 预览：front matter 卡片、<details>、链接、预览标签头上的按钮
	os.WriteFile(filepath.Join(work.Root, "rich.md"), []byte("---\ntitle: 富文本\n---\n\n# 富文本\n\n"+
		"<details>\n<summary>细节</summary>\n\n藏着的\n\n</details>\n\n去看[说明](README.md)吧\n"), 0o644)
	rd := a.Ed().OpenFile(r, "rich.md", true)
	wait("读 rich.md", func() bool { return uitest.Buf(rd) != nil })
	a.Exec("view.markdownSidePreview")
	wait("并排预览", func() bool {
		return a.Ed().SidePreviewOf(rd) != nil && tt.HasText(i18n.T("元数据")) && tt.HasText("细节")
	})
	accessCheck(t, tt, "并排预览")
	a.Exec("view.markdownSidePreview")
	wait("关掉并排预览", func() bool { return a.Ed().SidePreviewOf(rd) == nil })

	// 悬停提示：声明、注释、位置那个链接按钮（没存的改动里用到 A）
	sd := a.Ed().OpenFile(r, "src/a.go", true)
	wait("读 src/a.go", func() bool { return uitest.Ready(sd) })
	uitest.Buf(sd).Edit(text.Edit{Start: uitest.Buf(sd).Len(), End: uitest.Buf(sd).Len(), Text: "\nvar _ = A()\n"})
	use := uitest.Buf(sd).Len() - 3
	wait("符号索引", func() bool { return a.LSP().HoverAt(sd, use) != nil })
	uitest.Select(sd, use, use)
	sd.Run(text.ShowHover)
	wait("悬停提示", func() bool { return tt.HasText("work/src/a.go:4") })
	accessCheck(t, tt, "悬停提示")
	if dir := os.Getenv("WORKBENCH_SHOT"); dir != "" {
		writeShot(t, tt, dir, "hover.png")
	}

	// 语言服务器：状态栏那一项（带着状态的标签）和点开的菜单；设置页在最后一起查
	lspOn(t, a, langserver.Gopls)
	ready := lspStatusLabel(langclient.LSPServerInfo{Name: langserver.Gopls, State: lsp.Ready})
	wait("语言服务器就绪", func() bool { tt.Frame(); return shows(tt, ready) })
	accessCheck(t, tt, "状态栏的语言服务器")
	mustClick(t, tt, ready)
	if tt.Menu() == nil {
		t.Fatal("语言服务器那一项没开菜单")
	}
	accessCheck(t, tt, "语言服务器菜单")
	tt.CloseMenu()
	tt.Frame()

	// 语言服务器的补全列表（种类记号、旁边的文档）和签名帮助卡片一起开着；状态栏报进度时的那一项
	langclient.PopupsOf(sd).CloseTip() // 关掉上面的悬停提示
	uitest.Buf(sd).Edit(text.Edit{Start: uitest.Buf(sd).Len(), End: uitest.Buf(sd).Len(), Text: sigSrcGed + "\nfunc use() {\n\t\n}\n"})
	uitest.Select(sd, uitest.Buf(sd).Len()-3, uitest.Buf(sd).Len()-3)
	a.Win().RequestFocus(app.FocusEditor)
	wait("键盘给 src/a.go", func() bool { tt.Frame(); return sd.UsingEd() && edViewOf(sd).ed.Focused() })
	for _, s := range []string{"add", "(", "1", ",", " "} {
		tt.Type(s)
		tt.Frame()
	}
	wait("签名帮助", func() bool { tt.Frame(); return shows(tt, i18n.T("签名帮助")) })
	tt.Type("f")
	tt.Type("o")
	wait("服务器的补全", func() bool { tt.Frame(); return slices.Contains(edLabels(sd), "fooServer") })
	uitest.SetComplSel(sd, slices.Index(edLabels(sd), "fooServer"))
	win := tt.Image().Bounds()
	tt.SetSize(2000, win.Dy()) // 侧栏、右栏都开着：编辑器宽一点，旁边才放得下文档
	wait("补全的文档", func() bool { tt.Frame(); return tt.HasText("fooServer starts the server") })
	accessCheck(t, tt, "补全列表 + 文档 + 签名帮助")
	tt.SetSize(win.Dx(), win.Dy())
	tt.Key(0, wui.KeyEscape)
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	srv := sp.Live()[0]
	if err := srv.CreateProgress("load"); err != nil {
		t.Fatal(err)
	}
	srv.Progress("load", lsp.WorkDoneProgress{Kind: "begin", Title: "Loading", Message: "packages"})
	busy := lspStatusLabel(langclient.LSPServerInfo{Name: langserver.Gopls, State: lsp.Ready, Progress: "Loading: packages"})
	wait("语言服务器的进度", func() bool { tt.Frame(); return shows(tt, busy) })
	accessCheck(t, tt, "状态栏的语言服务器（进度）")
	srv.Progress("load", lsp.WorkDoneProgress{Kind: "end"})
	wait("进度完了", func() bool { tt.Frame(); return shows(tt, ready) })

	// 语言服务器的写操作：光标旁问新名字的框、改到别的仓库时的重构预览（按仓库分组的文件列表、diff、取消 / 应用）、代码操作列表（带灰掉的）
	usePath := filepath.Join(clean.Root, "use.go")
	if err := os.WriteFile(usePath, []byte("package clean\n\nvar _ = add\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv.Index(lsp.FileURI(usePath), "package clean\n\nvar _ = add\n")
	at := strings.Index(uitest.Text(sd), "func add") + len("func a")
	uitest.Select(sd, at, at)
	a.Exec("editor.rename")
	wait("问新名字", func() bool {
		tt.Frame()
		return uitest.RenameBox(a) != nil && tt.Focused(i18n.T("新名字"))
	})
	accessCheck(t, tt, "改名的输入框")
	*uitest.RenameBox(a).Input() = "plus"
	a.LSP().AcceptRename(uitest.RenameBox(a))
	wait("重构预览", func() bool {
		tt.Frame()
		cur := a.Ed().CurrentDoc()
		return cur != nil && uitest.Kind(cur) == docs.RefactorPreview && uitest.DiffModel(cur) != nil && shows(tt, i18n.T("应用改动"))
	})
	accessCheck(t, tt, "重构预览")
	// 开着的文件在预览之后又改了：顶栏换成“不能应用”和原因
	orig := uitest.Text(sd)
	uitest.Buf(sd).Edit(text.Edit{Start: 0, End: 0, Text: "// x\n"})
	wait("不能应用的预览", func() bool { tt.Frame(); return shows(tt, i18n.T("不能应用")) })
	accessCheck(t, tt, "不能应用的重构预览")
	a.LSP().CancelRefactor(a.Ed().CurrentDoc())
	uitest.Buf(sd).Edit(text.Edit{Start: 0, End: len(uitest.Text(sd)), Text: orig})
	tt.Frame()
	a.Exec("editor.codeAction")
	wait("代码操作列表", func() bool {
		tt.Frame()
		return uitest.ActionMenu(a) != nil && shows(tt, lsptest.DisabledReason)
	})
	accessCheck(t, tt, "代码操作菜单")
	a.LSP().CloseEditBox()
	tt.Frame()

	// 一个文件交给两个语言服务器（ty + ruff）：状态栏那一项写两个名字，点开的菜单重启、停止两个一起
	if err := os.WriteFile(filepath.Join(work.Root, "src", "c.py"), []byte("x = 1  # BAD\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lspOn(t, a, langserver.Gopls, langserver.TyServer, langserver.Ruff)
	pd := a.Ed().OpenFile(r, "src/c.py", true)
	wait("读好 c.py", func() bool { return uitest.Ready(pd) })
	both := lspStatusesLabel([]langclient.LSPServerInfo{{Name: langserver.TyServer, State: lsp.Ready}, {Name: langserver.Ruff, State: lsp.Ready}})
	wait("两个语言服务器就绪", func() bool { tt.Frame(); return shows(tt, both) })
	accessCheck(t, tt, "状态栏的两个语言服务器")
	mustClick(t, tt, both)
	if tt.Menu() == nil || !slices.Contains(shownMenu(t, tt), i18n.Tf("停止 %s", "ty, ruff")) {
		t.Fatal("两个语言服务器那一项的菜单")
	}
	accessCheck(t, tt, "两个语言服务器的菜单")
	tt.CloseMenu()
	a.Ed().OpenFile(r, "src/a.go", true)
	tt.Frame()

	// 普通文件夹：标题栏的"无 Git"和灰掉的按钮、Git 栏的仓库头、历史的提示
	plain := t.TempDir()
	os.WriteFile(filepath.Join(plain, "a.txt"), []byte("一\n"), 0o644)
	if err := a.Repos().AddRepoDir(plain); err != nil {
		t.Fatal(err)
	}
	pr := uitest.Repos(a)[len(uitest.Repos(a))-1]
	wait("普通文件夹", func() bool { return uitest.RepoLoaded(pr) && uitest.Plain(pr) && !uitest.RepoLoading(pr) })
	a.UseRepo(pr)
	a.Hist().SetHistAll(false)
	a.Exec("view.git")
	accessCheck(t, tt, "普通文件夹 + Git 栏")
	if !tt.HasText(i18n.T("这个文件夹不是 Git 仓库")) || !tt.HasText(i18n.T("无 Git")) {
		t.Error("普通文件夹：历史没有提示、标题栏没有\"无 Git\"")
	}

	// 语言服务器页：有一个自定义服务器（它那一块）、添加那一块有被拒的原因
	if err := a.LSP().LSPAddCustom(langserver.Custom{Name: "zz", Command: "zzls", Exts: []string{".zz"}}, true); err != nil {
		t.Fatal(err)
	}
	st := newTester(t, SettingsView(a), 600, 480)
	st.SetLocale(i18n.Locale())
	for i, page := range settingsPages {
		if i > 0 {
			mustClick(t, st, i18n.T(page))
		}
		accessCheck(t, st, "设置 · "+page)
	}
	// 改过几项：短竖线、“恢复默认值”、只看改过的；恢复默认的确认画在设置窗口上
	set := uitest.Settings(a)
	size, tools := set.EditorSize, set.Formatters
	set.EditorSize, set.Formatters = 20, map[string]string{"Go": "goimports", "Nim": "nimpretty"}
	a.Prefs().SettingsChanged()
	mustClick(t, st, i18n.T("更多"))
	if err := st.ChooseMenuItem(i18n.T("只看改过的")); err != nil {
		t.Fatal(err)
	}
	st.Frame()
	if _, ok := st.Access(i18n.Tf("把“%s”放回默认", i18n.T("字号"))); !ok {
		t.Error("改过的字号没有“恢复默认值”")
	}
	accessCheck(t, st, "设置 · 只看改过的")
	a.Win().AtSettings(true)
	a.Prefs().ResetSettings()
	wait("问恢复默认", func() bool { st.Frame(); return st.HasText(i18n.T("恢复默认设置？")) })
	accessCheck(t, st, "设置 · 上面的弹窗")
	a.Win().Cancel()
	a.Win().AtSettings(false)
	set.EditorSize, set.Formatters = size, tools
	a.Prefs().SettingsChanged()
	// 语言服务器页的几种样子：都收着（上面已查）；展开一个内置的、一个自定义的；添加表开着、有被拒的原因。
	// 窗口高一点，展开的都画得出来。
	lt := newTester(t, SettingsView(a), 600, 1400)
	settingsFormOf(a.W.Proc).lspFormOf(uitest.Settings(a), "").err = langclient.LSPCustomErrorText(langserver.ErrCustomNoExt)
	lt.SetLocale(i18n.Locale())
	lt.Frame()
	mustClick(t, lt, i18n.T(lspPageName))
	accessCheck(t, lt, "语言服务器 · 收着")
	mustClick(t, lt, i18n.Tf("展开 %s", langserver.Gopls))
	accessCheck(t, lt, "语言服务器 · 展开内置的")
	mustClick(t, lt, i18n.Tf("展开 %s", "zz"))
	accessCheck(t, lt, "语言服务器 · 展开自定义的")
	mustClick(t, lt, i18n.T(lspAddLabel))
	if !lt.HasText(langclient.LSPCustomErrorText(langserver.ErrCustomNoExt)) {
		t.Errorf("添加表开着时没有被拒的原因：%q", lt.Texts())
	}
	accessCheck(t, lt, "语言服务器 · 添加表开着、有错")
}
