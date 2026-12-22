package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 搜索页的按钮和框：三个开关在搜索框里面，窄了换到框下面；页签那一行的按钮收起、展开所有文件；行号右对齐；
// 没有结果时说是哪些条件，按一下去掉它们再搜；都排除了时不提条件。
func TestSearchTools(t *testing.T) {
	r := testutil.NewRepo(t, "tools")
	r.Write("a.txt", strings.Repeat("needle\n", 12))
	r.Write("b.txt", "one needle\n")
	r.Commit("init")
	a, tt, wait := newUI(t, testutil.Workspace(t, r.Root), "")
	a.Ed().ShowSidebar(workspace.ModeSearch)
	tt.Frame()
	search := func(text string, rows int) {
		t.Helper()
		uitest.SetSearchText(a, text)
		a.Search().SearchNow()
		wait(text, func() bool { return uitest.SearchDone(a) && len(uitest.SearchRows(a)) == rows })
		tt.Frame()
	}
	search("needle", 15)

	// 开关在框里：和框同一行，窄了在框下面
	inBox := func() bool {
		box, ok := tt.Find("搜索文字")
		on, ok2 := tt.Find("区分大小写")
		if !ok || !ok2 {
			t.Fatalf("没有搜索框或开关：%q", tt.Texts())
		}
		return on.Y < box.Y+box.H && on.X >= box.X+box.W-1
	}
	if !inBox() {
		t.Error("侧栏够宽时三个开关应在搜索框里面")
	}
	uitest.Layout(a).SidebarW = 180
	tt.Frame()
	tt.Frame()
	if inBox() {
		t.Error("侧栏 180 宽时三个开关应在搜索框下面")
	}
	uitest.Layout(a).SidebarW = 280
	tt.Frame()
	tt.Frame()

	// 行号右对齐：一位的和两位的右边齐
	tt.SetScale(2)
	edge := func(line int) float32 {
		b, ok := tt.Find(fmt.Sprintf("结果 a.txt:%d:1", line))
		if !ok {
			t.Fatalf("没有第 %d 行：%q", line, tt.Texts())
		}
		img := tt.Image()
		return float32(inkRunsOver(img, b, 2, img.RGBAAt(4, int((b.Y+b.H/2)*2)), 3, 60)[0].x1) / 2
	}
	if one, two := edge(3), edge(12); abs32(one-two) > 1 {
		t.Errorf("第 3 行的行号到 %.1f，第 12 行的到 %.1f，应右对齐", one, two)
	}

	mustClick(t, tt, "收起所有文件")
	if n := len(uitest.SearchRows(a)); n != 2 {
		t.Fatalf("收起所有文件以后 %d 行，应是 2", n)
	}
	mustClick(t, tt, "展开所有文件")
	if n := len(uitest.SearchRows(a)); n != 15 {
		t.Fatalf("展开所有文件以后 %d 行，应是 15", n)
	}

	// 没有结果：条件写出来，去掉再搜就有了
	mustClick(t, tt, "区分大小写")
	search("NEEDLE", 0)
	texts := tt.Texts()
	if i := slices.Index(texts, "没有结果"); i < 0 || texts[i+1] != "区分大小写" { // 开关的名字也是这几个字，看紧跟着标题的那句
		t.Errorf("没有结果时没说开着区分大小写：%q", tt.Texts())
	}
	mustClick(t, tt, "去掉条件再搜")
	wait("去掉条件", func() bool { return uitest.SearchDone(a) && len(uitest.SearchRows(a)) == 15 })
	if uitest.SearchQuery(a).CaseSensitive {
		t.Error("去掉条件以后区分大小写还开着")
	}
	tt.Frame()
	search("nothing like this", 0)
	mustText(t, tt, "没有结果")
	if tt.HasText("去掉条件再搜") {
		t.Error("没有条件时不该有“去掉条件再搜”")
	}

	// 都排除了
	search("needle", 15)
	for range 2 {
		a.Search().DismissFile(uitest.SearchRowMatch(uitest.SearchRows(a)[0]))
	}
	tt.Frame()
	mustText(t, tt, "结果都排除了")
}

// 窄侧栏里提交按钮写短的，读屏和提示还是整句。
func TestCommitLabelNarrow(t *testing.T) {
	r := testutil.NewRepo(t, "narrow")
	r.Write("base.txt", "x\n")
	r.Commit("init")
	for i := range 12 {
		r.Write(fmt.Sprintf("f%02d.txt", i), "x\n")
	}
	a, tt, wait := newUI(t, testutil.Workspace(t, r.Root), "")
	a.Ed().ShowSidebar(workspace.ModeGit)
	repo := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(repo, app.WhyManual)
	wait("状态", uitest.Idle(repo))
	short := func(w float32) bool {
		uitest.Layout(a).SidebarW = w
		for range 3 {
			tt.Frame()
		}
		mustText(t, tt, "提交全部 12 个文件")
		return slices.Contains(tt.Texts(), "提交 12 个")
	}
	if short(280) {
		t.Error("280 宽时放得下整句")
	}
	if !short(180) {
		t.Errorf("180 宽时应写短的：%q", tt.Texts())
	}
}
