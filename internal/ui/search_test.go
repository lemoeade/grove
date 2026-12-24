package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 搜索页：⇧⌘F 聚焦搜索框，敲字自动搜，点一处在预览标签里打开并选中它，回车固定；
// 三个开关、包含 / 排除、↓ 进结果、← → 收起展开。
func TestSearchPage(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	s := a.Ws.SearchView()
	// expect 等上次之后又搜完了一次、摘要里有 want（敲字后要等 150 ms 才搜，不能只看 Done）
	seen := 0
	expect := func(want string) {
		t.Helper()
		wait(want, func() bool {
			text, _ := a.Search().SearchSummary()
			return s.Searches() > seen && !uitest.SearchRunning(a) && strings.Contains(text, want)
		})
		seen = s.Searches()
		tt.Frame()
		mustText(t, tt, want)
	}

	tt.Key(wui.Cmd|wui.Shift, wui.KeyF)
	tt.Frame()
	if uitest.SidebarMode(a) != workspace.ModeSearch || !tt.Focused("搜索文字") {
		t.Fatalf("⇧⌘F 后 mode=%q，搜索框没有焦点", uitest.SidebarMode(a))
	}
	mustText(t, tt, "在所有文件里搜文字")
	tt.Type("改过")
	expect("1 处，1 个文件")
	mustText(t, tt, "结果文件 a.txt")

	// 点那一处："第 20 行（改过）"里"改"在第 13 个字节
	mustClickRow(t, tt, "结果 a.txt:20:14")
	d := a.Ed().CurrentDoc()
	if d == nil || uitest.Rel(d) != "a.txt" || uitest.Pinned(d) {
		t.Fatalf("没在预览标签里打开 a.txt：%+v", d)
	}
	wait("读 a.txt", func() bool { return uitest.Buf(d) != nil })
	tt.Frame()
	if p, _ := d.Cursor(); p.Line != 19 || uitest.Selected(d) != "改过" {
		t.Fatalf("光标 %+v 选中 %q", p, uitest.Selected(d))
	}
	if !tt.Focused("结果 a.txt:20:14") {
		t.Errorf("点结果后焦点应留在结果列表")
	}
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	if !uitest.Pinned(d) || a.Ed().CurrentDoc() != d {
		t.Errorf("回车应固定标签")
	}
	// ← 收起文件，→ 展开
	tt.Key(0, wui.KeyLeft)
	tt.Frame()
	if len(uitest.SearchRows(a)) != 1 || uitest.SearchRowOpen(uitest.SearchRows(a)[0]) || tt.HasText("结果 a.txt:20:14") {
		t.Fatalf("← 没收起：%+v", uitest.SearchRows(a))
	}
	tt.Key(0, wui.KeyRight)
	tt.Frame()
	if len(uitest.SearchRows(a)) != 2 {
		t.Fatalf("→ 没展开：%+v", uitest.SearchRows(a))
	}
	// 单击已经选着的行（不算选中变了）：文件行照样收起 / 展开，那一处照样再开
	if uitest.SearchSel(a) != 0 {
		t.Fatalf("← → 以后 sel=%d", uitest.SearchSel(a))
	}
	mustClickRow(t, tt, "结果文件 a.txt")
	tt.Frame()
	if len(uitest.SearchRows(a)) != 1 {
		t.Fatalf("单击选着的文件行没收起：%+v", uitest.SearchRows(a))
	}
	mustClickRow(t, tt, "结果文件 a.txt")
	tt.Frame()
	if len(uitest.SearchRows(a)) != 2 {
		t.Fatalf("再单击没展开：%+v", uitest.SearchRows(a))
	}
	mustClickRow(t, tt, "结果 a.txt:20:14")
	a.Ed().OpenFile(r, "README.md", true)
	tt.Frame()
	if c := a.Ed().CurrentDoc(); c == nil || uitest.Rel(c) != "README.md" {
		t.Fatalf("没换到 README.md：%+v", c)
	}
	mustClickRow(t, tt, "结果 a.txt:20:14")
	tt.Frame()
	if c := a.Ed().CurrentDoc(); c != d {
		t.Fatalf("单击选着的那一处没开回 a.txt：%+v", c)
	}

	// 区分大小写 / 全字匹配 / 正则
	mustClick(t, tt, "搜索文字")
	tt.Key(wui.Cmd, wui.KeyA)
	tt.Type("# DEMO")
	expect("1 处，1 个文件")
	mustClick(t, tt, "区分大小写")
	expect("没有结果")
	mustClick(t, tt, "区分大小写")
	mustClick(t, tt, "正则表达式")
	mustClick(t, tt, "搜索文字")
	tt.Key(wui.Cmd, wui.KeyA)
	tt.Type(`第 \d+ 行$`)
	expect("39 处，1 个文件")
	tt.Type("(")
	expect("正则写错了")
	mustClick(t, tt, "正则表达式")
	expect("没有结果")

	// 包含 / 排除
	mustClick(t, tt, "搜索文字")
	tt.Key(wui.Cmd, wui.KeyA)
	tt.Type("第")
	expect("41 处，2 个文件")
	mustClick(t, tt, "包含 / 排除的文件")
	mustClick(t, tt, "包含的文件")
	tt.Type("*.md")
	expect("1 处，1 个文件")
	mustText(t, tt, "结果文件 README.md")
	// 收起来条件还在，写成小标签；× 去掉它
	mustClick(t, tt, "包含 / 排除的文件")
	tt.Frame()
	if tt.HasText("包含的文件") || uitest.SearchQuery(a).Include != "*.md" {
		t.Fatalf("收起包含 / 排除：%+v", uitest.SearchQuery(a))
	}
	mustText(t, tt, "*.md")
	mustClick(t, tt, "去掉条件：*.md")
	expect("41 处，2 个文件")
	if tt.HasText("*.md") {
		t.Error("去掉了条件，小标签还在")
	}

	// 搜索框里 ↓：选中第一处并打开它
	mustClick(t, tt, "搜索文字")
	tt.Key(0, wui.KeyDown)
	tt.Frame()
	if uitest.SearchSel(a) != 1 || !tt.Focused("结果 README.md:3:1") {
		t.Fatalf("↓ 后 sel=%d", uitest.SearchSel(a))
	}
	if c := a.Ed().CurrentDoc(); c == nil || uitest.Rel(c) != "README.md" {
		t.Fatalf("↓ 没打开第一处：%+v", c)
	}
}

