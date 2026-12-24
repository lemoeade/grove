package ui

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// TestWorktreeRows 是工作树的一行行：目录没了的排在最后、写明，点开是一句说明和"清理…"（先问）；窄了先省掉状态的词，
// 名字还是整个；指针放上去每行都有"在工作区中打开"，"审查"只在展开以后的那一行、没有文件可看时灰着写原因；
// 组头、摘要、文件各有自己的右键菜单，灰着的项写原因；列表读不出来时在那一组里说。
func TestWorktreeRows(t *testing.T) {
	r := testutil.NewRepo(t, "proj")
	r.Write("a.txt", "一\n")
	r.Commit("初始")
	side := filepath.Dir(r.Root)
	const long = "feature/checkout-flow"
	r.Git("worktree", "add", "-q", "-b", long, filepath.Join(side, "feat"))
	r.Git("worktree", "add", "-q", "-b", "same", filepath.Join(side, "same"))
	r.Git("worktree", "add", "-q", "-b", "away", filepath.Join(side, "away"))
	f := r.In(filepath.Join(side, "feat"))
	f.Write("b.txt", "二\n")
	f.Commit("工作树里的提交")
	if err := os.RemoveAll(filepath.Join(side, "away")); err != nil {
		t.Fatal(err)
	}

	a, tt, wait := newUI(t, testutil.Workspace(t, r.Root), termState(t, false))
	showGroups(a)
	a.Exec("view.git")
	pr := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(pr, app.WhyManual)
	wait("工作树列表", func() bool { return uitest.AllLoaded(a)() && len(uitest.Worktrees(pr)) == 3 })
	mustClick(t, tt, "展开 工作树")
	wait("算状态", func() bool {
		return uitest.WorktreeInfo(pr) != nil && !uitest.WorktreesLoading(pr) && tt.HasText("可合并")
	})
	menuOf := func(row string) []string {
		t.Helper()
		if err := rightClickRow(tt, row); err != nil {
			t.Fatalf("右键 %q：%v", row, err)
		}
		m := menuWithWhy(t, tt)
		closeMenu(t, tt)
		tt.Frame()
		return m
	}
	has := func(what string, m []string, items ...string) {
		t.Helper()
		for _, s := range items {
			if !slices.Contains(m, s) {
				t.Errorf("%s的菜单里没有 %q：%q", what, s, m)
			}
		}
	}

	// 目录没了的
	mustText(t, tt, "目录没了")
	away, _ := tt.Visible("away")
	for _, s := range []string{long, "same"} {
		if b, ok := tt.Visible(s); !ok || b.Y >= away.Y {
			t.Errorf("%s 该在目录没了的前面：%v %v", s, b, away)
		}
	}
	has("目录没了", menuOf("away"), "在工作区中打开（目录没了）", "在此打开终端（目录没了）", "在 Finder 中显示（目录没了）", "复制路径", "清理失效的工作树…")
	mustClickRow(t, tt, "away")
	mustText(t, tt, "目录没了，只剩 Git 里的记录")
	accessCheck(t, tt, "目录没了的工作树展开")
	mustClick(t, tt, "清理…")
	wait("清理先问", func() bool { return a.Win().Confirming() != nil })
	a.Win().Cancel()
	tt.Frame()

	// 悬停：每行都有打开，可合并的还有审查
	tt.Advance(time.Second)
	for s, review := range map[string]bool{long: true, "same": false} {
		hoverOn(t, tt, s)
		if _, ok := tt.Access("在工作区中打开"); !ok || buttons(tt, "审查") > 0 != review {
			t.Errorf("指针在 %s 上：%q", s, tt.Texts())
		}
	}

	// 展开没有改动的：审查灰着
	mustClickRow(t, tt, "same")
	wait("读 same", func() bool { return !uitest.WtExpLoading(a) && tt.HasText("0 个提交 · 0 个文件") })
	if n := buttons(tt, "审查"); n != 1 {
		t.Errorf("展开以后有 %d 个审查按钮", n)
	}
	mustClick(t, tt, "审查")
	if n := len(uitest.Docs(a)); n != 0 {
		t.Errorf("灰着的审查开了 %d 个标签", n)
	}
	has("摘要", menuOf("0 个提交 · 0 个文件"), "在工作区中打开", "移除工作树…")

	// 展开有改动的：文件有自己的菜单，点审查开标签
	tt.Advance(time.Second)
	mustClickRow(t, tt, long)
	wait("读 feat", func() bool {
		return !uitest.WtExpLoading(a) && tt.HasText("1 个提交 · 1 个文件") && shows(tt, "b.txt")
	})
	accessCheck(t, tt, "展开的工作树")
	m := menuOf("b.txt")
	has("文件", m, "在编辑器中打开", "查看此版本", "在 Finder 中显示", "复制路径", "复制仓库内路径")
	if slices.Contains(m, "移除工作树…") {
		t.Errorf("文件的菜单里不该有移除工作树：%q", m)
	}
	hoverOn(t, tt, long)
	if n := buttons(tt, "审查"); n != 1 {
		t.Errorf("展开着的那一行上又多了审查：%d 个", n)
	}
	has("组头", menuOf("收起 工作树"), "新建工作树…", "清理失效的工作树…", "刷新工作树")

	// 窄侧栏：词先没，名字还是整个。符号的名字也是"可合并"，所以数个数
	tt.Advance(time.Second)
	mustClickRow(t, tt, "same") // 选着的那行右边是按钮，换一行选
	tt.Move(900, 500)
	words := func() (n int) {
		for _, s := range tt.Texts() {
			if s == "可合并" {
				n++
			}
		}
		return n
	}
	tt.Frame()
	tt.Frame()
	full, _ := tt.Visible(long)
	wide := words()
	uitest.Layout(a).SidebarW = 240
	tt.Frame()
	tt.Frame()
	if n := words(); n != wide-1 {
		t.Errorf("窄了该只少状态的词：%d 个，原来 %d 个", n, wide)
	}
	if b, ok := tt.Visible(long); !ok || b.W < full.W-0.5 {
		t.Errorf("窄了名字被压：%v，原来 %v", b, full)
	}
	uitest.Layout(a).SidebarW = 320
	tt.Frame()
	tt.Frame()
	if n := words(); n != wide {
		t.Errorf("宽回来以后 %d 个，原来 %d 个", n, wide)
	}

	// 读不出来：展开、收着都写
	uitest.FailWorktrees(pr, errors.New("fatal: 坏了"))
	tt.Frame()
	mustText(t, tt, "工作树读不出来：fatal: 坏了")
	mustClick(t, tt, "收起 工作树")
	mustText(t, tt, "工作树读不出来：fatal: 坏了")
}

