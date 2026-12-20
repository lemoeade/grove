package ged

import (
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/linediff"
	"github.com/lemoeade/grove/internal/testutil"

	"github.com/egoist/mygo/ui/editor"
)

// replaceState 是能就地替换的单栏编辑器，开着查找条的替换。
func replaceState(t *testing.T, src string) *Diff {
	t.Helper()
	d, s := editState(t, src, "a.txt")
	d.buf = s.Buf
	d.editable = true
	d.search.OpenReplace()
	return d
}

// TestReplaceAllInSelection：开着“在选区里查找”时全部替换只换选区里的（查找条数的那些），选区的尾跟着挪。
func TestReplaceAllInSelection(t *testing.T) {
	d := replaceState(t, "foo\nfoo ^foo foo|\nfoo")
	d.search.toggleScope()
	d.Find.With = "xyz12"
	d.search.Set("foo")
	if _, total, _ := d.search.Status(); total != 2 {
		t.Fatalf("选区里找到 %d 处", total)
	}
	if n := d.search.ReplaceAll(); n != 2 {
		t.Fatalf("换了 %d 处", n)
	}
	if got := strings.Join(d.lines[1], "\n"); got != "foo\nfoo xyz12 xyz12\nfoo" {
		t.Fatalf("全部替换：%q", got)
	}
	if sc := d.search.scope; sc == nil || sc[0] != (pos{1, 4}) || sc[1] != (pos{1, len("foo xyz12 xyz12")}) {
		t.Errorf("选区没跟着挪：%v", sc)
	}
}

// TestReplaceAllLongLine：一行 lineMax 字节之后的查找看不到，全部替换也不换。
func TestReplaceAllLongLine(t *testing.T) {
	long := strings.Repeat("a", lineMax) + "foo"
	d := replaceState(t, long+"\nfoo|")
	d.Find.With = "x"
	d.search.Set("foo")
	if _, total, _ := d.search.Status(); total != 1 {
		t.Fatalf("找到 %d 处", total)
	}
	if n := d.search.ReplaceAll(); n != 1 {
		t.Fatalf("换了 %d 处", n)
	}
	if d.lines[1][0] != long || d.lines[1][1] != "x" {
		t.Errorf("全部替换：%q", d.lines[1][1])
	}
}

// 一长串一样的字里找差不多的一长串（一片 a 里找两千个 a 加一个 b）：每个位置都对上一长段才差一个字，一个个位置试是
// 行长乘要找的字长，1 MB 的文件找一遍要几百毫秒。找到的还是那几处，不分大小写。
func TestFindNearMatches(t *testing.T) {
	q := strings.Repeat("a", 2000) + "b"
	lines := make([]string, 250) // 1 MB
	for i := range lines {
		lines[i] = strings.Repeat("a", 3999)
	}
	lines[100] = strings.Repeat("a", 3000) + strings.Repeat("A", 500) + "B" + strings.Repeat("a", 400)
	d := plainEd(t, lines)
	d.Find.Open = true
	start, cpu := time.Now(), testutil.CPUTime(t) // 按 CPU 时间算：机器忙时墙上时间慢好几倍
	d.search.Set(q)
	if el := testutil.CPUTime(t) - cpu; el > testutil.Budget(100*time.Millisecond) {
		t.Errorf("1 MB 里找 %d 个字用了 %v CPU（墙上 %v）", len(q), el, time.Since(start))
	}
	if ms := d.search.matches; len(ms) != 1 || ms[0].line != 100 || ms[0].start != 1500 || ms[0].end != 3501 {
		t.Errorf("找到 %+v，要第 100 行的 1500..3501", ms)
	}

	// 和一个个位置试的结果一样
	r := rand.New(rand.NewPCG(1, 2))
	for range 2000 {
		var b strings.Builder
		for range r.IntN(300) {
			b.WriteByte("aaaaaaAAb"[r.IntN(9)])
		}
		s := b.String()
		low := strings.Repeat("a", r.IntN(40)) + []string{"", "b", "ab", "ba"}[r.IntN(4)]
		if got, want := indexFoldASCII(s, low), strings.Index(strings.ToLower(s), low); got != want {
			t.Fatalf("indexFoldASCII(%q, %q) = %d，要 %d", s, low, got, want)
		}
	}
}

// TestFindCloseForgets：关了查找条，找到的清掉，之后改内容不再重找；再开时照样找。
func TestFindCloseForgets(t *testing.T) {
	d := replaceState(t, "foo foo|")
	d.Find.Text = "foo"
	d.search.Set(d.Find.Text)
	d.search.Close()
	if d.search.q != "" || len(d.search.matches) != 0 {
		t.Fatalf("关了还留着：q %q，%d 处", d.search.q, len(d.search.matches))
	}
	d.search.Open()
	d.search.Set(d.Find.Text)
	if _, total, _ := d.search.Status(); total != 2 {
		t.Errorf("再开找到 %d 处", total)
	}
}

