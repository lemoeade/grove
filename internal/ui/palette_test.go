package ui

import (
	"os"
	"path/filepath"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// 快速打开 / 命令面板：⌘P 敲名字回车固定打开；点标题栏的按钮和列表里的一项；
// ⇧⌘P 找命令、↓ 选、回车执行；Esc 关掉。
func TestPalette(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	input := "快速打开或命令"

	tt.Key(wui.Cmd, wui.KeyP)
	tt.Frame()
	if !uitest.PaletteOpen(a) || !tt.Focused(input) {
		t.Fatalf("⌘P 后面板没开或输入框没焦点：open=%v", uitest.PaletteOpen(a))
	}
	wait("文件列表", func() bool { return uitest.Files(r).Loaded })
	tt.Frame()
	if n := uitest.PaletteNote(a); len(uitest.PaletteItems(a)) != 0 || n != "" { // 第一次用：只有输入框和里面的灰字
		t.Fatalf("没打开过文件时该什么都不列：%d 项 %q", len(uitest.PaletteItems(a)), n)
	}
	tt.Type("a.tx")
	tt.Frame()
	mustText(t, tt, "打开 a.txt")
	if len(uitest.PaletteItems(a)) != 1 {
		t.Fatalf("a.tx 应只匹配 a.txt：%d 项", len(uitest.PaletteItems(a)))
	}
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	d := a.Ed().CurrentDoc()
	if uitest.PaletteOpen(a) || d == nil || uitest.Rel(d) != "a.txt" || !uitest.Pinned(d) {
		t.Fatalf("回车没固定打开 a.txt：open=%v doc=%+v", uitest.PaletteOpen(a), d)
	}

	// 标题栏的"快速打开"：空着时列最近打开的以外的……只有 a.txt 打开过，所以只有提示；
	// 敲 readme 点那一项
	mustClick(t, tt, "快速打开")
	tt.Frame()
	if !uitest.PaletteOpen(a) || !tt.Focused(input) {
		t.Fatal("点标题栏的快速打开没打开面板")
	}
	tt.Type("readme")
	tt.Frame()
	mustClickRow(t, tt, "打开 README.md")
	tt.Frame()
	if c := a.Ed().CurrentDoc(); uitest.PaletteOpen(a) || c == nil || uitest.Rel(c) != "README.md" {
		t.Fatalf("点一项没打开 README.md：open=%v", uitest.PaletteOpen(a))
	}
	// 现在空着打开列出最近的 a.txt
	tt.Key(wui.Cmd, wui.KeyP)
	tt.Frame()
	mustText(t, tt, "最近打开")
	mustText(t, tt, "打开 a.txt")
	// Esc 关掉
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	if uitest.PaletteOpen(a) || tt.HasText("最近打开") {
		t.Fatal("Esc 没关掉面板")
	}

	// ⇧⌘P：命令，显示分组和快捷键；↓↓↓↓ 选第五项，回车执行
	tt.Key(wui.Cmd|wui.Shift, wui.KeyP)
	tt.Frame()
	if !uitest.PaletteOpen(a) || uitest.PaletteText(a) != ">" || !tt.Focused(input) {
		t.Fatalf("⇧⌘P：open=%v text=%q", uitest.PaletteOpen(a), uitest.PaletteText(a))
	}
	mustText(t, tt, "命令 打开文件…")
	tt.Type("栏")
	tt.Frame()
	mustText(t, tt, "命令 侧栏")
	mustText(t, tt, "⌘B")
	// 5 个命令，名字里有“栏”的设置，最后是在终端运行
	if items := uitest.PaletteItems(a); len(items) < 7 || uitest.ItemText(items[0]) != "侧栏" || uitest.ItemText(items[4]) != "右栏（历史）" || uitest.ItemKind(items[5]) != app.ItemSetting || uitest.ItemKind(items[len(items)-1]) != app.ItemTerm {
		t.Fatalf(">栏：%+v", uitest.PaletteItems(a))
	}
	right := uitest.RightBar(a)
	tt.Key(0, wui.KeyDown)
	tt.Key(0, wui.KeyDown)
	tt.Key(0, wui.KeyDown)
	tt.Key(0, wui.KeyDown)
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	if uitest.PaletteOpen(a) || uitest.RightBar(a) == right {
		t.Fatalf("回车没执行第五项：open=%v right=%v", uitest.PaletteOpen(a), uitest.RightBar(a))
	}
}

// 命令面板里鼠标和键盘共用一个选中：指针动了选中才跟到它下面那行；指针不动时上下键移走的选中不会被拽回来，
// 面板开在不动的指针下面也不抢选中。WORKBENCH_SHOT=目录 时顺带存一张 palette-commands.png。
func TestPaletteMouseFollows(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, _ := newUI(t, ws, "")
	row := func(i int) wui.Rect {
		t.Helper()
		r, ok := tt.Find("命令 " + uitest.ItemText(uitest.PaletteItems(a)[i]))
		if !ok {
			t.Fatalf("找不到第 %d 行 %q", i, uitest.ItemText(uitest.PaletteItems(a)[i]))
		}
		return r
	}
	a.Palette().OpenPalette(">")
	tt.Frame()
	tt.Frame()
	if len(uitest.PaletteItems(a)) <= paletteRows {
		t.Fatalf("命令应多于 %d 项（要出滚动条）：%d", paletteRows, len(uitest.PaletteItems(a)))
	}
	r3 := row(3)
	tt.Move(r3.X+40, r3.Y+r3.H/2) // 指针第一次进面板：只记位置
	tt.Frame()
	if uitest.PaletteSel(a) != 0 {
		t.Fatalf("指针刚进面板不该改选中：sel=%d", uitest.PaletteSel(a))
	}
	tt.Move(r3.X+44, r3.Y+r3.H/2)
	tt.Frame()
	tt.Frame()
	if uitest.PaletteSel(a) != 3 {
		t.Fatalf("指针在第 3 行动了，选中应跟过去：sel=%d", uitest.PaletteSel(a))
	}
	tt.Key(0, wui.KeyDown)
	tt.Frame()
	tt.Frame()
	if uitest.PaletteSel(a) != 4 {
		t.Fatalf("↓ 后选中应是 4（指针不动不拽回来）：sel=%d", uitest.PaletteSel(a))
	}
	r1 := row(1)
	tt.Move(r1.X+44, r1.Y+r1.H/2)
	tt.Frame()
	tt.Frame()
	if uitest.PaletteSel(a) != 1 {
		t.Fatalf("指针移到第 1 行，选中应跟过去：sel=%d", uitest.PaletteSel(a))
	}
	if dir := os.Getenv("WORKBENCH_SHOT"); dir != "" {
		tt.SetScale(2)
		writeShot(t, tt, dir, "palette-commands.png")
	}
	// 重开：指针还停在列表上，选中从第一项开始
	a.Palette().ClosePalette()
	tt.Frame()
	a.Palette().OpenPalette(">")
	tt.Frame()
	tt.Frame()
	if uitest.PaletteSel(a) != 0 {
		t.Fatalf("重开面板时指针没动，不该抢选中：sel=%d", uitest.PaletteSel(a))
	}
}

// TestPaletteSnippetDeletedRows：">snip " 和 ">restore " 的结果行要画出字来（前缀和说明、文件名和几条历史），不是一条空行。
func TestPaletteSnippetDeletedRows(t *testing.T) {
	r0 := testutil.NewRepo(t, "pal")
	r0.Write("y.go", "package main\n\n")
	r0.Write("sub/gone.txt", "旧的\n")
	r0.Commit("初始")
	state := t.TempDir()
	if err := os.MkdirAll(filepath.Join(state, "snippets"), 0o755); err != nil {
		t.Fatal(err)
	}
	snip := `{"hello": {"prefix": "helsnip", "body": "fmt.Println(\"${1:hi}\")$0", "description": "打招呼的片段"}}`
	if err := os.WriteFile(filepath.Join(state, "snippets", "go.json"), []byte(snip), 0o644); err != nil {
		t.Fatal(err)
	}
	a, tt, wait := newUI(t, testutil.Workspace(t, r0.Root), state)
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))

	// 存一次 gone.txt（进本地历史），再把它删掉
	g := a.Ed().OpenFile(r, "sub/gone.txt", true)
	wait("读 gone.txt", func() bool { return uitest.Buf(g) != nil })
	uitest.Buf(g).Set("新的\n")
	a.Ed().WriteDoc(g, true)
	a.Ed().CloseDoc(g)
	if err := os.RemoveAll(filepath.Join(r0.Root, "sub")); err != nil {
		t.Fatal(err)
	}

	d := a.Ed().OpenFile(r, "y.go", true)
	wait("读 y.go", func() bool { return uitest.Buf(d) != nil })
	a.Palette().OpenPalette(">snip hel")
	// 片段目录在后台读（主线程上不碰磁盘）：读好了面板自己重算
	wait(">snip hel 的结果", func() bool {
		tt.Frame()
		items := uitest.PaletteItems(a)
		return len(items) == 1 && uitest.ItemKind(items[0]) == app.ItemSnippet
	})
	for _, s := range []string{"helsnip", "打招呼的片段"} {
		if !shows(tt, s) {
			t.Errorf(">snip 的行上没有 %q：%q", s, tt.Texts())
		}
	}
	a.Palette().ClosePalette()
	tt.Frame()

	a.Palette().OpenPalette(">restore gone")
	wait("读删掉的文件", func() bool {
		tt.Frame()
		items := uitest.PaletteItems(a)
		return len(items) == 1 && uitest.ItemKind(items[0]) == app.ItemDeleted
	})
	tt.Frame()
	it := uitest.PaletteItems(a)[0]
	for _, s := range []string{"gone.txt", uitest.ItemDetail(it)} {
		if !shows(tt, s) {
			t.Errorf(">restore 的行上没有 %q：%q", s, tt.Texts())
		}
	}
}

