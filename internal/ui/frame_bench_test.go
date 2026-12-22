package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// benchGoSource 生成约 300 行的逼真 Go 源码，用于完整编辑器帧基准。
func benchGoSource(pkg string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "package %s\n\nimport (\n\t\"context\"\n\t\"fmt\"\n\t\"slices\"\n\t\"strings\"\n\t\"sync\"\n\t\"time\"\n)\n\n", pkg)
	b.WriteString("// Entry 表示一条工作项记录。\ntype Entry struct {\n\tID        string\n\tTitle     string\n\tTags      []string\n\tUpdatedAt time.Time\n\tPriority  int\n\tDone      bool\n}\n\n")
	b.WriteString("// Store 维护按名称索引的工作项集合。\ntype Store struct {\n\tmu    sync.RWMutex\n\titems map[string]*Entry\n\torder []string\n}\n\n")
	b.WriteString("// NewStore 创建一个新的内存存储。\nfunc NewStore() *Store {\n\treturn &Store{items: make(map[string]*Entry, 32)}\n}\n\n")
	for i := range 16 {
		fmt.Fprintf(&b, "// ProcessBatch%02d 处理第 %d 批任务并汇总结果。\n", i+1, i+1)
		fmt.Fprintf(&b, "func (s *Store) ProcessBatch%02d(ctx context.Context, prefix string, limit int) ([]Entry, error) {\n", i+1)
		b.WriteString("\ts.mu.RLock()\n\tdefer s.mu.RUnlock()\n")
		b.WriteString("\tif err := ctx.Err(); err != nil {\n\t\treturn nil, err\n\t}\n")
		b.WriteString("\tvar out []Entry\n")
		b.WriteString("\tfor _, id := range s.order {\n")
		b.WriteString("\t\tif prefix != \"\" && !strings.HasPrefix(id, prefix) {\n\t\t\tcontinue\n\t\t}\n")
		b.WriteString("\t\tif e, ok := s.items[id]; ok && !e.Done {\n")
		b.WriteString("\t\t\tif slices.Contains(e.Tags, \"urgent\") || e.Priority > 2 {\n")
		b.WriteString("\t\t\t\tout = append(out, *e)\n")
		b.WriteString("\t\t\t}\n")
		b.WriteString("\t\t}\n")
		b.WriteString("\t\tif limit > 0 && len(out) >= limit {\n\t\t\tbreak\n\t\t}\n")
		b.WriteString("\t}\n")
		fmt.Fprintf(&b, "\tif len(out) == 0 {\n\t\treturn nil, fmt.Errorf(\"batch %02d: empty for %%q\", prefix)\n\t}\n", i+1)
		b.WriteString("\treturn out, nil\n}\n\n")
	}
	return b.String()
}

// startBenchUI 构造 1280×800 的完整 Grove 窗口无头基准驱动。
func startBenchUI(b *testing.B, ws string) *uitest.Driver {
	b.Helper()
	dr := uitest.Start(b, ws, "", func(a *app.App) func() {
		winOf(a.W).bareStart = true
		return View(a)
	})
	uitest.SetRightBar(dr.A, true) // 量的是历史开着、底栏收着
	uitest.SetBottomBar(dr.A, false)
	dr.T.SetSize(1280, 800)
	for _, r := range uitest.Repos(dr.A) {
		dr.A.Repos().RefreshRepo(r, app.WhyManual)
	}
	dr.WaitLoaded()
	return dr
}

