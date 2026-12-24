package ui

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 预览和源码之间（app/mdplace.go）：⇧⌘V 两边带着位置和键盘，去一行换回源码，‹ › 记得看的是哪边，⌘F 去源码里找，
// 作用在看不见的源码上的命令不能用。

type mdRun struct {
	t    *testing.T
	a    *app.App
	tt   *uitest.Tester
	wait func(string, func() bool)
	r    *repo.Repo
}

// sectionLines 是 mdSections 里一节几行。
const sectionLines = 6

// mdSections 是 n 节的文档：第 i 节（从 0 起）的标题在第 2+i*sectionLines 行，字是"第 i 节"。
func mdSections(n int, para string) string {
	var b strings.Builder
	b.WriteString("点这里[去第 30 节](#第-30-节)看看\n\n")
	for i := range n {
		fmt.Fprintf(&b, "## 第 %d 节\n\n%s\n\n%s\n\n", i, para, para)
	}
	return b.String()
}

func newMDRun(t *testing.T, files map[string]string) *mdRun {
	t.Helper()
	one := testutil.NewRepo(t, "one")
	for f, s := range files {
		one.Write(f, s)
	}
	one.Commit("初始")
	a, tt, wait := newUI(t, testutil.Workspace(t, one.Root), "")
	uitest.SetBottomBar(a, false)
	return &mdRun{t: t, a: a, tt: tt, wait: wait, r: uitest.Repos(a)[0]}
}

func (m *mdRun) open(rel string) *docs.Doc {
	m.t.Helper()
	m.a.Ed().OpenFile(m.r, rel, true)
	d := m.a.Ed().CurrentDoc()
	m.wait("读 "+rel, func() bool { return uitest.Buf(d) != nil })
	m.settle()
	return d
}

// settle 等滚动、动画和跳转停下来。
func (m *mdRun) settle() {
	for range 6 {
		m.tt.Frame()
		m.tt.Advance(60 * time.Millisecond)
	}
	m.tt.Frame()
}

func (m *mdRun) key(mods wui.Modifiers, k wui.Key) {
	m.tt.Key(mods, k)
	m.settle()
}

func (m *mdRun) exec(id string) {
	m.a.Exec(id)
	m.settle()
}

// top 是 d 的预览顶上那一处对着源码的哪一行。
func (m *mdRun) top(d *docs.Doc) float64 {
	m.t.Helper()
	box, ok := m.tt.Find(i18n.Tf("预览 %s", uitest.Title(d)))
	if !ok {
		m.t.Fatal("没有预览")
	}
	src := d
	if app.IsSidePreview(d) {
		src = app.PreviewSource(d)
	}
	v := mdViewOf(d, src)
	v.blocks = v.laidBlocks()
	L, ok := v.lineAt(box.Y)
	if !ok {
		m.t.Fatal("预览里没有块")
	}
	return L
}

func (m *mdRun) near(what string, got, want, by float64) {
	m.t.Helper()
	if math.Abs(got-want) > by {
		m.t.Errorf("%s在第 %.1f 行，应为 %.1f", what, got, want)
	}
}

func (m *mdRun) previewing(d *docs.Doc, want bool) {
	m.t.Helper()
	if uitest.Previewing(d) != want {
		m.t.Fatalf("显示着预览 %v，应为 %v", uitest.Previewing(d), want)
	}
}

func srcTop(d *docs.Doc) float64 { top, _ := d.TopLine(); return top }

