package snippets

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
)

// texts 是一个跳位每处的文字。
func texts(text string, st Stop) []string {
	var out []string
	for _, r := range st.Ranges {
		out = append(out, text[r[0]:r[1]])
	}
	return out
}

// 展开：默认值、同号跟着、第二行起补缩进、行首 Tab 换成文档的缩进、$0 最后（没写的补在末尾）、转义、
// 不认的照原样、默认里套的算跳位（跟着的那处里套的不算）。
func TestExpand(t *testing.T) {
	e := Expand("for ${1:i} := 0; $1 < ${2:n}; $1++ {\n\t$0\n}", "  ", "\t")
	if want := "for i := 0; i < n; i++ {\n  \t\n  }"; e.Text != want {
		t.Fatalf("fori：%q", e.Text)
	}
	if len(e.Stops) != 3 || e.Stops[0].N != 1 || e.Stops[1].N != 2 || e.Stops[2].N != 0 {
		t.Fatalf("跳位：%+v", e.Stops)
	}
	if got := texts(e.Text, e.Stops[0]); !slices.Equal(got, []string{"i", "i", "i"}) {
		t.Errorf("$1：%q", got)
	}
	if got := texts(e.Text, e.Stops[1]); !slices.Equal(got, []string{"n"}) {
		t.Errorf("$2：%q", got)
	}
	if r := e.Stops[2].Ranges[0]; r[0] != r[1] || e.Text[:r[0]] != "for i := 0; i < n; i++ {\n  \t" {
		t.Errorf("$0 在 %v", r)
	}

	cases := []struct{ body, text string }{
		{`\$x \} \\ ${1|a,b|} $TM_FILENAME`, `$x } \ ${1|a,b|} $TM_FILENAME`},
		{"$1 = ${1:x}", "x = x"},
		{"def ${1:name}(${2}):\n\t${0:pass}", "def name():\n        pass"},
		{"${1:unclosed", "${1:unclosed"},
		{"a\r\n\t${1:b}", "a\n        b"}, // 缓冲区里换行都是 \n：留着 \r 跳位就对不上插进去的字
	}
	for _, c := range cases {
		if e := Expand(c.body, "    ", "    "); e.Text != c.text {
			t.Errorf("%q 展开成 %q，应是 %q", c.body, e.Text, c.text)
		}
	}
	if e := Expand(`\$x`, "", "\t"); len(e.Stops) != 1 || e.Stops[0].Ranges[0] != [2]int{2, 2} {
		t.Errorf("没有跳位的：%+v", e.Stops)
	}
	if e := Expand("def f():\n\t${0:pass}", "", "  "); texts(e.Text, e.Stops[0])[0] != "pass" {
		t.Errorf("${0:pass} 应选中 pass：%+v", e.Stops)
	}
	e = Expand("${1:foo ${2:bar}} $1", "", "\t")
	if e.Text != "foo bar foo bar" || !slices.Equal(texts(e.Text, e.Stops[0]), []string{"foo bar", "foo bar"}) || !slices.Equal(texts(e.Text, e.Stops[1]), []string{"bar"}) {
		t.Errorf("套着的：%q %+v", e.Text, e.Stops)
	}

	// 引用回自己的（片段文件或语言服务器给的）：不无限递归，环里那处当空的
	for _, c := range []struct{ body, text string }{
		{"${1:$1}", ""},
		{"${1:a$1b} $1", "ab ab"},
		{"${1:x$2} ${2:y$1}", "xy yx"},
		{"${1:${1:z}}", ""},
		// L32：只写在第二处 $1 默认值里的 ${2:b} 也算 $2 的默认值，后面光着的 $2 跟着它
		{"${1:a} ${1:${2:b}} $2", "a b b"},
	} {
		if e := Expand(c.body, "", "\t"); e.Text != c.text {
			t.Errorf("%q 展开成 %q，应是 %q", c.body, e.Text, c.text)
		}
	}
}