// 键盘在搜索框和结果之间来回：⇧⌘F 时框里的字选着，直接打就换掉；↓ 进第一行，在第一行按 ↑ 回框里，字又选着。
func TestSearchKeysBetween(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	expect := func(q, want string) {
		t.Helper()
		wait(want, func() bool {
			text, _ := a.Search().SearchSummary()
			return uitest.SearchDone(a) && !uitest.SearchRunning(a) && strings.Contains(text, want)
		})
		tt.Frame()
		if uitest.SearchQuery(a).Text != q {
			t.Fatalf("框里是 %q，要 %q", uitest.SearchQuery(a).Text, q)
		}
	}
	focus := func() {
		t.Helper()
		tt.Key(wui.Cmd|wui.Shift, wui.KeyF)
		tt.Frame()
	}
	focus()
	tt.Type("改过")
	expect("改过", "1 处，1 个文件")
	focus()
	tt.Type("第")
	expect("第", "41 处，2 个文件")

	tt.Key(0, wui.KeyDown)
	tt.Frame()
	if uitest.SearchSel(a) != 1 || tt.Focused("搜索文字") {
		t.Fatalf("↓ 后 sel=%d", uitest.SearchSel(a))
	}
	tt.Key(0, wui.KeyUp)
	tt.Frame()
	if uitest.SearchSel(a) != 0 || tt.Focused("搜索文字") {
		t.Fatalf("↑ 到第一行：sel=%d", uitest.SearchSel(a))
	}
	tt.Key(0, wui.KeyUp)
	tt.Frame()
	if !tt.Focused("搜索文字") {
		t.Fatal("在第一行按 ↑ 没回搜索框")
	}
	tt.Type("改过")
	expect("改过", "1 处，1 个文件")
}

