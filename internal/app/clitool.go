package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/lemoeade/grove/internal/cli"
	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/lsp"
)

// 命令"安装命令行工具 grove"：把调 Grove 自己的脚本放进 PATH（cli.Install 挑地方），不要管理员权限，别的程序占着的不碰。

// cliCommands 是应用菜单里装 grove 命令的那一项。
func cliCommands() []*Command {
	return []*Command{{ID: "app.installCLI", Title: "安装命令行工具 grove", Writes: true, Group: AppGroup,
		Enabled: func(*App) bool { return runtime.GOOS != "windows" }, Run: func(a *App) { a.Space().InstallCLI() }}}
}

// InstallCLI 在后台装，装好了说装在哪。
func (sp SpaceMod) InstallCLI() {
	type done struct {
		path   string
		onPath bool
	}
	shell, install := sp.a.W.Shared.Settings.Shell, sp.a.W.Proc.InstallCLI
	core.Go(keepScope(sp.a), func(ctx context.Context) (done, error) {
		p, on, err := install(ctx, shell)
		return done{p, on}, err
	}, func(d done, err error) {
		var taken cli.ErrTaken
		switch {
		case errors.As(err, &taken):
			sp.a.SayNot(i18n.Tf("没装：%s 是别的程序", taken.Path))
		case errors.Is(err, cli.ErrMoved):
			sp.a.SayNot(i18n.T("没装：先把 Grove 放进“应用程序”文件夹再打开"))
		case err != nil:
			sp.a.Fail(i18n.T("安装命令行工具失败"), err)
		case d.onPath:
			sp.a.Say(i18n.Tf("装好了 %s，在新开的终端里用 grove 打开文件", d.path))
		default:
			sp.a.Say(i18n.Tf("装好了 %s；把 %s 加进 PATH 才能直接用 grove", d.path, filepath.Dir(d.path)))
		}
	})
}

// installCLI 是 Process.InstallCLI 真的那份：PATH 看登录 shell 的，从访达打开的应用自己的 PATH 里没有 Homebrew 那些。
func installCLI(ctx context.Context, shell string) (string, bool, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", false, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false, err
	}
	env, _ := (&lsp.LoginEnv{Shell: shell}).Get(ctx) // 取不到时是本进程的环境
	path := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			path = v
		}
	}
	return cli.Install(exe, filepath.SplitList(path), home)
}
