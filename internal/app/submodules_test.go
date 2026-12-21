package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// submodules.go：SubmoduleDir 拒绝越界路径、.git 与外部符号链接；各子模块操作守住非法路径。
func TestSubmodulePaths(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(alpha.Root, "sym_out")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(alpha.Root, "vendor", "lib"), 0o755); err != nil {
		t.Fatal(err)
	}

	a, _ := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]

	badPaths := []string{
		"",
		".",
		"../../outside",
		"vendor/../../outside",
		".git",
		".git/modules/x",
		"vendor/.git/hooks",
		".GIT",
		"/etc/passwd",
		"sym_out",
		"sym_out/sub",
	}
	for _, p := range badPaths {
		if dir, ok := a.Ops().SubmoduleDir(r, p); ok || dir != "" {
			t.Errorf("SubmoduleDir(%q) 应被拒绝，实际 (%q, %v)", p, dir, ok)
		}
	}

	// 合法仓库内路径（已存在与尚未初始化的）均通过
	for _, p := range []string{"vendor/lib", "vendor/uninit"} {
		dir, ok := a.Ops().SubmoduleDir(r, p)
		if !ok || dir == "" {
			t.Errorf("SubmoduleDir(%q) 应放行，实际 (%q, %v)", p, dir, ok)
		}
	}

	// AddSubmoduleRepo / SubmoduleWindow / InitSubmodule / UpdateSubmodule 均拒绝非法路径
	origWs := a.Ws.WsPath

	a.Ops().AddSubmoduleRepo(r, "../../outside")
	if a.Win().Confirming() != nil || a.Win().Alerting() == nil {
		t.Fatalf("AddSubmoduleRepo 非法路径应报错且不弹确认框：confirm=%v alert=%v", a.Win().Confirming(), a.Win().Alerting())
	}
	a.Win().Dismiss(a.Win().Alerting())

	a.Ws.saying = Saying{}
	a.Ops().SubmoduleWindow(r, "../../outside")
	if a.Ws.WsPath != origWs || a.Ws.saying.Text == "" {
		t.Fatalf("SubmoduleWindow 非法路径不应切工作区或开窗：ws=%q toast=%q", a.Ws.WsPath, a.Ws.saying.Text)
	}

	a.Ws.saying = Saying{}
	a.Ops().InitSubmodule(r, ".git/evil")
	if a.Win().Confirming() != nil || a.Ws.saying.Text == "" {
		t.Fatalf("InitSubmodule 非法路径不应弹确认框：confirm=%v toast=%q", a.Win().Confirming(), a.Ws.saying.Text)
	}

	a.Ws.saying = Saying{}
	a.Ops().UpdateSubmodule(r, "../../outside")
	if a.Win().Confirming() != nil || a.Ws.saying.Text == "" {
		t.Fatalf("UpdateSubmodule 非法路径不应弹确认框：confirm=%v toast=%q", a.Win().Confirming(), a.Ws.saying.Text)
	}
}
