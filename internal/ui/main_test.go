package ui

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/askpass"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
)

// TestMain 分出 askpass 模式：写命令的 GIT_ASKPASS 脚本 exec 的是 os.Executable()，测试里就是这个测试程序，
// 不分出去的话 git 要凭据时会把整套界面测试再跑一遍。
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "askpass" {
		os.Exit(askpass.Main(os.Args[2:]))
	}
	app.System = app.System.Offline()      // 不碰真的剪贴板、不上网
	app.System.LSPOptions = lspSafeOptions // 不起真的语言服务器、不跑登录 shell
	os.Exit(m.Run())
}

// lspSafeOptions 是界面测试里默认的语言服务器选项（TestMain 里装上）：起不来任何进程，PATH 里什么都没有，
// 不跑用户的登录 shell。要假服务器的测试用 uiFakeLSP 换掉。
func lspSafeOptions() lsp.Options {
	sp := lsptest.NewSpawner(lsptest.Config{})
	sp.FailWith(errors.New("测试里不起语言服务器"))
	return lsp.Options{Spawner: sp, Debounce: -1, StopTimeout: 200 * time.Millisecond,
		Env: func(context.Context) ([]string, error) { return []string{"PATH=/nonexistent"}, nil }}
}
