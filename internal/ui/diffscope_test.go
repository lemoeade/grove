package ui

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// foldScopes 是 Diff 里每条折叠条上写的所在符号，从上到下（和 ged 画折叠条一样：ged.ChangeAfter 找这段之后第一处改动，
// 再用 scopeAt 认；后面没有改动的是空）。ged 还没画出来时是 nil。
func foldScopes(d *docs.Doc) []string {
	if d == nil || edViewOf(d).diff == nil {
		return nil
	}
	rows := edViewOf(d).diff.Rows()
	var out []string
	for i, row := range rows {
		if row.Kind != ged.Fold {
			continue
		}
		text := ""
		if old := ged.ChangeAfter(rows, i); old >= 0 {
			text, _ = scopeAt(d, old)
		}
		out = append(out, text)
	}
	return out
}

// scopeFile 是两个长函数的 Go 文件（每个 40 行）；改了的是 First 和 Second 中间各一行，和一行超过 200 列的字符串。
func scopeFile(changed bool) string {
	var b strings.Builder
	b.WriteString("package demo\n\nimport \"fmt\"\n\n")
	for _, fn := range []string{"First", "Second"} {
		fmt.Fprintf(&b, "// %s 演示折叠条上的所在函数。\nfunc %s(n int) (int, error) {\n", fn, fn)
		for i := 1; i <= 40; i++ {
			line := fmt.Sprintf("\tn += %d // 第 %d 步", i, i)
			if changed && i == 20 {
				line = fmt.Sprintf("\tn *= %d // 第 %d 步，翻倍", i, i) // 有删有加：两边都有改了的词
			}
			b.WriteString(line + "\n")
		}
		if fn == "Second" {
			msg := strings.Repeat("一行很长的说明，", 12)
			if changed {
				msg = strings.Repeat("一行很长的说明（改过），", 12)
			}
			fmt.Fprintf(&b, "\tfmt.Println(%q)\n", msg)
		}
		b.WriteString("\treturn n, nil\n}\n\n")
	}
	return b.String()
}

func scopeRepo(t *testing.T) (*app.App, func(string, func() bool), *app.Repo) {
	t.Helper()
	repo := testutil.NewRepo(t, "scope")
	repo.Write("demo.go", scopeFile(false))
	repo.Commit("初始提交")
	repo.Write("demo.go", scopeFile(true))
	a, _, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	uitest.SetFullDiff(a, false)
	uitest.SetUnified(a, false)
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	return a, wait, r
}

// 折叠条上写藏着的行之后那处改动所在的函数（像 GitHub 块头 @@ 后面的那段），函数头那行去掉缩进和 {。
// 后面没有改动的折叠条不写（ged 的 TestChangeAfter）。
func TestDiffSepScope(t *testing.T) {
	repo := testutil.NewRepo(t, "scope")
	repo.Write("demo.go", scopeFile(false))
	repo.Commit("初始提交")
	repo.Write("demo.go", scopeFile(true))
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	uitest.SetFullDiff(a, false)
	uitest.SetUnified(a, false)
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	a.Ed().OpenDiff(r, git.Change{Kind: git.Unstaged, Code: 'M', Path: "demo.go"}, true)
	wait("demo.go 的 diff", func() bool { d := diffDoc(a, ""); return d != nil && !uitest.Loading(d) && len(foldScopes(d)) > 0 })
	tt.Frame()
	got := foldScopes(diffDoc(a, ""))
	want := []string{"func First(n int) (int, error)", "func Second(n int) (int, error)", "func Second(n int) (int, error)"}
	if !slices.Equal(got, want) { // 开头、两处改动之间、Second 里两处之间（最后一处离文件结尾不到上下文的行数，没有折叠条）
		t.Errorf("折叠条上写的所在函数：%q，应为 %q", got, want)
	}
	for _, g := range got {
		if strings.HasSuffix(g, "{") {
			t.Errorf("函数头应去掉行尾的 {：%q", g)
		}
	}

	if diffDoc(a, "").DiffOutline() == nil {
		t.Fatal("Go 文件的 Diff 应有旧的一边的大纲")
	}
}

// ⌥Z 在 Diff 标签里也管用：只切这一个标签的软换行。
func TestDiffSoftWrap(t *testing.T) {
	a, wait, r := scopeRepo(t)
	a.Ed().OpenDiff(r, git.Change{Kind: git.Unstaged, Code: 'M', Path: "demo.go"}, true)
	wait("demo.go 的 diff", func() bool { d := diffDoc(a, ""); return d != nil && !uitest.Loading(d) && uitest.DiffModel(d) != nil })
	d := diffDoc(a, "")
	if a.MD().WrapOf(d) {
		t.Fatal("Go 文件的 Diff 默认不该软换行")
	}
	if c := app.Find("view.softWrap"); !uitest.CmdGated(c) || !uitest.CmdEnabled(a, c) {
		t.Fatal("Diff 标签里 ⌥Z 应该能用")
	}
	a.Exec("view.softWrap")
	wait("软换行", func() bool { return a.MD().WrapOf(d) })
	a.Exec("view.softWrap")
	wait("关掉软换行", func() bool { return !a.MD().WrapOf(d) })
}