// 换成的字有好几行：选区、只在里面找的范围都跟着到对的地方。
func TestReplaceWithLines(t *testing.T) {
	d := replaceState(t, "foo bar foo|")
	d.Find.With = "A\nB"
	d.search.Set("foo")
	if !d.search.ReplaceOne() {
		t.Fatal("ReplaceOne 失败")
	}
	if got := strings.Join(d.lines[1], "\n"); got != "A\nB bar foo" {
		t.Errorf("ReplaceOne 多行替换 = %q", got)
	}
	in := replaceState(t, "x\n^foo foo|\ny")
	in.search.toggleScope()
	in.Find.With = "1\n2"
	in.search.Set("foo")
	if n := in.search.ReplaceAll(); n != 2 {
		t.Fatalf("ReplaceAll 换了 %d 处", n)
	}
	if got := strings.Join(in.lines[1], "\n"); got != "x\n1\n2 1\n2\ny" {
		t.Errorf("ReplaceAll 多行替换 = %q", got)
	}
	if sc := in.search.scope; sc == nil || sc[1] != (pos{3, 1}) {
		t.Errorf("多行 ReplaceAll 后 scope 尾 = %v，要 {3 1}", sc)
	}
}

// 开着“在选区里查找”时改字，框着的范围跟着字走：一处处替换、在它前面打字、撤销以后都还是原来那几个字，
// 选区外的不会被换掉。
func TestFindScopeFollowsEdits(t *testing.T) {
	g := geom{h: 400, lh: 20}
	open := func(src, with string) (*Diff, *Style) {
		d, s := cursorsState(t, src)
		d.buf = s.Buf
		d.search.OpenReplace()
		d.search.toggleScope()
		d.Find.With = with
		d.search.Set("foo")
		return d, s
	}
	check := func(what string, d *Diff, text string, total int) {
		t.Helper()
		if got := strings.Join(d.lines[1], "\n"); got != text {
			t.Errorf("%s：%q，要 %q", what, got, text)
		}
		if _, n, _ := d.search.Status(); n != total {
			t.Errorf("%s：选区里还有 %d 处，要 %d", what, n, total)
		}
	}
	d, _ := open("^foo foo| foo", "")
	for range 3 {
		d.search.ReplaceOne()
	}
	check("一处处换成空的", d, "  foo", 0)

	d, _ = open("^foo foo| foo", "longer")
	d.search.ReplaceOne()
	check("换成更长的", d, "longer foo foo", 1)

	d, s := open("x\n^foo\nfoo|\nfoo", "bar")
	d.exec(editor.NewlineBelow, pos{}, g, s)
	check("上面多一行", d, "x\n\nfoo\nfoo\nfoo", 2)

	d, s = open("^foo foo| foo", "longer")
	d.search.ReplaceAll()
	d.exec(editor.Undo, d.sel.b, g, s)
	check("全部替换再撤销", d, "foo foo foo", 2)
	d.search.ReplaceAll()
	check("撤销以后再换", d, "longer longer foo", 0)
}

// 就地编辑的 Diff 里“在选区里查找”框的是新的一边的字：旧的一边行号碰巧在里面的不算。
func TestFindScopeNewSideOnly(t *testing.T) {
	d := replaceState(t, "a\n^foo\nb|\nc")
	d.lines[0] = []string{"a", "foo old", "foo older", "c"}
	d.aligned = linediff.AlignTrim(d.lines[0], d.lines[1], false)
	d.search.toggleScope()
	d.search.Set("foo")
	if _, n, _ := d.search.Status(); n != 1 {
		t.Errorf("选区里找到 %d 处，要 1", n)
	}
}

// 有几个光标时在查找条里替换：只留一个光标。留着的话它们还在原来的行列上，不再对着原来的字，接着打的字就打错了地方。
func TestReplaceLeavesOneCaret(t *testing.T) {
	for _, all := range []bool{false, true} {
		d, s := cursorsState(t, "foo a|\nfoo b|")
		d.buf = s.Buf
		d.search.OpenReplace()
		d.Find.With = "longer"
		d.search.Set("foo")
		if all {
			d.search.ReplaceAll()
		} else {
			d.search.ReplaceOne()
		}
		if len(d.extra) != 0 {
			t.Errorf("全部替换 %v：还留着光标 %q", all, cursorsText(d))
		}
	}
}