// buf 是测试里的缓冲区，edit 在几处同时换（像多光标打字）。
type buf struct{ *text.Buffer }

func newBuf(s string) buf { return buf{text.NewBuffer(s)} }

func (b buf) edit(rs [][2]int, s string) {
	es := make([]text.Edit, len(rs))
	for i, r := range rs {
		es[i] = text.Edit{Start: r[0], End: r[1], Text: s}
	}
	b.Edit(es...)
}

// 一层套一层、都没有收尾的 }：照原样，时间跟长度走（每套一层就把后面的重拆一遍的话，几十层就拆不完了）。
func TestExpandUnclosed(t *testing.T) {
	body := strings.Repeat("${1:a", 22) + " $2"
	start := testutil.CPUTime(t)
	e := Expand(body, "", "\t")
	if d := testutil.CPUTime(t) - start; d > testutil.Budget(100*time.Millisecond) {
		t.Errorf("展开 22 层用了 %v CPU", d)
	}
	if want := strings.TrimSuffix(body, "$2"); e.Text != want || len(e.Stops) != 2 || e.Stops[0].Ranges[0] != [2]int{len(want), len(want)} {
		t.Errorf("得到 %q %v", e.Text, e.Stops)
	}
}

// 一万层没有收尾的 }：照原样，时间还是跟长度走。以前每退一层都把后面拆好的抄一遍（平方），语言服务器给的一条
// 50 KB 的片段要拆一两秒。
func TestExpandUnclosedDeep(t *testing.T) {
	const n = 10000
	body := strings.Repeat("${1:a", n) + " $2"
	start, cpu := time.Now(), testutil.CPUTime(t) // 按 CPU 时间算：机器忙时墙上时间慢好几倍
	e := Expand(body, "", "\t")
	if el := testutil.CPUTime(t) - cpu; el > testutil.Budget(100*time.Millisecond) {
		t.Errorf("展开 %d 层用了 %v CPU（墙上 %v）", n, el, time.Since(start))
	}
	if want := strings.TrimSuffix(body, "$2"); e.Text != want || len(e.Stops) != 2 || e.Stops[0].Ranges[0] != [2]int{len(want), len(want)} {
		t.Errorf("得到 %d 字节（要 %d）%v", len(e.Text), len(want), e.Stops)
	}
}

// 默认值一个引用下一个两次，展开的字每层翻倍（40 层就是 1 TB）：抄来的字到了上限就停，跳位照样都有。
func TestExpandDoubling(t *testing.T) {
	const n = 24
	var body strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&body, "${%d:a$%d$%d}", i, i+1, i+1)
	}
	e := Expand(body.String(), "", "\t")
	if most := body.Len() + maxCopied; len(e.Text) > most {
		t.Errorf("展开成 %d 字节，最多该是 %d", len(e.Text), most)
	}
	if len(e.Stops) != n+2 { // 还有没写默认值的 $25 和 $0
		t.Errorf("跳位 %d 个", len(e.Stops))
	}
}

