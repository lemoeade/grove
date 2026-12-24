package ui

import (
	"slices"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 编辑器区的终端：⌃⇧⌘`（term.newEditor）在编辑器区开一个终端标签（组里有、底栏没有），键盘给它；
// 编辑器区标签右键“挪回底栏”、底栏标签右键“挪到编辑器区”来回挪，shell 不重启、屏幕还在；
// 关标签：前台有命令在跑先问，一起关的（关闭全部）留着它；没命令的 ⌘W 直接关、不碰别的标签；
// 会话来回：重开窗口后标签还在、对得上编辑器区的终端，上次的输出喂回去。
func TestTermInEditor(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	state := termState(t, true)
	a, tt, wait := termUI(t, ws, state)
	r := uitest.Repos(a)[0]
	wait("git status", uitest.Idle(r))
	readyPane(t, a, tt)
	termDocs := func() []*docs.Doc {
		return slices.DeleteFunc(slices.Clone(a.Ed().AllDocs()), func(d *docs.Doc) bool { return uitest.Kind(d) != docs.Term })
	}
	// ready 画一帧让编辑器区那一格起 shell、拿到键盘，等出提示符
	ready := func(tab *app.TermTab) *app.TermPane {
		t.Helper()
		tt.Frame()
		p := tab.Current()
		if uitest.Term(p) == nil {
			t.Fatalf("编辑器区的终端没起来：%+v", p)
		}
		testutil.WaitTermReady(t, tt, uitest.Term(p), 300*time.Millisecond, 15*time.Second)
		tt.Frame()
		return p
	}

	tt.Key(wui.Ctrl|wui.Shift|wui.Cmd, wui.KeyBackquote)
	tt.Frame()
	ds := termDocs()
	if len(ds) != 1 || len(uitest.EdTerms(r)) != 1 || len(a.Term().TermTabs(r)) != 1 || a.Ed().CurrentDoc() != ds[0] || uitest.Title(ds[0]) != "终端 2" {
		t.Fatalf("⌃⇧⌘`：标签 %d 个（当前 %v），编辑器区 %d、底栏 %d", len(ds), a.Ed().CurrentDoc(), len(uitest.EdTerms(r)), len(a.Term().TermTabs(r)))
	}
	tab := uitest.EdTerms(r)[0]
	p := ready(tab)
	if _, at, ap := a.Term().ActivePane(); at != tab || ap != p || !a.Term().TermHasFocus() {
		t.Fatalf("键盘不在编辑器区的终端里：%v %v", at == tab, a.Term().TermHasFocus())
	}
	typeLine(t, tt, p, "echo ed-$((6*7))", "ed-42")
	mustText(t, tt, "挪回底栏")

	// 挪回底栏：同一个 shell、屏幕还在，排在最后、选中
	term := uitest.Term(p)
	mustRightClick(t, tt, "标签 终端 2", "挪回底栏")
	if len(termDocs()) != 0 || len(uitest.EdTerms(r)) != 0 || len(a.Term().TermTabs(r)) != 2 || uitest.TermSel(r) != 1 || a.Term().TermTabs(r)[1] != tab {
		t.Fatalf("挪回底栏后：标签 %d，编辑器区 %d，底栏 %d（选中 %d）", len(termDocs()), len(uitest.EdTerms(r)), len(a.Term().TermTabs(r)), uitest.TermSel(r))
	}
	tt.Frame()
	if uitest.Term(p) != term || !strings.Contains(uitest.Term(p).Text(), "ed-42") {
		t.Fatal("挪回底栏后 shell 换了或屏幕丢了")
	}
	typeLine(t, tt, p, "echo bottom-$((2+3))", "bottom-5")

	// 再挪到编辑器区（底栏标签的右键）
	mustRightClick(t, tt, "终端 2", "挪到编辑器区")
	if ds = termDocs(); len(ds) != 1 || len(uitest.EdTerms(r)) != 1 || len(a.Term().TermTabs(r)) != 1 || uitest.TermSel(r) != 0 || a.Ed().CurrentDoc() != ds[0] {
		t.Fatalf("挪到编辑器区后：标签 %d，编辑器区 %d，底栏 %d", len(ds), len(uitest.EdTerms(r)), len(a.Term().TermTabs(r)))
	}
	d := ds[0]
	tt.Frame()
	if uitest.Term(p) != term || !strings.Contains(uitest.Term(p).Text(), "bottom-5") {
		t.Fatal("挪到编辑器区后 shell 换了或屏幕丢了")
	}

	// 前台有命令：关闭全部留着它、提示；× 先问，取消不关，确认才关
	typeLine(t, tt, p, "sleep 30", "sleep 30")
	wait("sleep 在前台", func() bool { return p.Job() == "sleep" })
	a.Ed().CloseOthers(nil)
	if len(termDocs()) != 1 || !strings.Contains(uitest.Toast(a), "1 个终端标签有命令在运行，留着了") {
		t.Fatalf("关闭全部：标签 %d，提示 %q", len(termDocs()), uitest.Toast(a))
	}
	uitest.ClearToast(a)
	title := "关闭“" + a.Term().Label(tab) + "”？"
	a.Ed().CloseDoc(d)
	tt.Frame()
	if a.Win().Confirming() == nil || !tt.HasText(title) || !tt.HasText("“sleep”还在运行，关掉终端会结束它。") {
		t.Fatalf("有命令在跑没问：%+v", a.Win().Confirming())
	}
	mustClick(t, tt, "取消")
	if len(termDocs()) != 1 || uitest.Term(p) == nil {
		t.Fatal("取消了还是关了")
	}
	mustClick(t, tt, "关闭 "+uitest.Title(d))
	if a.Win().Confirming() == nil {
		t.Fatal("点 × 没问")
	}
	mustClick(t, tt, "关闭")
	tt.Frame()
	if len(termDocs()) != 0 || len(uitest.EdTerms(r)) != 0 || uitest.Term(p) != nil || len(a.Term().TermTabs(r)) != 1 {
		t.Fatalf("确认后没关：标签 %d，编辑器区 %d", len(termDocs()), len(uitest.EdTerms(r)))
	}

	// 没命令：键盘在里面 ⌘W 直接关（只关这一格 = 关标签），别的标签不动
	a.Ed().OpenFile(r, "README.md", true)
	wait("README 打开", func() bool { d := a.Ed().CurrentDoc(); return d != nil && uitest.Buf(d) != nil })
	a.Exec("term.newEditor")
	tab = uitest.EdTerms(r)[0]
	p = ready(tab)
	wait("知道 shell 是哪个进程", func() bool { return p.Job() == "" })
	tt.Key(wui.Cmd, wui.KeyW)
	tt.Frame()
	if a.Win().Confirming() != nil || len(termDocs()) != 0 || len(uitest.EdTerms(r)) != 0 {
		t.Fatalf("没命令的 ⌘W：confirm=%v，标签 %d", a.Win().Confirming(), len(termDocs()))
	}
	if cur := a.Ed().CurrentDoc(); cur == nil || uitest.Rel(cur) != "README.md" {
		t.Fatalf("关了终端标签之后当前标签 %v", cur)
	}

	// 会话来回：编辑器区的终端（当前标签）重开后还在，号重新排、对得上；输出喂回去
	a.Exec("term.newEditor")
	tab = uitest.EdTerms(r)[0]
	p = ready(tab)
	typeLine(t, tt, p, "echo keep-$((3*3))", "keep-9")
	a.Term().SaveTermHist()
	a.Flush()
	st, err := uitest.LoadState(state)
	if err != nil {
		t.Fatal(err)
	}
	s := st.Sessions[uitest.WsPath(a)]
	i := slices.IndexFunc(s.Tabs, func(t workspace.Tab) bool { return t.Kind == workspace.TabTerm })
	if i < 0 || s.Tabs[i].TermNum != uitest.TermNum(tab) || i != s.Active || s.Terms[uitest.RepoRoot(r)] == nil {
		t.Fatalf("会话里没记编辑器区的终端：%+v", s.Tabs)
	}
	ts := s.Terms[uitest.RepoRoot(r)].Tabs
	if len(ts) != 2 || ts[0].InEditor || !ts[1].InEditor || ts[1].Num != uitest.TermNum(tab) {
		t.Fatalf("会话里的终端：%+v", ts)
	}
	a.Close()

	a, tt, wait = termUI(t, ws, state)
	a.Start() // 放回上次的标签
	r = uitest.Repos(a)[0]
	wait("git status", uitest.Idle(r))
	ds = termDocs()
	if len(ds) != 1 || len(uitest.EdTerms(r)) != 1 || len(a.Term().TermTabs(r)) != 1 || a.Ed().CurrentDoc() != ds[0] {
		t.Fatalf("重开后：标签 %d（当前 %v），编辑器区 %d，底栏 %d", len(ds), a.Ed().CurrentDoc(), len(uitest.EdTerms(r)), len(a.Term().TermTabs(r)))
	}
	if _, rt := a.Term().TermTabOf(ds[0]); rt != uitest.EdTerms(r)[0] || !slices.ContainsFunc(a.Ed().AllDocs(), func(d *docs.Doc) bool { return uitest.Rel(d) == "README.md" }) {
		t.Fatal("重开后标签对不上编辑器区的终端，或别的标签丢了")
	}
	a.Win().RequestFocus(app.FocusEditor)
	p = ready(uitest.EdTerms(r)[0])
	if text := uitest.Term(p).Text(); !strings.Contains(text, "上次的输出（") || !strings.Contains(text, "keep-9") {
		t.Fatalf("重开后没喂回上次的输出：\n%s", text[max(0, len(text)-500):])
	}
	typeLine(t, tt, p, "echo again-$((1+2))", "again-3")
}

