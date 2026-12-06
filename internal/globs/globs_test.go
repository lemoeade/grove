package globs

import (
	"path"
	"slices"
	"strings"
	"testing"
)

// TestGlobs 是全文搜索的包含 / 排除（从 search 包搬过来的，行为不变）。
func TestGlobs(t *testing.T) {
	cases := []struct {
		globs, path string
		want        bool
	}{
		{"*.go", "a/b/c.go", true},
		{"*.go", "a/b/c.gox", false},
		{"node_modules", "web/node_modules/x/y.js", true},
		{"src/*.ts", "src/a.ts", true},
		{"src/*.ts", "src/x/a.ts", false},
		{"src/**/*.ts", "src/x/y/a.ts", true},
		{"src/**/*.ts", "src/a.ts", true},
		{"**/test/**", "a/test/b.go", true},
		{"docs", "docs/a.md", true},
		{"docs/", "x/docs/a.md", true},
		{"/docs/a.md", "docs/a.md", true},
		{"repo/docs", "docs/a.md", true},
		{"*.MD", "a.md", true}, // 不分大小写
		{"a?.txt", "ab.txt", true},
		{"a?.txt", "a/.txt", false},
		{" , *.md ,", "x.md", true},
		{"*.{md,txt}", "a/x.txt", true},
		{"*.{md,txt}", "x.go", false},
		// 非 ASCII（中文、带重音字符）不能被按字节转成 Latin-1 乱码
		{"文档/*.md", "文档/说明.md", true},
		{"文档/*.md", "文档/子目录/说明.md", false},
		{"文档/*.md", "docs/说明.md", false},
		{"café.txt", "a/café.txt", true},
		{"café.txt", "a/CAFÉ.TXT", true},
		{"café.txt", "a/cafe.txt", false},
		{"设计/**", "设计/图标.svg", true},
		{"设计/**", "设计/深色/按钮.png", true},
		{"设计/**", "其他/图标.svg", false},
		{"{文档,设计}/*.md", "设计/规范.md", true},
	}
	for _, c := range cases {
		gs, err := Compile(c.globs)
		if err != nil {
			t.Fatal(err)
		}
		if got := gs.Match("repo", c.path); got != c.want {
			t.Errorf("%q ~ %q = %v", c.globs, c.path, got)
		}
	}
}

// TestMatchRoot 是 files.exclude：都从仓库根算，**/ 开头的才是任何一级；目录合了底下整棵都算。
func TestMatchRoot(t *testing.T) {
	cases := []struct {
		pat, path string
		want      bool
	}{
		{"**/node_modules", "node_modules/a/b.js", true},
		{"**/node_modules", "web/node_modules/a.js", true},
		{"**/node_modules", "web/node_modules", true},
		{"node_modules", "node_modules/a.js", true},
		{"node_modules", "web/node_modules/a.js", false},
		{"*.log", "x.log", true},
		{"*.log", "logs/x.log", false},
		{"**/*.log", "logs/x.log", true},
		{"build", "build", true},
		{"build", "build/out/a.o", true},
		{"build", "src/build.go", false},
		{"**/.DS_Store", "a/.DS_Store", true},
		{"**/*.{js,map}", "dist/a.map", true},
		{"**/*.{js,map}", "dist/a.ts", false},
		{"docs/**/*.tmp", "docs/a/b.tmp", true},
		{"docs/**/*.tmp", "x/docs/a.tmp", false},
	}
	for _, c := range cases {
		gs, err := CompileList([]string{c.pat})
		if err != nil {
			t.Fatal(err)
		}
		if got := gs.MatchRoot(c.path); got != c.want {
			t.Errorf("%q ~ %q = %v", c.pat, c.path, got)
		}
	}
	if gs, _ := CompileList([]string{"a,b"}); !gs.MatchRoot("a,b") || gs.MatchRoot("a") {
		t.Error("CompileList 不按逗号拆")
	}
	if gs, _ := CompileList(nil); gs.MatchRoot("x") {
		t.Error("空的不该合")
	}
}