// 跳位会话：在 $1 的三处一起打字，后面的跳位、End 跟着挪；Tab 到 $2 再打；⇧Tab 回去；到 $0 结束；
// 别处改了对不上就结束；挨着的空跳位，打的字在前一个里。
func TestSession(t *testing.T) {
	e := Expand("for ${1:i} := 0; $1 < ${2:n}; $1++ {\n\t$0\n}", "", "\t")
	at := len("// head\n")
	b := newBuf("// head\n" + e.Text + "\n// tail\n")
	s := NewSession(at, e, b.Snapshot())
	if s == nil || s.Count() != 2 || s.Current() != 1 {
		t.Fatalf("会话：%+v", s)
	}
	b.edit(s.Ranges(), "idx")
	if !s.Sync(b.Snapshot()) {
		t.Fatal("在 $1 里打字不该结束")
	}
	if got := b.Slice(s.Start, s.End); got != "for idx := 0; idx < n; idx++ {\n\t\n}" {
		t.Fatalf("片段：%q", got)
	}
	if last := s.Move(1); last {
		t.Fatal("$2 不是最后")
	}
	if r := s.Ranges()[0]; b.Slice(r[0], r[1]) != "n" || s.Current() != 2 {
		t.Fatalf("$2 在 %v（%q）", r, b.Slice(r[0], r[1]))
	}
	b.edit(s.Ranges(), "len(xs)")
	if !s.Sync(b.Snapshot()) {
		t.Fatal("在 $2 里打字不该结束")
	}
	s.Move(-1)
	if got := texts(b.String(), s.Stops[0]); !slices.Equal(got, []string{"idx", "idx", "idx"}) {
		t.Errorf("⇧Tab 回 $1：%q", got)
	}
	s.Move(-1)
	if s.Current() != 1 {
		t.Error("第一个往前不动")
	}
	s.Move(1)
	if !s.Move(1) || !strings.HasSuffix(b.Slice(0, s.Ranges()[0][0]), "len(xs); idx++ {\n\t") {
		t.Fatalf("到 $0：%v", s.Ranges())
	}

	// 片段里跳位外面改了：会话结束；片段外面改的（补上的 import）跟着挪，几处还是原来的字；几处改得不一样也结束
	for _, ed := range []struct {
		what string
		at   int
		text string
		ok   bool
	}{
		{"片段前面", 0, "import x\n", true},
		{"片段后面", at + len(e.Text) + 1, "x", true},
		{"跳位外的 for", at + 1, "F", false},
		{"紧挨着片段前面", at, "x", false},
		{"只改一处 $1", at + len("for "), "x", false},
	} {
		b := newBuf("// head\n" + e.Text + "\n// tail\n")
		s := NewSession(at, e, b.Snapshot())
		b.edit([][2]int{{ed.at, ed.at}}, ed.text)
		if got := s.Sync(b.Snapshot()); got != ed.ok {
			t.Errorf("改%s：接着 %v，要 %v", ed.what, got, ed.ok)
		} else if got && (b.Slice(s.Start, s.End) != e.Text || !slices.Equal(texts(b.String(), s.Stops[0]), []string{"i", "i", "i"})) {
			t.Errorf("改%s：片段成了 %q，$1 是 %q", ed.what, b.Slice(s.Start, s.End), texts(b.String(), s.Stops[0]))
		}
	}

	// 两次 Sync 之间改了好几步（连打、退格、撤销）
	b = newBuf("// head\n" + e.Text + "\n// tail\n")
	s = NewSession(at, e, b.Snapshot())
	for _, typed := range []string{"a", "ab", "", "xyz"} {
		b.edit(s.Ranges(), typed)
		if !s.Sync(b.Snapshot()) {
			t.Fatalf("打 %q 不该结束", typed)
		}
	}
	b.Undo()
	b.Undo()
	if !s.Sync(b.Snapshot()) || !slices.Equal(texts(b.String(), s.Stops[0]), []string{"ab", "ab", "ab"}) {
		t.Errorf("撤销两步：%q", texts(b.String(), s.Stops[0]))
	}

	// 挨着的空跳位：打的字在 $1 里，$2 挪到后面
	e = Expand("${1}${2}x$0", "", "\t")
	b = newBuf(e.Text)
	s = NewSession(0, e, b.Snapshot())
	b.edit(s.Ranges(), "ab")
	if !s.Sync(b.Snapshot()) || s.Stops[0].Ranges[0] != [2]int{0, 2} || s.Stops[1].Ranges[0] != [2]int{2, 2} || s.End != 3 {
		t.Fatalf("空跳位：%+v", s)
	}
	if NewSession(0, Expand("x$0", "", "\t"), newBuf("x").Snapshot()) != nil {
		t.Error("只有 $0 的不该有会话")
	}
}

