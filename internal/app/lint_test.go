package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/shellrun"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
)

// 检查跑起来（临时仓库，命令都是 shell 一行，不跑真的 go vet）：保存时跑、问题标进编辑器（行列换成偏移）；退出 0 清掉；
// 没装、超时提示里说、记进输出栏；{file}、{dir} 只换掉自己那一片；跑着时又存只再跑一次；跑的时候打了字，位置跟着挪。
func TestLintOnSave(t *testing.T) {
	repo := testutil.NewRepo(t, "lint")
	repo.Write("a.go", "package a\nvar xyz = 1\n")
	repo.Write("b.go", "package a\n")
	repo.Write("sub/c.go", "package sub\n")
	repo.Commit("base")
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	t.Cleanup(a.Close)
	s := &a.W.Shared.Settings
	s.Shell, s.LintOnSave = "/bin/sh", true
	set := func(cmd string) { s.Linters = map[string]string{"Go": cmd} }
	open := func(name string) *docs.Doc {
		d := a.Ed().OpenFile(a.Ws.Repos[0], name, true)
		wait("读好 "+name, func() bool { return d.Buf != nil && !d.Loading })
		return d
	}
	idle := func() bool { return len(a.Probs().LintRunning()) == 0 }
	save := func(d *docs.Doc, what string) {
		t.Helper()
		d.Buf.Edit(text.Edit{Start: d.Buf.Len(), End: d.Buf.Len(), Text: "\n"})
		a.Ed().Save(d)
		if idle() {
			t.Fatalf("%s：存了没检查", what)
		}
		wait(what, idle)
	}
	probs := func() []string {
		list, _, _ := a.Probs().ProblemList()
		var out []string
		for _, q := range list {
			out = append(out, q.Rel+":"+q.Msg)
		}
		return out
	}
	d := open("a.go")

	set("printf 'a.go:2:5: boom\\n'; exit 1")
	save(d, "保存时检查")
	list, errs, _ := a.Probs().ProblemList()
	if len(list) != 1 || errs != 1 || list[0].Line != 2 || list[0].Col != 5 || list[0].Source != "printf" || list[0].Root != repo.Root {
		t.Fatalf("问题：%+v（错误 %d）", list, errs)
	}
	a.Probs().SyncProblems(d)
	ds := d.Diagnostics()
	at := d.Buf.Offset(text.Pos{Line: 1, Col: 4})
	if len(ds) != 1 || ds[0].Start != at || ds[0].End != at+3 || ds[0].Message != "boom" || ds[0].Severity != text.SeverityError {
		t.Fatalf("诊断：%+v（应从 %d 起三个字）", ds, at)
	}

	set("seq 1 6000 | sed 's/.*/a.go:2:5: boom &/'; exit 1") // 问题行比上限多：只留 MaxLintProblems 个
	save(d, "问题太多")
	if n := len(probs()); n != problems.MaxLintProblems {
		t.Fatalf("问题太多：留了 %d 个", n)
	}

	set("exit 0")
	save(d, "退出 0")
	a.Probs().SyncProblems(d)
	if len(probs()) != 0 || len(d.Diagnostics()) != 0 {
		t.Fatalf("退出 0 没清掉：%q %+v", probs(), d.Diagnostics())
	}

	failed := func() int {
		n := 0
		for _, o := range a.W.Output {
			if o.Failed && strings.Contains(o.Title, "检查 a.go") {
				n++
			}
		}
		return n
	}
	set("echo 'command not found: lintx' >&2; exit 127")
	save(d, "没装")
	if !strings.Contains(a.Ws.saying.Text, "没找到 lintx") || len(probs()) != 0 || failed() != 1 {
		t.Fatalf("没装：提示 %q，问题 %q，输出栏 %d 条", a.Ws.saying.Text, probs(), failed())
	}
	a.Ws.saying = Saying{}
	save(d, "又没装")
	if a.Ws.saying.Text != "已保存 a.go" || failed() != 1 {
		t.Errorf("保存时同一种语言失败第二次还提示：%q（输出栏 %d 条）", a.Ws.saying.Text, failed())
	}

	old := a.W.Proc.LintTimeout
	a.W.Proc.LintTimeout = 200 * time.Millisecond
	t.Cleanup(func() { a.W.Proc.LintTimeout = old })
	set("sleep 5")
	start := time.Now()
	a.Probs().Lint(d) // 手动的：失败都提示
	wait("超时", idle)
	if !strings.Contains(a.Ws.saying.Text, "没跑完") || failed() != 2 || time.Since(start) > 4*time.Second {
		t.Fatalf("超时：提示 %q，输出栏 %d 条，用了 %v", a.Ws.saying.Text, failed(), time.Since(start))
	}
	a.W.Proc.LintTimeout = old

	// {file}：每个文件只换自己的
	b := open("b.go")
	set(`f={file}; printf '%s:1:1: own\n' "${f##*/}"; exit 1`)
	save(d, "a.go 的")
	save(b, "b.go 的")
	if got := probs(); !slices.Equal(got, []string{"a.go:own", "b.go:own"}) {
		t.Fatalf("{file}：%q", got)
	}
	set("echo {file} >/dev/null; exit 0")
	save(d, "a.go 好了")
	if got := probs(); !slices.Equal(got, []string{"b.go:own"}) {
		t.Fatalf("{file} 只清自己的：%q", got)
	}

	// {dir}：换掉那个目录的（同目录别的文件的也算，子目录的不算）
	c := open("sub/c.go")
	set(`printf '%s/c.go:1:1: in dir\n' {dir}; exit 1`)
	save(c, "sub 的")
	if got := probs(); !slices.Equal(got, []string{"b.go:own", "sub/c.go:in dir"}) {
		t.Fatalf("{dir}：%q", got)
	}
	set("echo {dir} >/dev/null; exit 0")
	save(d, "根目录好了")
	if got := probs(); !slices.Equal(got, []string{"sub/c.go:in dir"}) {
		t.Fatalf("{dir}：%q", got)
	}

	// 没占位符：整个仓库这种语言的一起换；跑着时存三次只再跑一次
	runs := filepath.Join(t.TempDir(), "runs")
	set("echo run >> " + shellrun.Quote(runs) + "; sleep 0.3; printf 'a.go:2:5: boom\\n'; exit 1")
	for range 3 {
		d.Buf.Edit(text.Edit{Start: d.Buf.Len(), End: d.Buf.Len(), Text: "\n"})
		a.Ed().Save(d)
	}
	// 跑的时候在开头插一行（没存）：回来的诊断跟着挪
	d.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "// new\n"})
	wait("跑完两次", idle)
	if b, _ := os.ReadFile(runs); strings.Count(string(b), "run") != 2 {
		t.Errorf("跑着时存三次：跑了 %d 次", strings.Count(string(b), "run"))
	}
	if got := probs(); !slices.Equal(got, []string{"a.go:boom"}) {
		t.Fatalf("整个仓库一起换：%q", got)
	}
	a.Probs().SyncProblems(d)
	ds = d.Diagnostics()
	if len(ds) != 1 || ds[0].Start != at+len("// new\n") {
		t.Errorf("跑的时候打了字：%+v（应从 %d 起）", ds, at+len("// new\n"))
	}

	// 关掉保存时检查：存了不跑；手动的照跑，没有命令时提示
	s.LintOnSave = false
	d.Buf.Edit(text.Edit{Start: d.Buf.Len(), End: d.Buf.Len(), Text: "\n"})
	a.Ed().Save(d)
	if !idle() {
		t.Error("关着保存时检查还跑了")
	}
	set(langclient.FormatOff)
	a.Probs().Lint(d)
	if !idle() || a.Ws.saying.Text != "Go 的检查在设置里关掉了" {
		t.Errorf("关掉了：%q", a.Ws.saying.Text)
	}
	s.Linters = nil
	if a.Probs().LinterOf("Go") != "go vet ./{dir}" || a.Probs().LinterOf("Kotlin") != "" {
		t.Errorf("内置默认：%q %q", a.Probs().LinterOf("Go"), a.Probs().LinterOf("Kotlin"))
	}

	// 清空
	a.Probs().ClearProblems()
	a.Probs().SyncProblems(d)
	if len(probs()) != 0 || len(d.Diagnostics()) != 0 || a.Probs().HasProblems() {
		t.Errorf("清空：%q %+v", probs(), d.Diagnostics())
	}
}

