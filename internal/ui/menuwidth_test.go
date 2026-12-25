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
)

// 分支菜单里的上游写在右边：和分支同名的只写远程的名字，长的截短，不把分支名挤没；菜单不超过 menuMaxW，写不全的悬停
// 有全文。设了 WORKBENCH_SHOT 时顺便截图。
func TestBranchMenuWidth(t *testing.T) {
	long := "feature/" + strings.Repeat("a-very-long-branch-name-", 6) + "end"
	far := "release/" + strings.Repeat("somewhere-else-", 4) + "end"
	repo := testutil.NewRepo(t, "demo")
	repo.Write("a.txt", "1\n")
	repo.Commit("初始")
	bare := filepath.Join(t.TempDir(), "origin.git")
	repo.Git("init", "-q", "--bare", "-b", "main", bare)
	repo.Git("remote", "add", "origin", bare)
	repo.Git("push", "-q", "-u", "origin", "main")
	for _, b := range [][2]string{{long, long}, {"other", "main2"}, {"far", far}} {
		repo.Git("branch", b[0])
		repo.Git("push", "-q", "-u", "origin", b[0]+":"+b[1])
	}
	repo.Git("branch", "alone")
	repo.Git("tag", "v1")

	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("状态", uitest.Idle(r))
	tt.Frame()
	mustClickRow(t, tt, "分支 main")
	m := popMenus(t, tt)[0]
	if w := m.Panel.Bounds.W; w > menuMaxW {
		t.Errorf("菜单宽 %v", w)
	}
	item := func(m uitest.PopMenu, name string) wui.AccessInfo {
		t.Helper()
		i := slices.IndexFunc(m.Items, func(n wui.AccessInfo) bool { return n.Name == name })
		if i < 0 {
			t.Fatalf("没有 %q：%q", name, m.Names)
		}
		return m.Items[i]
	}
	for name, want := range map[string]string{
		"main":  "origin",
		"other": "origin/main2",
		"alone": "",
		long:    "origin\n" + long + "\norigin",
	} {
		if got := item(m, name).Description; got != want {
			t.Errorf("%s 右边和提示是 %q，不是 %q", name, got, want)
		}
	}
	tail, tip, _ := strings.Cut(item(m, "far").Description, "\n")
	if !strings.HasPrefix(tail, "origin/release/") || !strings.HasSuffix(tail, "…") || menuWidth(tail) > menuTailW {
		t.Errorf("长的上游该截短：%q，宽 %v", tail, menuWidth(tail))
	}
	if tip != "far\norigin/"+far {
		t.Errorf("提示 %q", tip)
	}
	if dir := os.Getenv("WORKBENCH_SHOT"); dir != "" {
		at := item(m, long).Bounds.Center()
		tt.Move(at.X, at.Y)
		writeShot(t, tt, dir, "menu-branches.png")
	}

	if err := chooseMenu(t, tt, "标签"); err != nil {
		t.Fatal(err)
	}
	if got := item(popMenus(t, tt)[1], "v1").Description; got != "刚刚" {
		t.Errorf("标签右边写着 %q", got)
	}
}
