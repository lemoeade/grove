//go:build unix

package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// pidAlive 是进程 pid 还在不在（kill 0 只查不发信号；EPERM 是在、只是不归我们管）。
func pidAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// ttyChildren 是应用有终端（tty）的子进程，按进程号排好。有 tty 就够认出终端，shells（见 shellNames）用不着。
func ttyChildren(ctx context.Context, _ []string) []int {
	out, err := exec.CommandContext(ctx, "ps", "-A", "-o", "pid=,ppid=,tty=").Output()
	if err != nil {
		return nil
	}
	me := os.Getpid()
	var kids []int
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || f[2] == "??" || f[2] == "-" {
			continue
		}
		pid, _ := strconv.Atoi(f[0])
		ppid, _ := strconv.Atoi(f[1])
		if ppid == me && pid > 0 {
			kids = append(kids, pid)
		}
	}
	slices.Sort(kids)
	return kids
}

// readProcs 跑一次 ps，sel 选进程（"-A" 或 "-p", "1,2"），按进程号返回；ps 失败（-p 的进程都没了也算）为 nil。
func readProcs(sel ...string) map[int]proc {
	out, err := exec.Command("ps", append(sel, "-o", procCols)...).Output()
	if err != nil {
		return nil
	}
	return parseProcs(string(out))
}

// foregroundJob 是一个 shell（进程号 pid）前台在跑的命令（主线程上关格、关标签之前问）。只看要看的两个进程：
// 两次 ps -p 比一次 ps -A 快好几倍。
func foregroundJob(pid int) string {
	sh, ok := readProcs("-p", strconv.Itoa(pid))[pid]
	if !ok {
		return "" // shell 已经没了
	}
	if sh.tpgid <= 0 || sh.tpgid == sh.pgid {
		return ""
	}
	return fgJob(readProcs("-p", strconv.Itoa(sh.tpgid)), sh)
}

// foregroundJobs 用针对性的 1~2 次 ps -p 读各个 shell（进程号 pids）前台的命令（后台轮询 agent 用）；
// 所有 shell 都在提示符等待时只跑 1 次轻量 ps -p，不再扫描全系统 ps -A；在提示符那里的不在表里。
func foregroundJobs(pids []int) map[int]string {
	pidList := formatPIDs(pids)
	if pidList == "" {
		return nil
	}
	out, err := exec.Command("ps", "-p", pidList, "-o", "pid,pgid,tpgid").Output()
	if err != nil {
		return nil
	}
	shells := parseShellPGIDs(string(out))
	if len(shells) == 0 {
		return nil
	}
	var tpgids []int
	for _, pid := range pids {
		sh, ok := shells[pid]
		if !ok || sh.tpgid <= 0 || sh.tpgid == sh.pgid {
			continue
		}
		if !slices.Contains(tpgids, sh.tpgid) {
			tpgids = append(tpgids, sh.tpgid)
		}
	}
	if len(tpgids) == 0 {
		return map[int]string{}
	}
	leads := readProcs("-p", formatPIDs(tpgids))
	jobs := make(map[int]string, len(tpgids))
	for _, pid := range pids {
		if sh, ok := shells[pid]; ok {
			if j := fgJob(leads, sh); j != "" {
				jobs[pid] = j
			}
		}
	}
	return jobs
}

// procCwds 是几个进程现在的工作目录，一次 lsof 读完（关窗口、换工作区时在主线程上读每个终端：一格一次 lsof 就卡）；
// 读不到的、timeout 里没读完的不在表里。
func procCwds(pids []int, timeout time.Duration) map[int]string {
	if len(pids) == 0 {
		return nil
	}
	ps := make([]string, len(pids))
	for i, pid := range pids {
		ps[i] = strconv.Itoa(pid)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	// 有的进程已经没了时 lsof 退出码是 1，还在的照样列出来：不看 err，读到多少算多少；-n -P 跳过主机名和端口解析
	out, _ := exec.CommandContext(ctx, "lsof", "-n", "-P", "-a", "-p", strings.Join(ps, ","), "-d", "cwd", "-Fn").Output()
	dirs := map[int]string{}
	pid := 0
	for _, line := range strings.Split(string(out), "\n") {
		if p, ok := strings.CutPrefix(line, "p"); ok {
			pid, _ = strconv.Atoi(p)
		} else if d, ok := strings.CutPrefix(line, "n"); ok && pid > 0 && filepath.IsAbs(d) {
			if _, seen := dirs[pid]; !seen {
				dirs[pid] = d
			}
		}
	}
	return dirs
}
