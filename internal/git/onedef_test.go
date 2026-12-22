package git

import (
	"regexp"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// git 只从这个包里起：读的走 Run / RunCtx（盖掉会改输出的用户配置、不拿可拿可不拿的锁），写的走 RunOp（不交互、能取消）。
// 别处自己 exec 一个，就少了这些；自己拆 git 列的冲突、自己找 .git 目录的，也用这里的。
func TestOneDefinition(t *testing.T) {
	t.Parallel()
	testutil.OneDefinition(t, "internal/git",
		testutil.OneDef{Re: regexp.MustCompile(`exec\.Command(Context)?\((\w+, )?"git"`), Use: "git.Run / git.RunCtx / git.RunOp"},
		testutil.OneDef{Re: regexp.MustCompile(`"ls-files",.*"-u"`), Use: "git.Unmerged"},
		testutil.OneDef{Re: regexp.MustCompile(`"--absolute-git-dir"|"--git-common-dir"`), Use: "git.GitDirsCtx"})
}
