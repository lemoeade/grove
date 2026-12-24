// Package procs 问系统别的进程的事：父进程、进程组、终端前台是谁、命令行、现在的目录、占多少内存。
// 直接问内核（macOS 的 sysctl 和 proc_info、Linux 的 /proc、Windows 的进程快照），不起 ps、lsof：起一次要几毫秒到几十毫秒，
// 这里一次是几微秒，所以在主线程上现问就行，不用在后台读、记下来、等超时。
package procs

// Proc 是一个进程。
type Proc struct {
	PID, Parent int
	Group       int    // 进程组（Windows 上没有，为 0）
	Front       int    // 它的终端的前台进程组；没有终端为 0
	TTY         int    // 它的终端的设备号；没有为 0
	Name        string // 可执行文件的名字，不带目录，系统可能截短（macOS 16 字节，Linux 15 字节）
	Start       int64  // 什么时候起的：Unix 时间，微秒
}

// Job 是 shell（进程号）前台在跑的命令的名字：在提示符那里等着、只有后台任务（&）的为 ""，shell 已经没了的也是；
// 前台那一组的组长没了、读不出名字的为 "?"。
func Job(shell int) string { return job(shell) }

// Get 是进程 pid；没有这个进程、已经退出只等着父进程来收的，ok 为 false。
func Get(pid int) (p Proc, ok bool) {
	if pid <= 0 {
		return Proc{}, false
	}
	return get(pid)
}

// Alive 是进程 pid 还在不在；不归我们管的（别的用户的）也算在。
func Alive(pid int) bool { return pid > 0 && alive(pid) }

// Args 是进程 pid 的命令行，第一个是它自己报的名字（argv[0]）；读不到为 nil。
func Args(pid int) []string {
	if pid <= 0 {
		return nil
	}
	return args(pid)
}

// Cwd 是进程 pid 现在的目录（解开了符号链接的）；读不到为 ""。Windows 上读不到。
func Cwd(pid int) string {
	if pid <= 0 {
		return ""
	}
	return cwd(pid)
}

// Memory 是进程组 group 里有几个进程，一共占多少常驻内存（字节）；Windows 上没有进程组，都是 0。
func Memory(group int) (n int, rss int64) {
	if group <= 0 {
		return 0, 0
	}
	return memory(group)
}