// 包含 / 排除下面两个"也搜"勾上就重搜，被忽略的、3 MB 的文件进结果；收起包含 / 排除时写成小标签，× 一个个去掉。
func TestSearchAlsoIgnoredBig(t *testing.T) {
	repo := testutil.NewRepo(t, "demo")
	repo.Write("a.txt", "第一\n")
	repo.Write(".gitignore", "out/\n")
	repo.Commit("初始")
	repo.Write("out/x.log", "第二\n")
	repo.Write("big.txt", strings.Repeat("0123456789\n", 3<<20/11)+"第三\n")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	s := a.Ws.SearchView()
	seen := 0
	expect := func(want string) {
		t.Helper()
		wait(want, func() bool {
			text, _ := a.Search().SearchSummary()
			return s.Searches() > seen && !uitest.SearchRunning(a) && strings.Contains(text, want)
		})
		seen = s.Searches()
		tt.Frame()
		mustText(t, tt, want)
	}
	tt.Key(wui.Cmd|wui.Shift, wui.KeyF)
	tt.Frame()
	tt.Type("第")
	expect("1 处，1 个文件")
	if tt.HasText("也搜被忽略的文件（.gitignore）") {
		t.Fatal("包含 / 排除收着也显示了勾选框")
	}
	// "重新搜索"：新配上的文件进来
	repo.Write("c.txt", "第四\n")
	mustClick(t, tt, "重新搜索")
	expect("2 处，2 个文件")
	if err := os.Remove(filepath.Join(repo.Root, "c.txt")); err != nil {
		t.Fatal(err)
	}
	mustClick(t, tt, "重新搜索")
	expect("1 处，1 个文件")
	mustClick(t, tt, "包含 / 排除的文件")
	mustClick(t, tt, "也搜被忽略的文件（.gitignore）")
	expect("2 处，2 个文件")
	mustText(t, tt, "结果文件 out/x.log")
	mustClick(t, tt, "也搜 2 MB 以上的大文件")
	expect("3 处，3 个文件")
	mustText(t, tt, "结果文件 big.txt")
	mustClick(t, tt, "搜索文字")
	tt.Key(0, wui.KeyEnter) // 记进最近搜索，连两个"也搜"
	expect("3 处，3 个文件")
	mustClick(t, tt, "包含 / 排除的文件")
	tt.Frame()
	if !uitest.SearchQuery(a).Ignored || !uitest.SearchQuery(a).Big {
		t.Errorf("收起把条件清了：%+v", uitest.SearchQuery(a))
	}
	mustClick(t, tt, "去掉条件：大文件")
	expect("2 处，2 个文件")
	mustClick(t, tt, "去掉条件：忽略的文件")
	expect("1 处，1 个文件")
	if uitest.SearchQuery(a).Ignored || uitest.SearchQuery(a).Big {
		t.Errorf("× 没去掉：%+v", uitest.SearchQuery(a))
	}

	// 最近搜索那一行带灰字，点了条件跟着回来，写成小标签
	mustClick(t, tt, "搜索文字")
	tt.Key(wui.Cmd, wui.KeyA)
	tt.Key(0, wui.KeyBackspace)
	tt.Frame()
	mustText(t, tt, "最近搜索 第  忽略 大")
	mustClick(t, tt, "最近搜索 第  忽略 大")
	expect("3 处，3 个文件")
	if uitest.SearchGlobs(a) || !uitest.SearchQuery(a).Ignored || !uitest.SearchQuery(a).Big || !tt.HasText("去掉条件：大文件") {
		t.Errorf("点了最近搜索：globs=%v %+v", uitest.SearchGlobs(a), uitest.SearchQuery(a))
	}
}

