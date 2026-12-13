package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 右边是工作区的 Diff 点进去就能打字，没有开关，也不另开文件标签：没点之前 J / K 跳改动，点了就是字；⌘F8 跳改动、光标跟着；
// Esc 收掉光标又是 J / K；暂存、丢弃的按钮照样在，丢弃完 ⌘Z 撤得回来；⌘D 多光标。已暂存的打字说一句只能看。
func TestDiffEditUI(t *testing.T) {
	m := testutil.NewRepo(t, "proj")
	m.Write("a.txt", "一\n二\n三\n四\n五\n六\n七\n")
	m.Write("b.txt", "甲\n")
	m.Commit("初始")
	m.Write("a.txt", "一\n二改\n三\n四\n五\n六改\n七\n")
	m.Write("b.txt", "甲\n乙\n")
	m.Git("add", "b.txt")
	a, tt, wait := newUI(t, testutil.Workspace(t, m.Root), t.TempDir())
	uitest.SetFullDiff(a, true)
	uitest.SetUnified(a, false)
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyOpen)
	wait("读状态", uitest.Idle(r))

	st, _ := r.ChangeOf("b.txt")
	ds := a.Ed().OpenDiff(r, st, true)
	wait("读 b.txt 的 diff", func() bool { tt.Frame(); return !uitest.Loading(ds) && edViewOf(ds).diff != nil })
	focusNewSide(t, tt, ds)
	tt.Key(0, wui.KeyX)
	tt.Frame()
	if !tt.HasText("暂存区里的内容只能看") {
		t.Errorf("已暂存的 Diff 里打字该说一句：%q", tt.Texts())
	}

	ch, _ := r.ChangeOf("a.txt")
	d := a.Ed().OpenDiff(r, ch, true)
	wait("a.txt 的 diff 能改", func() bool { tt.Frame(); return uitest.DiffEditable(d) && edViewOf(d).diff != nil })
	if n := len(a.Ed().AllDocs()); n != 2 || tt.HasText("只读 · ") {
		t.Fatalf("该直接能改、不另开标签：%d 个标签，%q", n, tt.Texts())
	}
	g, f := edViewOf(d).diff, uitest.EditDoc(d)
	caret := func(want int) {
		t.Helper()
		if l, _, ok := g.Caret(); !ok || l != want {
			t.Fatalf("光标在 %d（%v），应在第 %d 行", l, ok, want)
		}
	}
	tt.Frame()
	diffEditShot(t, tt)("diff-edit")

	// 没点之前：J 跳改动
	g.Focus()
	g.Refresh()
	tt.Frame()
	tt.Frame()
	tt.Key(0, wui.KeyJ)
	tt.Frame()
	if cur, _ := g.HunkNav().Current(); cur != 1 || f.Modified() {
		t.Fatalf("没放光标时 J 该跳到下一处：%d modified=%v", cur, f.Modified())
	}
	// 点进去：j、k 是字；⌘F8 / ⇧⌘F8 跳改动，光标跟着
	focusNewSide(t, tt, d)
	caret(0)
	tt.Type("jk")
	tt.Frame()
	if got := uitest.Text(f); !strings.HasPrefix(got, "jk一\n") {
		t.Fatalf("j、k 该打进文件：%q", got)
	}
	tt.Key(wui.Cmd, wui.KeyF8)
	tt.Frame()
	caret(5)
	tt.Key(wui.Cmd|wui.Shift, wui.KeyF8)
	tt.Frame()
	caret(0)
	if !found(tt, "暂存这一块") || !found(tt, "丢弃这一块") {
		t.Error("改着也该有暂存、丢弃这一块")
	}
	diffEditShot(t, tt)("diff-edit-dirty")
	tt.Key(wui.Cmd, wui.KeyS)
	wait("保存", func() bool { return !f.Modified() })
	if b, _ := os.ReadFile(filepath.Join(m.Root, "a.txt")); !strings.HasPrefix(string(b), "jk一\n") {
		t.Fatalf("⌘S 该写回文件：%q", b)
	}

	// 丢弃这一块：不问，⌘Z 撤回来
	wait("重读", func() bool { tt.Frame(); return uitest.Idle(r)() && uitest.DiffEditable(d) })
	mustClick(t, tt, "丢弃这一块")
	tt.Frame()
	tt.Frame()
	if got := uitest.Text(f); !strings.HasPrefix(got, "一\n") {
		t.Fatalf("丢弃：%q", got)
	}
	tt.Key(wui.Cmd, wui.KeyZ)
	tt.Frame()
	if got := uitest.Text(f); !strings.HasPrefix(got, "jk一\n") {
		t.Fatalf("⌘Z 该撤回丢弃的：%q", got)
	}
	tt.Key(wui.Cmd|wui.Shift, wui.KeyZ)
	tt.Frame()
	if got := uitest.Text(f); !strings.HasPrefix(got, "一\n") {
		t.Fatalf("⇧⌘Z 该重做：%q", got)
	}
	tt.Key(wui.Cmd, wui.KeyZ)
	tt.Frame()

	// ⌘D 两下：两处“改”一起改
	g.PlaceCaret(1, 3)
	g.Refresh()
	tt.Frame()
	tt.Key(wui.Cmd, wui.KeyD)
	tt.Key(wui.Cmd, wui.KeyD)
	tt.Frame()
	tt.Type("X")
	tt.Frame()
	if got := uitest.Text(f); got != "jk一\n二X\n三\n四\n五\n六X\n七\n" {
		t.Fatalf("⌘D 多光标：%q", got)
	}
	// Esc：先收成一个光标，再收掉，回到 J / K
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	if _, _, ok := g.Caret(); !ok {
		t.Fatal("头一个 Esc 只收多光标")
	}
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	if _, _, ok := g.Caret(); ok {
		t.Fatal("Esc 该收掉光标")
	}
	before := uitest.Text(f)
	tt.Key(0, wui.KeyK)
	tt.Frame()
	if uitest.Text(f) != before {
		t.Fatal("收掉光标后 K 不该打字")
	}
}