// ⇧⌘V 把看着的地方带过去；预览没滚过，源码的滚动和光标都不动。
func TestPreviewPlace(t *testing.T) {
	m := newMDRun(t, map[string]string{"a.md": mdSections(80, "正文。"), "big.md": mdSections(900, strings.Repeat("一段长一点的正文。", 6))})
	for _, f := range []string{"a.md", "big.md"} {
		d := m.open(f)
		m.a.Ed().JumpHere(docs.Jump{Line: 200})
		m.settle()
		src, caret := srcTop(d), d.CaretPos()
		if src < 100 {
			t.Fatalf("%s 源码没滚下去：%.1f", f, src)
		}
		m.key(wui.Shift|wui.Cmd, wui.KeyV)
		m.previewing(d, true)
		m.near(f+" 切到预览，顶上", m.top(d), src, 2)

		m.key(wui.Shift|wui.Cmd, wui.KeyV)
		m.previewing(d, false)
		if got := srcTop(d); math.Abs(got-src) > 0.1 || d.CaretPos() != caret {
			t.Errorf("%s 预览没滚过，源码从 %.1f %v 动到了 %.1f %v", f, src, caret, got, d.CaretPos())
		}

		m.key(wui.Shift|wui.Cmd, wui.KeyV)
		d.SeekLine(302)
		m.settle()
		m.near(f+" 预览滚到", m.top(d), 302, 2)
		m.key(wui.Shift|wui.Cmd, wui.KeyV)
		m.near(f+" 切回源码，顶上", srcTop(d), 302, 2)
		if first, last := d.VisibleLines(); d.CaretPos().Line < first || d.CaretPos().Line >= last {
			t.Errorf("%s 光标在第 %d 行，看得见的是 %d–%d", f, d.CaretPos().Line, first, last)
		}
	}
}

// 源码在开头时预览也在最开头（顶上的留白都在），切来切去不动。
func TestPreviewPlaceTop(t *testing.T) {
	m := newMDRun(t, map[string]string{"a.md": mdSections(80, "正文。")})
	d := m.open("a.md")
	m.a.Ed().JumpHere(docs.Jump{Line: 3, Col: 1})
	m.settle()
	for range 2 {
		m.key(wui.Shift|wui.Cmd, wui.KeyV)
		if y := mdViewOf(d, d).scroll.Y(); y != 0 {
			t.Errorf("预览滚下去了 %.1f", y)
		}
		m.key(wui.Shift|wui.Cmd, wui.KeyV)
		if srcTop(d) != 0 || d.CaretPos().Line != 3 {
			t.Errorf("源码动了：顶上 %.1f，光标 %v", srcTop(d), d.CaretPos())
		}
	}
}

// ⇧⌘V 以后键盘就在预览上，空格、PgDn 直接滚；切回来在编辑器上。
func TestPreviewKeys(t *testing.T) {
	m := newMDRun(t, map[string]string{"a.md": mdSections(80, "正文。"), "big.md": mdSections(900, strings.Repeat("一段长一点的正文。", 6))})
	m.tt.Move(5, 5)
	for _, f := range []string{"a.md", "big.md"} {
		d := m.open(f)
		m.key(wui.Shift|wui.Cmd, wui.KeyV)
		for _, k := range []wui.Key{wui.KeySpace, wui.KeyPageDown} {
			was := m.top(d)
			m.key(0, k)
			if got := m.top(d); got <= was+3 {
				t.Errorf("%s 按 %v 没滚：%.1f → %.1f", f, k, was, got)
			}
		}
		m.key(wui.Shift|wui.Cmd, wui.KeyV)
		text := uitest.Buf(d).String()
		m.tt.Type("x")
		m.settle()
		if uitest.Buf(d).String() == text {
			t.Errorf("%s 切回源码后键盘不在编辑器上", f)
		}
	}
}