// 多行搜索：⇧⏎ 在光标处换行、框变成多行的，LF 和 CRLF 的文件都搜到，预览里换行是 ⏎；替换框同样，全部替换写回各自的换行；清空回到一行。
func TestSearchMultiLine(t *testing.T) {
	repo := testutil.NewRepo(t, "demo")
	repo.Write("a.txt", "foo\nbar\n")
	repo.Write("b.txt", "foo\r\nbar\r\n")
	repo.Write("c.txt", "foo bar\n")
	repo.Commit("初始")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	tt.Key(wui.Cmd|wui.Shift, wui.KeyH)
	tt.Frame()
	one, _ := tt.Find("搜索文字")
	tt.Type("foo")
	tt.Key(wui.Shift, wui.KeyEnter)
	tt.Tester.Frame()
	tt.Frame()
	tt.Frame()
	if uitest.SearchQuery(a).Text != "foo\n" || !tt.Focused("搜索文字") {
		t.Fatalf("⇧⏎：%q，焦点在搜索框 %v", uitest.SearchQuery(a).Text, tt.Focused("搜索文字"))
	}
	tt.Type("bar") // 光标在换行后面
	tt.Frame()
	if uitest.SearchQuery(a).Text != "foo\nbar" {
		t.Fatalf("多行的框里打字：%q", uitest.SearchQuery(a).Text)
	}
	if two, _ := tt.Find("搜索文字"); two.H <= one.H {
		t.Errorf("多行的框没变高：%v → %v", one, two)
	}
	wait("搜 foo⏎bar", func() bool {
		ms := uitest.SearchResult(a).Matches
		return uitest.SearchDone(a) && len(ms) == 2 && ms[0].Preview == "foo⏎bar"
	})
	tt.Frame()
	mustText(t, tt, "2 处，2 个文件")
	if !tt.HasText("foo⏎bar") || tt.HasText("结果文件 c.txt") {
		t.Fatalf("预览没有 ⏎，或者搜到了一行里的；texts=%q", tt.Texts())
	}

	// 打开 CRLF 的那处：选中整个匹配（缓冲区里没有 \r）
	mustClickRow(t, tt, "结果 b.txt:1:1")
	d := a.Ed().CurrentDoc()
	wait("读 b.txt", func() bool { return d != nil && uitest.Buf(d) != nil && uitest.Selected(d) != "" })
	if got := uitest.Selected(d); got != "foo\nbar" {
		t.Errorf("选中 %q", got)
	}

	// 替换框：⇧⏎ 换行，预览里也是 ⏎；回车全部替换（先问）
	mustClick(t, tt, "替换为")
	tt.Type("xy")
	tt.Key(0, wui.KeyLeft)
	tt.Key(wui.Shift, wui.KeyEnter) // 替换框是普通的输入框：在光标处换行
	tt.Tester.Frame()
	tt.Frame()
	tt.Frame()
	if uitest.ReplaceText(a) != "x\ny" || a.Search().Preview(0) != "x⏎y" {
		t.Fatalf("替换框：%q 预览 %q", uitest.ReplaceText(a), a.Search().Preview(0))
	}
	tt.Key(0, wui.KeyEnter)
	wait("问全部替换", func() bool { return a.Win().Confirming() != nil })
	tt.Frame()
	mustText(t, tt, "把 2 处换成 “x⏎y”？")
	mustClick(t, tt, "全部替换")
	wait("全部替换写完", uitest.Replaced(a))
	if got := testutil.ReadFile(t, filepath.Join(repo.Root, "a.txt")); got != "x\ny\n" {
		t.Errorf("a.txt：%q", got)
	}
	if got := uitest.Text(d); got != "x\ny\n" || d.Modified() || testutil.ReadFile(t, filepath.Join(repo.Root, "b.txt")) != "x\r\ny\r\n" {
		t.Errorf("开着的 b.txt：%q modified=%v 盘上 %q", got, d.Modified(), testutil.ReadFile(t, filepath.Join(repo.Root, "b.txt")))
	}

	// 回车搜索记进最近搜索（⏎ 画出来），清空回到一行、焦点还在
	mustClick(t, tt, "搜索文字")
	tt.Key(0, wui.KeyEnter)
	wait("记进最近搜索", func() bool { return len(uitest.Shared(a).SearchHistory) > 0 })
	if got := uitest.Shared(a).SearchHistory[0].Text; got != "foo\nbar" {
		t.Errorf("最近搜索 %q", got)
	}
	tt.Key(wui.Cmd, wui.KeyA)
	tt.Key(0, wui.KeyBackspace)
	tt.Frame()
	tt.Frame()
	if uitest.SearchQuery(a).Text != "" || !tt.Focused("搜索文字") {
		t.Fatalf("清空：%q 焦点 %v", uitest.SearchQuery(a).Text, tt.Focused("搜索文字"))
	}
	if back, _ := tt.Find("搜索文字"); back.H != one.H {
		t.Errorf("回到一行的高 %v，原来 %v", back.H, one.H)
	}
	mustText(t, tt, "最近搜索 foo⏎bar")

	// 撤销上次替换：清空了搜索框也在；写盘的 a.txt 写回去，开着的 b.txt 留给 ⌘Z
	mustClick(t, tt, "撤销上次替换")
	if a.Win().Confirming() == nil || uitest.ConfirmTitle(a) != "撤销上次替换？" || !strings.Contains(uitest.ConfirmMsg(a), "把 1 个文件写回替换前的内容（开着的 1 个文件请在编辑器里 ⌘Z）") {
		t.Fatalf("问话 %+v", a.Win().Confirming())
	}
	tt.Key(0, wui.KeyEnter) // 底下的提示上也有一个"撤销"，不按名字点
	tt.Frame()
	if got := testutil.ReadFile(t, filepath.Join(repo.Root, "a.txt")); got != "foo\nbar\n" || tt.HasText("撤销上次替换") {
		t.Errorf("撤销后 a.txt %q，链接还在 %v", got, tt.HasText("撤销上次替换"))
	}
}

