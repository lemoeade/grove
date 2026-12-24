package ui

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 子模块走一遍：文件树里两行（右边灰的"子模块" / "未初始化"），回车初始化了的那行问添加为仓库、确认后加进来跳过去，
// 再回车直接跳；仓库菜单的"子模块"列着两个、点了在树里选中；子模块检出了别的提交时 Git 栏那一项带"子模块"胶囊，
// Diff 写两次提交、有两个按钮；丢弃它先问、确认后检出回记录的；没初始化的回车问初始化，确认后检出来。
func TestSubmodules(t *testing.T) {
	// 子模块从本机路径克隆：git 2.38 起要 protocol.file.allow（只在测试的环境里开，应用里不加）
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "protocol.file.allow")
	t.Setenv("GIT_CONFIG_VALUE_0", "always")
	m, lib := testutil.SubmoduleRepo(t, "main")
	head := lib.Git("rev-parse", "HEAD")
	subRoot := filepath.Join(m.Root, "vendor", "lib")
	a, tt, wait := newUI(t, testutil.Workspace(t, m.Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", func() bool { return uitest.Idle(r)() && len(uitest.Extra(r).Subs) == 2 })

	// 文件树：两行文件，标着子模块的状态
	a.Tree().Reveal(r, "vendor/lib")
	wait("文件树", func() bool { return uitest.Files(r).Loaded && shows(tt, "lib 2") })
	a.Tree().Reveal(r, "vendor/lib") // 文件列表读到以后再选中
	rows := a.Tree().TreeRows()
	sub := func(p string) byte {
		i := slices.IndexFunc(rows, func(row app.TreeRow) bool { return row.Path == p })
		if i < 0 {
			t.Fatalf("树里没有 %s", p)
		}
		return rows[i].Sub
	}
	if sub("vendor/lib") != ' ' || sub("vendor/lib 2") != '-' || sub("README.md") != 0 {
		t.Fatalf("子模块的行：%q %q %q", sub("vendor/lib"), sub("vendor/lib 2"), sub("README.md"))
	}
	if !shows(tt, "子模块") || !shows(tt, "未初始化") {
		t.Errorf("子模块那两行右边没写状态：%q", tt.Texts())
	}
	// 没初始化的那一行：打不开的灰着、写原因
	if err := rightClickRow(tt, "lib 2"); err != nil {
		t.Fatal(err)
	}
	if m := menuWithWhy(t, tt); !slices.Contains(m, "添加为仓库（还没初始化）") || !slices.Contains(m, "在新窗口中打开（还没初始化）") || !slices.Contains(m, "初始化并更新…") {
		t.Errorf("没初始化的子模块的菜单：%q", m)
	}
	closeMenu(t, tt)
	tt.Frame()

	// 回车：问添加为仓库，确认后加进来、跳过去；再回车直接跳，不再问
	a.Tree().ClickTreeRow(true, false)
	tt.Frame()
	if a.Win().Confirming() == nil || !tt.HasText("把子模块 vendor/lib 添加为工作区里的仓库？") {
		t.Fatalf("回车没问添加：%q", tt.Texts())
	}
	mustClickRow(t, tt, "添加")
	wait("加进来", func() bool { return len(uitest.Repos(a)) == 2 && uitest.Idle(uitest.Repos(a)[1])() })
	if cur := a.Ws.Current(); cur == nil || !git.SamePath(uitest.RepoRoot(cur), subRoot) {
		t.Fatalf("没跳到子模块：%v", cur)
	}
	a.Tree().Reveal(r, "vendor/lib")
	a.Tree().ClickTreeRow(true, false)
	if a.Win().Confirming() != nil || !git.SamePath(uitest.RepoRoot(a.Ws.Current()), subRoot) {
		t.Errorf("已经加进来了还在问：%v", a.Win().Confirming())
	}
	removeRepo(t, a, tt, uitest.Repos(a)[1]) // 后面只看父仓库
	tt.Frame()

	// 仓库菜单：子模块下面两项，点了在树里选中
	open := func() {
		t.Helper()
		tt.Frame()
		rightClickBlank(t, tt)
		if !slices.Contains(shownMenu(t, tt), "更多") {
			t.Fatalf("仓库菜单：%v", shownMenu(t, tt))
		}
	}
	open()
	if err := chooseMenu(t, tt, "更多", "子模块", "vendor/lib 2 · "+git.Short(head)+" · 未初始化"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if row, ok := a.Tree().CurRow(); !ok || row.Path != "vendor/lib 2" {
		t.Errorf("菜单里点了没在树里选中：%+v", row)
	}

	// 子模块里检出别的提交：Git 栏那一项带胶囊，Diff 写两次提交
	prev := lib.Git("rev-parse", "HEAD~1")
	m.In(subRoot).Git("checkout", "-q", "HEAD~1")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("子模块变了", func() bool { return uitest.Idle(r)() && uitest.Status(r).Unstaged == 1 })
	tt.Frame()
	ch := uitest.Status(r).Changes[0]
	if ch.Sub != "C.." {
		t.Fatalf("那一项是 %+v", ch)
	}
	mustText(t, tt, "子模块") // Git 栏的胶囊
	a.Ed().OpenDiff(r, ch, true)
	note := "子模块 vendor/lib：" + git.Short(head) + " → " + git.Short(prev)
	wait("子模块的 Diff", func() bool { d := a.Ed().CurrentDoc(); return d != nil && !uitest.Loading(d) && uitest.Info(d) != "" })
	if d := a.Ed().CurrentDoc(); !uitest.Submodule(d) || uitest.Info(d) != note {
		t.Errorf("Diff：%v %q，要 %q", uitest.Submodule(d), uitest.Info(d), note)
	}
	tt.Frame()
	if !shows(tt, note) || !shows(tt, "添加为仓库…") || !shows(tt, "在新窗口中打开子模块") {
		t.Errorf("子模块的 Diff 标签里：%q", tt.Texts())
	}

	// 丢弃：先问，确认后检出回记录的那次
	a.Ops().Discard(r, ch)
	tt.Frame()
	if a.Win().Confirming() == nil || !tt.HasText("把子模块 vendor/lib 检出回记录的提交？") {
		t.Fatalf("丢弃没问：%q", tt.Texts())
	}
	mustClickRow(t, tt, "检出")
	wait("检出回来", func() bool { return uitest.Idle(r)() && uitest.Status(r).Count == 0 })
	if got := m.In(subRoot).Git("rev-parse", "HEAD"); got != head {
		t.Errorf("子模块的 HEAD 是 %s，要 %s", got, head)
	}

	// 没初始化的：回车问初始化，确认后检出来
	a.Tree().Reveal(r, "vendor/lib 2")
	a.Tree().ClickTreeRow(true, false)
	tt.Frame()
	if a.Win().Confirming() == nil || !tt.HasText("初始化并更新子模块 vendor/lib 2？") {
		t.Fatalf("没初始化的回车没问：%q", tt.Texts())
	}
	mustClickRow(t, tt, "初始化并更新")
	wait("初始化", func() bool {
		s, _ := r.Submodule("vendor/lib 2")
		return uitest.Idle(r)() && s.Inited()
	})
	if _, err := os.Stat(filepath.Join(m.Root, "vendor", "lib 2", "b.txt")); err != nil {
		t.Errorf("初始化以后没检出文件：%v", err)
	}
	tt.Frame()
	if shows(tt, "未初始化") {
		t.Error("初始化以后还写着未初始化")
	}
}

// Git 栏里子模块那一项（检出了别的提交）：它是个目录，行内没有"在编辑器中打开"（开了只是一个读失败的标签），
// 右键的"打开"灰着；丢弃、暂存照常有。
func TestSubmoduleChangeRowActions(t *testing.T) {
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "protocol.file.allow")
	t.Setenv("GIT_CONFIG_VALUE_0", "always")
	m, _ := testutil.SubmoduleRepo(t, "main")
	m.In(filepath.Join(m.Root, "vendor", "lib")).Git("checkout", "-q", "HEAD~1")
	a, tt, wait := newUI(t, testutil.Workspace(t, m.Root), "")
	a.Exec("view.git")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", func() bool { return uitest.Idle(r)() && uitest.Status(r).Unstaged == 1 })
	tt.Frame()
	if ch := uitest.Status(r).Changes[0]; ch.Sub == "" {
		t.Fatalf("那一项不是子模块：%+v", ch)
	}
	box, ok := tt.Find("lib")
	if !ok {
		t.Fatalf("Git 栏里没有子模块那一项：%q", tt.Texts())
	}
	tt.Move(box.X+box.W/2, box.Y+box.H/2)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("暂存"); !ok {
		t.Fatalf("指针在子模块那一项上没出按钮：%q", tt.Texts())
	}
	if _, ok := tt.Find("在编辑器中打开"); ok {
		t.Error("子模块那一项不该有\"在编辑器中打开\"")
	}
	if err := rightClickRow(tt, "vendor/lib"); err != nil {
		t.Fatal(err)
	}
	if !menuDisabled(t, tt, "打开") {
		t.Error("子模块那一项右键的\"打开\"该灰着")
	}
	tt.Key(0, wui.KeyEscape)

	// 它的 Diff 标签右端也没有；提交里加子模块的那一项一样认得出来
	h := m.Git("rev-parse", "HEAD")
	files, err := git.DiffFiles(t.Context(), m.Root, m.Git("rev-parse", "HEAD~1"), h)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(files, func(f git.Change) bool { return f.Path == "vendor/lib" })
	if i < 0 || files[i].Sub == "" {
		t.Fatalf("提交里的子模块没认出来：%+v", files)
	}
	for _, ch := range []git.Change{uitest.Status(r).Changes[0], files[i]} {
		a.Ed().OpenDiff(r, ch, true)
		wait("子模块的 Diff", func() bool { tt.Frame(); return tt.HasText("添加为仓库…") })
		for _, tip := range []string{"在编辑器中打开", "在编辑器里查看此版本"} {
			if _, ok := tt.Find(tip); ok {
				t.Errorf("%c 子模块的 Diff 不该有%q", ch.Code, tip)
			}
		}
	}
}