// 去一行（:行号、搜索结果、问题…）换回源码，光标在那一行；‹ 回到预览刚才看着的地方，› 又是源码。
func TestPreviewJumpLine(t *testing.T) {
	m := newMDRun(t, map[string]string{"a.md": mdSections(80, "正文。"), "b.md": "# 别的\n"})
	d := m.open("a.md")
	m.key(wui.Shift|wui.Cmd, wui.KeyV)
	d.SeekLine(62)
	m.settle()

	m.exec("edit.goToLine")
	m.tt.Type("300")
	m.settle()
	if note := uitest.PaletteNote(m.a); !strings.Contains(note, "切到源码") {
		t.Errorf("敲着行号，底下写的是 %q", note)
	}
	m.key(0, wui.KeyEnter)
	m.previewing(d, false)
	if d.CaretPos().Line != 299 {
		t.Errorf("光标在第 %d 行，应为 299", d.CaretPos().Line)
	}
	m.exec("nav.back")
	m.previewing(d, true)
	m.near("‹ 回到预览，顶上", m.top(d), 62, 2)
	m.exec("nav.forward")
	m.previewing(d, false)
	if d.CaretPos().Line != 299 {
		t.Errorf("› 之后光标在第 %d 行，应为 299", d.CaretPos().Line)
	}

	// 从别的文件跳过来
	m.key(wui.Shift|wui.Cmd, wui.KeyV)
	m.open("b.md")
	m.a.Ed().OpenAt(m.r, "a.md", docs.Jump{Line: 120}, true)
	m.settle()
	m.previewing(d, false)
	if d.CaretPos().Line != 120 {
		t.Errorf("光标在第 %d 行，应为 120", d.CaretPos().Line)
	}
}

// 去一节（大纲、标题栏的路径、@）留在预览里滚过去，‹ 回到刚才那里；Esc 收掉 @ 也回去。
func TestPreviewJumpHeading(t *testing.T) {
	for _, f := range []string{"a.md", "big.md"} {
		m := newMDRun(t, map[string]string{"a.md": mdSections(80, "正文。"), "big.md": mdSections(900, strings.Repeat("一段长一点的正文。", 6))})
		d := m.open(f)
		m.key(wui.Shift|wui.Cmd, wui.KeyV)
		d.SeekLine(62)
		m.settle()
		at := func(i int) float64 { return float64(2 + i*sectionLines) }
		palette := func(q string) {
			m.exec("editor.symbol")
			m.tt.Type(q)
			m.settle()
		}

		palette("第 50 节")
		rc, ok := m.tt.Visible("第 50 节")
		if !ok || rc.H == 0 {
			t.Errorf("%s 预看的标题没露出来", f)
		}
		if got := m.top(d); got < at(30) || got > at(50) {
			t.Errorf("%s 预看着顶上是第 %.1f 行", f, got)
		}
		m.key(0, wui.KeyEscape)
		m.previewing(d, true)
		m.near(f+" Esc 之后顶上", m.top(d), 62, 2)

		palette("第 50 节")
		m.key(0, wui.KeyEnter)
		m.previewing(d, true)
		m.near(f+" 选了标题，顶上", m.top(d), at(50), 0.5)
		m.exec("nav.back")
		m.previewing(d, true)
		m.near(f+" ‹ 之后顶上", m.top(d), 62, 2)
		m.exec("nav.forward")
		m.near(f+" › 之后顶上", m.top(d), at(50), 0.5)
	}
}

// 点 #标题 的链接算 ‹ › 的一步；没有这个标题就不算。
func TestPreviewAnchorBack(t *testing.T) {
	m := newMDRun(t, map[string]string{"a.md": "点这里[去没有的](#没有)看看\n\n" + mdSections(80, "正文。"), "big.md": mdSections(900, strings.Repeat("一段长一点的正文。", 6))})
	back := app.Find("nav.back")
	d := m.open("a.md")
	m.key(wui.Shift|wui.Cmd, wui.KeyV)
	mustClick(t, m.tt, "去没有的")
	m.settle()
	if m.a.CanRun(back) {
		t.Error("没有这个标题，‹ 也能按了")
	}
	for _, f := range []string{"a.md", "big.md"} {
		if f != "a.md" {
			d = m.open(f)
			m.key(wui.Shift|wui.Cmd, wui.KeyV)
		}
		was := m.top(d)
		mustClick(t, m.tt, "去第 30 节")
		m.settle()
		to := m.top(d)
		if to < 30*sectionLines {
			t.Fatalf("%s 没滚到第 30 节：%.1f", f, to)
		}
		if !m.a.CanRun(back) {
			t.Fatalf("%s 跳过标题，‹ 不能按", f)
		}
		m.exec("nav.back")
		m.near(f+" ‹ 之后顶上", m.top(d), was, 1)
		m.exec("nav.forward")
		m.near(f+" › 之后顶上", m.top(d), to, 1)
	}
}