// TestSearchBoxCaret：一行的搜索框（searchBox）⇧⏎ 在光标处换行；清空按钮和 Esc 清空，键盘留在框里。
func TestSearchBoxCaret(t *testing.T) {
	repo := testutil.NewRepo(t, "demo")
	repo.Write("a.txt", "foo\nbar\n")
	repo.Commit("初始")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	tt.Key(wui.Cmd|wui.Shift, wui.KeyF)
	tt.Frame()
	tt.Type("abc")
	tt.Frame()
	mustClick(t, tt, "清除")
	tt.Frame()
	if uitest.SearchQuery(a).Text != "" || !tt.Focused("搜索文字") || tt.HasText("清除") {
		t.Fatalf("点清空：%q，焦点在框里 %v", uitest.SearchQuery(a).Text, tt.Focused("搜索文字"))
	}
	tt.Type("abc")
	tt.Frame()
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	if uitest.SearchQuery(a).Text != "" || !tt.Focused("搜索文字") {
		t.Fatalf("Esc：%q，焦点在框里 %v", uitest.SearchQuery(a).Text, tt.Focused("搜索文字"))
	}
	tt.Type("foobar")
	for range 3 {
		tt.Key(0, wui.KeyLeft)
	}
	tt.Key(wui.Shift, wui.KeyEnter)
	tt.Tester.Frame()
	tt.Frame()
	tt.Frame()
	if uitest.SearchQuery(a).Text != "foo\nbar" || !tt.Focused("搜索文字") {
		t.Fatalf("⇧⏎ 没插在光标处：%q，焦点在框里 %v", uitest.SearchQuery(a).Text, tt.Focused("搜索文字"))
	}
	wait("搜 foo⏎bar", func() bool {
		return uitest.SearchDone(a) && len(uitest.SearchResult(a).Matches) == 1
	})
}

// 指针停在一个文件行上（没点），键盘 ↓ 把选中挪到这一行：是键盘移动，不是单击，文件不该收起；
// 真单击没选着的文件行照样收起。
func TestSearchKeyOverHoveredFile(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	tt.Key(wui.Cmd|wui.Shift, wui.KeyF)
	tt.Frame()
	tt.Type("第")
	wait("搜完", func() bool {
		text, _ := a.Search().SearchSummary()
		return !uitest.SearchRunning(a) && strings.Contains(text, "41 处，2 个文件")
	})
	tt.Frame()
	rows := uitest.SearchRows(a)
	if len(rows) != 43 || !tt.HasText("结果文件 README.md") || !tt.HasText("结果文件 a.txt") {
		t.Fatalf("结果行：%d", len(rows))
	}
	mustClickRow(t, tt, "结果 README.md:3:1") // 列表拿到键盘，选中第 1 行
	if uitest.SearchSel(a) != 1 || !tt.Focused("结果 README.md:3:1") {
		t.Fatalf("点那一处后 sel=%d", uitest.SearchSel(a))
	}
	x, y, err := rowCenter(tt, "结果文件 a.txt")
	if err != nil {
		t.Fatal(err)
	}
	tt.Move(x, y) // 指针停在 a.txt 的文件行上，不点
	tt.Frame()
	tt.Key(0, wui.KeyDown)
	tt.Frame()
	if uitest.SearchSel(a) != 2 {
		t.Fatalf("↓ 后 sel=%d", uitest.SearchSel(a))
	}
	if rows := uitest.SearchRows(a); len(rows) != 43 || !uitest.SearchRowOpen(rows[2]) {
		t.Fatalf("键盘移到指针下的文件行把它收起了：%d 行", len(rows))
	}

	mustClickRow(t, tt, "结果文件 README.md") // 单击没选着的文件行：收起
	tt.Frame()
	if rows := uitest.SearchRows(a); len(rows) != 42 || uitest.SearchRowOpen(rows[0]) {
		t.Fatalf("单击没选着的文件行没收起：%d 行", len(rows))
	}
}

