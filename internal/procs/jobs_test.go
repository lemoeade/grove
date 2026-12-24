package procs

import "testing"

// 前台命令的名字：路径、Windows 的 .exe、登录 shell 的 - 去掉；node / bun / python 跑的脚本按脚本名。
func TestJobName(t *testing.T) {
	for _, c := range []struct {
		comm string
		args []string
		want string
	}{
		{"", []string{"/opt/homebrew/bin/claude"}, "claude"},
		{"", []string{"-zsh"}, "zsh"},
		{"", []string{"node", "/usr/local/bin/gemini"}, "gemini"},
		{"", []string{"node", "--no-warnings", "/x/opencode.js", "run"}, "opencode"},
		{"", []string{"python3", "-m"}, "python3"},
		{"", nil, "?"},
		{"zsh", []string{"-zsh"}, "zsh"},
		{"node", []string{"/usr/local/bin/node", "/usr/local/bin/gemini"}, "gemini"},
		{"node", []string{"claude"}, "claude"},                        // 改了进程名（process.title）
		{"node", []string{"npm run dev", "", ""}, "npm"},              // 改成了一句话，原来的参数盖掉了
		{"node", []string{"node", "", "/x/a b/codex.js"}, "codex"},    // 空的参数、路径带空格
		{"Python", []string{"/usr/bin/python3", "/x/aider"}, "aider"}, // 框架里的 Python 跑的脚本
		{"Electron", []string{"/Applications/Visual Studio Code.app/Contents/MacOS/Electron"}, "Electron"},
		{"averyveryverylon", []string{"/x/y z/averyveryverylongname"}, "averyveryverylongname"},
		{"sleep", []string{"sleep", "30"}, "sleep"},
		{"python3.12", []string{"python3", "-c", "import time\nfor i in a/b:\n    pass"}, "python3"}, // 后面跟的是代码，不是文件
		{"Python", []string{"python3", "-uc", "print(1/2)", "x.py"}, "python3"},
		{"node", []string{"node", "-e", "require('a/b').c()"}, "node"},
		{"node", []string{"node", "--eval", "a/b"}, "node"},
		{"node", []string{"node", "-pe", "1/2"}, "node"},
		{"bun", []string{"bun", "--print", "1/2"}, "bun"},
		{"deno", []string{"deno", "eval", "1/2"}, "deno"},
		{"ruby", []string{"ruby", "-ne", "puts 1/2"}, "ruby"},
		{"python3", []string{"python3", "-Wignore", "/x/aider.py"}, "aider"},
		{"python3", []string{"python3", "-E", "/x/aider.py"}, "aider"},
		{"node", []string{"/usr/local/bin/claude --x"}, "claude"}, // 改成了带参数的整条命令
		{"node", []string{"/Users/a b/bin/claude --dir /x/y"}, "claude"},
		{"node", []string{"/usr/local/bin/foo serve"}, "foo"},
		{"claude.exe", nil, "claude"},
		{"CODEX.EXE", nil, "CODEX"},
		{"node.exe", []string{`C:\Program Files\nodejs\node.exe`, `C:\Users\u\codex.js`}, "codex"},
		{"python.exe", []string{"python.exe", "-u", `C:\tools\aider.py`}, "aider"},
		{"", []string{`C:\bin\gemini.exe`}, "gemini"},
	} {
		if got := jobName(c.comm, c.args); got != c.want {
			t.Errorf("%q %q → %q，要 %q", c.comm, c.args, got, c.want)
		}
	}
}
