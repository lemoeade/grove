package lsp

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/testutil"
)

// ropeText 是按块存的 Text（像 mygo 的 editor.Snapshot）：Chunks 逐块给，块可以在字符中间断开；
// 两个版本可以共用块（同一个字符串）。
type ropeText struct {
	*StringText
	parts []string
}

func ropeOf(parts []string) ropeText {
	return ropeText{StringText: TextOf(strings.Join(parts, "")), parts: parts}
}

func (r ropeText) Chunks(start, end int, fn func(string) bool) {
	off := 0
	for _, p := range r.parts {
		a, b := max(start, off), min(end, off+len(p))
		if a < b && !fn(p[a-off:b-off]) {
			return
		}
		off += len(p)
	}
}

// split 把 s 在随机的字节处切成块（可能切在字符中间）。
func split(rng *rand.Rand, s string) []string {
	var out []string
	for len(s) > 0 {
		n := min(len(s), 1+rng.Intn(12))
		out = append(out, s[:n])
		s = s[n:]
	}
	return out
}

// checkChange 查 c 是从 old 到 cur 的合法改动：范围两头在 old 里是合法位置（不切字符、不过行尾），
// 用到 old 上得到 cur。
func checkChange(t *testing.T, old, cur string, c ContentChange, enc Encoding) {
	t.Helper()
	ot := TextOf(old)
	if c.Range != nil {
		for _, p := range []Position{c.Range.Start, c.Range.End} {
			if back := ToPos(ot, ToOff(ot, p, enc), enc); back != p {
				t.Fatalf("%s：%v 不是合法位置（%v）\nold=%q\ncur=%q", enc, p, back, old, cur)
			}
		}
		if ToOff(ot, c.Range.Start, enc) > ToOff(ot, c.Range.End, enc) {
			t.Fatalf("%s：开头在结尾后面 %v", enc, *c.Range)
		}
		if !utf8.ValidString(c.Text) && utf8.ValidString(cur) {
			t.Fatalf("%s：改动文本切开了字符 %q", enc, c.Text)
		}
	}
	if got := Apply(ot, c, enc); got != cur {
		t.Fatalf("%s：用上改动得到\n%q\n要的是\n%q\n改动 %+v", enc, got, cur, c)
	}
}

func TestDiffProperty(t *testing.T) {
	alphabets := map[string][]string{
		"ascii": {"a", "b", "c", " ", "\n", "x", "(", ")"},
		"cjk":   {"中", "文", "字", "丰", "㸭", "\n", "a", " "},
		"emoji": {"😀", "😁", "😃", "👍🏽", "🇨🇳", "\n", "a", "é", "é"},
	}
	rng := rand.New(rand.NewSource(1))
	gen := func(alpha []string, n int) string {
		var b strings.Builder
		for range n {
			b.WriteString(alpha[rng.Intn(len(alpha))])
		}
		return b.String()
	}
	for name, alpha := range alphabets {
		t.Run(name, func(t *testing.T) {
			for iter := range 3000 {
				old := gen(alpha, rng.Intn(60))
				// 在字符边界上挑一段换掉
				var bounds []int
				for i := range old {
					bounds = append(bounds, i)
				}
				bounds = append(bounds, len(old))
				a := bounds[rng.Intn(len(bounds))]
				b := bounds[rng.Intn(len(bounds))]
				if a > b {
					a, b = b, a
				}
				if iter%7 == 0 {
					b = a // 只插入
				}
				cur := old[:a] + gen(alpha, rng.Intn(4)) + old[b:]
				for _, enc := range []Encoding{UTF8, UTF16} {
					checkChange(t, old, cur, Diff(TextOf(old), TextOf(cur), enc), enc)
					// 按块存、块在字符中间断开时一样
					checkChange(t, old, cur, Diff(ropeOf(split(rng, old)), ropeOf(split(rng, cur)), enc), enc)
				}
			}
		})
	}
}

func TestDiffCases(t *testing.T) {
	pad := strings.Repeat("a", 20)
	cases := []struct {
		name, old, cur string
		enc            Encoding
		full           bool
		rng            Range
		text           string
	}{
		{name: "一样", old: pad, cur: pad, enc: UTF16, rng: Range{Position{0, 20}, Position{0, 20}}},
		{name: "末尾插入", old: pad, cur: pad + "b", enc: UTF16, rng: Range{Position{0, 20}, Position{0, 20}}, text: "b"},
		// 😀 F0 9F 98 80 和 😃 F0 9F 98 83 前三个字节一样：范围要退到字符开头
		{name: "emoji 共用前缀字节", old: pad + "😀" + pad, cur: pad + "😃" + pad, enc: UTF16,
			rng: Range{Position{0, 20}, Position{0, 22}}, text: "😃"},
		{name: "emoji utf-8", old: pad + "😀" + pad, cur: pad + "😃" + pad, enc: UTF8,
			rng: Range{Position{0, 20}, Position{0, 24}}, text: "😃"},
		// 中 E4 B8 AD 和 㸭 E3 B8 AD 后两个字节一样：后缀要退到字符开头
		{name: "CJK 共用后缀字节", old: pad + "中" + pad, cur: pad + "㸭" + pad, enc: UTF16,
			rng: Range{Position{0, 20}, Position{0, 21}}, text: "㸭"},
		{name: "换行里", old: "ab\n" + pad + "\ncd", cur: "ab\n" + pad + "X\ncd", enc: UTF16,
			rng: Range{Position{1, 20}, Position{1, 20}}, text: "X"},
		{name: "删掉一行", old: "one\ntwo\nthree\nfour\nfive\nsix", cur: "one\ntwo\nfour\nfive\nsix", enc: UTF8,
			rng: Range{Position{2, 0}, Position{3, 0}}},
		{name: "旧文本为空", old: "", cur: "hello", enc: UTF16, full: true},
		{name: "整个换掉", old: "hello world", cur: "HELLO WORLD", enc: UTF16, full: true},
		{name: "改了大半", old: pad + "x", cur: "b" + strings.Repeat("c", 19) + "x", enc: UTF16, full: true},
		{name: "清空", old: pad, cur: "", enc: UTF16, full: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Diff(TextOf(c.old), TextOf(c.cur), c.enc)
			checkChange(t, c.old, c.cur, got, c.enc)
			if c.full {
				if got.Range != nil {
					t.Fatalf("要整份，得到 %+v", got)
				}
				return
			}
			if got.Range == nil || *got.Range != c.rng || got.Text != c.text {
				t.Fatalf("得到 %+v %v，要 %v %q", got, got.Range, c.rng, c.text)
			}
		})
	}
}