// 从快速打开打开文件后焦点给编辑器；:行号 在当前文件里跳行。要主区的编辑器。
func TestPaletteToEditor(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	tt.Key(wui.Cmd, wui.KeyP)
	tt.Frame()
	wait("文件列表", func() bool { return uitest.Files(r).Loaded })
	tt.Type("a.tx")
	tt.Frame()
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	d := a.Ed().CurrentDoc()
	if uitest.PaletteOpen(a) || d == nil || uitest.Rel(d) != "a.txt" {
		t.Fatalf("回车没打开 a.txt：open=%v doc=%+v", uitest.PaletteOpen(a), d)
	}
	wait("读 a.txt", func() bool { return uitest.Buf(d) != nil })
	tt.Frame()
	tt.Frame()
	tt.Type("新")
	tt.Frame()
	if !d.Modified() {
		t.Fatal("打开后焦点应在编辑器里（敲的字没进去）")
	}
	d.Exec(text.Undo)
	tt.Frame()

	// :行号 在当前文件里跳
	tt.Key(wui.Cmd, wui.KeyP)
	tt.Frame()
	tt.Type(":20")
	tt.Frame()
	mustText(t, tt, "跳到第 20 行")
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	if pos, _ := d.Cursor(); pos.Line != 19 || uitest.PaletteOpen(a) {
		t.Fatalf("光标在 %+v，open=%v", pos, uitest.PaletteOpen(a))
	}
}

