package ui

import (
	"slices"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 只用键盘把改动一处处暂存掉：⌘K ⌥⌘S 暂存当前那处（不弹提示、下一处接着是当前的），最后一处暂存完停在原处写着
// "都暂存了"和下一个文件的按钮，J 走过去；没有一处处可分的（图片、新文件）整个文件暂存；丢弃能撤销；取消暂存在
// 已暂存的 Diff 里；菜单里也有。临时仓库。
func TestChangeKeys(t *testing.T) {
	repo := testutil.NewRepo(t, "keys")
	lines := testutil.DemoLines()
	repo.Write("a.txt", strings.Join(lines, "\n")+"\n")
	repo.Write("b.bin", "a\x00b")
	repo.Write("c.txt", strings.Join(lines, "\n")+"\n")
	repo.Commit("初始提交")
	lines[2], lines[29] = "第 3 行（改过）", "第 30 行（改过）"
	changed := strings.Join(lines, "\n") + "\n"
	repo.Write("a.txt", changed)
	repo.Write("b.bin", "a\x00c")
	repo.Write("c.txt", changed)
	repo.Write("n.txt", "新的\n")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	open := func(k git.Kind, code byte, p string) *docs.Doc {
		t.Helper()
		a.Ed().OpenDiff(r, git.Change{Kind: k, Code: code, Path: p}, true)
		wait("读 "+p, func() bool {
			d := a.Ed().CurrentDoc()
			return d != nil && uitest.Rel(d) == p && !uitest.Loading(d)
		})
		tt.Frame()
		focusNewSide(t, tt, a.Ed().CurrentDoc())
		tt.Key(0, wui.KeyEscape) // 收掉光标，J / K 才是跳改动
		tt.Frame()
		return a.Ed().CurrentDoc()
	}
	chord := func(m wui.Modifiers, k wui.Key) {
		t.Helper()
		tt.Key(wui.Cmd, wui.KeyK)
		tt.Frame()
		if !tt.HasText("⌘K") {
			t.Errorf("状态栏没写在等 ⌘K 后面的键：%q", tt.Texts())
		}
		tt.Key(m, k)
		tt.Frame()
	}
	stage := func() { t.Helper(); chord(wui.Cmd|wui.Alt, wui.KeyS) }
	staged := func() string { return strings.TrimSpace(repo.Git("diff", "--cached", "--name-only")) }

	d := open(git.Unstaged, 'M', "a.txt")
	stage()
	wait("暂存第一处", func() bool {
		return uitest.Idle(r)() && uitest.Status(r).Staged == 1 && len(uitest.DiffModel(d).Hunks()) == 1
	})
	tt.Frame()
	if i, in := edViewOf(d).diff.HunkNav().Current(); i != 0 || !in || uitest.Toast(a) != "" {
		t.Errorf("暂存以后当前是第 %d 处 %v，提示 %q", i, in, uitest.Toast(a))
	}
	if !shows(tt, "暂存这一块") {
		t.Error("下一处上没有按钮")
	}
	stage()
	wait("a.txt 都暂存了", func() bool { tt.Frame(); return uitest.Idle(r)() && tt.HasText("这个文件的改动都暂存了") })
	if !shows(tt, "下一个文件：b.bin（J）") {
		t.Errorf("没有下一个文件的按钮：%q", tt.Texts())
	}

	tt.Key(0, wui.KeyJ) // 键盘还在：走到图片、二进制的
	wait("J 到 b.bin", func() bool { d := a.Ed().CurrentDoc(); return uitest.Rel(d) == "b.bin" && !uitest.Loading(d) })
	tt.Frame()
	tt.Frame()
	for _, zen := range []bool{true, false} { // 窗口的组合键在卡片上也认，之后键盘还在卡片上
		if chord(0, wui.KeyZ); a.Win().ZenOn() != zen {
			t.Errorf("卡片上 ⌘K Z 之后禅模式 %v", !zen)
		}
		tt.Frame()
	}
	stage()
	wait("暂存 b.bin", func() bool { tt.Frame(); return uitest.Idle(r)() && tt.HasText("这个文件的改动都暂存了") })
	if got := staged(); got != "a.txt\nb.bin" {
		t.Fatalf("暂存区里是 %q", got)
	}
	mustClick(t, tt, "下一个文件：c.txt（J）")
	wait("到 c.txt", func() bool { d := a.Ed().CurrentDoc(); return uitest.Rel(d) == "c.txt" && !uitest.Loading(d) })
	d = a.Ed().CurrentDoc()
	wait("能改了", func() bool { tt.Frame(); return uitest.DiffEditable(d) })

	// 丢弃当前那处：不问，⌘Z 撤销；做不了的说为什么
	chord(wui.Cmd, wui.KeyR)
	if got := uitest.DiffNew(d).String(); strings.Contains(got, "第 3 行（改过）") || a.Win().Confirming() != nil {
		t.Errorf("丢弃第一处以后：%v", tt.Texts())
	}
	tt.Key(wui.Cmd, wui.KeyZ)
	tt.Frame()
	if got := uitest.DiffNew(d).String(); got != changed {
		t.Error("⌘Z 没撤销丢弃")
	}
	tt.Key(0, wui.KeyJ) // 没放过光标：还是跳改动，不是打字
	tt.Type("j")
	tt.Frame()
	if got := uitest.DiffNew(d).String(); got != changed {
		t.Error("撤销以后 J 打进文件里了")
	}
	chord(wui.Cmd, wui.KeyN)
	if !tt.HasText("这些改动还没暂存") {
		t.Errorf("未暂存的按取消暂存：%q", uitest.Toast(a))
	}

	// 新文件：整个文件，右键菜单里也有；走完了是前面的那个
	d = open(git.Untracked, '?', "n.txt")
	g := edViewOf(d).diff
	row := slices.IndexFunc(g.Rows(), func(r ged.Row) bool { return r.Kind != ged.Fold })
	tt.RightClickAt(g.LineX(1)+30, g.Bounds().Y+g.RowTop(row)+g.RowHeight()/2-g.ScrollY)
	tt.Frame()
	if m := shownMenu(t, tt); !slices.Contains(m, "暂存（git add）") || !slices.Contains(m, "删除文件…") {
		t.Errorf("新文件的菜单里没有暂存、删除：%q", m)
	}
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	stage()
	wait("暂存新文件", func() bool { tt.Frame(); return uitest.Idle(r)() && tt.HasText("这个文件的改动都暂存了") })
	if shows(tt, "上一个文件：a.txt（K）") {
		t.Error("这一组走完了，不该把人带回去")
	}

	// 已暂存的：取消暂存当前那处
	d = open(git.Staged, 'M', "a.txt")
	chord(wui.Cmd, wui.KeyN)
	wait("取消暂存第一处", func() bool { return uitest.Idle(r)() && len(uitest.DiffModel(d).Hunks()) == 1 })
	if out := repo.Git("diff", "--cached", "--", "a.txt"); strings.Contains(out, "第 3 行（改过）") || !strings.Contains(out, "第 30 行（改过）") {
		t.Errorf("取消暂存以后：\n%s", out)
	}
}
