package ui

import (
	"os"
	"testing"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/askpass"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/testutil"
)

// TestMain 分出 askpass 模式：写命令的 GIT_ASKPASS 脚本 exec 的是 os.Executable()，测试里就是这个测试程序，
// 不分出去的话 git 要凭据时会把整套界面测试再跑一遍。
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "askpass" {
		os.Exit(askpass.Main(os.Args[2:]))
	}
	app.System = app.System.Offline()           // 不碰真的剪贴板、不上网
	app.System.LSPOptions = lsptest.SafeOptions // 不起真的语言服务器、不跑登录 shell
	os.Exit(testutil.Run(m))
}
