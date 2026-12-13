package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// 问题列表单独画一块（在底栏里、连着状态栏的见 TestProblemsPanel）：两个仓库的按 仓库 → 文件 → 行 排；单击开到那一行
// （预览标签）、选中它，双击固定；点已经选着的那行也再开一次；↓ 换一条；仓库换了顺序马上重排、选中的还是那一条；
// 都没有了写"没有问题"。
func TestProblemRows(t *testing.T) {
	r1 := testutil.NewRepo(t, "shop")
	r1.Write("cart.go", "package shop\n\nfunc Add(x int) {\n\tvar unused int\n}\n")
	r1.Write("main.go", "package shop\nvar shadow = 1\n")
	r1.Commit("base")
	r2 := testutil.NewRepo(t, "lib")
	r2.Write("util.go", "package lib\n")
	r2.Commit("base")
	a, main, wait := newUI(t, testutil.Workspace(t, r1.Root, r2.Root), "")
	s := uitest.Settings(a)
	s.Shell = "/bin/sh"
	s.Linters = map[string]string{"Go": "printf 'cart.go:4:6: declared and not used: unused\\nmain.go:2:5: warning: shadow\\nutil.go:1:1: note: just a note\\n'; exit 1"}
	shop, lib := a.RepoFor(r1.Root), a.RepoFor(r2.Root)
	sel := func() *int { return a.ListSel(app.ListProblems, nil) }
	tt := newTester(t, func() {
		live(nil, nil, func(*winHook) {
			observe(wui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
				problemsPanel(s, wsOf(a.W, a.Ws), sel, a.Probs())
			}))
		})
	}, 700, 300)
	tt.Frame()
	mustText(t, tt, "没有问题")

	for _, f := range []struct {
		r   *app.Repo
		rel string
	}{{shop, "main.go"}, {lib, "util.go"}} {
		d := a.Ed().OpenFile(f.r, f.rel, true)
		wait("读好 "+f.rel, func() bool { return uitest.Ready(d) })
		a.Probs().Lint(d)
		wait("检查完", func() bool { return len(a.Probs().LintRunning()) == 0 })
	}
	tt.Frame()
	unused, shadow, note := "declared and not used: unused", "shadow", "just a note"
	order := func(want ...string) {
		t.Helper()
		y := float32(-1)
		for _, w := range want {
			b, ok := tt.Find(w)
			if !ok || b.Y <= y {
				t.Fatalf("%q 该在前一条下面（%v %+v）：%q", w, ok, b, tt.Texts())
			}
			y = b.Y
		}
	}
	order(unused, shadow, note)
	mustText(t, tt, "shop · cart.go:4:6")

	mustClickRow(t, tt, unused)
	wait("开到 cart.go", func() bool { d := a.Ed().CurrentDoc(); return uitest.Rel(d) == "cart.go" && uitest.Ready(d) })
	d := a.Ed().CurrentDoc()
	if p := d.CaretPos(); p != (text.Pos{Line: 3, Col: 5}) || uitest.Pinned(d) || *sel() != 0 {
		t.Errorf("单击：光标 %+v，固定 %v，选中第 %d 条", p, uitest.Pinned(d), *sel())
	}
	a.Ed().OpenFile(lib, "util.go", true)
	tt.Advance(1e9) // 和上一次点隔开，不算双击
	mustClickRow(t, tt, unused)
	if got := uitest.Rel(a.Ed().CurrentDoc()); got != "cart.go" {
		t.Errorf("点已经选着的那行该再开一次，现在是 %s", got)
	}
	tt.Key(0, wui.KeyDown)
	if got := uitest.Rel(a.Ed().CurrentDoc()); got != "main.go" || *sel() != 1 {
		t.Errorf("↓ 该到 main.go 那条：%s，第 %d 条", got, *sel())
	}

	a.Repos().MoveRepo(lib, 0)
	tt.Frame()
	order(note, unused, shadow)
	if *sel() != 2 {
		t.Errorf("换了顺序，选中的该还是 shadow 那条：第 %d 条", *sel())
	}

	tt.Advance(1e9)
	at, _ := tt.Find(unused)
	tt.ClickCount(at.Center(), 2)
	if d := a.Ed().CurrentDoc(); uitest.Rel(d) != "cart.go" || !uitest.Pinned(d) {
		t.Errorf("双击该固定：%s %v", uitest.Rel(d), uitest.Pinned(d))
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("没登记的读：%q", u)
	}
	a.Probs().ClearProblems()
	main.Frame()
	tt.Frame()
	mustText(t, tt, "没有问题")
}