// BenchmarkFrameFiles 测 3 仓库工作区下文件侧栏展开、打开 Go 文件时的完整 1280×800 稳态单帧开销。
func BenchmarkFrameFiles(b *testing.B) {
	alpha, beta, gamma, ws := testutil.ThreeRepos(b)
	for _, pair := range []struct {
		r   *testutil.Repo
		pkg string
	}{{alpha, "alpha"}, {beta, "beta"}, {gamma, "gamma"}} {
		pair.r.Write("cmd/app/main.go", fmt.Sprintf("package main\n\nfunc main() { println(%q) }\n", pair.pkg))
		pair.r.Write("internal/core/engine.go", benchGoSource("core")[:1200])
		pair.r.Write("internal/core/state.go", "package core\n\ntype State struct{ Ready bool }\n")
		pair.r.Write("pkg/server/handler.go", "package server\n\nfunc Handle() string { return \"ok\" }\n")
		pair.r.Write("pkg/server/router.go", "package server\n\nfunc Route() {}\n")
		pair.r.Write("docs/architecture.md", "# Architecture\n\nOverview.\n")
		pair.r.Commit("add project files")
	}
	alpha.Write("pkg/server/handler.go", "package server\n\nfunc Handle() string { return \"modified\" }\n")
	beta.Write("internal/core/state.go", "package core\n\ntype State struct{ Ready bool; Count int }\n")
	gamma.Write("pkg/server/new_file.go", "package server\n\nfunc New() {}\n")

	dr := startBenchUI(b, ws)
	a, tt := dr.A, dr.T
	uitest.SetSidebar(a, true)
	uitest.SetSidebarMode(a, workspace.ModeFiles)
	uitest.SetRightBar(a, false)
	uitest.SetBottomBar(a, false)

	repos := uitest.Repos(a)
	for _, r := range repos {
		uitest.SetRepoExpanded(r, true)
		a.Tree().EnsureFiles(r)
	}
	dr.Wait("文件树就绪", func() bool {
		for _, r := range repos {
			if !uitest.Files(r).Loaded {
				return false
			}
		}
		return true
	})
	for _, r := range repos {
		for _, dir := range []string{"cmd", "cmd/app", "internal", "internal/core", "pkg", "pkg/server", "docs"} {
			a.Tree().ToggleDir(r, dir)
		}
	}
	d := a.Ed().OpenFile(repos[1], "internal/core/engine.go", true)
	dr.WaitReady(d)
	dr.Wait("目录展开", func() bool { return len(a.Tree().TreeRows()) >= 20 })
	for range 3 {
		tt.Frame()
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		tt.Frame()
	}
}

// BenchmarkFrameGit 测 3 仓库均含已暂存/未暂存/未跟踪改动时 Git 侧栏活跃的完整 1280×800 稳态单帧开销。
func BenchmarkFrameGit(b *testing.B) {
	alpha, beta, gamma, ws := testutil.ThreeRepos(b)
	for _, r := range []*testutil.Repo{alpha, beta, gamma} {
		r.Write("internal/service.go", "package internal\n\nfunc Run() int { return 1 }\n")
		r.Write("internal/util.go", "package internal\n\nfunc Util() string { return \"a\" }\n")
		r.Write("pkg/api.go", "package pkg\n\nconst Version = 1\n")
		r.Commit("add tracked files")

		// 已暂存改动
		r.Write("pkg/api.go", "package pkg\n\nconst Version = 2\n")
		r.Git("add", "pkg/api.go")
		// 未暂存改动
		r.Write("internal/service.go", "package internal\n\nfunc Run() int { return 2 }\n")
		r.Write("internal/util.go", "package internal\n\nfunc Util() string { return \"b\" }\n")
		// 未跟踪文件
		r.Write("scratch/todo.md", "# TODO\n")
		r.Write("untracked.txt", "temp\n")
	}

	dr := startBenchUI(b, ws)
	a, tt := dr.A, dr.T
	uitest.SetSidebar(a, true)
	uitest.SetSidebarMode(a, workspace.ModeGit)
	uitest.SetRightBar(a, false)
	uitest.SetBottomBar(a, false)
	a.Git().SetAllGitOpen(true)

	d := a.Ed().OpenFile(uitest.Repos(a)[0], "internal/service.go", true)
	dr.WaitReady(d)
	dr.Wait("Git 变更行就绪", func() bool { return len(a.Git().GitRows()) >= 18 })
	for range 3 {
		tt.Frame()
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		tt.Frame()
	}
}