// 暂存、丢弃的按钮在两栏中间（统一视图在最左边）自己的一条里，不盖着字；长行改得多时高亮不碎（截图看）。
func TestHunkBarGutter(t *testing.T) {
	m := testutil.NewRepo(t, "proj")
	tail := ", 'the rest of this line is the same and long enough to reach the right edge of the pane');\n"
	m.Write("a.ts", "const a = 1;\n// 1) 播报态保留双眼并渲染嘴巴，而非切回 5 柱监听波形；动效遵守 prefers-reduced-motion，说明写得很长很长一直到右边\n"+
		"assert.match(robotSrc, /v-if=\"state === 'listening'\"\\s+class=\"robot-wave\"/"+tail+"const b = 2;\n")
	m.Commit("初始")
	m.Write("a.ts", "const a = 1;\n// 1) 持久分层表情：聆听声波、电子眼、待命微笑、思考三点、播报嘴巴均以平滑过渡切换，遵守 prefers-reduced-motion，说明写得很长\n"+
		"assert.match(robotSrc, /class=\"robot-face-layer robot-wave-layer\"[\\s\\S]*?'/"+tail+"const b = 2;\n")
	a, tt, wait := newUI(t, testutil.Workspace(t, m.Root), t.TempDir())
	uitest.SetFullDiff(a, true)
	uitest.SetUnified(a, false)
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyOpen)
	wait("读状态", uitest.Idle(r))
	ch, _ := r.ChangeOf("a.ts")
	d := a.Ed().OpenDiff(r, ch, true)
	wait("能改", func() bool { tt.Frame(); return uitest.DiffEditable(d) && edViewOf(d).diff != nil })
	for _, unified := range []bool{false, true} {
		uitest.SetUnified(a, unified)
		tt.Frame()
		g := edViewOf(d).diff
		g.PlaceCaret(2, 40)
		g.Focus()
		g.Refresh()
		tt.Frame()
		tt.Frame()
		lo, hi := g.Bounds().X, g.LineX(1)
		if !unified {
			lo += (g.Bounds().W - hunkBarW(hunkOps{stage: true, discard: true})) / 2
		}
		for _, name := range []string{"暂存这一块", "丢弃这一块"} {
			e, ok := tt.Find(name)
			if !ok {
				t.Fatalf("没有 %q", name)
			}
			if b := e; b.X < lo-1 || b.X+b.W > hi {
				t.Errorf("统一=%v：%q 在 %v，该在 %v 到 %v 之间，不盖字", unified, name, b, lo, hi)
			}
		}
		diffEditShot(t, tt)(map[bool]string{false: "hunkbar-side", true: "hunkbar-unified"}[unified])
	}
}

// diffEditShot 在 WORKBENCH_SHOT=目录 时存浅色、深色各一张。
func diffEditShot(t *testing.T, tt *uitest.Tester) func(name string) {
	return func(name string) {
		dir := os.Getenv("WORKBENCH_SHOT")
		if dir == "" {
			return
		}
		for _, dark := range []bool{false, true} {
			tt.SetDark(dark)
			tt.Frame()
			tt.Frame()
			suffix := "-light.png"
			if dark {
				suffix = "-dark.png"
			}
			savePNG(t, filepath.Join(dir, name+suffix), tt.Image())
		}
		tt.SetDark(false)
		tt.Frame()
	}
}

// found 是这一帧有元素显示或标着 s。
func found(tt *uitest.Tester, s string) bool { _, ok := tt.Find(s); return ok }

// Diff 标签的状态栏：已暂存的写只读，能改的改了写没保存。
func TestDiffEditStatus(t *testing.T) {
	m := testutil.NewRepo(t, "proj")
	m.Write("a.txt", "一\n二\n")
	m.Write("b.txt", "一\n二\n")
	m.Commit("初始")
	m.Write("a.txt", "一\n二改\n")
	m.Write("b.txt", "一\n二改\n")
	m.Git("add", "b.txt")
	a, tt, wait := newUI(t, testutil.Workspace(t, m.Root), t.TempDir())
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyOpen)
	wait("读状态", uitest.Idle(r))
	st, _ := r.ChangeOf("b.txt")
	ds := a.Ed().OpenDiff(r, st, true)
	wait("读 b.txt 的 diff", func() bool { tt.Frame(); return !uitest.Loading(ds) && edViewOf(ds).diff != nil })
	if !tt.HasText("只读 · ") {
		t.Errorf("已暂存的 Diff 状态栏该写只读：%q", tt.Texts())
	}
	ch, _ := r.ChangeOf("a.txt")
	d := a.Ed().OpenDiff(r, ch, true)
	wait("能改", func() bool { tt.Frame(); return uitest.DiffEditable(d) && edViewOf(d).diff != nil })
	g := edViewOf(d).diff
	g.PlaceCaret(0, 0)
	g.Focus()
	g.Refresh()
	tt.Frame()
	tt.Type("j")
	tt.Frame()
	if !tt.HasText("未保存 · ") {
		t.Errorf("状态栏该写没保存：%q", tt.Texts())
	}
}