// 读片段目录：文件里的同名覆盖内置、新加的加上、前缀数组各算一条、global 所有语言都有、TypeScript 借 JavaScript 的；
// 坏文件记进 Errs、别的照读；文件改了 Stale。目录名里有 glob 的元字符也照常读。
func TestLoad(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "[test]*?")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "go.json"), []byte(`{"fori": {"prefix": "fori", "body": "for {}", "description": "我的"}, "x": {"prefix": ["xa", "xb"], "body": ["a", "b"]}}`), 0o644)
	os.WriteFile(filepath.Join(dir, "global.json"), []byte(`{"date": {"body": "2026"}}`), 0o644)
	os.WriteFile(filepath.Join(dir, "typescript.json"), []byte(`{"iface": {"body": "interface $1 {$0}"}}`), 0o644)
	os.WriteFile(filepath.Join(dir, "rust.json"), []byte(`{"bad": `), 0o644)
	s := Load(dir)
	if len(s.Errs) != 1 || !strings.HasPrefix(s.Errs[0], "rust.json: ") {
		t.Fatalf("坏文件：%q", s.Errs)
	}
	got := map[string]Snippet{}
	for _, sn := range s.For("go") {
		got[sn.Prefix] = sn
	}
	if f := got["fori"]; !f.File || f.Body != "for {}" || f.Description() != "我的" {
		t.Errorf("fori 没被文件覆盖：%+v", f)
	}
	if f := got["forr"]; f.File || f.Description() != "for range 循环" {
		t.Errorf("内置的 forr：%+v", f)
	}
	if got["xa"].Body != "a\nb" || got["xb"].Name != "x" || got["xb"].Description() != "x" {
		t.Errorf("前缀数组：%+v %+v", got["xa"], got["xb"])
	}
	if got["date"].Lang != Global {
		t.Errorf("global 没进来：%+v", got["date"])
	}
	ts := s.For(LangKey("TypeScript"))
	for _, prefix := range []string{"iface", "afn", "date"} { // 自己的、JavaScript 的、global 的
		if !slices.ContainsFunc(ts, func(sn Snippet) bool { return sn.Prefix == prefix }) {
			t.Errorf("TypeScript 里没有 %s：%+v", prefix, ts)
		}
	}
	for _, lang := range []string{"", "tsx"} { // 纯文本、没有片段的语言
		if got := s.For(lang); len(got) != 1 || got[0].Prefix != "date" {
			t.Errorf("For(%q) 该只有 global 的：%+v", lang, got)
		}
	}
	if langs := s.Langs(); langs[0] != Global || !slices.Contains(langs, "go") || !slices.Contains(langs, "markdown") {
		t.Errorf("语言：%q", langs)
	}
	if s.Stale() {
		t.Fatal("没改就 Stale")
	}
	later := time.Now().Add(2 * time.Second)
	os.Chtimes(filepath.Join(dir, "go.json"), later, later)
	if !s.Stale() {
		t.Fatal("改了没 Stale")
	}
	if Load("").Stale() || len(Load(filepath.Join(dir, "没有")).Errs) != 0 {
		t.Error("没有目录")
	}
}

// 内置的：都解析得了、每种不超过 8 条、说明都在 builtinDescs 里（i18n 收得到）、写样板不盖已有的。
func TestBuiltins(t *testing.T) {
	s := Load("")
	for _, lang := range s.Langs() {
		list := s.Of(lang)
		if len(list) == 0 || len(list) > 8 {
			t.Errorf("%s 有 %d 条", lang, len(list))
		}
		for _, sn := range list {
			if !slices.Contains(builtinDescs, sn.Desc) {
				t.Errorf("%s/%s 的说明 %q 不在 builtinDescs 里", lang, sn.Name, sn.Desc)
			}
			if e := Expand(sn.Body, "", "\t"); len(e.Stops) == 0 {
				t.Errorf("%s/%s 没有 $0", lang, sn.Name)
			}
		}
	}
	dir := filepath.Join(t.TempDir(), "snippets")
	n, err := WriteBuiltins(dir)
	if err != nil || n != 5 {
		t.Fatalf("写样板：%d %v", n, err)
	}
	os.WriteFile(filepath.Join(dir, "go.json"), []byte(`{}`), 0o644)
	os.Remove(filepath.Join(dir, "shell.json"))
	if n, _ := WriteBuiltins(dir); n != 1 {
		t.Errorf("再写一次写了 %d 个", n)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "go.json")); string(b) != "{}" {
		t.Error("盖了已有的 go.json")
	}
}