// BenchmarkFrameHistory 测右栏历史面板活跃（含提交图与多条提交记录）的完整 1280×800 稳态单帧开销。
func BenchmarkFrameHistory(b *testing.B) {
	alpha, _, _, ws := testutil.ThreeRepos(b)
	alpha.Git("switch", "-q", "-c", "feature/ui")
	alpha.Write("feat1.go", "package alpha\n\nconst F1 = 1\n")
	alpha.Commit("feature: step 1")
	alpha.Write("feat2.go", "package alpha\n\nconst F2 = 2\n")
	alpha.Commit("feature: step 2")
	alpha.Git("switch", "-q", "main")
	alpha.Write("main1.go", "package alpha\n\nconst M1 = 1\n")
	alpha.Commit("main: update 1")
	alpha.Git("merge", "--no-ff", "-q", "-m", "merge feature/ui", "feature/ui")
	alpha.Git("tag", "v0.1.0")
	alpha.ManyCommits(35)

	dr := startBenchUI(b, ws)
	a, tt := dr.A, dr.T
	uitest.SetSidebar(a, true)
	uitest.SetSidebarMode(a, workspace.ModeFiles)
	uitest.SetRightBar(a, true)
	uitest.SetBottomBar(a, false)

	r := uitest.Repos(a)[0]
	d := a.Ed().OpenFile(r, "feat1.go", true)
	dr.WaitReady(d)
	dr.Wait("历史提交与图就绪", func() bool {
		h := app.HistOf(r)
		return uitest.HistReady(h) && len(uitest.Commits(h)) >= 30 && len(uitest.Graph(h)) >= 30
	})
	for range 3 {
		tt.Frame()
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		tt.Frame()
	}
}

// BenchmarkFrameEditor 测 300 行 Go 文件在编辑器打开（含语法高亮、小地图、多标签、状态栏）的完整 1280×800 稳态单帧开销。
func BenchmarkFrameEditor(b *testing.B) {
	alpha, beta, gamma, ws := testutil.ThreeRepos(b)
	src := benchGoSource("service")
	alpha.Write("internal/service/engine.go", src)
	alpha.Write("internal/service/types.go", "package service\n\ntype Config struct{ Addr string }\n")
	alpha.Commit("add 300-line service")
	// 制造一处改动以便装订线改动标记生效
	alpha.Write("internal/service/engine.go", strings.Replace(src, "limit > 0", "limit >= 1", 1))
	beta.Write("handler.go", "package beta\n\nfunc Serve() {}\n")
	beta.Commit("add handler")
	gamma.Write("README.md", "# gamma\n\nnotes.\n")
	gamma.Commit("add readme")

	dr := startBenchUI(b, ws)
	a, tt := dr.A, dr.T
	uitest.SetSidebar(a, true)
	uitest.SetSidebarMode(a, workspace.ModeFiles)
	uitest.SetRightBar(a, false)
	uitest.SetBottomBar(a, false)

	repos := uitest.Repos(a)
	d1 := a.Ed().OpenFile(repos[0], "internal/service/types.go", true)
	d2 := a.Ed().OpenFile(repos[1], "handler.go", true)
	d3 := a.Ed().OpenFile(repos[2], "README.md", true)
	d4 := a.Ed().OpenFile(repos[0], "internal/service/engine.go", true)
	dr.WaitReady(d1)
	dr.WaitReady(d2)
	dr.WaitReady(d3)
	dr.WaitReady(d4)
	a.Win().RequestFocus(app.FocusEditor)
	for range 3 {
		tt.Frame()
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		tt.Frame()
	}
}

// BenchmarkBeatManyChanges 测 10 个仓库一共 10,000 项改动、Git 栏里选中一行时跳一下（敲一个字、终端来一批输出）的开销。
// 选中的行上行内按钮一直画着，每一跳都问作用于几项（MenuChanges）：应该和改动有多少无关。
func BenchmarkBeatManyChanges(b *testing.B) {
	var roots []string
	for i := range 10 {
		r := testutil.NewRepo(b, fmt.Sprintf("r%d", i))
		r.Write("a.txt", "a\n")
		r.Commit("init")
		roots = append(roots, r.Root)
	}
	dr := startBenchUI(b, testutil.Workspace(b, roots...))
	a, tt := dr.A, dr.T
	a.Ed().ShowSidebar(workspace.ModeGit)
	for _, r := range uitest.Repos(a) {
		st := uitest.Status(r)
		for i := range 1000 {
			st.Changes = append(st.Changes, git.Change{Kind: git.Unstaged, Code: 'M', Path: fmt.Sprintf("file%04d.go", i)})
		}
		st.Count, st.Unstaged = 1000, 1000
		uitest.SetStatus(r, st)
	}
	a.Git().SetAllGitOpen(true)
	tt.Frame()
	if err := clickRow(tt, "file0005.go"); err != nil {
		b.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find("暂存"); !ok {
		b.Fatal("选中的行上应有行内按钮")
	}

	b.ResetTimer()
	for range b.N {
		tt.Frame()
	}
}
