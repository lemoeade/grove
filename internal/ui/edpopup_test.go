package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// openCompl 在光标处开一个有 items 的补全列表，画好。
func openCompl(tt *uitest.Tester, d *docs.Doc, items []text.Completion) {
	uitest.SetCompletions(d, &docs.Completions{Start: uitest.Cursor(d), Items: items})
	for range 3 {
		tt.Frame()
	}
}

// cardRect 是编辑器上叫 label 的那张卡在窗口里的框。
func cardRect(t *testing.T, tt *uitest.Tester, label string) wui.Rect {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("没有 %q；texts=%q", label, tt.Texts())
	}
	return r
}

func manyItems(n int) []text.Completion {
	out := make([]text.Completion, n)
	for i := range out {
		out[i] = text.Completion{Label: fmt.Sprintf("item%02d", i)}
	}
	return out
}

// complShown 是列表里整行露着的那些。
func complShown(tt *uitest.Tester, card wui.Rect) []string {
	var out []string
	for _, n := range tt.AccessAll() {
		if strings.HasPrefix(n.Name, "item") && n.Bounds.H > 10 && n.Bounds.Y >= card.Y && n.Bounds.Y+n.Bounds.H <= card.Y+card.H && !slices.Contains(out, n.Name) { // 露一条边的不算
			out = append(out, n.Name)
		}
	}
	slices.Sort(out)
	return out
}

// 补全列表怎么走：↓ 过了最后一行列表才滚，往回按 ↑ 先在露着的行里走，到顶了才滚；滚轮只滚列表；PageUp、PageDown 翻一页，到头停住。
func TestGedCompletionWalk(t *testing.T) {
	_, tt, d, _, _ := openGedFile(t)
	openCompl(tt, d, manyItems(40))
	card := func() wui.Rect { return cardRect(t, tt, "补全列表") }
	page := int((card().H - complEdge) / (edViewOf(d).ed.RowHeight() + 2))
	if page < 5 || page > edCompletionRows {
		t.Fatalf("露着 %d 行", page)
	}
	name := func(i int) string { return fmt.Sprintf("item%02d", i) }
	press := func(k wui.Key, n int) {
		for range n {
			tt.Key(0, k)
			tt.Frame()
		}
		tt.Frame()
	}
	at := func(what string, first, sel int) {
		t.Helper()
		got := complShown(tt, card())
		if len(got) != page || got[0] != name(first) {
			t.Errorf("%s：露着 %q，应从 %s 起 %d 行", what, got, name(first), page)
		}
		if s := uitest.ComplSel(d); s != sel {
			t.Errorf("%s：选中第 %d 项，应为 %d", what, s, sel)
		}
	}
	at("刚打开", 0, 0)
	press(wui.KeyDown, page+2)
	at("往下过了最后一行", 3, page+2)
	press(wui.KeyUp, page-1)
	at("往回走到露着的第一行", 3, 3)
	press(wui.KeyUp, 1)
	at("再往上列表才滚", 2, 2)
	press(wui.KeyPageDown, 1)
	at("翻下一页", 3, 2+page)
	press(wui.KeyPageDown, 10)
	at("翻到底停住", 40-page, 39)
	press(wui.KeyPageUp, 10)
	at("翻回顶停住", 0, 0)
	press(wui.KeyUp, 1)
	at("↑ 绕到最后", 40-page, 39)
	press(wui.KeyDown, 1)
	at("↓ 绕回第一项", 0, 0)

	c := card()
	tt.Wheel(c.X+40, c.Y+c.H/2, 0, 120)
	for range 3 {
		tt.Frame()
	}
	if got := complShown(tt, card()); len(got) == 0 || got[0] == name(0) {
		t.Errorf("滚轮没滚列表：%q", got)
	}
	if s := uitest.ComplSel(d); s != 0 {
		t.Errorf("滚轮挪了选中：%d", s)
	}
}

