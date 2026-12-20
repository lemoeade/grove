package globs

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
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

// 先比开头、结尾的字面再跑正则，结果和直接跑正则一样。
func TestLiteralEnds(t *testing.T) {
	pats := []string{
		"node_modules", "NODE_MODULES/", "*.min.js", "*", "/*.log", "/", "**/node_modules", "**/*.lock", "**/*", "**/", "**/**",
		"dist/**", "repo-a/build/**", "repo/docs/a.md", "**/.", "docs/**/*.tmp", "a*a", "a**/a", "*.{md,txt}", "{a,b/c}d", "a{b", "a}b", "a,b", "café.txt", "设计/**",
	}
	paths := []string{
		"", ".", "/", "a", "aa", "a/a", "a/b/a", "ab", "a}b", "a,b", "ad", "b/cd", "x.md", "X.TXT", "web/NODE_MODULES/", "node_modules", "app.min.js",
		"web/app.MIN.JS", "yarn.lock", "web/yarn.lock", "dist", "dist/", "DIST/sub/app.js", "repo-a/build/x", "REPO/docs/a.md", "docs/x.tmp", "docs/a/b/x.tmp",
		"x.log", "logs/x.log", "a/CAFÉ.TXT", "café.txt", "设计/深色/按钮.png",
	}
	for _, pat := range pats {
		gs, err := CompileList([]string{pat})
		if err != nil {
			t.Fatalf("%q：%v", pat, err)
		}
		for _, p := range paths {
			if got, want := gs[0].match(p), gs[0].re.MatchString(p); got != want {
				t.Errorf("%q 比 %q：%v，正则是 %v", pat, p, got, want)
			}
		}
	}
}

// 带 / 的规则也试仓库名开头的路径，哪一级目录合了都算；不带 / 的不比仓库名。
func TestMatchRepo(t *testing.T) {
	gs, err := Compile("node_modules,*.min.js,**/*.lock,dist/**,repo-a/build/**,repo/docs")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		repo, rel string
		want      bool
	}{
		{"repo-a", "internal/app/commands.go", false},
		{"repo-a", "build/out/main.o", true},
		{"repo-b", "build/out/main.o", false},
		{"repo-b", "web/node_modules/pkg/index.js", true},
		{"node_modules", "a.js", false},
		{"repo-b", "web/assets/bundle.min.js", true},
		{"repo-b", "web/yarn.lock", true},
		{"repo-b", "dist/assets/app.js", true},
		{"repo", "docs/a.md", true},
		{"repo", "docs2/a.md", false},
	} {
		if got := gs.Match(c.repo, c.rel); got != c.want {
			t.Errorf("Match(%q, %q) = %v，要 %v", c.repo, c.rel, got, c.want)
		}
	}
}

// TestFinderSameAsMatch：带缓存的 Finder 和 Set.Match 一条条比的答案一样（随机的规则和路径，同一个 Finder 连着问）；
// 十万个文件、四条 "**/x/**" 这样的规则过一遍，用的 CPU 不到不记的一半。
func TestFinderSameAsMatch(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	names := []string{"a", "b", "src", "node_modules", "dist", "x.go", "y.md", "Repo", "repo", "a.b"}
	pats := []string{"**/node_modules/**", "**/dist", "src/**", "*.go", "a", "repo/src/**", "**/a/*.md", "{a,b}/**", "repo", "**/*.b/**", "dist/"}
	for range 300 {
		var list []string
		for range 1 + rng.Intn(3) {
			list = append(list, pats[rng.Intn(len(pats))])
		}
		set, err := CompileList(list)
		if err != nil {
			t.Fatal(err)
		}
		f := set.Finder()
		for range 60 {
			var segs []string
			for range 1 + rng.Intn(5) {
				segs = append(segs, names[rng.Intn(len(names))])
			}
			repo, rel := names[rng.Intn(len(names))], strings.Join(segs, "/")
			if got, want := f.Match(repo, rel), set.Match(repo, rel); got != want {
				t.Fatalf("规则 %q，仓库 %q 里的 %q：Finder %v，Match %v", list, repo, rel, got, want)
			}
		}
	}

	set, err := Compile("**/node_modules/**, **/dist/**, **/build/**, **/vendor/**")
	if err != nil {
		t.Fatal(err)
	}
	n := 100000
	if testutil.Race { // race 下正则慢几十倍：比例一样，少比一些
		n = 2000
	}
	var paths []string
	for i := range n {
		d := i % (n / 20) // 一个目录里二十个文件
		paths = append(paths, fmt.Sprintf("pkg%d/sub%d/lib%d/src/mod%d/f%d.go", d%20, d%50, d%7, d, i))
	}
	cpu := func(match func(repo, rel string) bool) time.Duration {
		start := testutil.CPUTime(t) // 按 CPU 时间算：机器忙时墙上时间慢好几倍
		for _, p := range paths {
			if match("repo", p) {
				t.Fatalf("%s 不该合", p)
			}
		}
		return testutil.CPUTime(t) - start
	}
	plain, cached := cpu(set.Match), cpu(set.Finder().Match)
	t.Logf("%d 个文件：Set.Match %v，Finder %v", n, plain, cached)
	if 2*cached > plain { // 比的是两种比法的 CPU 时间之比（平常三倍多），不看绝对值
		t.Errorf("%d 个文件过一遍用了 %v CPU，不记的 %v：应该不到一半", n, cached, plain)
	}
}
