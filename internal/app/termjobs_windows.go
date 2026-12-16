//go:build windows

package app

import (
	"context"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	winProcessQueryLimitedInfo = 0x1000
	winStillActive             = 259
)

type winProcInfo struct {
	pid  int
	ppid int
	exe  string
}

// pidAlive 在 Windows 上通过 OpenProcess + GetExitCodeProcess 检查进程是否仍在运行。
func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := syscall.OpenProcess(winProcessQueryLimitedInfo, false, uint32(pid))
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(h)
	var code uint32
	if err := syscall.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == winStillActive
}

// winIgnoreHelper 判断是否为 Windows 控制台宿主或内部工具进程（不视为终端 shell / 前台命令）。
func winIgnoreHelper(exe string) bool {
	switch strings.ToLower(exe) {
	case "conhost.exe", "openconsole.exe":
		return true
	}
	return false
}

// snapshotWinProcs 拍摄一次系统进程快照，返回所有进程条目。
func snapshotWinProcs() []winProcInfo {
	snap, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer syscall.CloseHandle(snap)
	var pe syscall.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := syscall.Process32First(snap, &pe); err != nil {
		return nil
	}
	var out []winProcInfo
	for {
		out = append(out, winProcInfo{
			pid:  int(pe.ProcessID),
			ppid: int(pe.ParentProcessID),
			exe:  syscall.UTF16ToString(pe.ExeFile[:]),
		})
		if err := syscall.Process32Next(snap, &pe); err != nil {
			break
		}
	}
	return out
}

// ttyChildren 在 Windows 上枚举当前应用的直接子进程里跑 shells 之一（程序名小写、去掉 .exe，见 shellNames）的，
// 按 PID 升序返回。Windows 没有 tty 可看：只按父进程认会把语言服务器、格式化工具这些子进程也当成终端认领走。
func ttyChildren(ctx context.Context, shells []string) []int {
	if ctx != nil && ctx.Err() != nil {
		return nil
	}
	me := os.Getpid()
	var kids []int
	for _, p := range snapshotWinProcs() {
		if p.ppid != me || p.pid <= 0 {
			continue
		}
		if !slices.Contains(shells, strings.ToLower(trimExe(p.exe))) {
			continue
		}
		kids = append(kids, p.pid)
	}
	slices.Sort(kids)
	return kids
}

// foregroundJob 在 Windows 上查找 shell 进程 pid 下最深的活跃子进程名。
func foregroundJob(pid int) string {
	return foregroundJobs([]int{pid})[pid]
}

// foregroundJobs 通过单次系统进程快照遍历每个 shell 的后代进程树，识别前台命令与 agent。
func foregroundJobs(pids []int) map[int]string {
	if len(pids) == 0 {
		return nil
	}
	procs := snapshotWinProcs()
	if len(procs) == 0 {
		return nil
	}
	children := make(map[int][]winProcInfo, len(procs))
	for _, p := range procs {
		if winIgnoreHelper(p.exe) {
			continue
		}
		children[p.ppid] = append(children[p.ppid], p)
	}
	jobs := make(map[int]string, len(pids))
	for _, root := range pids {
		if root <= 0 {
			continue
		}
		if exe := deepestDescendant(root, children); exe != "" {
			if name := jobName(exe, nil); name != "" {
				jobs[root] = name
			}
		}
	}
	return jobs
}

// deepestDescendant 用广度优先遍历找 root 进程树中最深一层的后代可执行文件名（防环）。
func deepestDescendant(root int, children map[int][]winProcInfo) string {
	type node struct {
		pid   int
		exe   string
		depth int
	}
	seen := map[int]bool{root: true}
	var q []node
	for _, c := range children[root] {
		if !seen[c.pid] {
			seen[c.pid] = true
			q = append(q, node{pid: c.pid, exe: c.exe, depth: 1})
		}
	}
	bestDepth := 0
	bestExe := ""
	for len(q) > 0 {
		cur := q[0]
		q = q[1:]
		if cur.depth >= bestDepth && cur.exe != "" {
			bestDepth = cur.depth
			bestExe = cur.exe
		}
		for _, c := range children[cur.pid] {
			if !seen[c.pid] {
				seen[c.pid] = true
				q = append(q, node{pid: c.pid, exe: c.exe, depth: cur.depth + 1})
			}
		}
	}
	return bestExe
}

// procCwds 在 Windows 上依赖终端 OSC 7 上报目录，不调用外部工具。
func procCwds([]int, time.Duration) map[int]string { return nil }
