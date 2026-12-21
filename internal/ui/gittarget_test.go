package ui

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// threeLoaded 是读完状态的三个仓库（alpha、beta、gamma），底栏关着。
func threeLoaded(t *testing.T, ws string) *uitest.Driver {
	t.Helper()
	dr := newDriver(t, ws, "")
	uitest.SetBottomBar(dr.A, false)
	for _, r := range uitest.Repos(dr.A) {
		dr.A.Repos().RefreshRepo(r, app.WhyManual)
	}
	dr.Wait("读完三个仓库", uitest.AllLoaded(dr.A))
	return dr
}

// TestPushOpenTabRepo：推送推的是开着的标签的仓库，不管它是怎么打开的（⌘P、搜索结果、切标签都不点侧栏）；
// 在侧栏里点了别的仓库，就换成那个，标题栏的分支前面写上它的名字。
func TestPushOpenTabRepo(t *testing.T) {
	alpha, beta, _, ws := testutil.ThreeRepos(t)
	for _, r := range []*testutil.Repo{alpha, beta} {
		bare := filepath.Join(t.TempDir(), "remote.git")
		r.Git("init", "-q", "--bare", bare)
		r.Git("remote", "add", "origin", bare)
		r.Git("push", "-q", "-u", "origin", strings.TrimSpace(r.Git("rev-parse", "--abbrev-ref", "HEAD")))
		r.Write("local.txt", "x\n")
		r.Git("add", "local.txt")
		r.Git("commit", "-qm", "local only")
	}
	ahead := func(r *testutil.Repo) string { return strings.TrimSpace(r.Git("rev-list", "--count", "@{u}..HEAD")) }
	dr := threeLoaded(t, ws)
	a, tt := dr.A, dr.T
	ra, rb := uitest.Repos(a)[0], uitest.Repos(a)[1]
	if a.Ws.Current() != ra {
		t.Fatalf("一开始当前仓库是 %s，应是 alpha", uitest.RepoName(a.Ws.Current()))
	}
	a.Ed().OpenFile(rb, "beta.go", true)
	tt.Frame()
	tt.Key(wui.Cmd|wui.Alt, wui.KeyP)
	dr.Wait("推送", func() bool { return ahead(alpha) == "0" || ahead(beta) == "0" })
	if ahead(beta) != "0" || ahead(alpha) != "1" {
		t.Fatalf("开着 beta.go 按 ⌥⌘P：alpha 还领先 %s，beta 还领先 %s；该推的是 beta", ahead(alpha), ahead(beta))
	}
	if a.Ws.Current() != ra {
		t.Errorf("开标签把底栏终端、历史跟的仓库换成了 %s", uitest.RepoName(a.Ws.Current()))
	}

	// 侧栏里点了 alpha：Git 命令换成它，标签还开着 beta.go，标题栏写明是哪个
	a.Exec("view.git")
	tt.Frame()
	mustClick(t, tt, "alpha")
	if a.Ws.GitRepo() != ra {
		t.Fatalf("点了 alpha 的段头，Git 命令管的还是 %s", uitest.RepoName(a.Ws.GitRepo()))
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "alpha · ") {
		t.Errorf("标题栏的分支没写仓库名：%q", tt.Texts())
	}
	// 再点一下前面那个标签（没有换标签）也算回到 beta
	_, i := a.Ed().GroupDocs(a.Ed().FocusedGroup())
	a.Ed().SelectDoc(i)
	if a.Ws.GitRepo() != rb {
		t.Errorf("点了 beta.go 的标签，Git 命令管的还是 %s", uitest.RepoName(a.Ws.GitRepo()))
	}
}

// TestStageShowsNext：Git 栏里按空格暂存，主区跟着选中换到下一个还没暂存的文件，一个都不跳过；最后一个暂存完停在它上面，
// 再按空格是取消它，不是取消前面看过的。在 Diff 里打了字没保存的先存盘，照样换到下一个。
func TestStageShowsNext(t *testing.T) {
	alpha, beta, gamma, ws := testutil.ThreeRepos(t)
	gamma.Write("gamma.md", "# 改过\n")
	beta.Write("staged.txt", "agent 暂存的\n")
	beta.Git("add", "staged.txt")
	dr := threeLoaded(t, ws)
	a, tt := dr.A, dr.T
	a.Exec("view.git")
	tt.Frame()
	shown := func() string {
		d := a.Ed().CurrentDoc()
		if d == nil {
			return ""
		}
		return uitest.Change(d).Path
	}
	e, _ := tt.Find("alpha.txt")
	tt.ClickAt(e.X+5, e.Y+5)
	dr.Wait("alpha.txt 的 Diff", func() bool { return shown() == "alpha.txt" })
	staged := func(r *testutil.Repo, p string) bool {
		return slices.Contains(strings.Fields(r.Git("diff", "--cached", "--name-only")), p)
	}
	steps := []struct {
		repo       *testutil.Repo
		path, next string
	}{{alpha, "alpha.txt", "notes.md"}, {alpha, "notes.md", "beta.go"}, {beta, "beta.go", "gamma.md"}}
	for _, st := range steps {
		if got := shown(); got != st.path {
			t.Fatalf("该看 %s，主区是 %s", st.path, got)
		}
		typed := st.path == "notes.md"
		if typed {
			d := a.Ed().CurrentDoc()
			dr.Wait("notes.md 的 Diff 能改", func() bool { return uitest.DiffEditable(d) })
			uitest.Buf(uitest.EditDoc(d)).Set("在 Diff 里打的\n")
			tt.Frame()
		}
		tt.Key(0, wui.KeySpace)
		dr.Wait("暂存 "+st.path, func() bool { return staged(st.repo, st.path) && uitest.AllLoaded(a)() && shown() != st.path })
		if got := shown(); got != st.next {
			t.Fatalf("暂存 %s 之后主区是 %s，应是下一个没暂存的 %s", st.path, got, st.next)
		}
		if got := st.repo.Git("show", ":"+st.path); typed && got != "在 Diff 里打的" {
			t.Errorf("在 Diff 里改了没保存的 %s，暂存的是 %q", st.path, got)
		}
	}
	tt.Key(0, wui.KeySpace)
	dr.Wait("暂存 gamma.md", func() bool {
		d := a.Ed().CurrentDoc()
		return staged(gamma, "gamma.md") && uitest.AllLoaded(a)() && uitest.Change(d).Kind == git.Staged
	})
	if got := shown(); got != "gamma.md" {
		t.Fatalf("最后一个暂存完，主区是 %s，应停在 gamma.md 上", got)
	}
	tt.Key(0, wui.KeySpace)
	dr.Wait("取消暂存 gamma.md", func() bool { return !staged(gamma, "gamma.md") && uitest.AllLoaded(a)() })
	if !staged(beta, "staged.txt") {
		t.Error("别处暂存的 staged.txt 被取消了")
	}
}
