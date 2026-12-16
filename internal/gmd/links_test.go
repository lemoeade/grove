package gmd

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// linkAllowed：没有 OnLink 时只直接开 http / https / mailto 这种带协议的绝对地址；
// 相对路径、协议相对地址、带反斜杠或控制字符的、javascript: / file: 这些都不开。
func TestLinkAllowed(t *testing.T) {
	cases := []struct {
		dest string
		want bool
	}{
		{"https://example.com", true},
		{"HTTP://EXAMPLE.COM/a?b#c", true},
		{"mailto:a@b.c", true},
		{"javascript:alert(1)", false},
		{"JavaScript:alert(1)", false},
		{"file:///etc/passwd", false},
		{"data:text/html,x", false},
		{"//evil.com/x", false},
		{"docs/readme.md", false},
		{"./a:b", false}, // 冒号在 / 后面：是相对路径，不是协议
		{"a/b:c", false},
		{"?q=http:x", false},
		{"#http:x", false},
		{"readme.md", false},
		{"", false},
		{"https://a.com\\@evil.com", false},
		{"https://a.com/\x00", false},
		{"https://a.com/\nx", false},
	}
	for _, c := range cases {
		if got := linkAllowed(c.dest); got != c.want {
			t.Errorf("linkAllowed(%q) = %v，要 %v", c.dest, got, c.want)
		}
	}
}

// 给了 OnLink：点链接把原样的地址交给它（相对路径、#标题 都一样），不自己开。
func TestOnLinkReceivesDest(t *testing.T) {
	for _, dest := range []string{"https://example.com/x", "docs/a.md", "#top", "javascript:alert(1)"} {
		var got []string
		o := &Options{OnLink: func(u string) { got = append(got, u) }}
		tt := show(t, "Go to [the place]("+dest+") now.\n", o, testW, 300, false)
		if err := tt.Click("the place"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !slices.Equal(got, []string{dest}) {
			t.Errorf("%q：OnLink 收到 %q", dest, got)
		}
		if u := tt.OpenedURLs(); len(u) != 0 {
			t.Errorf("%q：给了 OnLink 还自己开了 %q", dest, u)
		}
	}
}

// 没有 OnLink：http(s) 的链接点了照 wui.Link 开，别的点了什么也不开。
func TestLinkOpensOnlySafeURLs(t *testing.T) {
	cases := []struct {
		dest string
		open bool
	}{
		{"https://example.com/x", true},
		{"mailto:a@b.c", true},
		{"javascript:alert(1)", false},
		{"docs/a.md", false},
		{"file:///etc/passwd", false},
	}
	for _, c := range cases {
		tt := show(t, "Go to [the place]("+c.dest+") now.\n", nil, testW, 300, false)
		if err := tt.Click("the place"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		got := tt.OpenedURLs()
		if c.open && !slices.Equal(got, []string{c.dest}) || !c.open && len(got) != 0 {
			t.Errorf("%q：开了 %q", c.dest, got)
		}
	}
}

// filler 是 n 段占地方的字，把后面的东西挤到视口外面。
func filler(n int) string {
	var b strings.Builder
	for i := range n {
		b.WriteString("Filler paragraph number ")
		b.WriteString(strconv.Itoa(i))
		b.WriteString(".\n\n")
	}
	return b.String()
}

// #锚点 的链接按 GitHub 的 slug（小写、空格变 -、去掉标点）找标题，点了把它滚进视口；找不到的不滚。
func TestAnchorLinkScrolls(t *testing.T) {
	const h = 300
	cases := []struct {
		anchor string
		scroll bool
	}{
		{"#target-heading", true},
		{"#Target-Heading", true}, // 地址里的大小写不论
		{"#target-heading-v2", false},
		{"#nowhere", false},
	}
	for _, c := range cases {
		// 链接前后有字：单独一个链接的段落 Find 给的是整段的框，点中间点不到链接
		src := "Go [jump](" + c.anchor + ") now.\n\n" + filler(30) + "## Target, Heading!\n\nbody\n"
		tt := show(t, src, nil, testW, h, false)
		before := find(t, tt, "Target, Heading!")
		if before.Y < h {
			t.Fatalf("标题一开始就在视口里：y=%v", before.Y)
		}
		if err := tt.Click("jump"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()
		after := find(t, tt, "Target, Heading!")
		in := after.Y >= 0 && after.Y+after.H <= h
		if in != c.scroll {
			t.Errorf("%s：点了以后标题 y=%v（原来 %v），要滚进视口 = %v", c.anchor, after.Y, before.Y, c.scroll)
		}
		if u := tt.OpenedURLs(); len(u) != 0 {
			t.Errorf("%s：#锚点 不该开地址，开了 %q", c.anchor, u)
		}
	}
}

// 脚注按定义的先后编号（不按引用的先后、不按标签），引用画成 [n]，文末一行一个 "n."；点 [n] 滚到那条脚注。
func TestFootnotes(t *testing.T) {
	const h = 300
	src := "First[^zeta] then[^alpha].\n\n" + filler(30) +
		"[^alpha]: Alpha note.\n\n[^zeta]: Zeta note.\n"
	tt := show(t, src, nil, testW, h, false)
	for _, s := range []string{"First[2] then[1].", "1.", "2.", "Alpha note.", "Zeta note."} {
		find(t, tt, s)
	}
	alpha, zeta := find(t, tt, "Alpha note."), find(t, tt, "Zeta note.")
	if alpha.Y >= zeta.Y {
		t.Errorf("脚注的先后：Alpha y=%v，Zeta y=%v", alpha.Y, zeta.Y)
	}
	one, two := find(t, tt, "1."), find(t, tt, "2.")
	if abs(one.Y-alpha.Y) > alpha.H || abs(two.Y-zeta.Y) > zeta.H {
		t.Errorf("编号和脚注没对上：1. y=%v Alpha y=%v；2. y=%v Zeta y=%v", one.Y, alpha.Y, two.Y, zeta.Y)
	}
	if zeta.Y < h {
		t.Fatalf("脚注一开始就在视口里：y=%v", zeta.Y)
	}

	// 点 [2]（引用在段落里，按字宽找到它的位置）
	p := find(t, tt, "First[2] then[1].")
	x0, x1 := ink(tt, p)
	tt.ClickAt(pt(x0+(x1-x0)*0.33, p.Y+p.H/2))
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	zeta = find(t, tt, "Zeta note.")
	if zeta.Y < 0 || zeta.Y+zeta.H > h {
		t.Errorf("点了 [2] 以后 Zeta 脚注 y=%v，不在视口里", zeta.Y)
	}
}