// 目录名里带着占位符（仓库里的名字是别人起的）：{file} 换进去的路径里的 {dir} 不再换，引号不会被拆开，目录名不当命令跑。
func TestLintPlaceholderInPath(t *testing.T) {
	repo := testutil.NewRepo(t, "lint")
	const rel = "{dir};touch PWNED;x/f.go"
	repo.Write(rel, "package a\n")
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	t.Cleanup(a.Close)
	s := &a.W.Shared.Settings
	s.Shell, s.Linters = "/bin/sh", map[string]string{"Go": "printf '%s:1:1: %s\\n' {file} {dir}"}
	d := a.Ed().OpenFile(a.Ws.Repos[0], rel, true)
	wait("读好", func() bool { return d.Buf != nil && !d.Loading })
	a.Probs().Lint(d)
	wait("检查完", func() bool { return len(a.Probs().LintRunning()) == 0 })
	if _, err := os.Stat(filepath.Join(repo.Root, "PWNED")); err == nil {
		t.Error("目录名当命令跑了")
	}
	if list, _, _ := a.Probs().ProblemList(); len(list) != 1 || list[0].Rel != rel || list[0].Msg != "{dir};touch PWNED;x" {
		t.Errorf("问题 %+v", list)
	}
}

// 仓库外文件的检查跑着时换了工作区：结果不能写进新工作区的问题列表，也不提示。
func TestLintOutsideRepoWorkspaceSwitch(t *testing.T) {
	ra, rb := testutil.NewRepo(t, "lintA"), testutil.NewRepo(t, "lintB")
	ra.Write("a.go", "package a\n")
	ra.Commit("base")
	rb.Write("b.go", "package b\n")
	rb.Commit("base")
	a, wait := newTestApp(t, testutil.Workspace(t, ra.Root))
	t.Cleanup(a.Close)
	out := filepath.Join(t.TempDir(), "x.go")
	os.WriteFile(out, []byte("package x\n"), 0o644)
	s := &a.W.Shared.Settings
	s.Shell = "/bin/sh"
	s.Linters = map[string]string{"Go": "sleep 0.3; printf '%s:1:1: stale\\n' {file}; exit 1"}
	d := a.Ed().OpenPath(out)
	wait("读好 x.go", func() bool { return d != nil && d.Buf != nil && !d.Loading })
	a.Probs().Lint(d)
	if len(a.Probs().LintRunning()) == 0 {
		t.Fatal("检查没跑起来")
	}
	a.Space().OpenWorkspace(testutil.Workspace(t, rb.Root))
	a.Ws.saying = Saying{}
	end := time.Now().Add(time.Second) // 命令 0.3 秒跑完（取消了就是被杀掉）：等结果回主线程
	wait("回主线程", func() bool { return time.Now().After(end) })
	if list, _, _ := a.Probs().ProblemList(); len(list) != 0 || a.Ws.saying.Text != "" {
		t.Fatalf("旧工作区的检查写进了新工作区：%+v（提示 %q）", list, a.Ws.saying.Text)
	}
}

