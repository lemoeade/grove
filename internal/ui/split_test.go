package ui

import (
	"slices"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

func groupTitles(a *app.App) [][]string {
	var out [][]string
	for _, g := range a.Ed().Groups() {
		ds, _ := a.Ed().GroupDocs(g)
		out = append(out, titles(ds))
	}
	return out
}

// 拖标签分屏：拖着到内容区右边缘，右半边铺一层强调色，松开分成左右两组；再拖回左边那组中间，右边那组收起。
// ⌘\ 把当前标签搬到右边新的一组、键盘跟过去（打字进的是它）；点左边那组的编辑器键盘回左边；
// 一个标签的组 ⌥⌘\ 只给提示；⌥⌘\ 往下分；关掉组里最后一个标签，那组收起、键盘到兄弟那组。
func TestEditorSplit(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	readme := a.Ed().OpenFile(r, "README.md", true)
	at := a.Ed().OpenFile(r, "a.txt", true)
	wait("读好", func() bool { return uitest.Buf(readme) != nil && uitest.Buf(at) != nil })
	tt.Frame()

	// 拖着时预览铺在右半边，松开才分
	f, _ := tt.Find("标签 a.txt")
	g, ok := tt.Find("编辑 a.txt")
	if !ok {
		t.Fatalf("找不到 a.txt 的编辑器；texts=%q", tt.Texts())
	}
	x0, y0 := f.X+f.W/2, f.Y+f.H/2
	x1, y1 := g.X+g.W*0.95, g.Y+g.H/2
	before := tt.Image().RGBAAt(int(x1), int(y1))
	tt.Press(x0, y0)
	for k := 1; k <= 4; k++ {
		s := float32(k) / 4
		tt.Move(x0+(x1-x0)*s, y0+(y1-y0)*s)
	}
	tt.Frame()
	if got := tt.Image().RGBAAt(int(x1), int(y1)); got == before || a.Ed().Split() {
		t.Fatalf("拖着时：右半边 %v（拖之前 %v），分屏 %v", got, before, a.Ed().Split())
	}
	tt.Release(x1, y1)
	tt.Frame()
	if got := groupTitles(a); len(got) != 2 || !slices.Equal(got[0], []string{"README.md"}) || !slices.Equal(got[1], []string{"a.txt"}) {
		t.Fatalf("拖到右边缘：%q", got)
	}
	left, ok1 := tt.Find("编辑 README.md")
	right, ok2 := tt.Find("编辑 a.txt")
	if !ok1 || !ok2 || left.X+left.W > right.X || a.Ed().CurrentDoc() != at {
		t.Fatalf("左右两个编辑器：%v %v，当前 %v", left, right, uitest.Title(a.Ed().CurrentDoc()))
	}
	accessCheck(t, tt, "左右两组")

	// 拖回左边那组中间：一组
	dragTo(t, tt, "标签 a.txt", "编辑 README.md", 0.5)
	if a.Ed().Split() || !slices.Equal(titles(uitest.Docs(a)), []string{"README.md", "a.txt"}) || a.Ed().CurrentDoc() != at {
		t.Fatalf("拖回中间：%q", groupTitles(a))
	}

	// ⌘\：a.txt 到右边，打字进的是它
	tt.Key(wui.Cmd, wui.KeyBackslash)
	tt.Frame()
	tt.Frame()
	if got := groupTitles(a); len(got) != 2 || !slices.Equal(got[1], []string{"a.txt"}) {
		t.Fatalf("⌘\\：%q", got)
	}
	tt.Type("Z")
	tt.Frame()
	if !at.Modified() || readme.Modified() {
		t.Fatalf("⌘\\ 后打字：a.txt 改了 %v，README 改了 %v", at.Modified(), readme.Modified())
	}
	tt.Key(wui.Cmd, wui.KeyZ)
	tt.Frame()
	// 点左边的编辑器：键盘回左边
	mustClick(t, tt, "编辑 README.md")
	tt.Type("Q")
	tt.Frame()
	if a.Ed().CurrentDoc() != readme || !readme.Modified() || at.Modified() {
		t.Fatalf("点左边以后打字：当前 %v，README 改了 %v，a.txt 改了 %v", uitest.Title(a.Ed().CurrentDoc()), readme.Modified(), at.Modified())
	}
	tt.Key(wui.Cmd, wui.KeyZ)
	tt.Frame()

	// 一个标签分不出来；开 u.txt 再 ⌥⌘\：左边上下两组
	tt.Key(wui.Cmd|wui.Alt, wui.KeyBackslash)
	tt.Frame()
	mustText(t, tt, "这一组只有一个标签，分不出新的一组")
	u := a.Ed().OpenFile(r, "u.txt", true)
	wait("u.txt 读好", func() bool { return uitest.Buf(u) != nil })
	tt.Key(wui.Cmd|wui.Alt, wui.KeyBackslash)
	tt.Frame()
	tt.Frame()
	if got := groupTitles(a); len(got) != 3 || !slices.Equal(got[1], []string{"u.txt"}) || uitest.EdGroup(uitest.EdA(uitest.EdRoot(a))) != nil || uitest.EdRow(uitest.EdA(uitest.EdRoot(a))) {
		t.Fatalf("⌥⌘\\：%q", got)
	}
	top, _ := tt.Find("编辑 README.md")
	bottom, _ := tt.Find("编辑 u.txt")
	if top.Y+top.H > bottom.Y || a.Ed().CurrentDoc() != u {
		t.Fatalf("上下两个编辑器：%v %v", top, bottom)
	}
	accessCheck(t, tt, "三组")

	// ⌘W 关掉 u.txt：那组收起，键盘到 README 那组
	tt.Key(wui.Cmd, wui.KeyW)
	tt.Frame()
	tt.Frame()
	if got := groupTitles(a); len(got) != 2 || !slices.Equal(got[0], []string{"README.md"}) || a.Ed().CurrentDoc() != readme {
		t.Fatalf("关了 u.txt：%q，当前 %v", got, a.Ed().CurrentDoc())
	}
}