// 键盘在编辑器区的终端里时，底栏标题行上的分屏按钮分的还是底栏的那一格（按钮在哪就对哪一格），不是有键盘的那个标签。
func TestBottomSplitWhileEditorTermFocused(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := termUI(t, ws, termState(t, true))
	r := uitest.Repos(a)[0]
	wait("git status", uitest.Idle(r))
	readyPane(t, a, tt)
	a.Exec("term.newEditor")
	tt.Frame()
	ed, bottom := uitest.EdTerms(r)[0], a.Term().CurTermTab(r)
	wait("编辑器区的终端拿到键盘", func() bool { tt.Frame(); _, at, _ := a.Term().ActivePane(); return at == ed })

	out, _ := tt.Find("输出")
	split := i18n.T("左右分屏")
	for _, n := range tt.AccessAll() {
		if strings.HasPrefix(n.Name, split) && n.Bounds.Y < out.Y+out.H && n.Bounds.Y+n.Bounds.H > out.Y {
			tt.ClickAt(n.Bounds.X+n.Bounds.W/2, n.Bounds.Y+n.Bounds.H/2)
			tt.Frame()
			if ed.PaneCount() != 1 || bottom.PaneCount() != 2 {
				t.Fatalf("点底栏的左右分屏：底栏 %d 格，编辑器区 %d 格", bottom.PaneCount(), ed.PaneCount())
			}
			return
		}
	}
	t.Fatalf("底栏标题行上没有 %q", split)
}

