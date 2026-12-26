package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/cli"
	"github.com/lemoeade/grove/internal/shellrun"
	"github.com/lemoeade/grove/internal/version"
)

// 终端里的 grove 命令怎么找到开着的 Grove。单实例锁一拿到就放不掉（要到进程退出），而 grove --wait 还得留着等，
// 所以另起一个自己（cliSend）去试：有开着的就把参数交过去、退出 0；没有就退出 notRunning，锁跟着放掉，再启动 Grove。

const (
	cliSend    = "cli-send"
	notRunning = 3
)

// cliMain 是 `Grove cli <参数…>`。
func cliMain(args []string) int {
	if v := mygo.App.Version(); v != "" {
		version.App = v
	}
	exe, err := os.Executable()
	if err != nil {
		exe = os.Args[0]
	}
	return cli.Main(args, cli.Host{
		Version: version.App,
		Send: func(arg string) bool {
			if os.Getenv("WORKBENCH_STATE") != "" && os.Getenv("WORKBENCH_SINGLE") == "" { // 这样的实例不排队，找不到它
				return false
			}
			c := exec.Command(exe, cliSend, arg)
			shellrun.HideConsole(c)
			err := c.Run()
			var exit *exec.ExitError
			return err == nil || !errors.As(err, &exit) || exit.ExitCode() != notRunning
		},
		Start: func(arg string) error { return start(exe, arg) },
	}, os.Stdin, os.Stdout, os.Stderr)
}

// sendMain 是 `Grove cli-send <请求>`：mygo 交过去的是 os.Args[1:]。
func sendMain(arg string) int {
	os.Args = []string{os.Args[0], arg}
	if mygo.App.RequestSingleInstanceLock() {
		return notRunning
	}
	return 0
}

// start 带着 arg 启动 Grove。打了包的经 open，和从程序坞点开的一样（不跟着终端走）；-n：正好又有一个刚起来时也把 arg 带到，
// 由单实例锁转交。WORKBENCH_* 是开发时的，带过去。
func start(exe, arg string) error {
	if app := bundle(exe); app != "" {
		args := []string{"-n", app}
		for _, kv := range os.Environ() {
			if strings.HasPrefix(kv, "WORKBENCH_") && !strings.HasPrefix(kv, "WORKBENCH_ASKPASS_") {
				args = append(args, "--env", kv)
			}
		}
		c := exec.Command("open", append(args, "--args", arg)...)
		shellrun.HideConsole(c)
		out, err := c.CombinedOutput()
		if err != nil {
			return errors.Join(err, errors.New(strings.TrimSpace(string(out))))
		}
		return nil
	}
	c := exec.Command(exe, arg)
	shellrun.SetProcSession(c) // ⌃C 只停 grove，不停 Grove
	return c.Start()
}

// bundle 是可执行文件 exe 所在的 .app；不在包里为 ""。
func bundle(exe string) string {
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	if app := filepath.Dir(filepath.Dir(filepath.Dir(exe))); filepath.Ext(app) == ".app" {
		return app
	}
	return ""
}
