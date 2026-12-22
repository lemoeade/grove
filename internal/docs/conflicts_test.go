package docs

import (
	"context"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/text"
)

// ParseConflicts：只认 <<<<<<< 打开之后的标记；没闭合的丢掉；CRLF、diff3、文件尾没有换行都认。
func TestParseConflicts(t *testing.T) {
	cases := []struct {
		name string
		text string
		want []ConflictBlock
	}{
		{"没有", "a\nb\n", nil},
		{"一块", "a\n<<<<<<< HEAD\nmine\n=======\ntheirs\n>>>>>>> feature\nb\n",
			[]ConflictBlock{{Start: 1, Mid: 3, Base: -1, End: 5, OursLabel: "HEAD", TheirsLabel: "feature"}}},
		{"两块", "<<<<<<< HEAD\n1\n=======\n2\n>>>>>>> b\nx\n<<<<<<< HEAD\n3\n4\n=======\n>>>>>>> b\n",
			[]ConflictBlock{
				{Start: 0, Mid: 2, Base: -1, End: 4, OursLabel: "HEAD", TheirsLabel: "b"},
				{Start: 6, Mid: 9, Base: -1, End: 10, OursLabel: "HEAD", TheirsLabel: "b"},
			}},
		{"diff3", "<<<<<<< HEAD\nmine\n||||||| merged common ancestors\nbase\n=======\ntheirs\n>>>>>>> topic\n",
			[]ConflictBlock{{Start: 0, Base: 2, Mid: 4, End: 6, OursLabel: "HEAD", TheirsLabel: "topic"}}},
		{"块外的 =======", "Title\n=======\n\n<<<<<<< HEAD\na\n=======\nb\n>>>>>>> x\n=======\n",
			[]ConflictBlock{{Start: 3, Mid: 5, Base: -1, End: 7, OursLabel: "HEAD", TheirsLabel: "x"}}},
		{"没闭合", "<<<<<<< HEAD\na\n=======\nb\n", nil},
		{"闭合的后面跟一块没闭合的", "<<<<<<< HEAD\na\n=======\nb\n>>>>>>> x\n<<<<<<< HEAD\nc\n",
			[]ConflictBlock{{Start: 0, Mid: 2, Base: -1, End: 4, OursLabel: "HEAD", TheirsLabel: "x"}}},
		{"嵌套的当普通行", "<<<<<<< HEAD\n<<<<<<< inner\n=======\nb\n>>>>>>> x\n",
			[]ConflictBlock{{Start: 0, Mid: 2, Base: -1, End: 4, OursLabel: "HEAD", TheirsLabel: "x"}}},
		{"CRLF", "a\r\n<<<<<<< HEAD\r\nm\r\n=======\r\nt\r\n>>>>>>> f\r\n",
			[]ConflictBlock{{Start: 1, Mid: 3, Base: -1, End: 5, OursLabel: "HEAD", TheirsLabel: "f"}}},
		{"文件尾没有换行", "<<<<<<< HEAD\nm\n=======\nt\n>>>>>>> f",
			[]ConflictBlock{{Start: 0, Mid: 2, Base: -1, End: 4, OursLabel: "HEAD", TheirsLabel: "f"}}},
		{"没有名字的标记", "<<<<<<<\nm\n=======\nt\n>>>>>>>\n",
			[]ConflictBlock{{Start: 0, Mid: 2, Base: -1, End: 4}}},
		{"八个 < 不算", "<<<<<<<< x\nm\n=======\nt\n>>>>>>> f\n", nil},
		{"名字带空格", "<<<<<<< HEAD (我的)\nm\n=======\nt\n>>>>>>> 3818438 (改第二行)\n",
			[]ConflictBlock{{Start: 0, Mid: 2, Base: -1, End: 4, OursLabel: "HEAD (我的)", TheirsLabel: "3818438 (改第二行)"}}},
	}
	for _, c := range cases {
		if got := ParseConflicts(c.text); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: ParseConflicts = %+v, want %+v", c.name, got, c.want)
		}
	}
}

