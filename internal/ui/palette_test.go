package ui

import (
	"os"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// 快速打开 / 命令面板：⌘P 敲名字回车固定打开、焦点给编辑器；:行号 跳行；点标题栏的按钮和列表里的一项；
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
	mustText(t, tt, "敲文件名在所有仓库里找")
	tt.Type("a.tx")
	tt.Frame()
	mustText(t, tt, "打开 demo/a.txt")
	if len(uitest.PaletteItems(a)) != 1 {
		t.Fatalf("a.tx 应只匹配 a.txt：%d 项", len(uitest.PaletteItems(a)))
	}
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	d := a.Ed().CurrentDoc()
	if uitest.PaletteOpen(a) || d == nil || uitest.Rel(d) != "a.txt" || !uitest.Pinned(d) {
		t.Fatalf("回车没固定打开 a.txt：open=%v doc=%+v", uitest.PaletteOpen(a), d)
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

	// 标题栏的"快速打开"：空着时列最近打开的以外的……只有 a.txt 打开过，所以只有提示；
	// 敲 readme 点那一项
	mustClick(t, tt, "快速打开")
	tt.Frame()
	if !uitest.PaletteOpen(a) || !tt.Focused(input) {
		t.Fatal("点标题栏的快速打开没打开面板")
	}
	tt.Type("readme")
	tt.Frame()
	mustClickRow(t, tt, "打开 demo/README.md")
	tt.Frame()
	if c := a.Ed().CurrentDoc(); uitest.PaletteOpen(a) || c == nil || uitest.Rel(c) != "README.md" {
		t.Fatalf("点一项没打开 README.md：open=%v", uitest.PaletteOpen(a))
	}
	// 现在空着打开列出最近的 a.txt
	tt.Key(wui.Cmd, wui.KeyP)
	tt.Frame()
	mustText(t, tt, "最近打开")
	mustText(t, tt, "打开 demo/a.txt")
	// Esc 关掉
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	if uitest.PaletteOpen(a) || tt.HasText("最近打开") {
		t.Fatal("Esc 没关掉面板")
	}

	// ⇧⌘P：命令，显示分组和快捷键；↓↓ 选第三项，回车执行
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
	if len(uitest.PaletteItems(a)) != 5 || uitest.ItemText(uitest.PaletteItems(a)[0]) != "侧栏" || uitest.ItemText(uitest.PaletteItems(a)[2]) != "右栏（历史）" || uitest.ItemKind(uitest.PaletteItems(a)[4]) != app.ItemTerm {
		t.Fatalf(">栏：%+v", uitest.PaletteItems(a))
	}
	right := uitest.RightBar(a)
	tt.Key(0, wui.KeyDown)
	tt.Key(0, wui.KeyDown)
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	if uitest.PaletteOpen(a) || uitest.RightBar(a) == right {
		t.Fatalf("回车没执行第三项：open=%v right=%v", uitest.PaletteOpen(a), uitest.RightBar(a))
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
