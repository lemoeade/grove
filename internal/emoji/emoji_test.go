package emoji

import (
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
)

func TestReplace(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"done :tada: :+1:", "done 🎉 👍"},
		{":rocket:", "🚀"},
		{"不认识 :no_such_emoji_x: 照原样", "不认识 :no_such_emoji_x: 照原样"},
		{"时间 10:100:20 和 a:fire:b 不换", "时间 10:100:20 和 a:fire:b 不换"},
		{"行内 `:tada:` 不换，外面 :tada: 换", "行内 `:tada:` 不换，外面 🎉 换"},
		{"两个反引号 ``a ` :tada:`` :fire:", "两个反引号 ``a ` :tada:`` 🔥"},
		{"转义 \\:tada: 不换", "转义 \\:tada: 不换"},
		{"```\n:tada:\n```\n:tada:\n", "```\n:tada:\n```\n🎉\n"},
		{"~~~md\n:fire:\n~~~~\n:fire:", "~~~md\n:fire:\n~~~~\n🔥"},
		{"https://example.com:8080/x", "https://example.com:8080/x"},
		{"(:smile:)", "(😄)"},
		// L31：缩进代码块、引用块里的围栏也是代码
		{"    :tada:\n", "    :tada:\n"},
		{"a\n\n\t:tada:\n\n    :fire:\nb :fire:", "a\n\n\t:tada:\n\n    :fire:\nb 🔥"},
		{"> ```\n> :tada:\n> ```\n> :tada:", "> ```\n> :tada:\n> ```\n> 🎉"},
		{">> ~~~\n>> :tada:\n>> ~~~\n", ">> ~~~\n>> :tada:\n>> ~~~\n"},
		// 段落后面缩进的行接着段落，列表项里缩进 4 格的是列表项的段落：都换
		{"text\n    :tada:", "text\n    🎉"},
		{"- item\n\n    :tada:\n\nout\n\n    :fire:", "- item\n\n    🎉\n\nout\n\n    :fire:"},
		{"1. item\n    :tada:", "1. item\n    🎉"},
	} {
		if got := Replace(c.in); got != c.want {
			t.Errorf("Replace(%q) = %q，要 %q", c.in, got, c.want)
		}
		if got := Replace(c.in); strings.Count(got, "\n") != strings.Count(c.in, "\n") {
			t.Errorf("Replace(%q) 改了行数", c.in)
		}
	}
	s := "没有短代码: 就是原来那个"
	if got := Replace(s); got != s {
		t.Fatal("没换时该返回原串")
	}
	if len(table) == 0 {
		t.Fatal("短代码表是空的")
	}
	if e, ok := Lookup("heart"); !ok || e != "❤️" {
		t.Errorf("heart = %q %v", e, ok)
	}
}

// URL、HTML 标签与属性、<style>…</style> 和 $…$ / $$…$$ 公式里的短代码一律不替换，外面的照常替换。
func TestReplaceSkipsURLHTMLStyleMath(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"URL 里的 :id:", "https://example.com/:id:/profile", "https://example.com/:id:/profile"},
		{"HTTP URL 里的 :tada:", "http://example.com/:tada:/x :fire:", "http://example.com/:tada:/x 🔥"},
		{"协议相对 ://", "see ://host/:smile:/a and :rocket:", "see ://host/:smile:/a and 🚀"},
		{"Markdown 链接里的 URL", "[api](https://api.example.com/users/:id:/posts) :tada:", "[api](https://api.example.com/users/:id:/posts) 🎉"},
		{"带括号的 URL", "See (https://example.com/a_(b)/:id:) :smile:", "See (https://example.com/a_(b)/:id:) 😄"},
		{"HTML 属性不换、标签外照换", `<a href="https://x.com/:tada:" title=":smile:">:fire:</a>`, `<a href="https://x.com/:tada:" title=":smile:">🔥</a>`},
		{"HTML data 属性", `<div class="sm:grid" data-x=":rocket:">hi :tada:</div>`, `<div class="sm:grid" data-x=":rocket:">hi 🎉</div>`},
		{"HTML img 属性", `<img src="a/:id:.png" alt=":smile:">`, `<img src="a/:id:.png" alt=":smile:">`},
		{"HTML 单行注释", `<!-- :tada: --> :fire:`, `<!-- :tada: --> 🔥`},
		{"单行 style", `<style>.a::before { content: ":tada:"; }</style> :fire:`, `<style>.a::before { content: ":tada:"; }</style> 🔥`},
		{"多行 style", "<style>\n.a { content: \":tada:\"; }\n</style>\n:fire:", "<style>\n.a { content: \":tada:\"; }\n</style>\n🔥"},
		{"大写 STYLE", `<STYLE>.x{content:":smile:"}</STYLE> :rocket:`, `<STYLE>.x{content:":smile:"}</STYLE> 🚀`},
		{"行内公式 $...$", `$f : A \to B$ and $:tada:$ outside :fire:`, `$f : A \to B$ and $:tada:$ outside 🔥`},
		{"行内公式含转义 \\$", `$a \$ :tada: b$ :rocket:`, `$a \$ :tada: b$ 🚀`},
		{"单行块公式 $$...$$", `$$a :tada: b$$ :fire:`, `$$a :tada: b$$ 🔥`},
		{"多行块公式 $$", "$$\n:tada:\n$$\n:fire:", "$$\n:tada:\n$$\n🔥"},
		{"开头的 $ 后面是空白不算，后面的公式照认", `$ 5 $a:tada:$ :fire:`, `$ 5 $a:tada:$ 🔥`},
		{"价格 $5 $10 不是公式", `It costs $5 :tada: and $10 :fire:`, `It costs $5 🎉 and $10 🔥`},
		{"普通小于号不是标签", `x < 5 :tada: and y > 3`, `x < 5 🎉 and y > 3`},
		{"无闭合 > 不是标签", `a<b :tada:`, `a<b 🎉`},
	}
	for _, c := range cases {
		got := Replace(c.in)
		if got != c.want {
			t.Errorf("%s: Replace(%q) = %q，要 %q", c.name, c.in, got, c.want)
		}
		if strings.Count(got, "\n") != strings.Count(c.in, "\n") {
			t.Errorf("%s: 改了行数", c.name)
		}
	}
}