// TestScreenshotDiffLook 是 Diff 的截图（WORKBENCH_SHOT=目录 时才跑）：
//
//	diff-scope.png  并排、只看改动附近：折叠条左边写所在函数
//	diff-wrap.png   统一、⌥Z 软换行：长的那行折成几行
//	diff-dark.png   深色、并排：红绿和折叠条的淡底
func TestScreenshotDiffLook(t *testing.T) {
	dir := os.Getenv("WORKBENCH_SHOT")
	if dir == "" {
		t.Skip("设置 WORKBENCH_SHOT=目录 才渲染截图")
	}
	repo := testutil.NewRepo(t, "scope")
	repo.Write("demo.go", scopeFile(false))
	repo.Commit("初始提交")
	repo.Write("demo.go", scopeFile(true))
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), t.TempDir())
	tt.SetScale(2)
	tt.SetTitleBar(shotBar)
	uitest.SetBottomBar(a, false)
	uitest.SetFullDiff(a, false)
	uitest.SetUnified(a, false)
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	a.Exec("view.git")
	a.Ed().OpenDiff(r, git.Change{Kind: git.Unstaged, Code: 'M', Path: "demo.go"}, true)
	wait("demo.go 的 diff", func() bool { d := diffDoc(a, ""); return d != nil && !uitest.Loading(d) && len(foldScopes(d)) > 0 })
	writeShot(t, tt, dir, "diff-scope.png")

	a.Exec("diff.unified")
	a.Exec("view.softWrap")
	tt.Frame()
	writeShot(t, tt, dir, "diff-wrap.png")

	a.Exec("view.softWrap")
	a.Exec("diff.unified")
	tt.SetDark(true)
	tt.Frame()
	writeShot(t, tt, dir, "diff-dark.png")
}

// 按改动那行认所在符号，不按第一行看得见的：改动在两个函数之间（上下文里是上一个函数的 }）时不写；
// Markdown 写最里层的标题（## 那节），不是包着全文的 #。
func TestDiffSepScopeChangedLine(t *testing.T) {
	body := func(changed bool) (goSrc, md string) {
		var g, m strings.Builder
		g.WriteString("package demo\n\n")
		m.WriteString("# 全文\n\n")
		for _, fn := range []string{"Alpha", "Beta"} {
			if fn == "Beta" {
				note := "// Beta 在后面。"
				if changed {
					note = "// Beta 在后面，改过的说明。"
				}
				g.WriteString(note + "\n")
			}
			fmt.Fprintf(&g, "func %s() {\n", fn)
			fmt.Fprintf(&m, "## %s 一节\n\n", fn)
			for i := range 30 {
				fmt.Fprintf(&g, "\t_ = %d\n", i)
				line := fmt.Sprintf("第 %d 行。", i)
				if changed && fn == "Beta" && i == 15 {
					line = "改过的第 15 行。"
				}
				m.WriteString(line + "\n\n")
			}
			g.WriteString("}\n\n")
		}
		return g.String(), m.String()
	}
	repo := testutil.NewRepo(t, "scope2")
	g0, m0 := body(false)
	repo.Write("demo.go", g0)
	repo.Write("notes.md", m0)
	repo.Commit("初始提交")
	g1, m1 := body(true)
	repo.Write("demo.go", g1)
	repo.Write("notes.md", m1)
	a, _, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	uitest.SetFullDiff(a, false)
	uitest.SetUnified(a, false)
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))

	a.Ed().OpenDiff(r, git.Change{Kind: git.Unstaged, Code: 'M', Path: "demo.go"}, true)
	wait("demo.go 的 diff", func() bool { d := diffDoc(a, ""); return d != nil && !uitest.Loading(d) && len(foldScopes(d)) > 0 })
	if got := foldScopes(diffDoc(a, "")); slices.ContainsFunc(got, func(s string) bool { return strings.HasPrefix(s, "func ") }) {
		t.Errorf("改动在两个函数之间，折叠条不该写函数：%q", got)
	}

	a.Ed().OpenDiff(r, git.Change{Kind: git.Unstaged, Code: 'M', Path: "notes.md"}, true)
	wait("notes.md 的 diff", func() bool {
		d := diffDoc(a, "")
		return d != nil && !uitest.Loading(d) && strings.HasSuffix(uitest.Title(d), "notes.md") && len(foldScopes(d)) > 0
	})
	got := foldScopes(diffDoc(a, ""))
	if !slices.Contains(got, "## Beta 一节") {
		t.Errorf("Markdown 应写改动所在的那节：%q", got)
	}
	if slices.Contains(got, "# 全文") {
		t.Errorf("不该写包着全文的标题：%q", got)
	}
}
