package search

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这里的测试都在 t.TempDir() 的临时仓库上跑；BenchmarkWorkspace 只读用户的工作区。

// fixture 建一个临时仓库：几种文件，外加二进制、超过 2 MB、被忽略、已删除的各一个。
func fixture(t testing.TB) Root {
	t.Helper()
	r := testutil.NewRepo(t, "demo")
	r.Write(".gitignore", "node_modules/\n")
	r.Write("a.go", "package a\n\n// Hello hello HELLO\nfunc helloWorld() {}\n\tx := \"hello\" // 中文 测试 hello\n")
	r.Write("docs/b.md", "# 标题\n\n测试一下，hello。\n")
	r.Write("docs/sub/c.md", "hello\n")
	r.Write("gone.txt", "hello\n")
	r.Commit("初始")
	if err := os.Remove(filepath.Join(r.Root, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	r.Write("bin.dat", "hello\x00hello\n")
	r.Write("big.txt", strings.Repeat("hello ", MaxFileSize/6+10))
	r.Write("node_modules/x.js", "hello\n")
	r.Write("new.txt", "未跟踪的 hello\n") // 未跟踪、没被忽略：要搜
	return Root{Name: "demo", Dir: r.Root}
}

func where(ms []Match) []string {
	var out []string
	for _, m := range ms {
		out = append(out, fmt.Sprintf("%s:%d:%d", m.Path, m.Line+1, m.Col+1))
	}
	return out
}

func TestModes(t *testing.T) {
	root := fixture(t)
	cases := []struct {
		name string
		q    Query
		want []string
	}{
		{"不区分大小写", Query{Text: "hello"}, []string{
			"a.go:3:4", "a.go:3:10", "a.go:3:16", "a.go:4:6", "a.go:5:8", "a.go:5:32",
			"docs/b.md:3:16", "docs/sub/c.md:1:1", "new.txt:1:14"}},
		{"区分大小写", Query{Text: "Hello", CaseSensitive: true}, []string{"a.go:3:4"}},
		{"整词", Query{Text: "hello", WholeWord: true, Include: "*.go"}, []string{
			"a.go:3:4", "a.go:3:10", "a.go:3:16", "a.go:5:8", "a.go:5:32"}},
		{"正则", Query{Text: `hel+o[A-Z]\w+`, Regexp: true, CaseSensitive: true}, []string{"a.go:4:6"}},
		{"正则不区分大小写", Query{Text: `^// h`, Regexp: true}, []string{"a.go:3:1"}},
		{"中文按字节算列", Query{Text: "测试"}, []string{"a.go:5:25", "docs/b.md:3:1"}},
		{"包含目录", Query{Text: "hello", Include: "docs/**"}, []string{"docs/b.md:3:16", "docs/sub/c.md:1:1"}},
		{"包含仓库名开头", Query{Text: "hello", Include: "demo/docs/sub"}, []string{"docs/sub/c.md:1:1"}},
		{"排除目录名", Query{Text: "hello", Exclude: "sub, *.go, new.txt"}, []string{"docs/b.md:3:16"}},
		{"花括号", Query{Text: "hello", Include: "*.{md,txt}", Exclude: "docs/sub/"}, []string{"docs/b.md:3:16", "new.txt:1:14"}},
	}
	for _, c := range cases {
		res := Search(context.Background(), []Root{root}, c.q)
		if res.Err != nil {
			t.Fatalf("%s: %v", c.name, res.Err)
		}
		if got := where(res.Matches); !slices.Equal(got, c.want) {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}

	res := Search(context.Background(), []Root{root}, Query{Text: "hello"})
	// 二进制和超过 2 MB 的跳过；删掉的不在 ls-files 里；node_modules 被忽略
	if res.Files != 4 || res.Skipped != 2 || res.Searched != 5 || res.Truncated {
		t.Errorf("files=%d skipped=%d searched=%d truncated=%v", res.Files, res.Skipped, res.Searched, res.Truncated)
	}
	m := res.Matches[4] // a.go 第 5 行：开头的制表符去掉、匹配在预览里的位置对得上
	if m.Preview != `x := "hello" // 中文 测试 hello` || m.Preview[m.PreviewCol:m.PreviewCol+m.Len] != "hello" {
		t.Errorf("预览 %q @%d", m.Preview, m.PreviewCol)
	}
	if m.Repo != "demo" || m.Root != root.Dir {
		t.Errorf("仓库 %q %q", m.Repo, m.Root)
	}

	for _, q := range []Query{{Text: ""}, {Text: "a(", Regexp: true}, {Text: "x", Include: "{"}} {
		if res := Search(context.Background(), []Root{root}, q); res.Err == nil && q.Include == "" {
			t.Errorf("%+v 应报错", q)
		}
	}
	if res := Search(context.Background(), []Root{root}, Query{Text: "a(", Regexp: true}); !strings.HasPrefix(res.Err.Error(), "正则写错了") {
		t.Errorf("错误 %v", res.Err)
	}
}

func TestPreviewLongLine(t *testing.T) {
	line := []byte(strings.Repeat("甲", 100) + "needle" + strings.Repeat("乙", 200))
	s := 300
	p, pc := preview(line, s, s+6)
	if !strings.HasPrefix(p, "…") || !strings.HasSuffix(p, "…") || p[pc:pc+6] != "needle" {
		t.Fatalf("预览 %q @%d", p, pc)
	}
	if len(p) > previewBefore+previewAfter+20 {
		t.Errorf("预览太长：%d 字节", len(p))
	}
}

// 很多结果：截在 MaxMatches，留下的是按路径、行排的前 MaxMatches 处，每次一样。
func TestCapAndOrder(t *testing.T) {
	dir := t.TempDir()
	var files []string
	for i := range 40 {
		name := fmt.Sprintf("f%02d.txt", i)
		files = append(files, name)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(strings.Repeat("x x x\n", 100)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root := Root{Name: "r", Dir: dir, Files: files}
	var first []string
	for range 5 {
		res := Search(context.Background(), []Root{root}, Query{Text: "x"})
		if len(res.Matches) != MaxMatches || !res.Truncated || res.Files != MaxMatches/300+1 {
			t.Fatalf("matches=%d truncated=%v files=%d", len(res.Matches), res.Truncated, res.Files)
		}
		got := where(res.Matches)
		if first == nil {
			first = got
			if got[0] != "f00.txt:1:1" || got[MaxMatches-1] != "f16.txt:67:3" {
				t.Fatalf("顺序：%s … %s", got[0], got[MaxMatches-1])
			}
		} else if !slices.Equal(first, got) {
			t.Fatal("两次结果不一样")
		}
	}
}

func TestCancel(t *testing.T) {
	root := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if res := Search(ctx, []Root{root}, Query{Text: "hello"}); res.Err != context.Canceled || len(res.Matches) != 0 {
		t.Fatalf("取消后 err=%v matches=%d", res.Err, len(res.Matches))
	}
}

// bigRepo 建 files 个 lines 行的文件（git init 但不提交：ls-files --others 也列出它们）。
func bigRepo(t testing.TB, files, lines int) Root {
	t.Helper()
	r := testutil.NewRepo(t, "big")
	var b strings.Builder
	for i := range lines {
		fmt.Fprintf(&b, "func handler%d(w http.ResponseWriter, r *http.Request) { // 第 %d 行 TODO 处理错误\n", i, i)
	}
	text := []byte(b.String())
	for i := range files {
		dir := filepath.Join(r.Root, fmt.Sprintf("pkg%02d", i/50))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%04d.go", i)), text, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return Root{Name: "big", Dir: r.Root}
}

// TestHundredThousandLines 是定好的预算：10 万行的工作区搜索 < 1 s（含 git ls-files；-race 下放宽，见 testutil.Budget）。
func TestHundredThousandLines(t *testing.T) {
	if testing.Short() {
		t.Skip("-short")
	}
	root := bigRepo(t, 1000, 100)
	for _, q := range []Query{
		{Text: "handler99("},                          // 字面，不区分大小写，每个文件一处：1000 个文件全搜一遍
		{Text: "handler7"},                            // 字面，截在 5000
		{Text: "ResponseWriter", CaseSensitive: true}, // 字面，每行一处：截在 5000
		{Text: "处理错误", WholeWord: true},
		{Text: `handler\d+5\(`, Regexp: true},
	} {
		r := root // 每次都现跑 ls-files
		start := time.Now()
		res := Search(context.Background(), []Root{r}, q)
		d := time.Since(start)
		if res.Err != nil {
			t.Fatal(res.Err)
		}
		t.Logf("%-16q %5d 处 %4d 个文件 搜了 %4d 个 %v", q.Text, len(res.Matches), res.Files, res.Searched, d.Round(time.Millisecond))
		if d > testutil.Budget(time.Second) {
			t.Errorf("%q 用了 %v，超过 %v", q.Text, d, testutil.Budget(time.Second))
		}
	}
}

func BenchmarkHundredThousandLines(b *testing.B) {
	root := bigRepo(b, 1000, 100)
	files := Search(context.Background(), []Root{root}, Query{Text: "x"}).Searched
	b.Logf("%d 个文件", files)
	for _, q := range []Query{{Text: "handler7"}, {Text: `handler\d+5\(`, Regexp: true}} {
		b.Run(q.Text, func(b *testing.B) {
			for b.Loop() {
				if res := Search(context.Background(), []Root{root}, q); res.Err != nil {
					b.Fatal(res.Err)
				}
			}
		})
	}
}

// BenchmarkSearchMissRegex 在预列好文件列表的 1000×100 行仓库上测 RE2 / regexp2 预筛收益（不含 git ls-files）。
func BenchmarkSearchMissRegex(b *testing.B) {
	root := bigRepo(b, 1000, 100)
	list := make([]string, 0, 1000)
	for i := range 1000 {
		list = append(list, fmt.Sprintf("pkg%02d/f%04d.go", i/50, i))
	}
	root.Files = list
	for _, q := range []Query{
		{Text: `nonexistent\d+Token\(`, Regexp: true},
		{Text: `(?=handler7)handler7\d+`, Regexp: true},
		{Text: `(?=nonexistent)nonexistent\d+`, Regexp: true},
	} {
		b.Run(q.Text, func(b *testing.B) {
			for b.Loop() {
				if res := Search(context.Background(), []Root{root}, q); res.Err != nil {
					b.Fatal(res.Err)
				}
			}
		})
	}
}

// BenchmarkWorkspace 在用户的真实工作区里搜（只读：ls-files 和读文件），没有就跳过。
func BenchmarkWorkspace(b *testing.B) {
	roots, err := workspace.Load(workspace.DefaultPath)
	if err != nil {
		b.Skip(err)
	}
	var rs []Root
	for _, dir := range roots {
		rs = append(rs, Root{Name: filepath.Base(dir), Dir: dir})
	}
	res := Search(context.Background(), rs, Query{Text: "the"})
	b.Logf("%d 个仓库，搜了 %d 个文件，跳过 %d 个，%d 处（截断=%v），%v", len(rs), res.Searched, res.Skipped, len(res.Matches), res.Truncated, res.Elapsed)
	for _, q := range []Query{{Text: "TODO", CaseSensitive: true}, {Text: "the"}, {Text: `func \w+\(`, Regexp: true}} {
		b.Run(q.Text, func(b *testing.B) {
			for b.Loop() {
				if res := Search(context.Background(), rs, q); res.Err != nil {
					b.Fatal(res.Err)
				}
			}
		})
	}
}

// "也搜被忽略的文件"：.gitignore 忽略的一个个列出来接在后面搜（按路径排、不重复）；
// 给了 Files（文件树的列表）也不改它；文件夹（不是 Git 仓库）没有被忽略的一说。
func TestIgnoredFiles(t *testing.T) {
	root := fixture(t)
	if err := os.MkdirAll(filepath.Join(root.Dir, "node_modules/pkg/deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root.Dir, "node_modules/pkg/deep/z.js"), []byte("x hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	q := Query{Text: "hello", Include: "*.js, *.txt"}
	if got := where(Search(context.Background(), []Root{root}, q).Matches); !slices.Equal(got, []string{"new.txt:1:14"}) {
		t.Fatalf("没开：%q", got)
	}
	q.Ignored = true
	res := Search(context.Background(), []Root{root}, q)
	if got := where(res.Matches); !slices.Equal(got, []string{"new.txt:1:14", "node_modules/pkg/deep/z.js:1:3", "node_modules/x.js:1:1"}) {
		t.Fatalf("开了：%q", got)
	}
	if res.IgnoredCut {
		t.Error("没超也说只搜了前面的")
	}
	all := Search(context.Background(), []Root{root}, Query{Text: "hello", Ignored: true})
	if seen := where(all.Matches); len(slices.Compact(slices.Clone(seen))) != len(seen) || all.Files != 6 {
		t.Errorf("全搜：%d 个文件 %q", all.Files, seen)
	}

	listed := make([]string, 1, 8)
	listed[0] = "a.go"
	tree := root
	tree.Files = listed
	res = Search(context.Background(), []Root{tree}, Query{Text: "hello", Ignored: true})
	if got := where(res.Matches); len(got) != 8 || got[6] != "node_modules/pkg/deep/z.js:1:3" {
		t.Errorf("给了 Files：%q", got)
	}
	if len(tree.Files) != 1 || listed[:2][1] != "" {
		t.Errorf("改了文件树的列表：%q", listed[:2])
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "p.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	plain := Search(context.Background(), []Root{{Name: "p", Dir: dir, Plain: true}}, Query{Text: "hello", Ignored: true})
	if plain.Err != nil || len(plain.Matches) != 1 {
		t.Errorf("文件夹：%v %q", plain.Err, where(plain.Matches))
	}
}

// "也搜 2 MB 以上的大文件"：3 MB 的平常跳过、开了能搜（预览照常截）；超过 MaxBigFileSize 的照旧跳过算进 Skipped。
func TestBigFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, size int) {
		t.Helper()
		b := []byte(strings.Repeat("abcdefghi\n", size/10))
		b = append(b, "needle in the haystack\n"...)
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("three.txt", 3<<20)
	write("huge.txt", MaxBigFileSize+1<<20)
	write("small.txt", 100)
	root := Root{Name: "r", Dir: dir, Files: []string{"huge.txt", "small.txt", "three.txt"}}
	res := Search(context.Background(), []Root{root}, Query{Text: "needle"})
	if got := where(res.Matches); !slices.Equal(got, []string{"small.txt:11:1"}) || res.Skipped != 2 {
		t.Fatalf("没开：%q skipped=%d", got, res.Skipped)
	}
	res = Search(context.Background(), []Root{root}, Query{Text: "needle", Big: true})
	want := fmt.Sprintf("three.txt:%d:1", 3<<20/10+1)
	if got := where(res.Matches); !slices.Equal(got, []string{"small.txt:11:1", want}) || res.Skipped != 1 {
		t.Fatalf("开了：%q skipped=%d", got, res.Skipped)
	}
	if m := res.Matches[1]; m.Preview != "needle in the haystack" {
		t.Errorf("预览 %q", m.Preview)
	}
	if (Query{}).MaxSize() != MaxFileSize || (Query{Big: true}).MaxSize() != MaxBigFileSize {
		t.Error("MaxSize")
	}
}

// Query.Limit：0 是 MaxMatches，往上加能多收，最多 MaxLimit；一个文件里的也按它截。
func TestLimit(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "x.txt"), []byte(strings.Repeat("x\n", MaxLimit+100)), 0o644); err != nil {
		t.Fatal(err)
	}
	root := Root{Name: "r", Dir: dir, Files: []string{"x.txt"}}
	for _, c := range []struct{ limit, want int }{{0, MaxMatches}, {12000, 12000}, {MaxLimit * 3, MaxLimit}} {
		res := Search(context.Background(), []Root{root}, Query{Text: "x", Limit: c.limit})
		if len(res.Matches) != c.want || !res.Truncated || res.Files != 1 {
			t.Errorf("limit %d：%d 处 truncated=%v", c.limit, len(res.Matches), res.Truncated)
		}
	}
}

// M51：正则的候选先取 2*limit 处，被拒掉的（全词模式下在标识符中间的、匹配空串的）不能把后面真的匹配挤掉：
// 几十处拒掉的后面那一处照样找得到，够数就停。
func TestRegexpRejectedCandidates(t *testing.T) {
	const limit = 10
	data := []byte(strings.Repeat("inner\n", 3*limit) + "x in y\n" + strings.Repeat("in\n", 2*limit))
	for _, c := range []struct {
		name string
		q    Query
		want []string // 前几处的 行:列
		n    int
	}{
		{"RE2 全词", Query{Text: `in`, Regexp: true, WholeWord: true}, []string{"31:3", "32:1"}, limit},
		{"RE2 空匹配", Query{Text: `y*`, Regexp: true}, []string{"31:6"}, 1},
		{"regexp2 全词", Query{Text: `(?=i)in`, Regexp: true, WholeWord: true}, []string{"31:3", "32:1"}, limit},
		{"regexp2 空匹配", Query{Text: `(?!z)y*`, Regexp: true}, []string{"31:6"}, 1},
	} {
		m, err := Compile(c.q)
		if err != nil {
			t.Fatalf("%s：%v", c.name, err)
		}
		ms, err := m.file(data, limit)
		if err != nil {
			t.Fatalf("%s：%v", c.name, err)
		}
		var got []string
		for _, x := range ms {
			got = append(got, fmt.Sprintf("%d:%d", x.Line+1, x.Col+1))
		}
		if len(got) != c.n || !slices.Equal(got[:min(len(got), len(c.want))], c.want) {
			t.Errorf("%s：%d 处 %v，要 %d 处、开头 %v", c.name, len(got), got, c.n, c.want)
		}
	}
	// 被拒得多、后面没有更多真的匹配：照样一处不多
	m, _ := Compile(Query{Text: `in`, Regexp: true, WholeWord: true})
	if ms, _ := m.file([]byte(strings.Repeat("inner ", 5*limit)+"in"), limit); len(ms) != 1 || ms[0].Col != 5*limit*6 {
		t.Errorf("最后一处：%+v", ms)
	}
}

// ASCII 不区分大小写搜索零拷贝扫描：无匹配时零分配，锚点覆盖无大小写字节、字母、单字符与混合大小写。
func TestFoldScannerZeroAlloc(t *testing.T) {
	data := []byte(strings.Repeat("alpha beta gamma delta 12345\n", 4000))
	for _, needle := range []string{"z_q", "xyzzy", "Q", "foo-bar", "handler99("} {
		m, err := Compile(Query{Text: needle})
		if err != nil {
			t.Fatal(err)
		}
		if got := m.Find(data); len(got) != 0 {
			t.Fatalf("%q 不该匹配", needle)
		}
		if n := testing.AllocsPerRun(10, func() {
			ms, err := m.file(data, 100)
			if err != nil || len(ms) != 0 {
				t.Fatal(err)
			}
		}); n != 0 {
			t.Errorf("%q 未命中分配了 %v 次", needle, n)
		}
	}
	// 命中正确性：覆盖单字符、含标点、混合大小写与连续出现
	hay := []byte("AbC_1 aBc_1 ABC_1 x_X_x\n")
	for _, c := range []struct {
		q    string
		cols []int
	}{
		{"abc_1", []int{0, 6, 12}},
		{"x", []int{18, 20, 22}},
		{"_1", []int{3, 9, 15}},
	} {
		m, _ := Compile(Query{Text: c.q})
		ms := m.Find(hay)
		var got []int
		for _, x := range ms {
			got = append(got, x.Col)
		}
		if !slices.Equal(got, c.cols) {
			t.Errorf("%q 命中列 %v，要 %v", c.q, got, c.cols)
		}
	}
}

// UTF-8 BOM 文件第 0 行的正则匹配（^foo、.*、\bfoo、regexp2 前瞻）与替换不把 BOM 算进首行内容。
func TestBOMLine0Regex(t *testing.T) {
	data := []byte("\xef\xbb\xbffoo bar\nbaz\n")
	for _, c := range []struct {
		name    string
		q       Query
		wantCol int
		wantLen int
		wantPre string
		repl    string
		wantOut string
	}{
		{"行首 ^foo", Query{Text: `^foo`, Regexp: true}, 0, 3, "foo bar", "qux", "\xef\xbb\xbfqux bar\nbaz\n"},
		{"整行 .*", Query{Text: `.*`, Regexp: true}, 0, 7, "foo bar", "LINE", "\xef\xbb\xbfLINE\nLINE\n"},
		{"词边界 \\bfoo", Query{Text: `\bfoo`, Regexp: true}, 0, 3, "foo bar", "X", "\xef\xbb\xbfX bar\nbaz\n"},
		{"regexp2 ^foo(?= )", Query{Text: `^foo(?= )`, Regexp: true}, 0, 3, "foo bar", "Y", "\xef\xbb\xbfY bar\nbaz\n"},
	} {
		m, err := Compile(c.q)
		if err != nil {
			t.Fatalf("%s：%v", c.name, err)
		}
		ms := m.Find(data)
		if len(ms) == 0 {
			t.Fatalf("%s：没匹配到", c.name)
		}
		if ms[0].Line != 0 || ms[0].Col != c.wantCol || ms[0].Len != c.wantLen || ms[0].Preview != c.wantPre {
			t.Errorf("%s：第 0 处 %+v", c.name, ms[0])
		}
		out, done, stale := m.Replace(data, ms, c.repl)
		if stale != 0 || done != len(ms) || string(out) != c.wantOut {
			t.Errorf("%s：替换 %q（done=%d stale=%d），要 %q", c.name, string(out), done, stale, c.wantOut)
		}
	}
}

// RE2 回退路径在大量候选被拒后仍准确匹配、提前停在 limit，并保留 ^ / \b / \B 左上下文。
func TestRE2FallbackEarlyExit(t *testing.T) {
	const limit = 5
	for _, c := range []struct {
		name string
		q    Query
		data string
		want []string
	}{
		{
			"行首 ^ 整词",
			Query{Text: `^in`, Regexp: true, WholeWord: true},
			strings.Repeat("inner\n", 40) + strings.Repeat("in\n", 20),
			[]string{"41:1", "42:1", "43:1", "44:1", "45:1"},
		},
		{
			"非词边界 \\Bbar 整词",
			Query{Text: `\Bbar`, Regexp: true},
			strings.Repeat("a", 0) + strings.Repeat("bar\n", 30) + strings.Repeat("foobar\n", 10),
			[]string{"31:4", "32:4", "33:4", "34:4", "35:4"},
		},
		{
			"空串回退后继续命中",
			Query{Text: `^z*`, Regexp: true},
			strings.Repeat("x\n", 40) + "zz\n" + strings.Repeat("z\n", 10),
			[]string{"41:1", "42:1", "43:1", "44:1", "45:1"},
		},
	} {
		m, err := Compile(c.q)
		if err != nil {
			t.Fatalf("%s：%v", c.name, err)
		}
		ms, err := m.file([]byte(c.data), limit)
		if err != nil {
			t.Fatalf("%s：%v", c.name, err)
		}
		var got []string
		for _, x := range ms {
			got = append(got, fmt.Sprintf("%d:%d", x.Line+1, x.Col+1))
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s：%v，要 %v", c.name, got, c.want)
		}
	}
}

// Truncated 边界：命中数刚好等于 Limit 且后面没有更多时 Truncated 为假；多 1 处才为真。
func TestTruncatedExactLimit(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []struct{ name, body string }{
		{"a.txt", "hit\nhit\nhit\n"},
		{"b.txt", "hit\nhit\n"},
	} {
		if err := os.WriteFile(filepath.Join(dir, f.name), []byte(f.body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root := Root{Name: "r", Dir: dir, Files: []string{"a.txt", "b.txt"}}
	// 总共 5 处：Limit=5 不截断，Limit=4 截断
	res5 := Search(context.Background(), []Root{root}, Query{Text: "hit", Limit: 5})
	if res5.Err != nil || len(res5.Matches) != 5 || res5.Truncated {
		t.Errorf("刚好等于 Limit：%d 处 truncated=%v err=%v", len(res5.Matches), res5.Truncated, res5.Err)
	}
	res4 := Search(context.Background(), []Root{root}, Query{Text: "hit", Limit: 4})
	if res4.Err != nil || len(res4.Matches) != 4 || !res4.Truncated {
		t.Errorf("超过 Limit 1 处：%d 处 truncated=%v err=%v", len(res4.Matches), res4.Truncated, res4.Err)
	}
	// 单文件刚好等于 Limit 也不截断
	single := Root{Name: "r", Dir: dir, Files: []string{"a.txt"}}
	res3 := Search(context.Background(), []Root{single}, Query{Text: "hit", Limit: 3})
	if res3.Err != nil || len(res3.Matches) != 3 || res3.Truncated {
		t.Errorf("单文件刚好等于 Limit：%d 处 truncated=%v", len(res3.Matches), res3.Truncated)
	}
}

// 匹配内部含非法 UTF-8 字节时，validMatchPreview 同步修正 Match.Len，保证预览切片合法不越界。
func TestValidMatchPreviewInvalidUTF8(t *testing.T) {
	dir := t.TempDir()
	// 连续坏字节会被合为一个 U+FFFD（3 字节），长度从 4（"a\x80\x81b"）变成 5（"a\ufffdb"）
	raw := []byte("prefix \x80\x81 a\x80\x81b suffix\n")
	if err := os.WriteFile(filepath.Join(dir, "odd.bin.txt"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	res := Search(context.Background(), []Root{{Name: "r", Dir: dir, Files: []string{"odd.bin.txt"}}},
		Query{Text: `a.+b`, Regexp: true})
	if res.Err != nil || len(res.Matches) != 1 {
		t.Fatalf("结果：%d 处 err=%v", len(res.Matches), res.Err)
	}
	m := res.Matches[0]
	if m.PreviewCol < 0 || m.Len < 0 || m.PreviewCol+m.Len > len(m.Preview) {
		t.Fatalf("越界：preview=%q col=%d len=%d", m.Preview, m.PreviewCol, m.Len)
	}
	got := m.Preview[m.PreviewCol : m.PreviewCol+m.Len]
	if got != "a\ufffdb" {
		t.Errorf("预览中的匹配 = %q，要 %q（完整预览 %q）", got, "a\ufffdb", m.Preview)
	}
}

func FuzzSearch(f *testing.F) {
	f.Add([]byte("hello world\nHELLO\n"), "hello", uint8(0))
	f.Add([]byte("\xef\xbb\xbffoo bar\r\nFOO\r\n"), "foo", uint8(1))
	f.Add([]byte("a\x80\x81b foo_bar foo\n"), "foo", uint8(2))
	f.Add([]byte("中文测试 hello\n"), "测试", uint8(3))
	f.Add([]byte("A\x91\n"), "A\x91", uint8(0))
	f.Add([]byte("\x83\n"), "\x83\n", uint8(0))
	f.Add([]byte("func handler5(x)\nfunc handler95(y)\n"), `handler\d+5\(`, uint8(4))
	f.Add([]byte("\u212ailo \u017fearch\n"), `kilo|search`, uint8(4))
	f.Add([]byte("foo1\nfoo2\n"), `\Afoo\d+`, uint8(4))
	f.Fuzz(func(t *testing.T, data []byte, text string, flags uint8) {
		if text == "" || len(text) > 64 || len(data) > 64<<10 {
			return
		}
		q := Query{
			Text:          text,
			CaseSensitive: flags&1 != 0,
			WholeWord:     flags&2 != 0,
			Regexp:        flags&4 != 0,
		}
		m, err := Compile(q)
		if err != nil || m.adv != nil {
			return
		}
		ms, err := m.file(data, 50)
		if err != nil {
			t.Fatal(err)
		}
		if m.re != nil && (!m.pre1.empty() || m.reSingleLine) {
			ref := *m
			ref.pre1, ref.pre2 = preLit{}, preLit{}
			ref.reSingleLine = false
			want, err := ref.file(data, 50)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(ms, want) {
				t.Fatalf("预筛与基准不一致 q=%+v data=%q:\n got=%+v\nwant=%+v", q, data, ms, want)
			}
		}
		for _, x := range ms {
			if x.Line < 0 || x.Col < 0 || x.PreviewCol < 0 || x.Len < 0 || x.PreviewCol+x.Len > len(x.Preview) {
				t.Fatalf("不变量破坏：%+v", x)
			}
		}
		// 替换不得 panic
		_, _, _ = m.Replace(data, ms, "X")
	})
}