// TestMatcher 是带缓存的比法和 MatchRoot 一样，Filter 原地去掉合的。
func TestMatcher(t *testing.T) {
	gs, _ := CompileList([]string{"**/node_modules", "build", "*.log"})
	paths := []string{"a.go", "build/x.o", "build", "web/node_modules/a/b.js", "web/node_modules/", "web/a.js", "x.log", "logs/x.log", "buildx/a"}
	m := gs.Matcher()
	for _, p := range paths {
		if got, want := m.Match(p), gs.MatchRoot(strings.TrimSuffix(p, "/")); got != want {
			t.Errorf("Matcher.Match(%q) = %v, MatchRoot = %v", p, got, want)
		}
	}
	kept, n := gs.Matcher().Filter(slices.Clone(paths))
	if want := []string{"a.go", "web/a.js", "logs/x.log", "buildx/a"}; !slices.Equal(kept, want) || n != 5 {
		t.Errorf("Filter = %q, %d", kept, n)
	}
	if kept, n := Set(nil).Matcher().Filter(paths); len(kept) != len(paths) || n != 0 {
		t.Error("空的规则什么也不去掉")
	}
}

// 验证 parentDir 在常见及边界路径上与 path.Dir 完全一致且零分配。
func TestParentDirEquivalence(t *testing.T) {
	cases := []string{
		"", ".", "/", "//", "a", "a/", "a/b", "a/b/", "a/b/c",
		"/a", "/a/", "/a/b", "a//b", "a///", "web/node_modules/a.js",
	}
	for _, p := range cases {
		if got, want := parentDir(p), path.Dir(p); got != want {
			t.Errorf("parentDir(%q) = %q, path.Dir = %q", p, got, want)
		}
		if n := testing.AllocsPerRun(20, func() { _ = parentDir(p) }); n != 0 {
			t.Errorf("parentDir(%q) 分配了 %v 次", p, n)
		}
	}
}

// 验证所有快路径类型与纯正则回退（g.re + path.Dir）在大量模式、大小写、Unicode（含 RE2 折叠 ſ/K）和边界路径上完全一致，且常见调用零分配。
func TestFastPathEquivalenceAndZeroAlloc(t *testing.T) {
	patterns := []string{
		"node_modules",
		"NODE_MODULES/",
		"*.go",
		"*.min.js",
		"*.LOCK",
		"*.sky",
		"*",
		"/*",
		"/*.log",
		"/foo",
		"/",
		"**/node_modules",
		"**/.DS_Store",
		"**/*.lock",
		"**/*.min.js",
		"**/*",
		"**/",
		"**/**",
		"dist/**",
		"repo-a/build/**",
		"repo-a/s/**",
		"repos/a/**",
		"repo/docs",
		"repo/docs/a.md",
		"repo/.",
		"**/. ",
		"**/.",
		"src/*.ts",
		"docs/**/*.tmp",
		"*.{md,txt}",
		"café.txt",
		"文档/*.md",
		"设计/**",
	}
	repos := []string{"repo", "repo-a", "repo-b", "REPO-A", "repos", "repoſ", "repo.log", "foo", "node_modules", ".", "", "a/b"}
	paths := []string{
		"",
		".",
		"/",
		"a.go",
		"A.GO",
		"web/node_modules/x.js",
		"web/node_moduleſ/x.js",
		"web/NODE_MODULES/",
		"web/assets/app.min.js",
		"web/assets/app.MIN.JS",
		"web/assets/app.min.jſ",
		"web/yarn.lock",
		"web/yarn.locK",
		"web/a.ſky",
		"web/a.sKy",
		"dist",
		"dist/",
		"dist/app.js",
		"DIST/sub/app.js",
		"build/out/main.o",
		"s/x.txt",
		"ſ/x.txt",
		"docs/a.md",
		"docs/",
		"foo/bar",
		"a/café.txt",
		"a/CAFÉ.TXT",
		"文档/说明.md",
		"设计/深色/按钮.png",
		"internal/app/commands.go",
		"x.log",
		"logs/x.log",
	}

	// 纯正则参考实现（与优化前逻辑一致）
	refUnder := func(g Glob, p string) bool {
		for q := p; q != "." && q != "/" && q != ""; q = path.Dir(q) {
			if g.re.MatchString(q) {
				return true
			}
		}
		return false
	}
	refMatch := func(s Set, repo, rel string) bool {
		for _, g := range s {
			if g.segment {
				for _, seg := range strings.Split(rel, "/") {
					if g.re.MatchString(seg) {
						return true
					}
				}
				continue
			}
			for _, p := range []string{rel, repo + "/" + rel} {
				if refUnder(g, p) {
					return true
				}
			}
		}
		return false
	}
	refMatchRoot := func(s Set, rel string) bool {
		for _, g := range s {
			if refUnder(g, rel) {
				return true
			}
		}
		return false
	}

	for _, pat := range patterns {
		gs, err := CompileList([]string{pat})
		if err != nil {
			t.Fatalf("CompileList(%q): %v", pat, err)
		}
		for _, p := range paths {
			if got, want := gs.MatchRoot(p), refMatchRoot(gs, p); got != want {
				t.Errorf("MatchRoot pat=%q path=%q: got=%v want=%v", pat, p, got, want)
			}
			for _, repo := range repos {
				if got, want := gs.Match(repo, p), refMatch(gs, repo, p); got != want {
					t.Errorf("Match pat=%q repo=%q path=%q: got=%v want=%v", pat, repo, p, got, want)
				}
			}
		}
	}

	// 常见规则集合的 Set.Match 与 Set.MatchRoot 零分配
	gs, err := Compile("node_modules,*.min.js,**/*.lock,dist/**,repo-a/build/**,repo/docs")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		repo, rel string
		want      bool
	}{
		{"repo-b", "internal/app/commands.go", false},
		{"repo-a", "internal/app/commands.go", false},
		{"repo-a", "build/out/main.o", true},
		{"repo-b", "build/out/main.o", false},
		{"repo-b", "web/node_modules/pkg/index.js", true},
		{"repo-b", "web/assets/bundle.min.js", true},
		{"repo-b", "web/yarn.lock", true},
		{"repo-b", "dist/assets/app.js", true},
		{"repo", "docs/a.md", true},
	} {
		if got := gs.Match(c.repo, c.rel); got != c.want {
			t.Fatalf("Match(%q, %q) = %v, want %v", c.repo, c.rel, got, c.want)
		}
		if n := testing.AllocsPerRun(20, func() {
			_ = gs.Match(c.repo, c.rel)
		}); n != 0 {
			t.Errorf("Set.Match(%q, %q) 分配了 %v 次", c.repo, c.rel, n)
		}
		if n := testing.AllocsPerRun(20, func() {
			_ = gs.MatchRoot(c.rel)
		}); n != 0 {
			t.Errorf("Set.MatchRoot(%q) 分配了 %v 次", c.rel, n)
		}
	}
}