// Resolved：四种解法换上的文字和范围；文件尾没有换行时换上的也不带。
func TestResolved(t *testing.T) {
	text := "a\n<<<<<<< HEAD\nm1\nm2\n||||||| base\nb\n=======\nt\n>>>>>>> f\nz\n"
	b := ParseConflicts(text)[0]
	want := map[Take]string{
		TakeOurs:         "a\nm1\nm2\nz\n",
		TakeTheirs:       "a\nt\nz\n",
		TakeBoth:         "a\nm1\nm2\nt\nz\n",
		TakeBothReversed: "a\nt\nm1\nm2\nz\n",
	}
	for how, w := range want {
		start, end, repl := Resolved(text, b, how)
		if got := text[:start] + repl + text[end:]; got != w {
			t.Errorf("how %d: %q, want %q", how, got, w)
		}
	}

	tail := "x\n<<<<<<< HEAD\nm\n=======\nt\n>>>>>>> f"
	start, end, repl := Resolved(tail, ParseConflicts(tail)[0], TakeBoth)
	if got := tail[:start] + repl + tail[end:]; got != "x\nm\nt" {
		t.Errorf("文件尾: %q", got)
	}
	empty := "<<<<<<< HEAD\n=======\nt\n>>>>>>> f\n"
	start, end, repl = Resolved(empty, ParseConflicts(empty)[0], TakeOurs)
	if got := empty[:start] + repl + empty[end:]; got != "" {
		t.Errorf("我的那边空: %q", got)
	}
}

// ResolvedAll：每一块的编辑和单独调 Resolved 给的一样（四种解法、diff3、CRLF、最后一块后面没有换行），套上去以后没有标记剩下。
func TestResolvedAll(t *testing.T) {
	for _, s := range []string{
		"a\n<<<<<<< HEAD\nm1\nm2\n||||||| base\nb\n=======\nt\n>>>>>>> f\nz\n<<<<<<< HEAD\n=======\nt2\n>>>>>>> f\n",
		"<<<<<<< HEAD\r\nm\r\n=======\r\nt\r\n>>>>>>> f\r\nmid\r\n<<<<<<< HEAD\r\nm2\r\n=======\r\n>>>>>>> f",
		"没有冲突\n",
	} {
		blocks := ParseConflicts(s)
		for how := TakeOurs; how <= TakeBothReversed; how++ {
			edits := ResolvedAll(s, blocks, how)
			if len(edits) != len(blocks) {
				t.Fatalf("how %d: %d 块得到 %d 处编辑", how, len(blocks), len(edits))
			}
			for i, b := range blocks {
				start, end, repl := Resolved(s, b, how)
				if want := (text.Edit{Start: start, End: end, Text: repl}); edits[i] != want {
					t.Errorf("how %d 第 %d 块: %+v，单独算是 %+v", how, i, edits[i], want)
				}
			}
			buf := text.NewBuffer(s)
			buf.Edit(edits...)
			if left := ParseConflicts(buf.String()); len(left) != 0 {
				t.Errorf("how %d: 套上去以后还剩 %d 块: %q", how, len(left), buf.String())
			}
		}
	}
}

// CountConflicts 一行一行读出来的处数和 ParseConflicts 整个读的一样：随机拼标记行、CRLF、比读的缓冲还长的行、没有结尾换行。
func TestCountConflictsMatchesParse(t *testing.T) {
	long := strings.Repeat("x", 70<<10)
	lines := []string{"<<<<<<< HEAD", "||||||| base", "=======", ">>>>>>> b", "a", "", "<<<<<<<", "=======x", long, long + "=======", "<<<<<<< " + long}
	r := rand.New(rand.NewPCG(7, 11))
	blocks := 0
	for i := range 400 {
		var b strings.Builder
		for range r.IntN(24) {
			// 标记按顺序出现的机会多一些，不然很少凑得成一块
			for _, k := range [][]int{{0, 4, 2, 3}, {r.IntN(len(lines))}}[r.IntN(2)] {
				b.WriteString(lines[k])
				b.WriteString([]string{"\n", "\r\n"}[r.IntN(2)])
			}
		}
		s := b.String()
		if r.IntN(3) == 0 {
			s = strings.TrimRight(s, "\r\n")
		}
		want := len(ParseConflicts(s))
		n, binary, err := CountConflicts(context.Background(), strings.NewReader(s))
		if n != want || binary || err != nil {
			t.Fatalf("第 %d 次: 数出 %d 处（二进制 %v，%v），应为 %d 处", i, n, binary, err, want)
		}
		blocks += want
	}
	if blocks < 100 {
		t.Errorf("一共只凑出 %d 块，没测到什么", blocks)
	}

	if n, binary, err := CountConflicts(context.Background(), strings.NewReader("\x00\x01<<<<<<< a\n=======\n>>>>>>> b\n")); n != 0 || !binary || err != nil {
		t.Errorf("二进制: %d 处，二进制 %v，%v", n, binary, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := CountConflicts(ctx, strings.NewReader("a\nb\n")); err == nil {
		t.Error("取消了还当读完了")
	}
}
