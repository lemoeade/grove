package ui

import (
	"bytes"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 窗口矮、Git 栏行多时侧栏的底边在状态栏上面：原来段切换下面那列是 Fill()（高 100%），比剩下的地方高出段切换那一行，
// Git 栏滚到底最后的提交框、文件页底部的筛选框都压在状态栏下面。（提交框现在挪到了改动上面：滚到底看最后一个文件。）
func TestSidebarFits(t *testing.T) {
	repo := testutil.NewRepo(t, "tall")
	repo.Write("a.txt", "a\n")
	repo.Commit("初始提交")
	for i := range 60 {
		repo.Write(fmt.Sprintf("f%02d.txt", i), "x\n")
	}
	ws := testutil.Workspace(t, repo.Root)
	a, tt, wait := newUI(t, ws, "")
	uitest.SetBottomBar(a, false) // 不起 shell
	const h = 480
	tt.SetSize(1000, h)
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	status := float32(h - statusHeight)
	fits := func(what, s string) {
		t.Helper()
		rc, ok := tt.Find(s)
		if !ok || rc.H <= 0 {
			t.Fatalf("%s：没有 %q: %q", what, s, tt.Texts())
		}
		if rc.Y+rc.H > status {
			t.Errorf("%s：%q 的底边 %.1f 在状态栏（%.1f）下面", what, s, rc.Y+rc.H, status)
		}
	}

	a.Ed().ShowSidebar(workspace.ModeFiles)
	tt.Frame()
	fits("文件页", i18n.T("筛选文件"))

	a.Ed().ShowSidebar(workspace.ModeGit)
	tt.Frame()
	// 提交框在改动上面：文件再多，不滚也看得见
	fits("Git 栏顶上", i18n.Tf("提交 %s 的改动…", uitest.RepoName(r)))
	last := "f59.txt"
	tt.Move(100, 200)
	tt.Scroll(100, 200, 0, 100000)
	wait("Git 栏滚到底", func() bool { rc, ok := tt.Find(last); return ok && rc.H > 0 })
	fits("Git 栏滚到底", last)
	if dir := os.Getenv("WORKBENCH_SHOT"); dir != "" { // 矮窗口里 Git 栏滚到底：最后一行在状态栏上面
		savePNG(t, filepath.Join(dir, "fix-gitbar-bottom.png"), tt.Image())
	}
}

// 标签多了标签条横着滚：mygo 自己的 6 pt 滚动条（原来盖在标签的字上）裁掉了，指针在标签条上时底边有一条 2 pt 的细条；
// 换了当前标签（新开的、后退回去的）会滚到看得见。
func TestTabStripScroll(t *testing.T) {
	repo := testutil.NewRepo(t, "strip")
	for i := range 20 {
		repo.Write(fmt.Sprintf("file-%02d.go", i), "package x\n")
	}
	repo.Commit("初始提交")
	ws := testutil.Workspace(t, repo.Root)
	a, tt, wait := newUI(t, ws, "")
	uitest.SetBottomBar(a, false) // 不起 shell
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	for i := range 20 {
		a.Ed().OpenFile(r, fmt.Sprintf("file-%02d.go", i), true)
	}
	wait("20 个标签", func() bool { return len(uitest.Docs(a)) == 20 && !uitest.Loading(uitest.Docs(a)[19]) })
	tt.Frame()
	tabBox := func(name string) image.Rectangle {
		rc, _ := tt.Visible(i18n.Tf("标签 %s", name))
		return image.Rect(int(rc.X), int(rc.Y), int(rc.X+rc.W), int(rc.Y+rc.H))
	}
	last := tabBox("file-19.go")
	if last.Empty() || !tabBox("file-00.go").Empty() || wsOf(a.W, a.Ws).group(a.Ed().FocusedGroup()).strip.MaxX() <= 0 {
		t.Fatalf("新开的最后一个标签应滚进视图、第一个滚出去: 最后 %v 第一 %v MaxX %.0f", last, tabBox("file-00.go"), wsOf(a.W, a.Ws).group(a.Ed().FocusedGroup()).strip.MaxX())
	}

	// 指针在标签条上：底边 2 pt 是细条（一长段深一点的像素），往上 3–9 pt（原来 6 pt 滚动条的地方）没有
	bottom := (last.Min.Y+last.Max.Y)/2 + headerHeight/2
	run := func(y int) int {
		img, longest, n := tt.Image(), 0, 0
		for x := 300; x < last.Max.X; x++ {
			if c := img.RGBAAt(x, y); c.R < 205 && c.G < 205 && c.B < 210 {
				n++
				longest = max(longest, n)
			} else {
				n = 0
			}
		}
		return longest
	}
	if n := run(bottom - 1); n > 40 {
		t.Errorf("指针不在标签条上时不该有细条，底边有 %d px 深色", n)
	}
	tt.Move(float32(last.Min.X-150), float32(bottom-headerHeight/2))
	tt.Frame()
	if n := run(bottom - 1); n < 100 {
		t.Errorf("指针在标签条上时底边应有细条，只有 %d px 深色", n)
	}
	for y := bottom - 9; y < bottom-3; y++ {
		if n := run(y); n > 40 {
			t.Errorf("标签条底边往上 %d pt 有 %d px 深色：mygo 的滚动条没裁掉", bottom-y, n)
		}
	}
	if dir := os.Getenv("WORKBENCH_SHOT"); dir != "" { // 标签挤不下、指针在标签条上：底边的细条
		savePNG(t, filepath.Join(dir, "fix-tabstrip.png"), tt.Image())
	}

	// 换到第一个标签（后退、命令面板这样不点标签换过去的）：滚回最左
	a.Ed().SelectDoc(0)
	tt.Frame()
	if uitest.DocSel(a) != 0 || tabBox("file-00.go").Empty() || wsOf(a.W, a.Ws).group(a.Ed().FocusedGroup()).strip.X() != 0 {
		t.Errorf("换到第一个标签后它应滚进视图: 当前 %d 框 %v X %.0f", uitest.DocSel(a), tabBox("file-00.go"), wsOf(a.W, a.Ws).group(a.Ed().FocusedGroup()).strip.X())
	}

	// 换到右边露不出来的一个：滚到看得见时右边让出淡下去的那一段，它自己不淡
	a.Ed().SelectDoc(12)
	tt.Frame()
	if box, next := tabBox("file-12.go"), tabBox("file-13.go"); box.Empty() || next.Dx() < stripFade-1 {
		t.Errorf("file-12 %v 右边该留出 %d，后面的标签只露出 %v", box, stripFade, next)
	}

	// 挤不下时标签条后面有“全部标签”：选哪个就换到哪个；放得下就没有这个按钮
	mustClick(t, tt, "全部标签")
	if err := chooseMenu(t, tt, "file-03.go"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if uitest.DocSel(a) != 3 || tabBox("file-03.go").Empty() {
		t.Errorf("从“全部标签”选了 file-03.go，当前是 %d、框 %v", uitest.DocSel(a), tabBox("file-03.go"))
	}
	for len(uitest.Docs(a)) > 2 {
		a.Ed().CloseDoc(uitest.Docs(a)[2])
	}
	tt.Frame()
	tt.Frame()
	if rc, ok := tt.Find("全部标签"); ok {
		t.Errorf("两个标签放得下，不该有“全部标签”：%v", rc)
	}
}

// 分了屏时一眼看得出键盘在哪组：那组的当前标签顶上是 activeLine，别的组的是灰的（offInk）；换一组跟着换。
func TestTabTopLine(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	d := a.Ed().OpenFile(r, "a.txt", true)
	d2 := a.Ed().OpenFile(r, "README.md", true)
	wait("读两个文件", func() bool { return !uitest.Loading(d) && !uitest.Loading(d2) })
	a.Exec("view.splitRight")
	tt.Frame()
	tt.Frame()
	check := func(front, back string) {
		t.Helper()
		img := tt.Image()
		at := func(name string) style.Color {
			rc, ok := tt.Visible(i18n.Tf("标签 %s", name))
			if !ok {
				t.Fatalf("没有标签 %s", name)
			}
			c := img.RGBAAt(int(rc.X+rc.W/2), int(rc.Y))
			return style.RGB(c.R, c.G, c.B)
		}
		th := lightTheme()
		if f, b := at(front), at(back); f != activeLine(th) || b != offInk(th) {
			t.Errorf("键盘在 %s：它顶上 %v（应 %v），%s 顶上 %v（应 %v）", front, f, activeLine(th), back, b, offInk(th))
		}
	}
	check("README.md", "a.txt")
	a.Ed().FocusGroup(a.Ed().GroupOf(d))
	tt.Frame()
	check("a.txt", "README.md")
}

// 提示出着的时候移到旁边的元素上，新的提示马上出来，第一帧就在它该在的地方：以前先盖在侧栏的页签上、下一帧才跳到下面。
// 逐帧比画面（Move 自己画一帧）：Find 和读屏树给的是排版以后的位置，看不出这一帧画错了。
func TestTipsSwitchInPlace(t *testing.T) {
	repo := testutil.NewRepo(t, "tips")
	for _, f := range []string{"a.txt", "b.txt", "x1.txt", "x2.txt", "x3.txt"} {
		repo.Write(f, "a\n")
	}
	repo.Commit("初始提交")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	uitest.SetBottomBar(a, false) // 不起 shell
	uitest.SetRightBar(a, false)  // 历史没读完时在转圈，每一帧都不一样
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	for _, f := range []string{"a.txt", "b.txt"} {
		d := a.Ed().OpenFile(r, f, true)
		wait("读 "+f, func() bool { return !uitest.Loading(d) })
	}
	a.Ed().ShowSidebar(workspace.ModeFiles)
	wait("文件树", func() bool { return tt.HasText("x3.txt") })

	for _, names := range [][]string{
		{i18n.T("文件"), i18n.T("搜索"), "Git", i18n.T("大纲"), "Git", i18n.T("新建文件…"), i18n.T("新建文件夹…")},
		{i18n.Tf("标签 %s", "a.txt"), i18n.Tf("标签 %s", "b.txt")},
		{"x1.txt", "x2.txt", "x3.txt", "x1.txt"}, // 文件树的行
	} {
		tt.Move(0, 0)
		tt.Advance(time.Second)
		for i, name := range names {
			b, ok := tt.Find(name)
			if !ok {
				t.Fatalf("没有 %q: %q", name, tt.Texts())
			}
			tt.Move(b.X+min(b.W/2, 20), b.Y+b.H/2)
			if i == 0 {
				tt.Advance(time.Second)
			}
			first := tt.Image()
			tip, ok := tt.AccessByRole(wui.RoleTooltip, "")
			if !ok || tip.Bounds.H < 10 {
				t.Fatalf("移到 %q 上没有提示，或读屏拿不到它的框：%v", name, tip.Bounds)
			}
			if gap := tip.Bounds.Y - b.Y - b.H; b.Y < tipBelowY && (gap < tipGap-0.5 || gap > tipGap+0.5) { // 两行的（文件标签）也是
				t.Errorf("%q 的提示离它 %.1f，应该是 %d：元素 %v 提示 %v", name, gap, tipGap, b, tip.Bounds)
			}
			for range 5 {
				tt.Tester.Frame()
			}
			if last := tt.Image(); !bytes.Equal(first.Pix, last.Pix) {
				t.Errorf("移到 %q 上，提示的第一帧和后来的不一样（跳了一下）", name)
				if dir := os.Getenv("WORKBENCH_SHOT"); dir != "" {
					savePNG(t, filepath.Join(dir, fmt.Sprintf("tip-first-%d-%d.png", len(names), i)), first)
					savePNG(t, filepath.Join(dir, fmt.Sprintf("tip-last-%d-%d.png", len(names), i)), last)
				}
			}
		}
	}
}

// 紧贴标题栏下面的元素（侧栏的 文件 | 搜索 | Git、标签条上的标签、右栏的 当前仓库 | 所有仓库）提示往下弹，
// 不盖住红绿灯和标题栏；每一段有自己的提示（带快捷键）。靠下的元素（Git 栏分组标题上的按钮）照旧往上弹。
func TestTipsBelowTitleBar(t *testing.T) {
	repo := testutil.NewRepo(t, "tips")
	repo.Write("src/deep/a.txt", "a\n")
	repo.Commit("初始提交")
	repo.Write("new.txt", "没跟踪\n")
	ws := testutil.Workspace(t, repo.Root, testutil.NewRepo(t, "other").Root)
	a, tt, wait := newUI(t, ws, "")
	uitest.SetBottomBar(a, false) // 不起 shell
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	d := a.Ed().OpenFile(r, "src/deep/a.txt", true)
	wait("读 a.txt", func() bool { return !uitest.Loading(d) })
	a.UseRepo(r)
	wait("历史", func() bool { return uitest.HistLoaded(app.HistOf(r)) })

	// hover 把指针停在 anchor（Find 得到的字或名字）上，等提示出来，返回两者的框
	hover := func(anchor, tip string) (wui.Rect, wui.Rect) {
		t.Helper()
		tt.Move(0, 0)
		tt.Advance(time.Second) // 上一个提示收掉、过了"接着就出"的 0.4 s
		tt.Frame()
		ar, ok := tt.Find(anchor)
		if !ok || ar.W <= 0 {
			t.Fatalf("没有 %q: %q", anchor, tt.Texts())
		}
		tt.Move(ar.X+min(ar.W/2, 20), ar.Y+ar.H/2)
		tt.Frame()
		tt.Advance(700 * time.Millisecond)
		tt.Frame()
		tr, ok := tt.Find(tip)
		if !ok || tr.W <= 0 {
			t.Fatalf("停在 %q 上没有提示 %q: %q", anchor, tip, tt.Texts())
		}
		return ar, tr
	}
	below := func(anchor, tip string) {
		t.Helper()
		ar, tr := hover(anchor, tip)
		if tr.Y < ar.Y+ar.H || tr.Y < barHeight {
			t.Errorf("%q 的提示 %q 应在它下面（标题栏下沿 %d）：元素 %v 提示 %v", anchor, tip, barHeight, ar, tr)
		}
	}

	a.Ed().ShowSidebar(workspace.ModeFiles)
	tt.Frame()
	below(i18n.T("文件"), app.Tip(i18n.T("文件"), "view.files"))
	if dir := os.Getenv("WORKBENCH_SHOT"); dir != "" { // 侧栏"文件"那段的提示在它下面、红绿灯露着
		savePNG(t, filepath.Join(dir, "fix-tip-below.png"), tt.Image().SubImage(image.Rect(0, 0, 480, 140)))
	}
	below(i18n.T("搜索"), app.Tip(i18n.T("搜索"), "view.search"))
	below("Git", app.Tip("Git", "view.git"))
	below(i18n.Tf("标签 %s", "a.txt"), tabTip(a.Ed().CurrentDoc()))
	// 右栏的 当前仓库 | 所有仓库 在面板头下面一行，提示照常在上面，只要不进标题栏
	if ar, tr := hover(i18n.T("所有仓库"), i18n.T("所有仓库：各仓库的提交按时间合并（否则只看当前仓库）")); tr.Y < barHeight {
		t.Errorf("%q 的提示盖到了标题栏（下沿 %d）：元素 %v 提示 %v", i18n.T("所有仓库"), barHeight, ar, tr)
	}

	a.Ed().ShowSidebar(workspace.ModeGit)
	tt.Frame()
	label := i18n.T("暂存所有未暂存的改动")
	tt.Move(0, 0)
	tt.Advance(time.Second)
	tt.Frame()
	hoverOn(t, tt, "收起 改动") // 按钮指针在这一行上才有，hover 先把指针挪开就没了
	ar, ok := tt.Find(label)
	if !ok {
		t.Fatalf("没有 %q: %q", label, tt.Texts())
	}
	tt.Move(ar.X+ar.W/2, ar.Y+ar.H/2)
	tt.Frame()
	tt.Advance(700 * time.Millisecond)
	tt.Frame()
	tr, ok := tt.Find(i18n.T("暂存所有未暂存的改动，含未跟踪的文件（git add -A；有冲突时只暂存这些文件，冲突的不动）"))
	if !ok {
		t.Fatalf("停在 %q 上没有提示: %q", label, tt.Texts())
	}
	if tr.Y+tr.H > ar.Y {
		t.Errorf("Git 栏里 %q 的提示应照旧在上面：元素 %v 提示 %v", label, ar, tr)
	}
}