// 一行全是没收尾的反引号、<a、$a、<!-- 也不会慢成平方。
func TestUnmatchedDelimiters(t *testing.T) {
	var ticks strings.Builder
	for i := 1; i <= 300; i++ {
		ticks.WriteString(strings.Repeat("`", i))
		ticks.WriteByte('a')
	}
	ticks.WriteString(" :tada:")
	in := ticks.String()
	start := testutil.CPUTime(t)
	got := Replace(in)
	if took := testutil.CPUTime(t) - start; took > testutil.Budget(50*time.Millisecond) {
		t.Fatalf("300 组不同长度未闭合反引号花了 %v CPU", took)
	}
	if !strings.HasSuffix(got, " 🎉") {
		t.Error("未闭合反引号末尾的 :tada: 应正常替换")
	}

	unclosed := strings.Repeat("<a ", 5000) + strings.Repeat("$a ", 5000) + strings.Repeat("<!-- ", 20000) + ":fire:"
	start = testutil.CPUTime(t)
	got2 := Replace(unclosed)
	if took := testutil.CPUTime(t) - start; took > testutil.Budget(50*time.Millisecond) {
		t.Fatalf("大量未闭合 <a / $a / <!-- 花了 %v CPU", took)
	}
	if !strings.HasSuffix(got2, "🔥") {
		t.Error("末尾 :fire: 应正常替换")
	}
}

// 一行里反引号串的长度各不相同、都没收尾：每种长度不各往后扫一遍行尾（原来是 串数 × 行长，一千五百种长度、
// 一兆的一行要半秒）。前面有几百种没收尾的，后面成对的照样是行内代码。
func TestBacktickRunLengths(t *testing.T) {
	var ticks strings.Builder
	for i := 1; i <= 1500; i++ {
		ticks.WriteString(strings.Repeat("`", i))
		ticks.WriteByte('a')
	}
	in := ticks.String() + " :tada:"
	start := testutil.CPUTime(t) // 按 CPU 时间算：机器忙时墙上时间慢好几倍
	got := Replace(in)
	if took := testutil.CPUTime(t) - start; took > testutil.Budget(100*time.Millisecond) {
		t.Errorf("1500 种长度的反引号串（%d KB）花了 %v", len(in)>>10, took)
	}
	if !strings.HasSuffix(got, " 🎉") || len(got) != len(in)-len(":tada:")+len("🎉") {
		t.Error("没收尾的反引号后面的 :tada: 应正常替换")
	}

	in = ticks.String()[len("`a``a"):] + strings.Repeat(" `:fire:` ``:fire: ` :fire:`` :tada:", 20000) // 一个、两个的留给后面配对
	start = testutil.CPUTime(t)
	got = Replace(in)
	if took := testutil.CPUTime(t) - start; took > testutil.Budget(100*time.Millisecond) {
		t.Errorf("没收尾的反引号后面两万组行内代码（%d KB）花了 %v", len(in)>>10, took)
	}
	if n := strings.Count(got, "🎉"); n != 20000 || strings.Contains(got, "🔥") || strings.Count(got, ":fire:") != 60000 {
		t.Errorf("换了 %d 个 :tada:（要 20000 个），行内代码里的 :fire: 不该换", n)
	}

	for _, c := range []struct{ in, want string }{
		{"``` :tada: `` :tada: ` :tada: `` :tada:", "``` 🎉 `` :tada: ` :tada: `` 🎉"},
		{"\\``` :tada: `` :fire:", "\\``` :tada: `` 🔥"}, // 转义的那个反引号后面两个算一串，和后面的配对
		{"` :tada: `` :tada: ``` :tada:", "` 🎉 `` 🎉 ``` 🎉"},
		{"`` :tada: ` :tada: `` :tada: `", "`` :tada: ` :tada: `` 🎉 `"},
	} {
		if got := Replace(c.in); got != c.want {
			t.Errorf("Replace(%q) = %q，要 %q", c.in, got, c.want)
		}
	}
}

// 一行里很多段行内代码，长短混着、有没收尾的。
func TestManyCodeSpans(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"`a:tada:` `b:fire:` ``c ` :rocket:`` :+1:", "`a:tada:` `b:fire:` ``c ` :rocket:`` 👍"},
		{"`a:tada:` `b:tada:` `c:tada:` `d:tada:` `e:tada:` :rocket:", "`a:tada:` `b:tada:` `c:tada:` `d:tada:` `e:tada:` 🚀"},
		{"``:tada:`` `a` `b` `c` `d` ```:fire:``` `unclosed :smile:", "``:tada:`` `a` `b` `c` `d` ```:fire:``` `unclosed 😄"},
	} {
		if got := Replace(c.in); got != c.want {
			t.Errorf("Replace(%q) = %q，要 %q", c.in, got, c.want)
		}
	}
}