// 结果行放不下时先截命中前面的字，换成的字留到最后。
func TestFitHit(t *testing.T) {
	width := func(s string) float32 { return float32(len([]rune(s))) }
	long := strings.Repeat("x", 100)
	for _, c := range []struct {
		before, hit, with, rest string
		room                    float32
		wantBefore, wantHit     string
	}{
		{"return ", "foo", "", "()", 40, "return ", "foo"},
		{"if err := ", "foo", "", long, 40, "if err := ", "foo"},
		{strings.Repeat("a", 60), "foo", "", "", 23, "…" + strings.Repeat("a", 7), "foo"},
		{"一二三四五六七八九十", "foo", "", long, 14, "…八九十", "foo"},
		{"long prefix here", "foo", "", "tail", 4, "", "foo"},
		{"const price = ", "discount", "reduction", "(x)", 27, "…= ", "discount"},
		{"const price = ", "discount", "reduction", "(x)", 18, "", "discount"},
		{"const price = ", "discount", "reduction", "(x)", 14, "", "dis…"},
		{"const price = ", "discount", "reduction", "(x)", 5, "", "d…"},
	} {
		if b, h := fitHit(c.before, c.hit, c.with, c.rest, c.room, width); b != c.wantBefore || h != c.wantHit {
			t.Errorf("fitHit(%q, %q, %q, 宽 %v) = %q %q，要 %q %q", c.before, c.hit, c.with, c.room, b, h, c.wantBefore, c.wantHit)
		}
	}
}

// 文件在哪放不下时省目录的中间，仓库名和最后一级目录总在；名字缩到最短也放不下就只写仓库名。
func TestPlaceFit(t *testing.T) {
	const steps = "src/checkout/steps"
	for _, c := range []struct {
		at   place
		free int
		want string
	}{
		{place{"web", "", ""}, 1, "web"},
		{place{"", "", ""}, 1, ""},
		{place{"", "", "GBK"}, 1, "GBK"},
		{place{"", steps, ""}, 18, steps},
		{place{"", steps, ""}, 17, "src/…/steps"},
		{place{"web", steps, ""}, 17, "web · src/…/steps"},
		{place{"web", steps, ""}, 3, "web · …/steps"},
		{place{"web", steps, ""}, -9, "web"},
		{place{"", steps, ""}, -9, "…/steps"},
		{place{"web", steps, "GBK"}, 30, "web · src/checkout/steps · GBK"},
		{place{"web", steps, "GBK"}, 23, "web · src/…/steps · GBK"},
	} {
		got := c.at.fit(float32(c.free), float32(c.free+12), func(s string) float32 { return float32(len([]rune(s))) })
		if got != c.want {
			t.Errorf("%+v 宽 %d：%q，要 %q", c.at, c.free, got, c.want)
		}
	}
}

// 结果的文件行写着文件在哪：几个仓库时是"仓库 · 目录"，只有一个仓库时只有目录。
func TestSearchPlace(t *testing.T) {
	alpha, _, _, three := testutil.ThreeRepos(t)
	alpha.Write("docs/deep/a.txt", "needle\n")
	for _, c := range []struct{ ws, place, label string }{
		{three, "alpha · docs/deep", "结果文件 alpha/docs/deep/a.txt"},
		{testutil.Workspace(t, alpha.Root), "docs/deep", "结果文件 docs/deep/a.txt"},
	} {
		a, tt, wait := newUI(t, c.ws, "")
		a.Ed().ShowSidebar(workspace.ModeSearch)
		uitest.SetSearchText(a, "needle")
		a.Search().SearchNow()
		wait("搜索", func() bool { return uitest.SearchDone(a) })
		tt.Frame()
		if !slices.Contains(tt.Texts(), c.place) {
			t.Errorf("%d 个仓库：文件行没写 %q；texts=%q", len(uitest.Repos(a)), c.place, tt.Texts())
		}
		mustText(t, tt, c.label)
	}
}