// 预览里 ⌘F 换到源码、停在同一处，查找框拿着键盘；旁边的预览里去源文件的标签找。
func TestPreviewFind(t *testing.T) {
	m := newMDRun(t, map[string]string{"a.md": mdSections(80, "正文。")})
	typed := func(what string, d *docs.Doc) {
		t.Helper()
		text := uitest.Buf(d).String()
		m.tt.Type("第 77")
		m.settle()
		if uitest.Buf(d).String() != text {
			t.Errorf("%s：字敲进了源码", what)
		}
		g := edViewOf(d).ed
		if g == nil || !g.Find.Open || g.Find.Text != "第 77" {
			t.Errorf("%s：查找条没开，或者没拿到键盘", what)
		}
		m.key(0, wui.KeyEscape)
	}
	d := m.open("a.md")
	for _, k := range []wui.Key{wui.KeyF, wui.KeyG} {
		m.key(wui.Shift|wui.Cmd, wui.KeyV)
		d.SeekLine(302)
		m.settle()
		m.key(wui.Cmd, k)
		m.previewing(d, false)
		m.near("切到源码，顶上", srcTop(d), 302, 2)
		typed("预览里查找", d)
	}

	m.exec("view.markdownSidePreview")
	m.wait("旁边的预览", func() bool { return m.a.Ed().SidePreviewOf(d) != nil })
	pv := m.a.Ed().SidePreviewOf(d)
	m.a.Ed().SelectIn(m.a.Ed().GroupOf(pv), 0)
	m.settle()
	if m.a.Ed().CurrentDoc() != pv {
		t.Fatal("旁边的预览没成为当前标签")
	}
	m.key(wui.Cmd, wui.KeyF)
	if m.a.Ed().CurrentDoc() != d {
		t.Fatal("⌘F 没去源文件的标签")
	}
	typed("旁边的预览里查找", d)
}

// 作用在源码上的命令，显示着预览时不能用，说"先切到源码"；切回来又能用。
func TestPreviewCommands(t *testing.T) {
	m := newMDRun(t, map[string]string{"a.md": mdSections(10, "正文。")})
	d := m.open("a.md")
	why := i18n.T("先切到源码")
	off := []string{"view.softWrap", "view.blame", "edit.insertSnippet"}
	for _, id := range uitest.EditorCmds("editor.") {
		if id != "editor.symbol" {
			off = append(off, id)
		}
	}
	if len(off) < 16 {
		t.Fatalf("编辑器的命令只找到 %d 条", len(off))
	}
	for _, id := range off {
		if got := m.a.WhyNot(app.Find(id)); got == why {
			t.Errorf("源码显示着，%s 说 %q", id, got)
		}
	}
	m.key(wui.Shift|wui.Cmd, wui.KeyV)
	text := uitest.Buf(d).String()
	for _, id := range off {
		c := app.Find(id)
		if got := m.a.WhyNot(c); got != why && uitest.CmdEnabled(m.a, c) || m.a.CanRun(c) {
			t.Errorf("预览里 %s 说 %q", id, got)
		}
		m.a.Exec(id)
	}
	m.settle()
	if uitest.Buf(d).String() != text {
		t.Error("看不见的源码被改了")
	}
	for _, id := range []string{"edit.find", "edit.goToLine", "editor.symbol", "view.markdownPreview"} {
		if c := app.Find(id); c != nil && !m.a.CanRun(c) {
			t.Errorf("预览里 %s 也不能用了：%q", id, m.a.WhyNot(c))
		}
	}
}
