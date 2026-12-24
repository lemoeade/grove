package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// 五块落点：离哪条边不到 1/4 就是那边，两边都近取更近的，中间是搬进这组，外面不算；预览盖的是新组会占的那一半。
func TestDropSide(t *testing.T) {
	for _, c := range []struct {
		x, y float32
		want Side
	}{
		{200, 150, SideCenter}, {101, 150, SideCenter}, {99, 150, SideLeft}, {350, 150, SideRight},
		{200, 10, SideTop}, {200, 290, SideBottom}, {10, 20, SideLeft}, {20, 10, SideTop},
		{390, 295, SideBottom}, {-1, 150, SideNone}, {200, 301, SideNone},
	} {
		if got := DropSide(c.x, c.y, 400, 300); got != c.want {
			t.Errorf("(%v, %v) 落在 %v，要 %v", c.x, c.y, got, c.want)
		}
	}
	if DropSide(1, 1, 0, 0) != SideNone {
		t.Error("没排过的组不该有落点")
	}
	for s, want := range map[Side][4]float32{
		SideCenter: {0, 0, 400, 300}, SideLeft: {0, 0, 200, 300}, SideRight: {200, 0, 200, 300},
		SideTop: {0, 0, 400, 150}, SideBottom: {0, 150, 400, 150},
	} {
		if x, y, w, h := DropRect(s, 400, 300); [4]float32{x, y, w, h} != want {
			t.Errorf("%v 的预览 %v，要 %v", s, [4]float32{x, y, w, h}, want)
		}
	}
}

func groupTitles(a *App) [][]string {
	var out [][]string
	for _, g := range a.Ed().Groups() {
		ds, _ := a.Ed().GroupDocs(g)
		var ts []string
		for _, d := range ds {
			ts = append(ts, d.Title)
		}
		out = append(out, ts)
	}
	return out
}