// 编辑器把诊断沿编辑挪过之后，同一批问题再报一次（检查命令重跑、报的一样）：位置只挪一次，不按旧版本再挪一遍。
func TestLintAnchorNotMovedTwice(t *testing.T) {
	repo := testutil.NewRepo(t, "anchor")
	repo.Write("a.go", "package a\nvar xyz = 1\n")
	repo.Commit("base")
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]
	d := a.Ed().OpenFile(r, "a.go", true)
	wait("读文件", func() bool { return !d.Loading })
	ps := []problems.Problem{{Root: r.Root, Rel: "a.go", Line: 2, Col: 5, Msg: "boom", Source: "lint"}}
	a.Probs().SetLint(r.Root, "Go", slices.Clone(ps))
	a.Probs().SyncProblems(d)
	d.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "// x\n"})
	want := d.Buf.Offset(text.Pos{Line: 2, Col: 4})
	if ds := d.Diagnostics(); len(ds) != 1 || ds[0].Start != want {
		t.Fatalf("改了以后诊断该跟着挪到 %d：%+v", want, ds)
	}
	a.Probs().SetLint(r.Root, "Go", slices.Clone(ps))
	a.Probs().SyncProblems(d)
	if ds := d.Diagnostics(); len(ds) != 1 || ds[0].Start != want {
		t.Fatalf("同一批问题再报一次后诊断在 %+v，该在 %d", ds, want)
	}
}
