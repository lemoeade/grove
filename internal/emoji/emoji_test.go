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

// 大量不同长度未闭合反引号（旧实现 O(L^1.5)）以及大量未闭合 <a / $a 都在线性时间内完成。
func TestUnmatchedDelimitersLinear(t *testing.T) {
	var ticks strings.Builder
	for i := 1; i <= 300; i++ {
		ticks.WriteString(strings.Repeat("`", i))
		ticks.WriteByte('a')
	}
	ticks.WriteString(" :tada:")
	in := ticks.String()
	start := time.Now()
	got := Replace(in)
	if took := time.Since(start); took > testutil.Budget(50*time.Millisecond) {
		t.Fatalf("300 组不同长度未闭合反引号花了 %v", took)
	}
	if !strings.HasSuffix(got, " 🎉") {
		t.Error("未闭合反引号末尾的 :tada: 应正常替换")
	}

	unclosed := strings.Repeat("<a ", 5000) + strings.Repeat("$a ", 5000) + ":fire:"
	start = time.Now()
	got2 := Replace(unclosed)
	if took := time.Since(start); took > testutil.Budget(50*time.Millisecond) {
		t.Fatalf("大量未闭合 <a / $a 花了 %v", took)
	}
	if !strings.HasSuffix(got2, "🔥") {
		t.Error("末尾 :fire: 应正常替换")
	}
}

// 行内反引号 ≤ 8 段走栈上零分配快速路径，超过 8 段平滑切到 map 路径，结果一致。
func TestBacktickSmallAndOverflowPaths(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"8 段以内多对行内代码", "`a:tada:` `b:fire:` ``c ` :rocket:`` :+1:", "`a:tada:` `b:fire:` ``c ` :rocket:`` 👍"},
		{"正好 8 段（4 对）", "`a:tada:` `b:tada:` `c:tada:` `d:tada:` :fire:", "`a:tada:` `b:tada:` `c:tada:` `d:tada:` 🔥"},
		{"跨过 8 段切到 map（5 对 = 10 段）", "`a:tada:` `b:tada:` `c:tada:` `d:tada:` `e:tada:` :rocket:", "`a:tada:` `b:tada:` `c:tada:` `d:tada:` `e:tada:` 🚀"},
		{"跨过 8 段含混合长度与未闭合", "``:tada:`` `a` `b` `c` `d` ```:fire:``` `unclosed :smile:", "``:tada:`` `a` `b` `c` `d` ```:fire:``` `unclosed 😄"},
	}
	for _, tc := range cases {
		if got := Replace(tc.in); got != tc.want {
			t.Errorf("%s: Replace(%q) = %q，要 %q", tc.name, tc.in, got, tc.want)
		}
	}

	// 无替换且 ≤ 8 段反引号的行全程零分配（预热短代码表后）
	_, _ = Lookup("tada")
	noReplace := "Use `config:reload`, `mode:fast`, and ``nested `tick:1` code`` at 127.0.0.1:8080.\n"
	if allocs := testing.AllocsPerRun(50, func() {
		if got := Replace(noReplace); got != noReplace {
			t.Fatalf("不该修改原串：%q", got)
		}
	}); allocs != 0 {
		t.Errorf("≤ 8 段反引号无替换行分配了 %v 次，期望 0 次", allocs)
	}
}
