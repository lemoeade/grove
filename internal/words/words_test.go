package words

import (
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
)

// split 用 end 从头一段段切开 s。
func split(s string, end func(string, int) int) []string {
	var out []string
	for at := 0; at < len(s); {
		e := end(s, at)
		out = append(out, s[at:e])
		at = e
	}
	return out
}

// back 用 start 从尾一段段往前切。
func back(s string, start func(string, int) int) []string {
	var out []string
	for at := len(s); at > 0; {
		b := start(s, at)
		out = append(out, s[b:at])
		at = b
	}
	slices.Reverse(out)
	return out
}

// TestWords：名字、连着的标点、连着的空白各是一个词，emoji 一个一个，往前切和往后切一样。
func TestWords(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"foo_bar1  :=  x", "foo_bar1|  |:=|  |x"},
		{"});", "});"},
		{"a.b(\"c\")", "a|.|b|(\"|c|\")"},
		{"x👍👍🏽!", "x|👍|👍🏽|!"},
		{"é1 £5", "é1| |£|5"},
		{"\t\tif", "\t\t|if"},
		{"第3个，x", "第|3|个|，|x"},
	} {
		if got := strings.Join(split(c.in, End), "|"); got != c.want {
			t.Errorf("往后：%q 切成 %q，应为 %q", c.in, got, c.want)
		}
		if got := strings.Join(back(c.in, Start), "|"); got != c.want {
			t.Errorf("往前：%q 切成 %q，应为 %q", c.in, got, c.want)
		}
	}
}

// TestParts：一个名字里的几段，下划线跟着后面的字；不是名字的照整个词。
func TestParts(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"getUserName_byId", "get|User|Name|_by|Id"},
		{"HTTPServer2Go", "HTTP|Server2|Go"},
		{"__init__", "__init|__"},
		{"MAX_LEN", "MAX|_LEN"},
		{"a := fooBar);", "a| |:=| |foo|Bar|);"},
		{"éÉcole", "é|École"},
	} {
		if got := strings.Join(split(c.in, PartEnd), "|"); got != c.want {
			t.Errorf("往后：%q 切成 %q，应为 %q", c.in, got, c.want)
		}
		if got := strings.Join(back(c.in, PartStart), "|"); got != c.want {
			t.Errorf("往前：%q 切成 %q，应为 %q", c.in, got, c.want)
		}
	}
}

// TestEast：中文、日文按词走，两头切的一样；词中间也算它那个词。
func TestEast(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("别的系统上一个字一个词")
	}
	for _, c := range []struct{ in, want string }{
		{"把购物车里的价钱加起来", "购物车"},
		{"把購物車裡的價錢加起來", "購物車"},
		{"打开文件，然后保存到磁盘。", "文件"},
		{"東京都に住んでいる学生", "学生"},
		{"用户name然后保存", "然后"},
		{"𠮷野家的牛肉饭", "牛肉"},
	} {
		all := split(c.in, End)
		if !slices.Contains(all, c.want) {
			t.Errorf("%q 切成 %q，里面该有 %q", c.in, all, c.want)
		}
		if got := back(c.in, Start); !slices.Equal(got, all) {
			t.Errorf("%q 往前切成 %q，往后切成 %q", c.in, got, all)
		}
		i := strings.Index(c.in, c.want)
		if a, b := At(c.in, i+len("一")); c.in[a:b] != c.want { // 第二个字上
			t.Errorf("%q 里 %q 的第二个字上是 %q", c.in, c.want, c.in[a:b])
		}
	}
}

// TestEastLong：没有标点的一大段里只分光标旁边的，不跟着整段变慢。
func TestEastLong(t *testing.T) {
	s := strings.Repeat("把购物车里的价钱加起来然后保存到磁盘", 40000)
	End(s, 0) // 词典只读一次，不算在里面
	at, before := len(s)/2, testutil.CPUTime(t)
	at -= at % len("一")
	for range 50 {
		at = End(s, at)
	}
	if d := testutil.CPUTime(t) - before; d > testutil.Budget(500*time.Millisecond) {
		t.Errorf("走 50 个词用了 %v", d)
	}
}

// FuzzWords：什么样的字都往前走得动、停在字的边界上，两头切的一样。
func FuzzWords(f *testing.F) {
	for _, s := range []string{"getUserName_byId", "把购物车里的价钱", "a👨‍👩‍👧b", "\xff\xfe字", "が゙ぎ", "🇨🇳🇯🇵x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > 400 {
			return
		}
		for _, c := range []struct{ end, start func(string, int) int }{{End, Start}, {PartEnd, PartStart}} {
			a, b := split(s, c.end), back(s, c.start)
			if strings.Join(a, "") != s || !slices.Equal(a, b) {
				t.Fatalf("%q 往后切成 %q，往前切成 %q", s, a, b)
			}
		}
	})
}
