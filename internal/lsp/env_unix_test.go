//go:build unix

package lsp

import (
	"testing"

	"github.com/lemoeade/grove/internal/shellrun"
)

// 没指定 shell 时取环境用的和终端、格式化用的是同一个（shellrun.Default）；指定了用指定的。
func TestLoginEnvShell(t *testing.T) {
	for _, sh := range []string{"", "/opt/homebrew/bin/fish"} {
		t.Setenv("SHELL", sh)
		if got := (&LoginEnv{}).shell(); got == "" || got != shellrun.Default() {
			t.Errorf("$SHELL=%q：取环境用 %q，shellrun.Default() 是 %q", sh, got, shellrun.Default())
		}
	}
	if got := (&LoginEnv{Shell: "/bin/dash"}).shell(); got != "/bin/dash" {
		t.Errorf("指定了 shell：%q", got)
	}
}