// 分屏的模型：⌘\ 把当前标签搬到右边新的一组、键盘跟过去；拖到中间换组、拖到边上再分（可以嵌套）；
// 关组里最后一个标签组就收起，兄弟占满、键盘到兄弟；只有一个标签、太小时不分；合并按组的顺序接起来；
// ‹ › 和打开已经开着的文件都跳到它所在的组。
func TestEditorGroups(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]
	readme := a.Ed().OpenFile(r, "README.md", true)
	at := a.Ed().OpenFile(r, "a.txt", true)
	wait("读完", func() bool { return !readme.Loading && !at.Loading })

	if a.Ed().Split() || len(a.Ed().Groups()) != 1 || !slices.Equal(a.Ed().AllDocs(), a.Ws.Editor.Docs) {
		t.Fatal("一开始只有一组")
	}
	// ⌘\：a.txt 搬到右边
	first := a.Ws.Editor.Grp
	a.Ed().SplitEditor(true)
	if got := groupTitles(a); !slices.Equal(got[0], []string{"README.md"}) || !slices.Equal(got[1], []string{"a.txt"}) || len(got) != 2 {
		t.Fatalf("⌘\\ 之后：%q", got)
	}
	if !a.Ws.Editor.Ed.Row || a.Ws.Editor.Ed.Ratio != 0.5 || a.Ws.Editor.Grp == first || a.Ed().CurrentDoc() != at || !a.Win().WantsFocus(FocusEditor) {
		t.Fatalf("右边的新组：row=%v ratio=%v 当前 %v", a.Ws.Editor.Ed.Row, a.Ws.Editor.Ed.Ratio, a.Ed().CurrentDoc().Title)
	}
	// 只有一个标签：分不出来
	a.Ed().SplitEditor(false)
	if len(a.Ed().Groups()) != 2 || a.Ws.saying.Text != "这一组只有一个标签，分不出新的一组" {
		t.Fatalf("一个标签也分了：%q %q", groupTitles(a), a.Ws.saying.Text)
	}

	// 在左边那组开 u.txt（键盘先回左边），⌥⌘\ 搬到它下面：左边上下两组 + 右边一组
	a.Ed().FocusGroup(first)
	if a.Ed().CurrentDoc() != readme {
		t.Fatalf("回到左边：当前 %v", a.Ed().CurrentDoc().Title)
	}
	u := a.Ed().OpenFile(r, "u.txt", true)
	a.Ws.Editor.Grp.H = 2*MinGroupH - 1
	a.Ed().SplitEditor(false)
	if a.Ws.saying.Text != "这一组太小，分不开了" || len(a.Ed().Groups()) != 2 {
		t.Fatalf("太小也分了：%q", groupTitles(a))
	}
	a.Ws.Editor.Grp.H = 600
	a.Ed().SplitEditor(false)
	if got := groupTitles(a); len(got) != 3 || !slices.Equal(got[0], []string{"README.md"}) || !slices.Equal(got[1], []string{"u.txt"}) ||
		!slices.Equal(got[2], []string{"a.txt"}) || a.Ws.Editor.Ed.A.Row || a.Ws.Editor.Ed.A.Leaf != nil {
		t.Fatalf("嵌套分屏：%q", got)
	}
	if !slices.Equal(titlesOf(a.Ed().AllDocs()), []string{"README.md", "u.txt", "a.txt"}) {
		t.Fatalf("所有标签：%q", titlesOf(a.Ed().AllDocs()))
	}

	// 打开已经在右边的 a.txt：键盘跳过去；‹ 回到 u.txt 那组
	a.Ed().OpenFile(r, "a.txt", true)
	right := a.Ws.Editor.Grp
	if a.Ed().CurrentDoc() != at || slices.Contains(a.Ed().Groups()[:2], right) {
		t.Fatalf("打开开着的文件：当前 %v", a.Ed().CurrentDoc().Title)
	}
	a.Ed().Back()
	if a.Ed().CurrentDoc() != u {
		t.Fatalf("‹ 之后当前 %v", a.Ed().CurrentDoc().Title)
	}

	// 拖 README 到右边那组中间：左上那组空了收起，u.txt 那组占满左边
	if a.Ed().CanDrop(readme, a.Ed().GroupOf(readme), SideCenter) || !a.Ed().CanDrop(readme, right, SideCenter) {
		t.Fatal("拖回自己那组中间不该动，拖到别的组中间要动")
	}
	if a.Ed().CanDrop(u, a.Ed().GroupOf(u), SideLeft) {
		t.Fatal("自己那组只有它一个时不该能分")
	}
	a.Ed().DropDoc(readme, right, SideCenter)
	if got := groupTitles(a); len(got) != 2 || !slices.Equal(got[0], []string{"u.txt"}) || !slices.Equal(got[1], []string{"a.txt", "README.md"}) {
		t.Fatalf("拖到中间：%q", got)
	}
	if a.Ws.Editor.Grp != right || a.Ed().CurrentDoc() != readme || !a.Ws.Editor.Ed.Row {
		t.Fatalf("键盘跟着标签：当前 %v", a.Ed().CurrentDoc().Title)
	}
	// 拖 a.txt 到左边那组的上边：左边又上下分开，a.txt 在上
	left := a.Ed().GroupOf(u)
	a.Ed().DropDoc(at, left, SideTop)
	if got := groupTitles(a); len(got) != 3 || !slices.Equal(got[0], []string{"a.txt"}) || !slices.Equal(got[1], []string{"u.txt"}) ||
		!slices.Equal(got[2], []string{"README.md"}) {
		t.Fatalf("拖到上边：%q", got)
	}
	// 拖到别的组的标签上：插在它前面
	a.Ed().DropOnTab(readme, u)
	if got := groupTitles(a); len(got) != 2 || !slices.Equal(got[1], []string{"README.md", "u.txt"}) {
		t.Fatalf("拖到标签上：%q", got)
	}

	// 关组里最后一个标签：组收起，兄弟占满，键盘到兄弟
	a.Ed().FocusGroup(a.Ed().GroupOf(at))
	a.Ed().RemoveDoc(at)
	if a.Ed().Split() || a.Ed().CurrentDoc() == nil || !slices.Equal(titlesOf(a.Ws.Editor.Docs), []string{"README.md", "u.txt"}) {
		t.Fatalf("关了最后一个：%q，当前 %v", groupTitles(a), a.Ed().CurrentDoc())
	}

	// 再分开，关掉别的组里的标签（不是有键盘的那组）：那组收起，键盘不动
	a.Ed().SelectDoc(0)
	a.Ed().SplitEditor(true)
	cur := a.Ed().CurrentDoc()
	other := a.Ed().Groups()[0]
	ds, _ := a.Ed().GroupDocs(other)
	a.Ed().RemoveDoc(ds[0])
	if a.Ed().Split() || a.Ed().CurrentDoc() != cur {
		t.Fatalf("关别的组的最后一个：%q，当前 %v", groupTitles(a), a.Ed().CurrentDoc())
	}

	// 合并：按组的顺序接起来，当前标签不变
	a.Ed().OpenFile(r, "a.txt", true)
	a.Ed().SplitEditor(true)
	a.Ed().SplitEditor(true) // 新组只有一个标签了：不动
	a.Ed().FocusGroup(a.Ed().Groups()[0])
	cur = a.Ed().CurrentDoc()
	a.Ed().MergeGroups()
	if a.Ed().Split() || !slices.Equal(titlesOf(a.Ws.Editor.Docs), []string{"README.md", "a.txt"}) || a.Ed().CurrentDoc() != cur {
		t.Fatalf("合并：%q，当前 %v", titlesOf(a.Ws.Editor.Docs), a.Ed().CurrentDoc().Title)
	}
	_ = root
}

