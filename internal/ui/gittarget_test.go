package ui

import (
	"path/filepath"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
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
		t.Fatalf("一开始当前仓库是 %s，应是 alpha", a.Ws.Current().Name)
	}
	a.Ed().OpenFile(rb, "beta.go", true)
	tt.Frame()
	tt.Key(wui.Cmd|wui.Alt, wui.KeyP)
	dr.Wait("推送", func() bool { return ahead(alpha) == "0" || ahead(beta) == "0" })
	if ahead(beta) != "0" || ahead(alpha) != "1" {
		t.Fatalf("开着 beta.go 按 ⌥⌘P：alpha 还领先 %s，beta 还领先 %s；该推的是 beta", ahead(alpha), ahead(beta))
	}
	if a.Ws.Current() != ra {
		t.Errorf("开标签把底栏终端、历史跟的仓库换成了 %s", a.Ws.Current().Name)
	}

	// 侧栏里点了 alpha：Git 命令换成它，标签还开着 beta.go，标题栏写明是哪个
	a.Exec("view.git")
	tt.Frame()
	mustClick(t, tt, "alpha")
	if a.Ws.GitRepo() != ra {
		t.Fatalf("点了 alpha 的段头，Git 命令管的还是 %s", a.Ws.GitRepo().Name)
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "alpha · ") {
		t.Errorf("标题栏的分支没写仓库名：%q", tt.Texts())
	}
	// 再点一下前面那个标签（没有换标签）也算回到 beta
	_, i := a.Ed().GroupDocs(a.Ed().FocusedGroup())
	a.Ed().SelectDoc(i)
	if a.Ws.GitRepo() != rb {
		t.Errorf("点了 beta.go 的标签，Git 命令管的还是 %s", a.Ws.GitRepo().Name)
	}
}
