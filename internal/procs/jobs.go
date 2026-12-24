package procs

import (
	"path/filepath"
	"strings"
)

// isInterpreter 是跑脚本的解释器：前台是它们时按脚本的名字算（脚本写的 agent：node / bun / python 跑的）。
func isInterpreter(name string) bool {
	switch strings.ToLower(name) {
	case "node", "bun", "deno", "python", "python3", "ruby":
		return true
	}
	return false
}

// takesCode 报告解释器的参数 arg 后面跟的是不是一段代码：python 的 -c，别的 -e / -p / --eval / --print，单个字母的可以
// 和别的连着写（-uc、-pe）；deno 的是子命令 eval。
func takesCode(interp, arg string) bool {
	switch arg {
	case "--eval", "--print", "eval":
		return true
	}
	if len(arg) < 2 || len(arg) > 4 || arg[0] != '-' || arg[1] == '-' { // 更长的是带值的（python 的 -Wignore）
		return false
	}
	last := arg[len(arg)-1]
	if strings.HasPrefix(strings.ToLower(interp), "python") {
		return last == 'c'
	}
	return last == 'e' || last == 'p'
}

// Base 是命令的名字：去掉目录（/ 和 \ 都算）、登录 shell 开头的 -、Windows 的 .exe（不分大小写）；cmd 为空时为空。
func Base(cmd string) string {
	if cmd == "" {
		return ""
	}
	name := strings.TrimPrefix(filepath.Base(strings.ReplaceAll(cmd, "\\", "/")), "-")
	if n := len(name) - len(".exe"); n > 0 && strings.EqualFold(name[n:], ".exe") {
		return name[:n]
	}
	return name
}

// jobName 是进程的命令名，comm 是可执行文件的名字（Proc.Name），args 是命令行：
//   - comm 或 argv[0] 是解释器时：改过进程名的（argv[0] 不是解释器，比如把 process.title 设成 claude 的）取 argv[0]，
//     否则取跑的脚本的名字（跳过 - 开头的参数和 run，去掉扩展名），没有脚本、跑的是命令行里写的代码就是解释器的名字；
//   - 否则取 comm；comm 被系统截短了、argv[0] 是它加长的样子时取 argv[0]；
//   - comm 为空时按 argv[0] 算，都没有为 "?"。
//
// 改过的进程名是整句话的（"npm run dev"、"/usr/local/bin/claude --x"），只取命令那个词；路径里的空格不是。
func jobName(comm string, args []string) string {
	title := ""
	if len(args) > 0 {
		title = args[0]
	}
	if word, _, ok := strings.Cut(title, " "); ok && !strings.ContainsAny(word, `/\`) {
		title = word
	}
	name, a0 := Base(comm), Base(title)
	if name == "" {
		name = a0
	}
	if name == "" {
		return "?"
	}
	if isInterpreter(name) || isInterpreter(a0) {
		if a0 != "" && !isInterpreter(a0) {
			cmd, _, _ := strings.Cut(title, " -") // 先去掉选项：它们的值里可能也有 /
			word, _, _ := strings.Cut(Base(cmd), " ")
			return word
		}
		for _, arg := range args[min(1, len(args)):] {
			if takesCode(name, arg) {
				break
			}
			if arg == "" || arg == "run" || strings.HasPrefix(arg, "-") {
				continue
			}
			base := filepath.Base(strings.ReplaceAll(arg, "\\", "/"))
			return strings.TrimSuffix(base, filepath.Ext(base))
		}
		if a0 != "" {
			return a0
		}
		return name
	}
	if len(a0) > len(name) && strings.HasPrefix(a0, name) {
		return a0
	}
	return name
}