// ⌘P 里文件、仓库、命令混着列：会改东西的命令排第一时没有选中的行，回车什么都不做，↓ 再回车才跑；敲仓库的名字回车切过去。
func TestPaletteMixed(t *testing.T) {
	a, tt, wait, web, _ := mixedPalette(t)
	r := uitest.Repos(a)[0]
	web.Write("src/app.ts", "changed\n")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("看到改动", func() bool { return uitest.Idle(r)() && uitest.Status(r).Count == 1 })

	tt.Key(wui.Cmd, wui.KeyP)
	tt.Frame()
	tt.Type("stash")
	tt.Frame()
	tt.Frame()
	mustText(t, tt, "会改东西，按 ↓ 再回车")
	mustText(t, tt, "命令 贮藏改动（stash）…")
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	if !uitest.PaletteOpen(a) || !uitest.Idle(r)() || uitest.Status(r).Count != 1 {
		t.Fatalf("没选中时回车不该做什么：open=%v idle=%v 改动 %d", uitest.PaletteOpen(a), uitest.Idle(r)(), uitest.Status(r).Count)
	}
	tt.Key(0, wui.KeyDown)
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	if uitest.PaletteOpen(a) {
		t.Fatal("↓ 再回车应执行并关掉面板")
	}
	mustText(t, tt, "贮藏 1 个文件") // 先开框，键盘在说明里
	tt.Key(0, wui.KeyEnter)
	wait("贮藏好", func() bool { return uitest.Idle(r)() && uitest.Status(r).Count == 0 })

	tt.Key(wui.Cmd, wui.KeyP)
	tt.Frame()
	tt.Type("api")
	tt.Frame()
	mustText(t, tt, "切到仓库 api")
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	if uitest.PaletteOpen(a) || a.Ws.Current() != uitest.Repos(a)[1] {
		t.Fatalf("回车没切到 api：open=%v", uitest.PaletteOpen(a))
	}
}