// 按打的字排：大小写也对得上的最前，再是开头对得上、里面某个词的开头对得上、只是字按顺序出现的。垫在服务器后面的词不越过服务器的。
func TestComplFilterTiers(t *testing.T) {
	names := func(items []text.Completion) (out []string) {
		for _, it := range items {
			out = append(out, it.Label)
		}
		return out
	}
	items := func(labels ...string) (out []text.Completion) {
		for _, l := range labels {
			out = append(out, text.Completion{Label: l})
		}
		return out
	}
	for _, c := range []struct {
		typed string
		extra int
		in    []string
		want  []string
	}{
		{"get", 0, []string{"widget", "forget_me", "doGet", "GetAll", "get_one", "greet", "getTwo", "set"},
			[]string{"get_one", "getTwo", "GetAll", "doGet", "widget", "forget_me", "greet"}},
		{"Get", 0, []string{"getOne", "GetAll", "doGet"}, []string{"GetAll", "getOne", "doGet"}},
		{"pr", 1, []string{"Printf", "Println", "print"}, []string{"Printf", "Println", "print"}},
		{"ser", 0, []string{"observer", "HTTPServer", "http_server", "Serve"}, []string{"Serve", "HTTPServer", "http_server", "observer"}},
		{"", 0, []string{"b", "a"}, []string{"b", "a"}},
	} {
		if got := names(complFilter(items(c.in...), c.typed, c.extra)); !slices.Equal(got, c.want) {
			t.Errorf("打 %q：%q，应为 %q", c.typed, got, c.want)
		}
	}
	if got := complHits("widgetGet", "get"); !slices.Equal(got, []int{6, 7, 8}) {
		t.Errorf("加粗的应是词开头的那处：%v", got)
	}
}

// 又打了字回到第一项；只是候选换了一批（服务器回来了），用户挪到的那项还选着。
func TestGedCompletionKeepsPick(t *testing.T) {
	_, tt, d, _, _ := openGedFile(t)
	openCompl(tt, d, manyItems(6))
	uitest.SetComplSel(d, 2)
	tt.Frame()
	more := append([]text.Completion{{Label: "fresh"}}, manyItems(6)...)
	openCompl(tt, d, more)
	if got := uitest.ComplSel(d); got != 3 {
		t.Errorf("候选换了一批：选中第 %d 项，应还是 item02（3）", got)
	}
	tt.Type("i")
	tt.Frame()
	if got := uitest.ComplSel(d); got > 0 {
		t.Errorf("又打了字：选中第 %d 项，应回到第一项", got)
	}
}

// 名字和类型抢地方时先截类型：窄列表里很长的名字比以前的 220 宽。
func TestGedCompletionLongName(t *testing.T) {
	_, tt, d, _, _ := openGedFile(t)
	long := "NewClientWithDefaultTransportAndRetryPolicy"
	openCompl(tt, d, []text.Completion{{Label: long, Detail: "func(ctx context.Context, options ...Option) (*Client, error)"}, {Label: "short", Detail: "int"}})
	card := cardRect(t, tt, "补全列表")
	var name wui.Rect
	for _, n := range tt.AccessAll() {
		if n.Name == long && n.Bounds.H < edViewOf(d).ed.RowHeight() {
			name = n.Bounds
		}
	}
	if name.W < card.W*0.7 {
		t.Errorf("长名字只有 %v 宽，列表 %v", name, card)
	}
}

// 悬停提示放在哪：上下哪边空得多放哪边，最高半个编辑器，靠右时按卡片真正的宽度往左挪；声明、位置那一行一直看得见。
func TestGedHoverRoom(t *testing.T) {
	_, tt, d, _, _ := openGedFile(t)
	ed := edViewOf(d).ed.Bounds()
	show := func(line int, doc string) wui.Rect {
		t.Helper()
		off := uitest.Buf(d).Offset(text.Pos{Line: line})
		h := &langclient.Hover{Start: off, End: off + 1, Code: "func Example() error", Doc: langclient.DocText{Text: doc}, Loc: "demo.go:3"}
		uitest.ShowHover(d, h)
		for range 3 {
			tt.Frame()
		}
		return cardRect(t, tt, "悬停提示")
	}
	long := strings.TrimSpace(strings.Repeat("一行很长的说明，写到放不下为止。\n", 80))
	r := show(1, long)
	if r.H > ed.H/2+1 || r.H < ed.H/2-2 {
		t.Errorf("长说明的卡高 %v，应是编辑器 %v 的一半", r.H, ed.H)
	}
	if line := caretLine(d, 1); r.Y < line.Y+line.H {
		t.Errorf("靠上的名字：卡片 %v 应在那一行 %v 下面", r, line)
	}
	for _, s := range []string{"func Example() error", "demo.go:3"} {
		if b, ok := tt.Find(s); !ok || b.Y < r.Y || b.Y+b.H > r.Y+r.H {
			t.Errorf("%q 应一直在卡里：%v / %v", s, b, r)
		}
	}
	code, _ := tt.Find("func Example() error")
	tt.Wheel(r.X+40, r.Y+r.H/2, 0, 200)
	for range 3 {
		tt.Frame()
	}
	if after, ok := tt.Find("func Example() error"); !ok || after != code {
		t.Errorf("滚说明时声明跟着走了：%v → %v", code, after)
	}
	if short := show(1, "一句话"); short.H > 100 || short.W > 300 {
		t.Errorf("短说明的卡应贴着字：%v", short)
	}
}