// 问题面板（临时仓库，检查命令是 shell 一行）：两个仓库的问题一起列、按 仓库 → 文件 → 行 排；底栏标签和状态栏数
// 错误 + 警告（提示不算）；单击开到那一行（预览标签）、编辑器里有诊断，双击固定；⇧⌘M 开关问题页；编辑器右键“检查”；清空。
func TestProblemsPanel(t *testing.T) {
	r1 := testutil.NewRepo(t, "shop")
	r1.Write("cart.go", "package shop\n\nfunc Add(x int) {\n\tvar unused int\n}\n")
	r1.Write("main.go", "package shop\nvar shadow = 1\n")
	r1.Commit("base")
	r2 := testutil.NewRepo(t, "lib")
	r2.Write("util.go", "package lib\n")
	r2.Commit("base")
	a, tt, wait := newUI(t, testutil.Workspace(t, r1.Root, r2.Root), "")
	s := uitest.Settings(a)
	s.Shell = "/bin/sh"
	// 每个仓库根下跑：不在这个仓库里的文件（stat 不到）自己丢掉
	s.Linters = map[string]string{"Go": "printf 'cart.go:4:6: declared and not used: unused\\nmain.go:2:5: warning: shadow\\nutil.go:1:1: note: just a note\\n'; exit 1"}
	shop, lib := a.RepoFor(r1.Root), a.RepoFor(r2.Root)
	main := a.Ed().OpenFile(shop, "main.go", true)
	util := a.Ed().OpenFile(lib, "util.go", true)
	wait("读好", func() bool {
		tt.Frame()
		return uitest.Buf(main) != nil && uitest.Buf(util) != nil && !uitest.Loading(main) && !uitest.Loading(util)
	})
	idle := func() bool { return len(a.Probs().LintRunning()) == 0 }

	tt.Key(wui.Shift|wui.Cmd, wui.KeyM)
	tt.Frame()
	if !uitest.BottomBar(a) || uitest.BottomTab(a) != app.BottomProblems {
		t.Fatalf("⇧⌘M 没开问题页：底栏 %v，页 %d", uitest.BottomBar(a), uitest.BottomTab(a))
	}
	mustText(t, tt, "没有问题")

	a.Probs().Lint(util)
	tt.Frame()
	mustText(t, tt, "正在检查 printf…")
	wait("lib 检查完", idle)
	a.Exec("lint.run") // util.go 是当前标签；问题还是那一条（编辑器右键照 VS Code 没有“检查”）
	wait("又检查完", idle)
	a.Probs().Lint(main)
	wait("shop 检查完", idle)
	tt.Frame()
	list, errs, warns := a.Probs().ProblemList()
	var got []string
	for _, q := range list {
		got = append(got, a.Probs().ProblemPlace(q))
	}
	if strings.Join(got, "|") != "shop · cart.go:4:6|shop · main.go:2:5|lib · util.go:1:1" || errs != 1 || warns != 1 {
		t.Fatalf("问题：%q（错误 %d 警告 %d）", got, errs, warns)
	}
	mustText(t, tt, "问题 2")
	above(t, tt, "declared and not used: unused", "shadow")
	above(t, tt, "shadow", "just a note")
	a.Repos().MoveRepo(lib, 0) // 侧栏拖动仓库：面板马上按新顺序排，不等下一次检查
	tt.Frame()
	if list, _, _ := a.Probs().ProblemList(); len(list) != 3 || a.Probs().ProblemPlace(list[0]) != "lib · util.go:1:1" {
		t.Fatalf("lib 挪到前面以后：%+v", list)
	}
	above(t, tt, "just a note", "declared and not used: unused")
	a.Repos().MoveRepo(lib, 1)
	tt.Frame()
	above(t, tt, "shadow", "just a note")
	if !shows(tt, i18n.Tn("%d 个问题", 2)) {
		t.Errorf("状态栏没有计数；texts=%q", tt.Texts())
	}

	mustClick(t, tt, "declared and not used: unused")
	wait("开到 cart.go", func() bool {
		tt.Frame()
		d := a.Ed().CurrentDoc()
		return d != nil && uitest.Rel(d) == "cart.go" && uitest.Ready(d)
	})
	tt.Frame()
	d := a.Ed().CurrentDoc()
	if p := d.CaretPos(); p != (text.Pos{Line: 3, Col: 5}) || uitest.Pinned(d) {
		t.Errorf("单击：光标 %+v，固定 %v", p, uitest.Pinned(d))
	}
	if ds := d.Diagnostics(); len(ds) != 1 || uitest.Text(d)[ds[0].Start:ds[0].End] != "unused" {
		t.Errorf("编辑器里的诊断：%+v", ds)
	}
	// 换到别的标签再单击已经选着的那一行：又开回 cart.go（不只认选中变了）
	a.Ed().OpenFile(lib, "util.go", true)
	tt.Frame()
	if d := a.Ed().CurrentDoc(); d == nil || uitest.Rel(d) != "util.go" {
		t.Fatal("没换到 util.go")
	}
	tt.Advance(time.Second)                              // 和上一次点隔开，不算双击
	mustClickRow(t, tt, "declared and not used: unused") // 指针点（tt.Click 是辅助功能按下，本来就选）
	wait("又开到 cart.go", func() bool {
		tt.Frame()
		d := a.Ed().CurrentDoc()
		return d != nil && uitest.Rel(d) == "cart.go"
	})
	at, ok := tt.Find("declared and not used: unused")
	if !ok {
		t.Fatal("行没了")
	}
	tt.ClickAt(at.X+at.W/2, at.Y+at.H/2)
	tt.ClickAt(at.X+at.W/2, at.Y+at.H/2)
	tt.Frame()
	if !uitest.Pinned(a.Ed().CurrentDoc()) {
		t.Error("双击没固定")
	}

	tt.Key(wui.Shift|wui.Cmd, wui.KeyM)
	tt.Frame()
	if uitest.BottomBar(a) {
		t.Fatal("在问题页时 ⇧⌘M 没关底栏")
	}
	uitest.SetBottomTab(a, app.BottomOutput)
	uitest.SetBottomBar(a, true)
	tt.Frame()
	tt.Key(wui.Shift|wui.Cmd, wui.KeyM) // 底栏开在别的页：换到问题页，不关
	tt.Frame()
	if !uitest.BottomBar(a) || uitest.BottomTab(a) != app.BottomProblems {
		t.Fatal("底栏开在输出页时 ⇧⌘M 没换到问题页")
	}

	mustClick(t, tt, "清空")
	tt.Frame()
	if a.Probs().HasProblems() || !tt.HasText("没有问题") || shows(tt, i18n.Tn("%d 个问题", 2)) || len(a.Ed().CurrentDoc().Diagnostics()) != 0 {
		t.Errorf("清空以后：%v %q", a.Probs().HasProblems(), tt.Texts())
	}
	mustText(t, tt, "问题")
}