// mixedPalette 是有 web、api 两个仓库的窗口，状态和文件列表都读完了。
func mixedPalette(t *testing.T) (a *app.App, tt *uitest.Tester, wait func(string, func() bool), web, api *testutil.Repo) {
	t.Helper()
	web, api = testutil.NewRepo(t, "web"), testutil.NewRepo(t, "api")
	for _, f := range []string{"src/app.ts", "src/push.ts", "src/pushState.ts", "src/router.ts", "page/user/shell.ts", "README.md"} {
		web.Write(f, "x\n")
	}
	for _, f := range []string{"cmd/api/main.go", "internal/push/push.go", "internal/push/push_test.go", "go.mod"} {
		api.Write(f, "x\n")
	}
	web.Commit("Initial commit")
	api.Commit("Initial commit")
	a, tt, wait = newUI(t, testutil.Workspace(t, web.Root, api.Root), "")
	for _, r := range uitest.Repos(a) {
		a.Repos().RefreshRepo(r, app.WhyManual)
		a.Tree().EnsureFiles(r)
	}
	wait("读完两个仓库", func() bool {
		for _, r := range uitest.Repos(a) {
			if !uitest.Idle(r)() || !uitest.Files(r).Loaded {
				return false
			}
		}
		return true
	})
	return a, tt, wait, web, api
}

// TestScreenshotPaletteMix 是 ⌘P 一个框的截图（WORKBENCH_SHOT=目录 时才跑），浅色深色：
//
//	mix-file   敲 push：文件在前，命令在后
//	mix-hold   敲 stash：会改东西的命令排第一，不预选
//	mix-repo   敲 api：正好是仓库的名字
//	mix-help   敲 ?：全部找法
func TestScreenshotPaletteMix(t *testing.T) {
	dir := shotDir(t)
	a, tt, _, _, _ := mixedPalette(t)
	tt.SetScale(2)
	tt.SetTitleBar(shotBar)
	for _, dark := range []bool{false, true} {
		tt.SetDark(dark)
		for name, q := range map[string]string{"mix-file": "push", "mix-hold": "stash", "mix-repo": "api", "mix-empty": "", "mix-help": "?"} {
			a.Palette().OpenPalette(q)
			tt.Frame()
			tt.Frame()
			tone := "light"
			if dark {
				tone = "dark"
			}
			writeShot(t, tt, dir, name+"-"+tone+".png")
			a.Palette().ClosePalette()
			tt.Frame()
		}
	}
}