// buttons 是界面上名字叫 name 的按钮有几个。
func buttons(tt *uitest.Tester, name string) int {
	n := 0
	for _, e := range tt.AccessAll() {
		if e.Name == name && e.Role == wui.RoleButton {
			n++
		}
	}
	return n
}

// TestWorktreeTip：提示的头一句是状态，没什么可说的就没有这一句；路径写成 ~；领先、落后和没提交的处数也在；清理的原因用界面的语言。
func TestWorktreeTip(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	w := app.Worktree{Path: filepath.Join(home, "code", "feat"), Head: "0123456789abcdef", Branch: "feat"}
	tip := wtTip(w, app.WtPlain, &app.WtInfo{Dirty: 3, Ahead: 2, Behind: 1})
	want := strings.Join([]string{i18n.Tf("分支 %s", "feat"), "~/code/feat", "HEAD 0123456",
		"3 处未提交的改动", "比主工作树领先 2、落后 1 个提交"}, "\n")
	if tip != want {
		t.Errorf("提示：\n%s\n要：\n%s", tip, want)
	}
	if tip := wtTip(w, app.WtMergeable, nil); !strings.HasPrefix(tip, "可合并\n") {
		t.Errorf("有状态的头一句：%q", tip)
	}
	w.Prunable, w.PruneReason = true, "gitdir file points to non-existent location"
	if tip := wtTip(w, app.WtGone, nil); !strings.HasPrefix(tip, "目录没了，只剩 Git 里的记录\n") || strings.Contains(tip, "gitdir") {
		t.Errorf("目录没了的提示：%q", tip)
	}
}
