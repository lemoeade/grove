package ged

import (
	"errors"
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/linediff"
	"github.com/lemoeade/grove/internal/testutil"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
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
	d.search.ToggleScope()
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
	in.search.ToggleScope()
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

// 保留大小写：每一处按它原来的样子换。
func TestReplaceKeepsCase(t *testing.T) {
	d := replaceState(t, "foo Foo FOO|")
	d.Find.With, d.Find.KeepCase = "bar", true
	d.search.Set("foo")
	if n := d.search.ReplaceAll(); n != 3 || strings.Join(d.lines[1], "\n") != "bar Bar BAR" {
		t.Errorf("换了 %d 处：%q", n, d.lines[1])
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
		d.search.ToggleScope()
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
	d.search.ToggleScope()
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

// reFinder 是测试用的 Finder：标准库的正则；slow 时每一行都说太慢。
type reFinder struct {
	re   *regexp.Regexp
	slow bool
}

func (f reFinder) FindLine(line string, emit func(start, end int)) error {
	if f.slow {
		return errors.New("slow")
	}
	for _, loc := range f.re.FindAllStringIndex(line, -1) {
		emit(loc[0], loc[1])
	}
	return nil
}

func (f reFinder) ExpandLine(line string, start int, with string) string {
	loc := f.re.FindStringSubmatchIndex(line[start:])
	return string(f.re.ExpandString(nil, with, line[start:], loc))
}

// TestFindOptions：三个开关都没开、要找的是 ASCII 时 ged 自己找，别的交给 Style.Finder；换开关就重找，写错了说得出为什么。
func TestFindOptions(t *testing.T) {
	d := replaceState(t, "foo Foo\nfoobar 1\nbar 22|")
	var asked []string
	d.style.Finder = func(text string, by FindOptions) (Finder, error) {
		asked = append(asked, text)
		if !by.Regexp {
			text = regexp.QuoteMeta(text)
		}
		if by.Word {
			text = `\b` + text + `\b`
		}
		if !by.Case {
			text = "(?i)" + text
		}
		re, err := regexp.Compile(text)
		if err != nil {
			return nil, err
		}
		return reFinder{re: re}, nil
	}
	count := func(q string, by FindOptions) int {
		t.Helper()
		d.Find.Text, d.Find.FindOptions = q, by
		d.search.Set(q)
		_, n, _ := d.search.Status()
		return n
	}
	if n := count("foo", FindOptions{}); n != 3 || asked != nil {
		t.Errorf("平时找到 %d 处，问了 %q", n, asked)
	}
	if n := count("foo", FindOptions{Case: true}); n != 2 {
		t.Errorf("区分大小写找到 %d 处", n)
	}
	if n := count("foo", FindOptions{Word: true}); n != 2 {
		t.Errorf("全字找到 %d 处", n)
	}
	if n := count("行", FindOptions{}); n != 0 || asked[len(asked)-1] != "行" {
		t.Errorf("不是 ASCII 的没交给 Finder：%d 处，问了 %q", n, asked)
	}

	// 写错了的正则：一处都没有，说得出原因；改对了就好
	if n := count("(", FindOptions{Regexp: true}); n != 0 || d.search.Err() == nil || errors.Is(d.search.Err(), ErrFindSlow) {
		t.Errorf("写错了的正则：%d 处，%v", n, d.search.Err())
	}
	if n := count(`(\d)(\d*)`, FindOptions{Regexp: true}); n != 2 || d.search.Err() != nil {
		t.Fatalf("正则找到 %d 处，%v", n, d.search.Err())
	}

	// 替换展开 $1，改过的行按同一个条件重找
	d.Find.With = "<$2$1>"
	if n := d.search.ReplaceAll(); n != 2 {
		t.Fatalf("换了 %d 处", n)
	}
	if got := strings.Join(d.lines[1], "\n"); got != "foo Foo\nfoobar <1>\nbar <22>" {
		t.Errorf("全部替换：%q", got)
	}
	d.Find.With = "$1"
	d.search.cur = 0
	d.search.ReplaceOne()
	if n := len(d.search.at[1]); n != 2 || d.lines[1][1] != "foobar <1>" { // 旧的一边还有两处，不算
		t.Errorf("替换一处以后新的一边 %d 处，%q", n, d.lines[1][1])
	}

	// 选着字打开查找条：开着正则时要找的是这几个字
	d.sel = selection{side: 1, a: pos{1, 7}, b: pos{1, 8}}
	d.lines[1][1] = "foobar .1>"
	d.search.Open()
	if d.Find.Text != `\.` {
		t.Errorf("选中的点成了 %q", d.Find.Text)
	}
	d.search.Close()
	if d.search.Err() != nil || d.search.finder != nil {
		t.Error("关了还留着查找条件")
	}
}

// TestFindSlow：正则太慢没找完时一处都不给、也不换；内容再变不重试（每敲一个字都卡），改了条件才再找。
func TestFindSlow(t *testing.T) {
	d := replaceState(t, "aa\naa|")
	slow, tries := true, 0
	d.style.Finder = func(string, FindOptions) (Finder, error) {
		tries++
		return reFinder{regexp.MustCompile("a"), slow}, nil
	}
	d.Find.Regexp = true
	d.search.Set("a")
	if _, n, _ := d.search.Status(); n != 0 || !errors.Is(d.search.Err(), ErrFindSlow) {
		t.Fatalf("太慢时 %d 处，%v", n, d.search.Err())
	}
	if n := d.search.ReplaceAll(); n != 0 || d.lines[1][0] != "aa" {
		t.Fatalf("没找完还换了 %d 处", n)
	}
	d.search.finder = reFinder{re: regexp.MustCompile("a")}
	d.search.again()
	if _, n, _ := d.search.Status(); n != 0 {
		t.Error("内容变了又找了一遍")
	}
	slow = false
	d.search.Set("aa?")
	if _, n, _ := d.search.Status(); n != 4 || d.search.Err() != nil {
		t.Errorf("改了条件以后 %d 处，%v", n, d.search.Err())
	}

	// 每一行都不慢，加起来太久
	defer func(b time.Duration) { findBudget = b }(findBudget)
	findBudget = -1
	d.search.Set("a+")
	if !errors.Is(d.search.Err(), ErrFindSlow) {
		t.Errorf("过了 findBudget 还在找：%v", d.search.Err())
	}
}

// TestFindClearOfBar：跳到的那一处不会压在查找条或者吸着的行底下：能滚的滚开，已经在最顶上的让查找条挪到它下面。
func TestFindClearOfBar(t *testing.T) {
	const w, h, barW, barH = 700, 400, 320, 64
	pad := strings.Repeat("x", 70) // 不折时整行摆得下，最后的 hit 在查找条的位置
	lines := make([]string, 200)
	for i := range lines {
		lines[i] = pad
		if i%5 == 1 {
			lines[i] = pad + " hit"
		}
	}
	for _, wrap := range []bool{false, true} {
		d := plainEd(t, lines)
		s := Style{Code: DefaultTheme(wui.LightTheme()), Font: wui.Font{Family: "monospace", Size: 13}, Wrap: wrap,
			FindBar: func(bar wui.Element) { bar.Style(style.Width(barW), style.Height(barH)) }}
		tt := mounted(d, func() Style { return s }, w, h)
		tt.Frame()
		d.search.Open()
		d.search.Set("hit")
		d.Refresh()
		moved := false
		for range 45 {
			for range 3 {
				tt.Frame()
			}
			g := d.geomNow(&s)
			m := d.search.matches[d.search.cur]
			y := float32(d.wrap.top(m.line)+d.cache.line(1, m.line, &s).caretRow(m.start))*g.lh - d.ScrollY
			x0, x1 := d.search.curX(g, &s)
			box := d.search.box
			if y < 0 || y+g.lh > h {
				t.Fatalf("折行 %v：第 %d 行不在视图里（%v）", wrap, m.line, y)
			}
			if x1 > box.X && x0 < box.X+box.W && y < box.Y+box.H && y+g.lh > box.Y {
				t.Fatalf("折行 %v：第 %d 行（y %v，x %v–%v）压在查找条 %+v 底下", wrap, m.line, y, x0, x1, box)
			}
			moved = moved || box.Y != findTop
			d.search.Step(-1)
			d.Refresh()
		}
		if !moved {
			t.Errorf("折行 %v：最顶上的那处没让查找条挪开", wrap)
		}
	}
}

// 选着一处按 ⌘F 从那一处开始；它本来就是按框里的字找到的时，框里的（正则）不被它盖掉。
func TestFindStartsAtSelection(t *testing.T) {
	at := func(d *Diff) int { cur, _, _ := d.search.Status(); return cur }
	open := func(d *Diff) { d.search.Open(); d.search.Set(d.Find.Text) }

	d, _ := cursorsState(t, "foo\nfoo foo\nx ^foo| foo")
	open(d)
	if d.Find.Text != "foo" || at(d) != 4 {
		t.Fatalf("选着第 4 处：框里 %q，第 %d 处", d.Find.Text, at(d))
	}

	// 正则找到的一处：表达式留着
	d, _ = cursorsState(t, "fa\nfb\n^fc|\nfa")
	d.style.Finder = func(q string, by FindOptions) (Finder, error) {
		if !by.Regexp {
			q = regexp.QuoteMeta(q)
		}
		re, err := regexp.Compile(q)
		return reFinder{re: re}, err
	}
	d.Find.Text, d.Find.Regexp = "f[abc]", true
	open(d)
	if d.Find.Text != "f[abc]" || at(d) != 3 {
		t.Fatalf("选着正则找到的一处：框里 %q，第 %d 处", d.Find.Text, at(d))
	}
	// 开着时又按：当前那处不动
	d.search.Step(1)
	open(d)
	if d.Find.Text != "f[abc]" || at(d) != 4 {
		t.Fatalf("开着时再按：框里 %q，第 %d 处", d.Find.Text, at(d))
	}
	// 换选了别的字：拿它找，正则转义
	d.lines[1][1] = "a.b"
	d.sel = selection{side: 1, a: pos{1, 3}, b: pos{1, 0}}
	open(d)
	if d.Find.Text != `a\.b` || at(d) != 1 {
		t.Fatalf("选了别的字：框里 %q，第 %d 处", d.Find.Text, at(d))
	}
	// 只选着一处的一部分不算那一处
	d, _ = cursorsState(t, "foobar ^foo|")
	d.Find.Text = "foobar"
	open(d)
	if d.Find.Text != "foo" || at(d) != 2 {
		t.Fatalf("选着别的字：框里 %q，第 %d 处", d.Find.Text, at(d))
	}
}

// Esc 以后光标在当前那处、选中它；没找也没跳就关的、跳过以后又点了别处的留在原地。
func TestFindCloseSelects(t *testing.T) {
	const src = "one\nfoo\nfoo\nfoo\nend|"
	d, _ := cursorsState(t, src)
	was := d.sel
	d.search.Open()
	d.search.Set(d.Find.Text)
	d.Find.Text = "foo" // 敲字
	d.search.Set("foo")
	d.search.Step(1)
	told := 0
	d.style.Changed = func() { told++ }
	d.search.Close()
	if got := d.Selected(); got != "foo" || d.sel.a.line != 2 || told != 1 {
		t.Fatalf("关了以后选着 %q，第 %d 行，说了 %d 声", got, d.sel.a.line, told)
	}

	d.sel = was
	d.search.Open() // 框里还是 foo
	d.search.Set(d.Find.Text)
	d.search.Close()
	if d.sel != was || told != 1 {
		t.Errorf("开了又关，光标到了 %v", d.sel)
	}

	d.search.Open()
	d.search.Set(d.Find.Text)
	d.search.Step(1)
	d.sel = selection{side: 1, a: pos{0, 1}, b: pos{0, 1}} // 点了别处
	d.search.Close()
	if d.sel.b != (pos{0, 1}) {
		t.Errorf("点了别处再关，光标到了 %v", d.sel)
	}
}

// 全部替换以后说得出换了几处；撤销、再找就不说了。
func TestFindReplaced(t *testing.T) {
	d := replaceState(t, "foo foo\nfoo|")
	d.Find.With = "bar"
	d.search.Set("foo")
	if n := d.search.Replaced(); n != 0 {
		t.Fatalf("还没换就说换了 %d 处", n)
	}
	if d.search.ReplaceAll(); d.search.Replaced() != 3 {
		t.Fatalf("说换了 %d 处，要 3", d.search.Replaced())
	}
	d.buf.Undo()
	if n := d.search.Replaced(); n != 0 {
		t.Errorf("撤销以后还说换了 %d 处", n)
	}
	d.search.again()
	d.search.ReplaceAll()
	if d.search.Set("fo"); d.search.Replaced() != 0 {
		t.Errorf("换了要找的字还说换了 %d 处", d.search.Replaced())
	}
}
