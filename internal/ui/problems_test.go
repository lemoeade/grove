package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 问题面板（临时仓库，检查命令是 shell 一行）：两个仓库的问题一起列、按 仓库 → 文件 → 行 排；底栏标签和状态栏数
// 错误 + 警告（提示不算）；单击开到那一行（预览标签）、编辑器里有诊断，点已经选着的那行也再开一次，↓ 换一条，
// 双击固定；仓库换了顺序马上重排、选中的还是那一条；⇧⌘M 开关问题页；清空。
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
	if strings.Join(got, "|") != "shop/cart.go:4:6|shop/main.go:2:5|lib/util.go:1:1" || errs != 1 || warns != 1 {
		t.Fatalf("问题：%q（错误 %d 警告 %d）", got, errs, warns)
	}
	if _, ok := tt.Find("问题 2"); !ok {
		t.Errorf("底栏的标签没写有几个问题：%q", tt.Texts())
	}
	above(t, tt, "declared and not used: unused", "shadow")
	above(t, tt, "shadow", "just a note")
	// 一个文件一段：标题行写文件名、在哪、几条，下面每条先写信息
	var rows []string
	n := 0
	for _, r := range problemRowsOf(list, a.Probs().ProblemDir, false) {
		if r.head {
			rows = append(rows, fmt.Sprintf("%s（%s）%d", filepath.Base(r.q.Abs()), r.dir, r.n))
		} else {
			rows = append(rows, fmt.Sprintf("%d %s", n, r.q.At()))
			n++
		}
	}
	if want := []string{"cart.go（shop）1", "0 4:6", "main.go（shop）1", "1 2:5", "util.go（lib）1", "2 1:1"}; !slices.Equal(rows, want) {
		t.Fatalf("分段：%q", rows)
	}
	above(t, tt, "cart.go，1 个问题", "declared and not used: unused")
	a.Repos().MoveRepo(lib, 0) // 侧栏拖动仓库：面板马上按新顺序排，不等下一次检查
	tt.Frame()
	if list, _, _ := a.Probs().ProblemList(); len(list) != 3 || a.Probs().ProblemPlace(list[0]) != "lib/util.go:1:1" {
		t.Fatalf("lib 挪到前面以后：%+v", list)
	}
	above(t, tt, "just a note", "declared and not used: unused")
	a.Repos().MoveRepo(lib, 1)
	tt.Frame()
	above(t, tt, "shadow", "just a note")
	if !shows(tt, "1 个错误、1 个警告") {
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
	tt.Key(0, wui.KeyDown)
	tt.Frame()
	sel := func() int { return probSel(a) }
	if got := uitest.Rel(a.Ed().CurrentDoc()); got != "main.go" || sel() != 1 {
		t.Errorf("↓ 该到 main.go 那条：%s，第 %d 条", got, sel())
	}
	a.Repos().MoveRepo(lib, 0)
	tt.Frame()
	if sel() != 2 {
		t.Errorf("换了顺序，选中的该还是 shadow 那条：第 %d 条", sel())
	}
	a.Repos().MoveRepo(lib, 1)
	tt.Move(0, 0) // 停着的那行会出提示，字和行里的一样
	tt.Advance(time.Second)
	tt.Frame()
	at, ok := tt.Find("declared and not used: unused")
	if !ok {
		t.Fatal("行没了")
	}
	tt.ClickAt(at.X+at.W/2, at.Y+at.H/2)
	tt.ClickAt(at.X+at.W/2, at.Y+at.H/2)
	tt.Frame()
	if d := a.Ed().CurrentDoc(); uitest.Rel(d) != "cart.go" || !uitest.Pinned(d) {
		t.Errorf("双击该固定：%s %v", uitest.Rel(d), uitest.Pinned(d))
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("没登记的读：%q", u)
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
	if a.Probs().HasProblems() || !tt.HasText("没有问题") || shows(tt, "1 个错误、1 个警告") || len(a.Ed().CurrentDoc().Diagnostics()) != 0 {
		t.Errorf("清空以后：%v %q", a.Probs().HasProblems(), tt.Texts())
	}
	mustText(t, tt, "问题")
}

// TestStepProblem：F8 / ⇧F8 在当前文件里一个个走错误和警告（提示不算），走完去下一个文件，仓库之间也接着走，到头绕回来；
// 光标所在那行的行尾写着消息，指针停上去给全文，设置里能换成每一行都写或者不写。
func TestStepProblem(t *testing.T) {
	r1, r2, _, ws := testutil.ThreeRepos(t)
	src := "package a\n\nvar one = 1\nvar two = 2\nvar three = 3\n"
	r1.Write("p1.go", src)
	r2.Write("p2.go", src)
	a, tt, wait := newUI(t, ws, "")
	type found struct {
		line int
		sev  text.Severity
		msg  string
	}
	set := func(r *testutil.Repo, rel string, fs ...found) {
		var ps []problems.Problem
		for _, f := range fs {
			ps = append(ps, problems.Problem{Root: r.Root, Rel: rel, Line: f.line, Col: 5, Sev: f.sev, Msg: f.msg, Source: "vet"})
		}
		a.Probs().SetLint(r.Root, "Go", ps)
	}
	set(r1, "p1.go", found{3, text.SeverityWarning, "one unused\nmore about it"}, found{4, text.SeverityHint, "just a hint"}, found{5, text.SeverityError, "three bad"})
	set(r2, "p2.go", found{4, text.SeverityError, "two bad"})
	d := a.Ed().OpenFile(a.RepoFor(r1.Root), "p1.go", true)
	wait("编辑器", func() bool {
		tt.Frame()
		return uitest.Ready(d) && d.UsingEd() && edViewOf(d).ed.Bounds().H > 0 && len(d.Diagnostics()) == 3
	})
	a.Win().RequestFocus(app.FocusEditor)
	wait("键盘给编辑器", func() bool { tt.Frame(); return edViewOf(d).ed.Focused() })
	step := func(mods wui.Modifiers, rel string, line int) {
		t.Helper()
		tt.Key(mods, wui.KeyF8)
		wait("跳到 "+rel, func() bool {
			tt.Frame()
			d := a.Ed().CurrentDoc()
			return d != nil && uitest.Ready(d) && uitest.Rel(d) == rel && d.CaretPos() == (text.Pos{Line: line - 1, Col: 4}) && edViewOf(d).ed.Focused()
		})
	}
	step(0, "p1.go", 3)
	notes := func() []ged.Note { tt.Frame(); return edViewOf(d).ed.Notes() }
	if ns := notes(); len(ns) != 1 || ns[0].Line != 2 || strings.TrimSpace(ns[0].Text) != "one unused" {
		t.Errorf("光标所在行的行尾：%+v", ns)
	}
	s := uitest.Settings(a)
	s.ProblemText = "all"
	a.Prefs().SettingsChanged()
	if ns := notes(); len(ns) != 2 || ns[1].Line != 4 {
		t.Errorf("每一行都写：%+v", ns)
	}
	s.ProblemText = "off"
	a.Prefs().SettingsChanged()
	if ns := notes(); len(ns) != 0 {
		t.Errorf("关了还写：%+v", ns)
	}
	step(0, "p1.go", 5) // 提示（第 4 行）不停
	step(0, "p2.go", 4)
	step(0, "p1.go", 3)
	step(wui.Shift, "p2.go", 4)
	step(wui.Shift, "p1.go", 5)

	// 开不成的文件（问题还在列表里、文件没了）：停在它那儿再按一下接着往后走，不是一直回到它
	bad := func(rel string, line int) problems.Problem {
		return problems.Problem{Root: r1.Root, Rel: rel, Line: line, Col: 5, Sev: text.SeverityError, Msg: "bad", Source: "vet"}
	}
	a.Probs().SetLint(r1.Root, "Go", []problems.Problem{bad("a.go", 1), bad("p1.go", 3)})
	a.Ed().OpenFile(a.RepoFor(r2.Root), "p2.go", true)
	at := func(rel string, line int) {
		t.Helper()
		a.Probs().StepProblem(-1)
		wait("到 "+rel, func() bool {
			tt.Frame()
			d := a.Ed().CurrentDoc()
			return uitest.Rel(d) == rel && !uitest.Loading(d) && (!uitest.Ready(d) || d.CaretPos().Line == line-1)
		})
	}
	at("p1.go", 3)
	at("a.go", 1)
	if uitest.Ready(a.Ed().CurrentDoc()) {
		t.Fatal("a.go 不该开得成")
	}
	at("p2.go", 4)
}

// 问题页的“只看错误”：只列错误、标题行上的数也只数错误，标签上的数和 F8 走的不变；选中的那条没列出来时一行也不亮，再列出来还是它；
// 一条错误也没有时说另有几条没列、能全部列出。标题行太窄时这几个按钮在“更多”里。一条问题也没有时能检查当前文件、打开设置。
func TestProblemsErrorsOnly(t *testing.T) {
	r1 := testutil.NewRepo(t, "shop")
	r1.Write("a.go", "package a\n\nvar one = 1\nvar two = 2\nvar three = 3\n")
	r1.Write("b.go", "package a\n\nvar four = 4\n")
	r1.Commit("base")
	a, tt, wait := newUI(t, testutil.Workspace(t, r1.Root), "")
	uitest.Settings(a).Linters = map[string]string{"Go": "true"}
	r := uitest.Repos(a)[0]
	uitest.SetBottomTab(a, app.BottomProblems)
	uitest.SetBottomBar(a, true)
	tt.Frame()

	// 空的：没有文件时检查不了；打开设置到“格式化和检查”
	mustText(t, tt, "没有问题")
	if n, ok := tt.Access("检查当前文件"); !ok || !n.Disabled {
		t.Errorf("没开文件时“检查当前文件”该是灰的：%+v %v", n, ok)
	}
	opened := ""
	uitest.OnOpenSettings(a, func() { opened = uitest.WantedSettings(a) })
	mustClick(t, tt, "打开设置")
	if opened != formatPageName {
		t.Errorf("打开设置该翻到“格式化和检查”：%q", opened)
	}
	if tt.HasText("只看错误") {
		t.Error("一条问题也没有，不该有“只看错误”")
	}

	bad := func(rel string, line int, sev text.Severity, msg string) problems.Problem {
		return problems.Problem{Root: r1.Root, Rel: rel, Line: line, Col: 5, Sev: sev, Msg: msg, Source: "vet"}
	}
	warn, one, two := bad("a.go", 3, text.SeverityWarning, "warn one"), bad("a.go", 4, text.SeverityError, "bad two"), bad("b.go", 3, text.SeverityWarning, "warn four")
	set := func(ps ...problems.Problem) {
		a.Probs().SetLint(r1.Root, "Go", ps)
		tt.Frame()
		tt.Frame()
	}
	set(warn, one, two)
	sel := func() int { return probSel(a) }
	mustClickRow(t, tt, "warn one")
	wait("开到 a.go", func() bool { tt.Frame(); d := a.Ed().CurrentDoc(); return d != nil && uitest.Ready(d) })
	if sel() != 0 {
		t.Fatalf("选中的该是第 0 条：%d", sel())
	}
	mustClick(t, tt, "只看错误")
	tt.Frame()
	mustText(t, tt, "bad two")
	mustText(t, tt, "a.go，1 个问题")
	if !shows(tt, "问题 3") {
		t.Errorf("标签上的数不变：%q", tt.Texts())
	}
	if tt.HasText("warn one") || tt.HasText("warn four") || tt.HasText("b.go，1 个问题") {
		t.Errorf("只看错误时还列着警告：%q", tt.Texts())
	}
	set(bad("a.go", 1, text.SeverityWarning, "warn zero"), warn, one, two) // 前面多了一条：选中的那条（没列出来）成了第 1 条
	if sel() != 1 {
		t.Errorf("没列出来的那条也该跟着：第 %d 条", sel())
	}
	set(warn, two)
	mustText(t, tt, "没有错误")
	mustText(t, tt, "另有 2 个警告和提示没列出来")
	mustClick(t, tt, "全部列出")
	tt.Frame()
	mustText(t, tt, "warn one")
	if tt.HasText("没有错误") || sel() != 0 {
		t.Errorf("全部列出以后选中的还是那一条：第 %d 条；%q", sel(), tt.Texts())
	}

	// 放在右边、最窄：标题行上只剩更多和关闭
	uitest.Settings(a).TermDock = "right"
	uitest.SetRightBar(a, false)
	uitest.Layout(a).TermW = workspace.TermMinW
	tt.Frame()
	tt.Frame()
	again := app.Tip("检查当前文件", "lint.run")
	for _, s := range []string{"只看错误", again, "清空"} {
		if tt.HasText(s) {
			t.Errorf("窄了 %q 该在“更多”里", s)
		}
	}
	more := func(item string) {
		t.Helper()
		mustClick(t, tt, "更多底栏操作")
		if err := chooseMenu(t, tt, item); err != nil {
			t.Fatalf("“更多”里该有 %q：%v", item, err)
		}
		tt.Frame()
	}
	more("只看错误")
	mustText(t, tt, "没有错误")
	more("清空问题")
	mustText(t, tt, "没有问题")
	uitest.SetBottomTab(a, app.BottomOutput)
	a.Log(r, "$ git fetch", "", false)
	tt.Frame()
	more("清空输出")
	if n := len(uitest.Output(a)); n != 0 {
		t.Errorf("从“更多”里清空输出：还有 %d 条", n)
	}
}

// probSel 是选中的那条在 ProblemList 里的下标，没有为 -1。
func probSel(a *app.App) int {
	list, _, _ := a.Probs().ProblemList()
	i := -1
	for _, r := range problemRowsOf(list, a.Probs().ProblemDir, false) {
		if r.head {
			continue
		}
		if i++; r.key() == wsOf(a.W, a.Ws).probs.cur.Peek() {
			return i
		}
	}
	return -1
}

// 问题列表里一条的右键菜单：跳到那一处（开成固定的标签）、复制“在哪: 说明（谁说的）”、在文件树里显示；仓库外的文件最后一项灰着说原因。
func TestProblemMenu(t *testing.T) {
	r1 := testutil.NewRepo(t, "shop")
	r1.Write("sub/a.go", "package a\n\nvar one = 1\n")
	r1.Commit("base")
	a, tt, wait := newUI(t, testutil.Workspace(t, r1.Root), "")
	r := uitest.Repos(a)[0]
	outside := filepath.Join(t.TempDir(), "out.go")
	if err := os.WriteFile(outside, []byte("package out\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := uitest.RepoRoot(r)
	a.Probs().SetLint(root, "Go", []problems.Problem{
		{Root: root, Rel: "sub/a.go", Line: 3, Col: 5, Sev: text.SeverityError, Msg: "one unused", Source: "vet"},
		{Rel: filepath.ToSlash(outside), Line: 1, Sev: text.SeverityWarning, Msg: "far away"},
	})
	uitest.SetBottomTab(a, app.BottomProblems)
	uitest.SetBottomBar(a, true)
	tt.Frame()
	var copied string
	a.W.Proc.CopyText = func(s string) { copied = s }
	open := func(msg string) []string {
		t.Helper()
		b, ok := tt.Visible(msg)
		if !ok {
			t.Fatalf("看不到 %q：%q", msg, tt.Texts())
		}
		tt.RightClickAt(b.X+4, b.Y+4)
		tt.Frame()
		return menuWithWhy(t, tt)
	}
	choose := func(label string) {
		t.Helper()
		if err := tt.ChooseMenuItem(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}

	if m, want := open("one unused"), []string{"跳到这一处", "复制这条问题", "在文件树里显示"}; !slices.Equal(m, want) {
		t.Fatalf("菜单 %q，要 %q", m, want)
	}
	choose("复制这条问题")
	if want := "sub/a.go:3:5: one unused (vet)"; copied != want {
		t.Errorf("复制的是 %q，要 %q", copied, want)
	}
	open("one unused")
	choose("跳到这一处")
	wait("开到第 3 行", func() bool {
		tt.Frame()
		d := a.Ed().CurrentDoc()
		return uitest.Rel(d) == "sub/a.go" && uitest.Ready(d) && d.CaretPos().Line == 2
	})
	open("one unused")
	choose("在文件树里显示")
	if !tt.HasText("a.go") {
		t.Error("文件树该展开到 a.go")
	}
	if m := open("far away"); len(m) != 3 || m[2] != "在文件树里显示（不在工作区的仓库里）" {
		t.Errorf("仓库外的文件：%q", m)
	}
}
