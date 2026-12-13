package ui

import (
	"slices"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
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
// ⌘\ 把当前标签搬到右边新的一组、键盘跟过去；点左边那组的编辑器键盘回左边（打字进的是哪个见 TestEditorSplitTyping）；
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
	if !tt.Focused("编辑 a.txt") {
		t.Fatal("⌘\\ 后键盘不在 a.txt 上")
	}
	// 点左边的编辑器：键盘回左边
	mustClick(t, tt, "编辑 README.md")
	if a.Ed().CurrentDoc() != readme || !tt.Focused("编辑 README.md") {
		t.Fatalf("点左边以后：当前 %v，键盘在 README 上 %v", uitest.Title(a.Ed().CurrentDoc()), tt.Focused("编辑 README.md"))
	}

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

// 同一个 SVG 左右两组各开一份（镜像标签），都看预览：改了两边都标没保存，各缩放各的；拖分隔条，左边那组变宽；切走再切回来，倍数和滚到的地方还在；绑定都登记了。
func TestSplitSameDoc(t *testing.T) {
	r := testutil.NewRepo(t, "one")
	r.Write("pic.svg", `<svg xmlns="http://www.w3.org/2000/svg" width="1600" height="1200"><rect width="1600" height="1200" fill="#c00"/></svg>`+"\n")
	r.Write("a.txt", "a\n")
	r.Commit("base")
	a, tt, wait := newUI(t, testutil.Workspace(t, r.Root), "")
	uitest.SetBottomBar(a, false)
	repo := a.RepoFor(r.Root)
	open := func(rel string) *docs.Doc {
		t.Helper()
		d := a.Ed().OpenFile(repo, rel, true)
		wait("读文件 "+rel, func() bool { return !uitest.Loading(d) })
		tt.Frame()
		tt.Frame()
		return d
	}
	open("a.txt")
	left := open("pic.svg")
	a.Exec("view.markdownPreview")
	tt.Frame()
	a.Exec("view.openInOtherGroup")
	wait("右边那份读好", func() bool { d := a.Ed().CurrentDoc(); return d != left && !uitest.Loading(d) })
	for range 3 {
		tt.Frame()
	}
	right := a.Ed().CurrentDoc()
	if !uitest.Previewing(right) {
		a.Exec("view.markdownPreview")
		tt.Frame()
	}
	right.Insert("<!-- x -->\n")
	tt.Frame()
	n := 0
	for _, s := range tt.Texts() {
		if s == i18n.T("有没保存的改动") {
			n++
		}
	}
	if n != 2 {
		t.Errorf("两边的标签都该标没保存，标了 %d 个", n)
	}
	if g := groupTitles(a); len(g) != 2 || right == left {
		t.Fatalf("该有两组、各一份：%q", g)
	}
	tt.Key(0, wui.KeyEqual) // 键盘在右边那张上
	tt.Frame()
	lv, rv := &viewOf(left).img, &viewOf(right).img
	if rv.zoom.Get() == 0 || lv.zoom.Get() != 0 {
		t.Fatalf("只该放大右边那张：左 %v 右 %v", lv.zoom.Get(), rv.zoom.Get())
	}

	bar, ok := tt.Find("拖动调整分屏大小")
	if !ok {
		t.Fatal("没有分隔条")
	}
	tt.Press(bar.X+bar.W/2, bar.Y+100)
	tt.Frame()
	tt.Move(bar.X+bar.W/2+120, bar.Y+100)
	tt.Frame()
	tt.Release(bar.X+bar.W/2+120, bar.Y+100)
	tt.Frame()
	if b, _ := tt.Find("拖动调整分屏大小"); b.X < bar.X+100 {
		t.Fatalf("分隔条该往右挪 120：%v → %v", bar.X, b.X)
	}

	tt.Key(0, wui.KeyEqual)
	tt.Key(0, wui.KeyEqual)
	tt.Frame()
	b, _ := tt.Find("拖动调整分屏大小")
	tt.Scroll(b.X+150, b.Y+300, 0, 80)
	tt.Frame()
	tt.Frame()
	sc := rv.scroll[0]
	zoom, x, y := rv.zoom.Get(), sc.X(), sc.Y()
	if y == 0 {
		t.Fatal("没滚动")
	}
	open("a.txt")
	g := a.Ed().GroupOf(right)
	ds, _ := a.Ed().GroupDocs(g)
	a.Ed().SelectIn(g, slices.Index(ds, right))
	for range 3 {
		tt.Frame()
	}
	if rv.zoom.Get() != zoom || sc.X() != x || sc.Y() != y {
		t.Errorf("切回来倍数 %v → %v、滚动 %v,%v → %v,%v", zoom, rv.zoom.Get(), x, y, sc.X(), sc.Y())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("有没登记的绑定：%v", u)
	}
}

// 分屏以后打字进的是有键盘的那一组：⌘\ 分出去的那个，点左边那组以后是左边的。
func TestEditorSplitTyping(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	readme := a.Ed().OpenFile(r, "README.md", true)
	at := a.Ed().OpenFile(r, "a.txt", true)
	wait("读好", func() bool { return uitest.Buf(readme) != nil && uitest.Buf(at) != nil })
	tt.Frame()
	tt.Key(wui.Cmd, wui.KeyBackslash)
	tt.Frame()
	tt.Frame()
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
}