func titlesOf(ds []*docs.Doc) []string {
	var out []string
	for _, d := range ds {
		out = append(out, d.Title)
	}
	return out
}

// 分屏随会话存进 state.json（Tabs 按组的顺序排，叶子记自己的标签在 Tabs 里的下标、当前第几个、键盘在哪组）、重开放回去；
// 没有 Layout 的老会话照旧一组；记的标签磁盘上没了，那组就不要了。只有一组时不写 layout。
func TestEditorLayoutRoundTrip(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	state := t.TempDir()
	a, wait := newTestAppIn(t, ws, state)
	r := a.Ws.Repos[0]
	a.Ed().OpenFile(r, "README.md", true)
	at := a.Ed().OpenFile(r, "a.txt", true)
	u := a.Ed().OpenFile(r, "u.txt", true)
	wait("读完", func() bool { return !at.Loading && !u.Loading })
	a.Ed().SplitEditor(true) // 右边 u.txt
	diff := a.Ed().OpenDiff(r, git.Change{Kind: git.Unstaged, Path: "a.txt"}, true)
	a.Ed().DropDoc(at, a.Ws.Editor.Grp, SideBottom) // 右边上下：u.txt + Diff / a.txt
	a.Ws.Editor.Ed.Ratio = 0.3
	if got := groupTitles(a); len(got) != 3 || !slices.Equal(got[2], []string{"a.txt"}) {
		t.Fatalf("分好的：%q", got)
	}
	a.Ed().FocusGroup(a.Ed().Groups()[1])
	a.Flush()
	a.Close()

	// Diff 标签也记，是右上那组的第二个、当前的
	st, err := loadState(state)
	if err != nil {
		t.Fatal(err)
	}
	s := st.Sessions[ws]
	l := s.Layout
	if l == nil || !l.Row || l.Ratio != 0.3 || l.A == nil || !slices.Equal(l.A.Tabs, []int{0}) || l.B.Row ||
		!slices.Equal(l.B.A.Tabs, []int{1, 2}) || !l.B.A.Focus || l.B.A.Sel != 1 || !slices.Equal(l.B.B.Tabs, []int{3}) ||
		s.Tabs[2].Kind != workspace.TabDiff {
		j, _ := json.Marshal(l)
		t.Fatalf("存的布局：%s，标签 %v", j, s.Tabs)
	}

	b, wait := newTestAppIn(t, ws, state)
	b.Space().restoreTabs()
	t.Cleanup(b.Close)
	wait("重开的读完", func() bool {
		return !slices.ContainsFunc(b.Ed().AllDocs(), func(d *docs.Doc) bool { return d.Loading })
	})
	if got := groupTitles(b); len(got) != 3 || !slices.Equal(got[0], []string{"README.md"}) || !slices.Equal(got[1], []string{"u.txt", diff.Title}) ||
		!slices.Equal(got[2], []string{"a.txt"}) {
		t.Fatalf("重开的组：%q", got)
	}
	if !b.Ws.Editor.Ed.Row || b.Ws.Editor.Ed.Ratio != 0.3 || b.Ws.Editor.Ed.B.Row || b.Ws.Editor.Grp != b.Ed().Groups()[1] || b.Ed().CurrentDoc().Kind != docs.Diff {
		t.Fatalf("重开的树：row=%v ratio=%v 当前 %v", b.Ws.Editor.Ed.Row, b.Ws.Editor.Ed.Ratio, b.Ed().CurrentDoc().Title)
	}

	// u.txt 没了：右上那组不要，右边只剩 a.txt 那组（先关掉 Diff，那组只剩 u.txt）
	b.Ed().RemoveDoc(b.Ed().CurrentDoc())
	b.Flush()
	b.Close()
	testutil.GitOut(t, root, "clean", "-fq", "u.txt")
	c, wait := newTestAppIn(t, ws, state)
	c.Space().restoreTabs()
	t.Cleanup(c.Close)
	wait("读完", func() bool {
		return !slices.ContainsFunc(c.Ed().AllDocs(), func(d *docs.Doc) bool { return d.Loading })
	})
	if got := groupTitles(c); len(got) != 2 || !slices.Equal(got[0], []string{"README.md"}) || !slices.Equal(got[1], []string{"a.txt"}) {
		t.Fatalf("少了一个文件后：%q", got)
	}

	// 合并成一组再存：不写 layout；老会话没有 layout：一组
	c.Ed().MergeGroups()
	c.Flush()
	if st := c.Space().session(); st.Layout != nil {
		t.Fatalf("一组也写了 layout：%+v", st.Layout)
	}
	old := &workspace.Session{Tabs: []workspace.Tab{{Path: at.Abs}}, Active: 0}
	d, _ := newTestApp(t, ws)
	t.Cleanup(d.Close)
	d.Ws.Space.saved = old
	d.Space().restoreTabs()
	if d.Ed().Split() || len(d.Ws.Editor.Docs) != 1 {
		t.Fatalf("老会话：%q", groupTitles(d))
	}
}

