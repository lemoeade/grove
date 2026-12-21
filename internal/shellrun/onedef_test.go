package shellrun

import (
	"regexp"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// 起子进程的这几条规矩只在这个包里写一遍：没指定时用哪个 shell、给进程组发信号。别处再写出系统自带的 shell 的路径，
// 或者在 kill 那里自己给进程号取负，这里就不过。
func TestOneDefinition(t *testing.T) {
	testutil.OneDefinition(t, "internal/shellrun",
		testutil.OneDef{Re: regexp.MustCompile(`"/bin/zsh"|"/bin/bash"|"(?i:cmd\.exe)"`), Use: "shellrun.Default / shellrun.System"},
		testutil.OneDef{Re: regexp.MustCompile(`\b(syscall|unix)\.Kill\(\s*-`), Use: "shellrun.KillGroup / shellrun.SignalGroup（不到 2 的进程号它不发）"},
		testutil.OneDef{Re: regexp.MustCompile(`\bexec\.ErrWaitDelay\b`), Use: "shellrun.Succeeded"})
}