// 同号套在自己默认值里（${1:${1:y}}）：只算外面那一处；打一个字不崩（以前两处重叠，Sync 切反了 panic），
// 手里的几处重叠了也只是结束会话。
func TestSessionNestedSameNumber(t *testing.T) {
	for _, body := range []string{"${1:${1:y}}x$0", "${1:a${1:y}b}x$0", "${1:a${2:$1}b}x$0"} {
		e := Expand(body, "", "\t")
		if len(e.Stops) == 0 || len(e.Stops[0].Ranges) != 1 {
			t.Errorf("%q 的 $1：%+v", body, e.Stops)
			continue
		}
		for _, typed := range []string{"q", "qq"} {
			b := newBuf(e.Text)
			s := NewSession(0, e, b.Snapshot())
			if s == nil {
				t.Fatalf("%q 没有会话", body)
			}
			b.edit(s.Ranges(), typed)
			if !s.Sync(b.Snapshot()) {
				t.Errorf("%q 打 %q 就结束了", body, typed)
			}
		}
	}
	b := newBuf("abc")
	s := &Session{Start: 0, End: 3, at: b.Snapshot(),
		Stops: []Stop{{N: 1, Ranges: [][2]int{{0, 2}, {1, 2}}}, {N: 0, Ranges: [][2]int{{3, 3}}}}}
	b.edit([][2]int{{0, 2}}, "xyzw")
	if s.Sync(b.Snapshot()) {
		t.Error("重叠的几处不该接着")
	}
}

// 占位符一层套一层：套到 maxNest 层为止都算数，再深的那个 ${n: 照原样当文字；套上一百万层（语言服务器给的补全
// 可以这么长）不把栈撑爆（撑爆了整个进程退出，拦不住），收尾的和没收尾的都一样。
func TestNestingLimit(t *testing.T) {
	nest := func(n int) string {
		var b strings.Builder
		for i := 1; i <= n; i++ {
			fmt.Fprintf(&b, "${%d:", i)
		}
		return b.String() + "x" + strings.Repeat("}", n)
	}
	e := Expand(nest(maxNest), "", "\t")
	if e.Text != "x" || len(e.Stops) != maxNest+1 {
		t.Fatalf("%d 层：文字 %q，%d 个跳位", maxNest, e.Text, len(e.Stops))
	}
	for _, st := range e.Stops[:maxNest] {
		if len(st.Ranges) != 1 || st.Ranges[0] != [2]int{0, 1} {
			t.Fatalf("第 %d 号的范围 %v", st.N, st.Ranges)
		}
	}
	// 多一层：最里面那个 ${101: 当文字，它的 } 给外面那层收了尾，最后多出来的一个 } 也是文字
	e = Expand(nest(maxNest+1), "", "\t")
	if want := fmt.Sprintf("${%d:x}", maxNest+1); e.Text != want || len(e.Stops) != maxNest+1 {
		t.Fatalf("%d 层：文字 %q（要 %q），%d 个跳位", maxNest+1, e.Text, want, len(e.Stops))
	}

	const deep = 1_000_000
	start := testutil.CPUTime(t)
	for _, body := range []string{
		strings.Repeat("${1:", deep) + "x" + strings.Repeat("}", deep),
		strings.Repeat("${1:", deep) + "x",
		nest(deep),
	} {
		if e := Expand(body, "", "\t"); len(e.Stops) == 0 {
			t.Fatal("没有跳位")
		}
	}
	if d := testutil.CPUTime(t) - start; d > testutil.Budget(2*time.Second) {
		t.Errorf("套 %d 层的三条用了 %v", deep, d)
	}
}
