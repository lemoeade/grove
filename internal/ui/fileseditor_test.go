package ui

import (
	"bytes"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/textenc"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 文件与编辑器的小功能：树里拖动、访达拖入、被忽略的行、编码条、大纲、保存整理。都在临时仓库里。

// ⌘S 按设置整理：去掉行尾空白（光标所在的行不动），toast 说整理了几行。
func TestTidySave(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	os.WriteFile(filepath.Join(root, "t.txt"), []byte("a  \nb  \nc"), 0o644)
	a, tt, wait := newUI(t, ws, "")
	uitest.Settings(a).TrimTrailing, uitest.Settings(a).FinalNewline = true, true
	r := uitest.Repos(a)[0]
	d := a.Ed().OpenFile(r, "t.txt", true)
	wait("读好", func() bool { return uitest.Buf(d) != nil })
	mustClickRow(t, tt, "编辑 t.txt")
	uitest.Select(d, 5, 5) // 第二行的 b 后面
	tt.Type("!")
	tt.Frame()
	tt.Key(wui.Cmd, wui.KeyS)
	tt.Frame()
	if got, _ := os.ReadFile(filepath.Join(root, "t.txt")); string(got) != "a\nb!  \nc\n" || d.Modified() {
		t.Fatalf("⌘S 整理后：%q", got)
	}
	mustText(t, tt, "已保存 t.txt · 整理了 2 行")
	wait("保存后", uitest.Idle(r))
}

// filesUI 开好文件树：root 是仓库，等到 want 出现在树里。
func filesUI(t *testing.T, ws string, want string) (*app.App, *uitest.Tester, func(string, func() bool)) {
	t.Helper()
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Ed().ShowSidebar(workspace.ModeFiles)
	a.Repos().RefreshRepo(r, app.WhyManual)
	a.Tree().EnsureFiles(r)
	wait("文件树", func() bool { return uitest.Idle(r)() && uitest.Files(r).Loaded && tt.HasText(want) })
	return a, tt, wait
}

// chooseRow 点一下树里的 name 选中它（单击会预览），再把标签都关掉，免得标签上的名字比树里的先被找到。
func chooseRow(t *testing.T, a *app.App, tt *uitest.Tester, name string) {
	t.Helper()
	mustClickRow(t, tt, name)
	a.Exec("file.closeAll")
	tt.Frame()
}

// 拖选中的文件到目录行上：拖在上面时那行高亮，松手移过去；拖到列表空着的地方是移到仓库根（只有一个仓库，
// 没有仓库行；好几个仓库时拖到仓库行，见 TestTreeDragToRepoRow）；拖目录先问；
// 从访达拖到目录行上先问再复制；筛选时不能拖（按住拖是拖着选）。
func TestTreeDragMove(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	for _, p := range []string{"lib/x.txt", "docs/n.md"} {
		os.MkdirAll(filepath.Join(root, filepath.Dir(p)), 0o755)
		os.WriteFile(filepath.Join(root, p), []byte(p+"\n"), 0o644)
	}
	a, tt, wait := filesUI(t, ws, "docs")
	r := uitest.Repos(a)[0]

	chooseRow(t, a, tt, "u.txt")
	lib, _ := tt.Find("lib")
	f, _ := tt.Find("u.txt")
	scale := float32(tt.Image().Bounds().Dx()) / 1440
	px := func() color.RGBA { // lib 那行靠右的底色（Find 到的是整行）
		return tt.Image().RGBAAt(int((lib.X+lib.W*0.8)*scale), int((lib.Y+lib.H/2)*scale))
	}
	x0, y0, x1, y1 := f.X+f.W/2, f.Y+f.H/2, lib.X+lib.W/2, lib.Y+lib.H/2
	tt.Move(x1, y1)
	tt.Frame()
	hover := px()
	tt.Press(x0, y0)
	for k := 1; k <= 4; k++ {
		s := float32(k) / 4
		tt.Move(x0+(x1-x0)*s, y0+(y1-y0)*s)
	}
	tt.Frame()
	if over := px(); over == hover {
		t.Errorf("拖在目录行上没有高亮：%v", over)
	}
	tt.Release(x1, y1)
	tt.Frame()
	if a.Win().Confirming() != nil || !testutil.Exists(filepath.Join(root, "lib", "u.txt")) || testutil.Exists(filepath.Join(root, "u.txt")) {
		t.Fatalf("一个干净的文件应直接移过去：confirm=%+v", a.Win().Confirming())
	}
	wait("树里 lib 展开、选中移过去的", func() bool {
		row, ok := a.Tree().TreeRowAt(uitest.TreeSel(a))
		return uitest.Idle(r)() && ok && row.Path == "lib/u.txt" && tt.HasText("x.txt")
	})

	// 拖到空着的地方：回到仓库根（它已经选中了）
	tt.Frame()
	dragAt(t, tt, "u.txt", blankX, blankY)
	if !testutil.Exists(filepath.Join(root, "u.txt")) {
		t.Fatal("拖到空着的地方没移到仓库根")
	}
	wait("树里", func() bool { return uitest.Idle(r)() && uitest.Files(r).Has("u.txt") })

	// 目录：先问，点"移动"才移
	chooseRow(t, a, tt, "docs")
	dragTo(t, tt, "docs", "lib", 0.5)
	if a.Win().Confirming() == nil || uitest.ConfirmTitle(a) != "把 docs 移到 lib？" || !testutil.Exists(filepath.Join(root, "docs")) {
		t.Fatalf("拖目录没先问：%+v", a.Win().Confirming())
	}
	mustClickRow(t, tt, "移动")
	if a.Win().Confirming() != nil || !testutil.Exists(filepath.Join(root, "lib", "docs", "n.md")) {
		t.Fatal("点了移动没移")
	}
	wait("树里", func() bool { return uitest.Idle(r)() && uitest.Files(r).Has("lib/docs/n.md") })

	// 从访达拖到目录行上：先问，点"复制"才复制
	out := t.TempDir()
	os.WriteFile(filepath.Join(out, "z.txt"), []byte("z\n"), 0o644)
	lib, _ = tt.Find("lib")
	if !tt.DropFiles(lib.X+lib.W/2, lib.Y+lib.H/2, filepath.Join(out, "z.txt")) {
		t.Fatal("目录行没接访达拖来的文件")
	}
	if a.Win().Confirming() == nil || uitest.ConfirmTitle(a) != "把 1 项复制到 lib？" {
		t.Fatalf("访达拖来的没先问：%+v", a.Win().Confirming())
	}
	mustClickRow(t, tt, "复制")
	wait("复制进来", func() bool { return uitest.Idle(r)() && uitest.Files(r).Has("lib/z.txt") })
	if !testutil.Exists(filepath.Join(out, "z.txt")) {
		t.Error("复制把原来的拿走了")
	}

	// 筛选时：没有目录行可放，按住选中的行拖是拖着选，不移动
	a.Tree().SetFilter("txt")
	wait("筛选", func() bool { return tt.HasText("z.txt") && !tt.HasText("docs") })
	chooseRow(t, a, tt, "a.txt")
	dragTo(t, tt, "a.txt", "z.txt", 0.5)
	if a.Win().Confirming() != nil || !testutil.Exists(filepath.Join(root, "a.txt")) || uitest.TreeChosen(a).Len() < 2 {
		t.Fatalf("筛选时拖了：confirm=%v 选中 %d", a.Win().Confirming() != nil, uitest.TreeChosen(a).Len())
	}
}

// 好几个仓库时把文件拖到仓库行上是移到那个仓库的根。
func TestTreeDragToRepoRow(t *testing.T) {
	repo := testutil.NewRepo(t, "first")
	repo.Write("lib/x.txt", "x\n")
	repo.Commit("base")
	other := testutil.NewRepo(t, "second")
	other.Write("b.txt", "b\n")
	other.Commit("base")
	a, tt, wait := filesUI(t, testutil.Workspace(t, repo.Root, other.Root), "lib")
	r := uitest.Repos(a)[0]
	a.Tree().Reveal(r, "lib/x.txt")
	wait("lib 展开", func() bool { tt.Frame(); return tt.HasText("x.txt") })
	chooseRow(t, a, tt, "x.txt")
	dragTo(t, tt, "x.txt", "first（仓库）", 0.5)
	if !testutil.Exists(filepath.Join(repo.Root, "x.txt")) || testutil.Exists(filepath.Join(repo.Root, "lib", "x.txt")) {
		t.Fatal("拖到仓库行没移到仓库根")
	}
}

// 从文件树拖到编辑器区：文件在那一组开成固定标签；只有目录时盖一层不可放的光标（底下是编辑器，本来是 I 形），松手什么都
// 不开，拖出去光标就恢复。
func TestTreeDragToEditor(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	os.MkdirAll(filepath.Join(root, "docs"), 0o755)
	os.WriteFile(filepath.Join(root, "docs", "n.md"), []byte("n\n"), 0o644)
	a, tt, wait := filesUI(t, ws, "docs")
	r := uitest.Repos(a)[0]
	d := a.Ed().OpenFile(r, "a.txt", true)
	wait("读好 a.txt", func() bool { tt.Frame(); return uitest.Ready(d) })
	ed, ok := tt.Find("编辑 a.txt")
	if !ok {
		t.Fatal("编辑器没画")
	}
	x, y := ed.X+ed.W/2, ed.Y+ed.H/2
	tt.Move(x, y)
	tt.Frame()
	if tt.Cursor() != style.CursorText {
		t.Fatalf("编辑器上的光标是 %v", tt.Cursor())
	}

	drag := func(path string) wui.Rect {
		a.Tree().Reveal(r, path) // 拖得动的是选中的行
		tt.Frame()
		tt.Frame()
		b := pathBox(t, a, path)
		tt.Press(b.X+b.W/2, b.Y+b.H/2)
		tt.Move(b.X+b.W/2+8, b.Y+b.H/2)
		tt.Move(x-5, y)
		tt.Frame()
		tt.Move(x, y)
		tt.Frame()
		return b
	}
	from := drag("docs")
	if tt.Cursor() != style.CursorNotAllowed {
		t.Errorf("拖着目录时编辑器上的光标是 %v，应是不可放", tt.Cursor())
	}
	tt.Move(from.X+from.W/2, from.Y+from.H/2)
	tt.Frame()
	if tt.Cursor() == style.CursorNotAllowed {
		t.Error("拖回文件树，光标还是不可放")
	}
	tt.Move(x, y)
	tt.Release(x, y)
	tt.Frame()
	if n := len(uitest.Docs(a)); n != 1 {
		t.Fatalf("放下目录不该开标签：%d 个", n)
	}
	if tt.Move(x+1, y); tt.Cursor() != style.CursorText {
		t.Errorf("放下目录之后编辑器上的光标是 %v", tt.Cursor())
	}

	drag("u.txt")
	if tt.Cursor() == style.CursorNotAllowed {
		t.Error("拖着文件时光标不该是不可放")
	}
	tt.Release(x, y)
	tt.Frame()
	if cur := a.Ed().CurrentDoc(); cur == nil || uitest.Rel(cur) != "u.txt" || len(uitest.Docs(a)) != 2 {
		t.Fatalf("放下 u.txt 没开：当前 %v，%d 个标签", uitest.Title(cur), len(uitest.Docs(a)))
	}
}

// 显示被忽略的文件：开了灰行出现（目录点箭头读一层），快速打开不含它们；关掉就没了。
func TestIgnoredRows(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	os.WriteFile(filepath.Join(root, ".gitignore"), []byte("build/\n*.log\n"), 0o644)
	os.WriteFile(filepath.Join(root, "debug.log"), []byte("log\n"), 0o644)
	os.MkdirAll(filepath.Join(root, "build", "obj"), 0o755)
	os.WriteFile(filepath.Join(root, "build", "out.bin"), []byte("bin\n"), 0o644)
	a, tt, wait := filesUI(t, ws, ".gitignore")
	r := uitest.Repos(a)[0]
	if tt.HasText("debug.log") || tt.HasText("build") {
		t.Fatal("默认不该显示被忽略的")
	}

	a.Exec("files.ignored")
	if !uitest.Settings(a).ShowIgnored {
		t.Fatal("开关没开")
	}
	wait("灰行", func() bool { return tt.HasText("debug.log") && tt.HasText("build") })
	if tt.HasText("out.bin") {
		t.Fatal("被忽略的目录不该一开始就读")
	}
	mustClickRow(t, tt, "展开 build")
	wait("读一层", func() bool { return tt.HasText("out.bin") && tt.HasText("obj") })

	a.Palette().OpenPalette("")
	tt.Frame()
	tt.Type("debug")
	tt.Frame()
	for _, it := range uitest.PaletteItems(a) {
		if uitest.ItemKind(it) == app.ItemFile {
			t.Errorf("快速打开里有被忽略的：%q", uitest.ItemText(it))
		}
	}
	a.Palette().ClosePalette()

	a.Exec("files.ignored")
	wait("灰行没了", func() bool { return !tt.HasText("debug.log") && !tt.HasText("out.bin") && uitest.Files(r).Loaded })
}

// @ 面板找符号，回车跳过去。
func TestSymbolPalette(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	os.WriteFile(filepath.Join(root, "doc.md"), []byte("# 标题\n\n## 第一节\n\n正文\n"), 0o644)
	a, tt, wait := newUI(t, ws, "")
	d := a.Ed().OpenFile(uitest.Repos(a)[0], "doc.md", true)
	wait("读好", func() bool { return uitest.Buf(d) != nil })
	a.Palette().OpenPalette("@")
	tt.Frame()
	tt.Type("第一")
	tt.Frame()
	if len(uitest.PaletteItems(a)) != 1 || uitest.ItemKind(uitest.PaletteItems(a)[0]) != app.ItemSymbol {
		t.Fatalf("@第一：%+v", uitest.PaletteItems(a))
	}
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	if p := d.CaretPos(); uitest.PaletteOpen(a) || p.Line != 2 {
		t.Fatalf("@ 回车没跳过去：行 %d", p.Line+1)
	}
}

// 编码：GB18030 能编辑、没有条；编不回原样的（单独的 0x80）只读，"转成 UTF-8…"先问（多一句提醒）再转；
// Big5 只读、有"换编码…"，状态栏的编码点开能换：按 UTF-8、GB18030 解不通也打开、条上说明，
// "自动识别编码重新打开"回到 Big5，文件不动。认不出的只有说明。
func TestEncodingBar(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	enc := func(e encoding.Encoding, s string) []byte {
		b, err := e.NewEncoder().Bytes([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	os.WriteFile(filepath.Join(root, "gb.txt"), enc(simplifiedchinese.GB18030, "中文\n"), 0o644)
	os.WriteFile(filepath.Join(root, "lossy.txt"), append(enc(simplifiedchinese.GB18030, "中文"), 0x80, '\n'), 0o644)
	os.WriteFile(filepath.Join(root, "tw.txt"), enc(traditionalchinese.Big5, "設定檔讀取失敗時，程式會回傳錯誤並記錄日誌。\n"), 0o644)
	os.WriteFile(filepath.Join(root, "bad.txt"), []byte{0x80, 0x80, 0xFF, '\n'}, 0o644)
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]

	g := a.Ed().OpenFile(r, "gb.txt", true)
	wait("读好", func() bool { return uitest.Buf(g) != nil })
	tt.Frame()
	if _, ok := tt.Find("编码 GB18030"); !ok || g.ReadOnly() || !g.Editable() || tt.HasText("换编码…") {
		t.Fatalf("GB18030 应能编辑、没有条：只读 %v", g.ReadOnly())
	}

	d := a.Ed().OpenFile(r, "lossy.txt", true)
	wait("读好", func() bool { return uitest.Buf(d) != nil })
	tt.Frame()
	mustText(t, tt, "按 GB18030 解码显示，有编回去和原来不一样的字节，只读")
	if !d.ReadOnly() || !uitest.Lossy(d) {
		t.Fatalf("编不回原样的应只读：%v %v", d.ReadOnly(), uitest.Lossy(d))
	}
	mustClickRow(t, tt, "转成 UTF-8…")
	if a.Win().Confirming() == nil || uitest.ConfirmTitle(a) != "把 lossy.txt 转成 UTF-8 保存？" || !strings.Contains(uitest.ConfirmMsg(a), "0x80") {
		t.Fatalf("没先问，或没提醒字节会变：%+v", a.Win().Confirming())
	}
	mustClickRow(t, tt, "转换")
	if got, _ := os.ReadFile(filepath.Join(root, "lossy.txt")); string(got) != "中文€\n" || uitest.Enc(d) != textenc.UTF8 || d.ReadOnly() {
		t.Fatalf("转完：%q %q", got, uitest.Enc(d))
	}
	tt.Frame()
	if tt.HasText("存不回原样") || !tt.HasText("lossy.txt 已转成 UTF-8") {
		t.Errorf("转完条还在，或没有提示：%q", uitest.Toast(a))
	}
	if _, ok := tt.Find("编码 UTF-8"); !ok {
		t.Error("状态栏没换成 UTF-8")
	}

	w := a.Ed().OpenFile(r, "tw.txt", true)
	wait("读好", func() bool { return uitest.Buf(w) != nil })
	tt.Frame()
	if tt.HasText("换编码…") || w.ReadOnly() || !w.Editable() { // 编得回原样的 Big5 能编辑，没有只读条
		t.Fatalf("Big5 应能编辑、没有条：只读 %v", w.ReadOnly())
	}
	mustClickRow(t, tt, "编码 Big5")
	if m := shownMenu(t, tt); !slices.Contains(m, "用别的编码重新打开") || !slices.Contains(m, "Shift_JIS") || !slices.Contains(m, "转成 UTF-8…") || slices.Contains(m, "自动识别编码重新打开") {
		t.Fatalf("状态栏编码的菜单：%q", m)
	}
	if err := chooseMenu(t, tt, "UTF-8"); err != nil {
		t.Fatal(err)
	}
	wait("按 UTF-8 重开", func() bool {
		return uitest.Enc(w) == textenc.UTF8 && tt.HasText("按 UTF-8 解码有解不出来的字节，只读")
	})
	if !w.ReadOnly() || w.Convertible() || tt.HasText("转成 UTF-8…") {
		t.Error("解不通的应只读、不能转")
	}
	mustClickRow(t, tt, "换编码…")
	if err := chooseMenu(t, tt, "GB18030"); err != nil {
		t.Fatal(err)
	}
	wait("按 GB18030 重开", func() bool {
		return uitest.Enc(w) == textenc.GB18030 && tt.HasText("按 GB18030 解码有解不出来的字节，只读")
	})
	if !w.ReadOnly() || uitest.ForcedEnc(w) != textenc.GB18030 {
		t.Errorf("Big5 的“，”（A1 41）这些落在 GB18030 的用户区，应只读：只读 %v，%q", w.ReadOnly(), uitest.ForcedEnc(w))
	}
	mustClickRow(t, tt, "编码 GB18030")
	if err := chooseMenu(t, tt, "自动识别编码重新打开"); err != nil {
		t.Fatal(err)
	}
	wait("自动识别", func() bool {
		return uitest.Enc(w) == textenc.Big5 && uitest.ForcedEnc(w) == "" && !w.ReadOnly() && !tt.HasText("换编码…")
	})
	if got, _ := os.ReadFile(filepath.Join(root, "tw.txt")); !bytes.Equal(got, enc(traditionalchinese.Big5, "設定檔讀取失敗時，程式會回傳錯誤並記錄日誌。\n")) {
		t.Error("换编码把文件改了")
	}

	b := a.Ed().OpenFile(r, "bad.txt", true)
	wait("读好", func() bool { return uitest.Buf(b) != nil && tt.HasText("编码不明") })
	if tt.HasText("转成 UTF-8…") || !b.ReadOnly() {
		t.Error("认不出的文件不该能转、应只读")
	}
}
