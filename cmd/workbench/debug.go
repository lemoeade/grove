package main

import (
	"log"
	"os"
	"time"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/app"
)

// 这个文件是开发、测试、量内存用的环境变量（AGENTS.md 里列着）在启动时做的事。写着“仅开发构建”的在正式包里不管用：
// mygo.IsDev 在 mygo build 时编译成 false（改环境变量也打不开），go run、mygo dev、mygo build -debug 是 true。

// debugSecond（量内存）：WORKBENCH_SECOND=<工作区> 启动时再开一个窗口；WORKBENCH_SECOND_CLOSE=<时长> 过这么久把它关掉
// （看关掉的窗口占的内存还不还回来）。
func debugSecond(wins *app.Windows, a *app.App) {
	if p := os.Getenv("WORKBENCH_SECOND"); p != "" {
		if b := wins.Open(p, nil); b != nil && b != a {
			if d, err := time.ParseDuration(os.Getenv("WORKBENCH_SECOND_CLOSE")); err == nil {
				bw := b.W.Win
				time.AfterFunc(d, func() { bw.Update(bw.Close) })
			}
		}
	}
}

// debugStart 是命令行参数派出去以后的那些开关，都只管第一个窗口 a。
func debugStart(a *app.App) {
	if mygo.IsDev() && os.Getenv("WORKBENCH_PANIC") != "" {
		go func() {
			time.Sleep(3 * time.Second)
			panic("WORKBENCH_PANIC：测试崩溃日志")
		}()
	}

	// 调试（量内存）：WORKBENCH_FOCUS=editor / terminal 启动时把键盘给当前标签的编辑器或终端，
	// 没有辅助功能权限也能量"光标在编辑器 / 终端里、窗口在前面"的内存。
	switch os.Getenv("WORKBENCH_FOCUS") {
	case "editor":
		a.W.Update(func() { a.Win().RequestFocus(app.FocusEditor) })
	case "terminal":
		a.W.Update(func() { a.Win().RequestTermFocus(nil) })
	}
	// 调试（量内存）：WORKBENCH_TERMS=all 启动时就开所有仓库所有终端标签的 shell（不等第一次显示），
	// 用来量"几个仓库各开几个终端"的空闲内存；最早就是启动时每个仓库开一个。
	if os.Getenv("WORKBENCH_TERMS") == "all" {
		a.W.Update(a.Term().StartAllTerms)
	}
	// 调试（仅开发构建）：WORKBENCH_TERM_CMD=命令 在第一个仓库的第一个终端里等出了提示符敲这一行再回车
	// 打包发布版禁止此环境变量，防止通过启动环境向交互式登录 shell 注入任意命令。
	if mygo.IsDev() {
		if line := os.Getenv("WORKBENCH_TERM_CMD"); line != "" {
			a.W.Update(func() { a.Term().TypeInTerminal(line) })
		}
	}
	// 调试（量内存）：WORKBENCH_ALLOPEN=搜索词 是量内存用的"全开"（app.AllOpen）：仓库都读完后再开两个 Diff 标签，
	// 侧栏搜这个词，当前仓库的终端标签都起 shell；搜完日志里一行"全开：…（用时 … ms…）"。
	if q := os.Getenv("WORKBENCH_ALLOPEN"); q != "" {
		a.W.Update(func() { a.Space().AllOpen(q) })
	}

	// 调试（仅开发构建）：WORKBENCH_CAPTURE=文件.png 时，启动 5 秒（或 WORKBENCH_CAPTURE_AFTER，如 2s）后把窗口内容
	// 存成 PNG，没有录屏权限也能看到真实窗口的样子。底下弹的提示只留 4 秒，要看它得早点截。
	if mygo.IsDev() {
		if out := os.Getenv("WORKBENCH_CAPTURE"); out != "" {
			after, err := time.ParseDuration(os.Getenv("WORKBENCH_CAPTURE_AFTER"))
			if err != nil {
				after = 5 * time.Second
			}
			win := a.W.Win
			go func() {
				time.Sleep(after)
				png, err := win.CapturePage()
				if err == nil {
					err = os.WriteFile(out, png, 0o644)
				}
				log.Printf("capture %s: %v", out, err)
			}()
		}
	}
}