// bigDoc 是约 2 MB、按 4 KB 分块的文本（中英混排，一行 60 来个字节），块是彼此独立的字符串。
func bigDoc() []string {
	line := "\tfmt.Println(\"中文 mixed ascii 文本\", x, y) // 注释 comment\n"
	var parts []string
	var b strings.Builder
	for n := 0; n < 2<<20; {
		b.WriteString(line)
		n += len(line)
		if b.Len() >= 4096 {
			parts = append(parts, strings.Clone(b.String()))
			b.Reset()
		}
	}
	return append(parts, b.String())
}

// TestDiffBigDocCost 量 2 MB 文档改一个字时一次 Diff 的代价。
//
// 预算 2 ms：Diff 在连接的写 goroutine 里跑，不占主线程；冲刷本来就有 200 ms 防抖，按键再快一次冲刷也只算一次。
// 2 ms 是防抖的 1%，打字时写 goroutine 几乎一直闲着。实测（M 系列，不开 -race）共用块的情况在 5–40 µs（看缓存冷热），
// 主要是收集 512 个块和逐块比指针；不共用块（Text 没有 Chunks、每次都是新字符串）时要把 2 MB 读一遍，
// 也在 1 ms 以内（0.3–0.7 ms）。拼全文（String()）要复制 2 MB、每次按键多分配 2 MB，正是要避免的。
func TestDiffBigDocCost(t *testing.T) {
	parts := bigDoc()
	old := ropeOf(parts)
	// 改中间那块的一个字：只换掉那块，其余块共用（像 rope）
	k := len(parts) / 2
	np := append([]string(nil), parts...)
	at := strings.IndexByte(np[k], '\n') + 1 // 行首，不切开字符
	np[k] = np[k][:at] + "插" + np[k][at:]
	cur := ropeOf(np)
	want := old.Len()/2 + 1 // 改动大约在中间
	measure := func(name string, o, c Text, budget time.Duration) {
		t.Helper()
		var ch ContentChange
		const n = 50
		start := testutil.CPUTime(t) // 不用墙上时间：机器忙时等核的那段会算进来
		for range n {
			ch = Diff(o, c, UTF16)
		}
		per := (testutil.CPUTime(t) - start) / n
		if ch.Range == nil || ch.Text != "插" {
			t.Fatalf("%s：改动不对 %+v", name, ch)
		}
		if off := ToOff(o, ch.Range.Start, UTF16); off < want-4096 || off > want+4096 {
			t.Fatalf("%s：改动位置 %d 不在中间", name, off)
		}
		t.Logf("%s：每次 %v（预算 %v）", name, per, budget)
		if per > budget {
			t.Fatalf("%s：每次 %v，超过预算 %v", name, per, budget)
		}
	}
	measure("共用块", old, cur, testutil.Budget(2*time.Millisecond))
	// 没有 Chunks、两份不共用内存：比较要读全文，预算宽一些
	measure("整串", TextOf(strings.Clone(old.String())), TextOf(strings.Clone(cur.String())), testutil.Budget(5*time.Millisecond))

	// 参照：拼全文的代价
	start := time.Now()
	for range 50 {
		_ = strings.Clone(cur.String())
	}
	t.Logf("参照：复制 2 MB 每次 %v", time.Since(start)/50)
}

func TestPieces(t *testing.T) {
	r := ropeOf([]string{"ab", "", "c中", "文"})
	if got := strings.Join(pieces(r), ""); got != "abc中文" {
		t.Fatal(got)
	}
	if got := pieces(TextOf("")); got != nil {
		t.Fatal(got)
	}
	// 只有 Slice 的 Text：按 64 KB 切
	s := strings.Repeat("x", pieceBytes*2+5)
	got := pieces(sliceOnly{TextOf(s)})
	if len(got) != 3 || strings.Join(got, "") != s {
		t.Fatalf("%d 段", len(got))
	}
}

// sliceOnly 只有 Text 接口的方法（没有 String、Chunks）。
type sliceOnly struct{ t *StringText }

func (s sliceOnly) Len() int                    { return s.t.Len() }
func (s sliceOnly) LineCount() int              { return s.t.LineCount() }
func (s sliceOnly) LineStart(i int) int         { return s.t.LineStart(i) }
func (s sliceOnly) LineEnd(i int) int           { return s.t.LineEnd(i) }
func (s sliceOnly) LineOf(off int) int          { return s.t.LineOf(off) }
func (s sliceOnly) Slice(start, end int) string { return s.t.Slice(start, end) }

func ExampleDiff() {
	c := Diff(TextOf("func main() {\n\tprintln(1)\n}\n"), TextOf("func main() {\n\tprintln(42)\n}\n"), UTF16)
	fmt.Println(*c.Range, c.Text)
	// Output: {{1 9} {1 10}} 42
}