// caretLine 是 d 第 line 行第一个字在窗口里的框。
func caretLine(d *docs.Doc, line int) wui.Rect {
	box, _ := edViewOf(d).ed.CharBox(line, 0)
	b := edViewOf(d).ed.Bounds()
	return wui.Rect{X: b.X + box.X, Y: b.Y + box.Y, W: box.W, H: box.H}
}

// hoverRect：名字在下半边时卡片放上面；靠右边时右边留 8，按卡片真正的宽度算；卡里的字对着名字。
func TestHoverRect(t *testing.T) {
	area := wui.Rect{W: 800, H: 600}
	for _, c := range []struct {
		name string
		w, h float32
		at   wui.Rect
		want wui.Rect
	}{
		{"上半边放下面", 200, 80, wui.Rect{X: 100, Y: 100, H: 20}, wui.Rect{X: 87, Y: 122, W: 200, H: 80}},
		{"下半边放上面", 200, 80, wui.Rect{X: 100, Y: 500, H: 20}, wui.Rect{X: 87, Y: 418, W: 200, H: 80}},
		{"最高半个编辑器", 200, 900, wui.Rect{X: 100, Y: 100, H: 20}, wui.Rect{X: 87, Y: 122, W: 200, H: 300}},
		{"窄卡靠右不挪", 200, 80, wui.Rect{X: 590, Y: 100, H: 20}, wui.Rect{X: 577, Y: 122, W: 200, H: 80}},
		{"出了右边往左挪", 200, 80, wui.Rect{X: 700, Y: 100, H: 20}, wui.Rect{X: 592, Y: 122, W: 200, H: 80}},
	} {
		if got := hoverRect(c.w, c.h, c.at, area); got != c.want {
			t.Errorf("%s：%v，应为 %v", c.name, got, c.want)
		}
	}
}

// 悬停说明里的 Markdown 排好了画：记号不露出来，标题、列表、代码各是各的；链接能点，照预览那样打开；点定义在哪过去。
func TestHoverMarkdown(t *testing.T) {
	a, tt, d, _, _ := openGedFile(t)
	var opened []string
	uitest.OnOpenURL(a, func(u string) error { opened = append(opened, u); return nil })
	off := uitest.Buf(d).Offset(text.Pos{Line: 1})
	doc := "Uses `ctx` and **stops**.\n\n## Notes\n\n- one\n- two\n\n```go\nfunc example() {}\n```\n\nSee [the docs](https://example.com/docs)."
	uitest.ShowHover(d, &langclient.Hover{Start: off, End: off + 1, Code: "func Example() error", Doc: langclient.DocText{Text: doc, Markdown: true}})
	for range 3 {
		tt.Frame()
	}
	for _, s := range []string{"Uses ctx and stops.", "Notes", "one", "func example() {}", "See the docs."} {
		if !tt.HasText(s) {
			t.Errorf("没有 %q：%q", s, tt.Texts())
		}
	}
	for _, s := range []string{"```", "**", "## ", "](https"} {
		if tt.HasText(s) {
			t.Errorf("露出了 Markdown 的记号 %q：%q", s, tt.Texts())
		}
	}
	link, ok := tt.Find("the docs")
	if !ok {
		t.Fatalf("没有链接：%q", tt.Texts())
	}
	tt.ClickAt(link.X+link.W/2, link.Y+link.H/2)
	tt.Frame()
	if len(opened) != 1 || opened[0] != "https://example.com/docs" {
		t.Errorf("点链接打开了 %q", opened)
	}
}