// 在侧边打开：没有标签时就是打开；只有一组时向右分出一组、键盘跟过去；键盘在最后一组时接着开进它，不再分；
// 开在别的组的跳过去；开在这组的搬到侧边的组，这组只有它一个就只提示；太小就提示、开在这组；
// 多选都进同一个侧边的组、最后一个当前。
func TestOpenSide(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	for _, n := range []string{"b.txt", "c.txt", "d.txt", "e.txt"} {
		if err := os.WriteFile(filepath.Join(root, n), []byte(n+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]
	t.Cleanup(func() {
		wait("都读完", func() bool {
			return !slices.ContainsFunc(a.Ed().AllDocs(), func(d *docs.Doc) bool { return d.Loading })
		})
	})

	readme := a.Ed().OpenFileSide(r, "README.md")
	if a.Ed().Split() || a.Ed().CurrentDoc() != readme || !readme.Pinned {
		t.Fatalf("没有标签时：%q", groupTitles(a))
	}
	left := a.Ws.Editor.Grp
	at := a.Ed().OpenFileSide(r, "a.txt")
	if got := groupTitles(a); len(got) != 2 || !slices.Equal(got[0], []string{"README.md"}) || !slices.Equal(got[1], []string{"a.txt"}) {
		t.Fatalf("在侧边开 a.txt：%q", got)
	}
	right := a.Ws.Editor.Grp
	if !a.Ws.Editor.Ed.Row || a.Ws.Editor.Ed.A.Leaf != left || a.Ws.Editor.Ed.B.Leaf != right || a.Ed().CurrentDoc() != at || !at.Pinned || !a.Win().WantsFocus(FocusEditor) {
		t.Fatalf("右边的新组：row=%v 当前 %v", a.Ws.Editor.Ed.Row, a.Ed().CurrentDoc().Title)
	}
	// 键盘在右边（最后一组）：进现有的右组
	u := a.Ed().OpenFileSide(r, "u.txt")
	if got := groupTitles(a); len(got) != 2 || !slices.Equal(got[1], []string{"a.txt", "u.txt"}) || a.Ws.Editor.Grp != right || a.Ed().CurrentDoc() != u {
		t.Fatalf("再在侧边开 u.txt：%q", got)
	}

	// 左组两个标签时在侧边开其中一个：搬到右组
	a.Ed().FocusGroup(left)
	b := a.Ed().OpenFile(r, "b.txt", true)
	a.Ed().OpenFileSide(r, "README.md")
	if got := groupTitles(a); len(got) != 2 || !slices.Equal(got[0], []string{"b.txt"}) || !slices.Equal(got[1], []string{"a.txt", "u.txt", "README.md"}) ||
		a.Ws.Editor.Grp != right || a.Ed().CurrentDoc() != readme {
		t.Fatalf("搬到右组：%q", got)
	}
	// 左组只剩它一个：只提示
	a.Ed().FocusGroup(left)
	a.Ws.saying = Saying{}
	a.Ed().OpenFileSide(r, "b.txt")
	if got := groupTitles(a); len(got) != 2 || !slices.Equal(got[0], []string{"b.txt"}) || a.Ws.Editor.Grp != left || a.Ed().CurrentDoc() != b ||
		a.Ws.saying.Text != "这一组只有一个标签，分不出新的一组" {
		t.Fatalf("只有一个标签：%q %q", got, a.Ws.saying.Text)
	}
	// 开在右组的：跳过去选中它
	a.Ed().OpenFileSide(r, "a.txt")
	if got := groupTitles(a); len(got) != 2 || len(got[1]) != 3 || a.Ws.Editor.Grp != right || a.Ed().CurrentDoc() != at {
		t.Fatalf("开在右组的：%q，当前 %v", got, a.Ed().CurrentDoc().Title)
	}

	// 一组、太小：提示，开在这组
	a.Ed().MergeGroups()
	a.Ws.Editor.Grp.W = 2*MinGroupW - 1
	a.Ws.saying = Saying{}
	c := a.Ed().OpenFileSide(r, "c.txt")
	if a.Ed().Split() || a.Ed().CurrentDoc() != c || !c.Pinned || a.Ws.saying.Text != "这一组太小，分不开了" {
		t.Fatalf("太小：%q %q", groupTitles(a), a.Ws.saying.Text)
	}

	// 多选两个：都进新分出的右组，最后一个当前
	a.Ws.Editor.Grp.W = 800
	n := len(a.Ws.Editor.Docs)
	a.Tree().OpenRowsSide([]TreeRow{{Repo: r, Row: files.Row{Path: "d.txt"}}, {Repo: r, Row: files.Row{Path: "docs", Dir: true}}, {Repo: r, Row: files.Row{Path: "e.txt"}}})
	if got := groupTitles(a); len(got) != 2 || len(got[0]) != n || !slices.Equal(got[1], []string{"d.txt", "e.txt"}) ||
		a.Ed().CurrentDoc().Title != "e.txt" || a.Ws.Editor.Grp != a.Ws.Editor.Ed.B.Leaf {
		t.Fatalf("多选在侧边打开：%q，当前 %v", got, a.Ed().CurrentDoc().Title)
	}
}

// 标签的"拆分"子菜单：四个方向都把 d 搬进它那组那一边新分出的一组（左 / 上的新组在前），键盘跟过去，
// 不在键盘那组的标签也行；那组只有它一个、那个方向太小时分不了（菜单里灰）。
func TestSplitDoc(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]
	readme := a.Ed().OpenFile(r, "README.md", true)
	at := a.Ed().OpenFile(r, "a.txt", true)
	wait("读完", func() bool { return !readme.Loading && !at.Loading })

	for _, c := range []struct {
		s          Side
		row, first bool
	}{{SideRight, true, false}, {SideLeft, true, true}, {SideBottom, false, false}, {SideTop, false, true}} {
		old := a.Ws.Editor.Grp
		if !a.Ed().CanSplit(at, c.s) {
			t.Fatalf("%v：不能分", c.s)
		}
		a.Ed().SplitDoc(at, c.s)
		nn := a.Ed().GroupOf(at)
		want := [2]*Group{old, nn}
		if c.first {
			want = [2]*Group{nn, old}
		}
		if a.Ws.Editor.Ed.Leaf != nil || a.Ws.Editor.Ed.Row != c.row || [2]*Group{a.Ws.Editor.Ed.A.Leaf, a.Ws.Editor.Ed.B.Leaf} != want || a.Ws.Editor.Grp != nn || a.Ed().CurrentDoc() != at || !a.Win().WantsFocus(FocusEditor) {
			t.Fatalf("%v：row=%v，%q，当前 %v", c.s, a.Ws.Editor.Ed.Row, groupTitles(a), a.Ed().CurrentDoc().Title)
		}
		if a.Ed().CanSplit(at, SideRight) || a.Ed().CanSplit(at, SideBottom) {
			t.Fatalf("%v：只有它一个的组还能分", c.s)
		}
		a.Ed().MergeGroups()
	}

	// 不在键盘那组的：分它自己那组
	a.Ed().SelectDoc(0)
	a.Ed().SplitDoc(at, SideBottom)
	if got := groupTitles(a); len(got) != 2 || !slices.Equal(got[1], []string{"a.txt"}) || a.Ws.Editor.Ed.Row || a.Ed().CurrentDoc() != at {
		t.Fatalf("分当前标签以外的：%q", got)
	}
	a.Ed().MergeGroups()

	// 太小：那个方向灰，另一个方向能分；不是四个方向之一的不算
	a.Ws.Editor.Grp.W, a.Ws.Editor.Grp.H = 2*MinGroupW-1, 600
	if a.Ed().CanSplit(at, SideLeft) || a.Ed().CanSplit(at, SideRight) || !a.Ed().CanSplit(at, SideTop) || a.Ed().CanSplit(at, SideCenter) || a.Ed().CanSplit(at, SideNone) {
		t.Fatal("太窄时：左右该灰、上下能分")
	}
	a.Ed().SplitDoc(at, SideRight)
	if a.Ed().Split() {
		t.Fatal("太窄也分了")
	}
}

// TestCloseOthersAndViewMarksCap 验证 CloseOthers / CloseAllEditors 行为差异与 EditorState.views 上限（<= 256）。
func TestCloseOthersAndViewMarksCap(t *testing.T) {
	r := testutil.NewRepo(t, "ed")
	r.Write("a.txt", "a\n")
	r.Write("b.txt", "b\n")
	r.Write("c.txt", "c\n")
	r.Commit("init")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	t.Cleanup(a.Close)
	rp := a.Ws.Repos[0]

	da := a.Ed().OpenFile(rp, "a.txt", true)
	db := a.Ed().OpenFile(rp, "b.txt", true)
	dc := a.Ed().OpenFile(rp, "c.txt", true)
	wait("读完三个文件", func() bool { return da.Buf != nil && db.Buf != nil && dc.Buf != nil })

	// 拆分成两组：左组 [a, b]，右组 [c]
	a.Ed().SplitEditor(true)
	if !a.Ed().Split() || len(a.Ed().Groups()) != 2 {
		t.Fatalf("拆分失败：groups=%d", len(a.Ed().Groups()))
	}
	// 焦点回左组，CloseOthers(da) 只关左组里除 da 外的（db），不动右组的 dc
	a.Ed().FocusGroup(a.Ed().GroupOf(da))
	a.Ed().CloseOthers(da)
	if len(a.Ed().AllDocs()) != 2 || a.Ed().GroupOf(da) == nil || a.Ed().GroupOf(dc) == nil || a.Ed().GroupOf(db) != nil {
		t.Fatalf("CloseOthers 应只关当前组：docs=%d", len(a.Ed().AllDocs()))
	}

	// 标记 da 为已修改，CloseAllEditors 应关掉所有组里未修改的（dc），留着 da 并提示
	da.Buf.Set("modified\n")
	a.Ed().CloseAllEditors()
	if len(a.Ed().AllDocs()) != 1 || a.Ed().AllDocs()[0] != da || a.Ws.saying.Text == "" {
		t.Fatalf("CloseAllEditors 结果不对：docs=%v toast=%q", a.Ed().AllDocs(), a.Ws.saying.Text)
	}
}

type stubEdView struct {
	docs.EditorView
	first, last int
}

func (s stubEdView) VisibleLines() (int, int) { return s.first, s.last }

// TestViewMarksEviction 直接通过 noteView 逻辑验证 views 严格受 maxViewMarks(=256) 限制且淘汰最旧项。
func TestViewMarksEviction(t *testing.T) {
	a := Blank()
	makeDrawnDoc := func(i int) *docs.Doc {
		d := docs.NewPath(fmt.Sprintf("/tmp/evict_%03d.go", i))
		d.Buf = text.NewBuffer("line0\nline1\nline2\nline3\n")
		d.SetEditorView(stubEdView{first: 1, last: 3})
		off := d.Buf.Offset(text.Pos{Line: 2, Col: 1})
		d.SetSelections(text.Selection{Anchor: off, Head: off})
		return d
	}
	d0 := makeDrawnDoc(0)
	d1 := makeDrawnDoc(1)
	a.Ed().noteView(d0)
	a.Ed().noteView(d1)
	// 再次 noteView(d0) 把 d0 刷新到最新（顺序：[d1, d0]）；再加 maxViewMarks-1 个不同文件（总数 257），只应淘汰最旧的 d1、保住 d0
	a.Ed().noteView(d0)
	for i := 2; i < maxViewMarks+1; i++ {
		a.Ed().noteView(makeDrawnDoc(i))
	}
	if got := len(a.Ws.Editor.views); got != maxViewMarks {
		t.Fatalf("EditorState.views 长度 = %d，期望上限 %d", got, maxViewMarks)
	}
	if got := len(a.Ws.Editor.viewOrder); got != len(a.Ws.Editor.views) {
		t.Fatalf("viewOrder(%d) 与 views(%d) 不同步", got, len(a.Ws.Editor.views))
	}
	if _, ok := a.Ws.Editor.views[d1.Key()]; ok {
		t.Fatal("最旧的 d1 应已被淘汰")
	}
	if _, ok := a.Ws.Editor.views[d0.Key()]; !ok {
		t.Fatal("被刷新过的 d0 应保留在缓存里")
	}
	// resumeView 恢复并删掉记录
	d0New := docs.NewPath(d0.Abs)
	a.Ed().resumeView(d0New)
	if d0New.Top != 1 {
		t.Fatalf("resumeView 未恢复 Top=1：实际 %d", d0New.Top)
	}
	if _, ok := a.Ws.Editor.views[d0.Key()]; ok {
		t.Fatal("resumeView 后应删除已恢复的记录")
	}
	// 再连续灌入大量不同文件，始终不超过 maxViewMarks
	for i := maxViewMarks + 1; i < maxViewMarks+100; i++ {
		a.Ed().noteView(makeDrawnDoc(i))
	}
	if got := len(a.Ws.Editor.views); got > maxViewMarks || len(a.Ws.Editor.viewOrder) != got {
		t.Fatalf("连续写入后仍应受限：views=%d order=%d cap=%d", got, len(a.Ws.Editor.viewOrder), maxViewMarks)
	}
}
