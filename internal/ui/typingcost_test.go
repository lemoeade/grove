package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 打字时不在主线程上每个键都整篇重算（issue #11）：开着粘性滚动、文件有改动块，连敲 N 个键，
// 大纲只在停手 StickyPause 后解析一次（StickySlow 改成 0，当它解析得慢）；改动块一直用同一个 docs.HunkTracker 增量算，不从头整篇 diff。
// 停手后粘性滚动的标题、改动块都和从头算的一样。用计数不用计时（CI 负载下计时不稳）。
func TestTypingNoFullRecompute(t *testing.T) {
	keep := docs.StickySlow
	docs.StickySlow = 0
	t.Cleanup(func() { docs.StickySlow = keep })

	var b strings.Builder
	b.WriteString("package main\n\n")
	for i := range 40 {
		fmt.Fprintf(&b, "func F%d() {\n", i)
		for range 40 {
			b.WriteString("\tprintln(1)\n")
		}
		b.WriteString("}\n\n")
	}
	src := b.String()
	repo := testutil.NewRepo(t, "typing")
	repo.Write("big.go", src)
	repo.Commit("base")
	repo.Write("big.go", strings.Replace(src, "func F3() {\n\tprintln(1)", "func F3() {\n\tprintln(3)", 1))
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	d := a.Ed().OpenFile(uitest.Repos(a)[0], "big.go", true)
	wait("读好", func() bool { return uitest.Buf(d) != nil && uitest.Base(d) != nil && !uitest.Loading(d) })
	a.Win().RequestFocus(app.FocusEditor)
	for range 3 {
		tt.Frame()
	}
	// 光标放进 F20 里面、F20 那段滚到中间：粘性滚动吸着 func F20() {
	head := 2 + 20*43
	line := head + 10
	d.GoTo(text.Pos{Line: line, Col: 1})
	d.ScrollTo(line - 5)
	tt.Frame()
	tt.Frame()
	if !slices.Contains(edViewOf(d).ed.Stuck(1), head) {
		t.Fatalf("该吸着 func F20() {（第 %d 行）：%v", head, edViewOf(d).ed.Stuck(1))
	}

	parses, rebuilds := docs.OutlineParses(), app.HunkRebuilds()
	const n = 20
	for range n {
		tt.Type("x")
		tt.Frame()
	}
	if !strings.Contains(uitest.Line(d, line), strings.Repeat("x", n)) {
		t.Fatalf("没打进去：%q", uitest.Line(d, line))
	}
	if got := docs.OutlineParses() - parses; got > 1 {
		t.Errorf("连敲 %d 个键大纲解析了 %d 次，应在停手前不解析（至多 1 次）", n, got)
	}
	if got := app.HunkRebuilds() - rebuilds; got != 0 {
		t.Errorf("连敲 %d 个键改动块从头算了 %d 次，应一直增量", n, got)
	}

	// 停手：解析一次，吸着的标题照旧
	before := docs.OutlineParses()
	tt.Advance(docs.StickyPause + 50e6)
	tt.Frame()
	tt.Frame()
	if got := docs.OutlineParses() - before; got != 1 {
		t.Errorf("停手后该解析一次，解析了 %d 次", got)
	}
	if !slices.Contains(edViewOf(d).ed.Stuck(1), head) {
		t.Errorf("停手后该吸着 func F20() {：%v", edViewOf(d).ed.Stuck(1))
	}

	// 增量算的块和从头算的一样：F3 里改的一处 + 这里打字的一处
	fresh := (&docs.HunkTracker{}).Hunks(uitest.Base(d), uitest.Buf(d))
	if got := a.Ed().DocHunks(d); !slices.Equal(got, fresh) || len(got) != 2 {
		t.Errorf("块 %+v，从头算是 %+v", got, fresh)
	}
	a.Ed().TogglePeek(d, line)
	tt.Frame()
	tt.Frame()
	if !shows(tt, "第 2 / 2 处改动") {
		t.Errorf("点打字那一行该开第 2 块的卡：%q", tt.Texts())
	}
}

// 侧栏开着大纲时打字也不在主线程上每个键都整篇解析：大纲页和粘性滚动一样，大的、解析慢的文件改着时先给旧的那棵，
// 停手 StickyPause 再解析一次（粘性滚动关了，只剩大纲页在要大纲）。停手后大纲里有新加的符号。
func TestTypingOutlinePanel(t *testing.T) {
	keep := docs.StickySlow
	docs.StickySlow = 0
	t.Cleanup(func() { docs.StickySlow = keep })

	var b strings.Builder
	b.WriteString("package main\n\n")
	for i := range 40 {
		fmt.Fprintf(&b, "func F%d() {\n\tprintln(1)\n}\n\n", i)
	}
	repo := testutil.NewRepo(t, "outline")
	repo.Write("big.go", b.String())
	repo.Commit("base")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	uitest.Settings(a).NoStickyScroll = true
	uitest.SetSidebar(a, true)
	uitest.SetSidebarMode(a, workspace.ModeOutline)
	d := a.Ed().OpenFile(uitest.Repos(a)[0], "big.go", true)
	wait("大纲", func() bool { return uitest.Buf(d) != nil && !uitest.Loading(d) && tt.HasText("F0") })
	a.Win().RequestFocus(app.FocusEditor)
	d.GoTo(text.Pos{Line: 1, Col: 0})
	tt.Frame()
	tt.Frame()

	parses := docs.OutlineParses()
	const n = 20
	for _, ch := range "\nfunc Zed() {}" {
		tt.Type(string(ch))
		tt.Frame()
	}
	for range n {
		tt.Type("x")
		tt.Frame()
	}
	if got := docs.OutlineParses() - parses; got > 1 {
		t.Errorf("大纲页开着连敲键大纲解析了 %d 次，应在停手前不解析（至多 1 次）", got)
	}
	tt.Advance(docs.StickyPause + 50e6)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Zed") {
		t.Errorf("停手后大纲该有新加的 Zed：%q", tt.Texts())
	}
}