// 键盘在编辑器区的终端里时，菜单栏和命令面板里的终端命令对的是它：重新启动还在它自己的仓库里（当前仓库是别的也一样）、
// 不打开底栏，底栏里那一格不动；底栏的标签都关了时重命名、关闭标签也照样对它（以前拿着空的底栏标签去改，直接崩了）。
func TestTermCommandsOnEditorTerm(t *testing.T) {
	alpha, beta, _, ws := testutil.ThreeRepos(t)
	a, tt, wait := termUI(t, ws, termState(t, true))
	wait("读完状态", uitest.AllLoaded(a))
	ra, rb := a.RepoFor(alpha.Root), a.RepoFor(beta.Root)
	bottom := readyPane(t, a, tt)
	a.Exec("term.newEditor")
	tt.Frame()
	ed := uitest.EdTerms(ra)[0]
	p := ed.Current()
	// focused 把键盘给编辑器区的终端，等它的 shell 出提示符、知道是哪个进程（不然重新启动、关闭会先问）
	focused := func() {
		t.Helper()
		a.Term().FocusTermTab(ed)
		wait("编辑器区的终端拿到键盘", func() bool { tt.Frame(); _, at, _ := a.Term().ActivePane(); return at == ed && a.Term().TermHasFocus() })
		testutil.WaitTermReady(t, tt, uitest.Term(p), 300*time.Millisecond, 15*time.Second)
		wait("知道 shell 是哪个进程", func() bool { return p.Job() == "" })
	}
	focused()

	// 命令面板：键盘到了输入框里，命令还对它
	old, below := uitest.Term(p), uitest.Term(bottom)
	a.Palette().OpenPalette(">")
	tt.Frame()
	tt.Type("重新启动终端")
	tt.Frame()
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	if uitest.Term(bottom) != below || uitest.Term(p) == old {
		t.Fatalf("面板里重新启动：底栏的换了 = %v，编辑器区的换了 = %v", uitest.Term(bottom) != below, uitest.Term(p) != old)
	}

	// 菜单栏：当前仓库是 beta，重新启动的还是 alpha 的这一格，在 alpha 里
	a.UseRepo(rb)
	uitest.SetBottomBar(a, false)
	focused()
	a.Exec("term.restart")
	focused()
	typeLine(t, tt, p, "echo in-$(basename \"$PWD\")", "in-alpha")
	if uitest.BottomBar(a) {
		t.Fatal("重新启动编辑器区的终端把底栏打开了")
	}

	// 底栏一个标签都没有
	a.UseRepo(ra)
	wait("底栏那一格的进程号", func() bool { return bottom.Job() == "" })
	a.Term().CloseTermTab(ra, uitest.TermTabs(ra)[0])
	focused()
	a.Exec("term.rename")
	tt.Frame()
	if a.Term().TermRenaming(ed) == nil || !tt.Focused("终端标签的名字") {
		t.Fatalf("重命名：%+v", uitest.TermRename(a))
	}
	tt.Type("构建")
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	if uitest.TermName(ed) != "构建" {
		t.Fatalf("改名后是 %q", uitest.TermName(ed))
	}
	focused()
	a.Exec("term.closeTab")
	tt.Frame()
	if len(uitest.EdTerms(ra)) != 0 || uitest.Term(p) != nil {
		t.Fatal("关闭终端标签没关编辑器区的那个")
	}
}