func BenchmarkGlobs50k(b *testing.B) {
	const total = 50000
	dirs := []string{
		"internal/app", "internal/ui", "internal/files", "internal/search",
		"pkg/core/util", "web/src/components", "web/src/pages", "cmd/workbench",
		"docs/architecture", "scripts/ci",
	}
	exts := []string{".go", ".ts", ".tsx", ".js", ".md", ".json", ".css", ".yml"}
	paths := make([]string, total)
	for i := range total {
		d := dirs[i%len(dirs)]
		sub := "m" + string(rune('a'+(i/len(dirs))%26))
		switch {
		case i%200 == 0:
			paths[i] = "web/node_modules/pkg/index.js"
		case i%250 == 0:
			paths[i] = "web/assets/bundle.min.js"
		case i%300 == 0:
			paths[i] = "web/yarn.lock"
		case i%350 == 0:
			paths[i] = "dist/assets/app.js"
		case i%400 == 0:
			paths[i] = "build/out/main.o"
		default:
			paths[i] = d + "/" + sub + "/file_" + string(rune('0'+i%10)) + exts[i%len(exts)]
		}
	}
	gs, err := Compile("node_modules,*.min.js,**/*.lock,dist/**,repo-a/build/**")
	if err != nil {
		b.Fatal(err)
	}
	var sink int
	b.Run("SetMatch", func(b *testing.B) {
		b.ResetTimer()
		for range b.N {
			hits := 0
			for i, p := range paths {
				repo := "repo-b"
				if i%4 == 0 {
					repo = "repo-a"
				}
				if gs.Match(repo, p) {
					hits++
				}
			}
			sink += hits
		}
	})
	b.Run("MatchRoot", func(b *testing.B) {
		b.ResetTimer()
		for range b.N {
			hits := 0
			for _, p := range paths {
				if gs.MatchRoot(p) {
					hits++
				}
			}
			sink += hits
		}
	})
	b.Run("Matcher", func(b *testing.B) {
		b.ResetTimer()
		for range b.N {
			m := gs.Matcher()
			hits := 0
			for _, p := range paths {
				if m.Match(p) {
					hits++
				}
			}
			sink += hits
		}
	})
	_ = sink
}
