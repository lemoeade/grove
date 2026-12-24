package procs

import (
	"errors"
	"slices"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// stillActive 是 GetExitCodeProcess 说进程还在跑的退出码（STILL_ACTIVE）。
const stillActive = 259

// open 打开进程 pid 只为了问它的事。
func open(pid int) (windows.Handle, error) {
	return windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
}

func alive(pid int) bool {
	h, err := open(pid)
	if err != nil {
		return !errors.Is(err, windows.ERROR_INVALID_PARAMETER) // 没有这个进程；别的（没权限）是在
	}
	defer windows.CloseHandle(h)
	var code uint32
	return windows.GetExitCodeProcess(h, &code) != nil || code == stillActive
}

// startOf 是进程 pid 什么时候起的，读不到为 0。
func startOf(pid int) int64 {
	h, err := open(pid)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(h)
	var made, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &made, &exited, &kernel, &user) != nil {
		return 0
	}
	return made.Nanoseconds() / 1000
}

// all 是一次进程快照里的全部进程（没有开始时间：一个个打开才问得到）。
func all() []Proc {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)
	var out []Proc
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		out = append(out, Proc{PID: int(e.ProcessID), Parent: int(e.ParentProcessID), Name: windows.UTF16ToString(e.ExeFile[:])})
	}
	return out
}

func get(pid int) (Proc, bool) {
	ps := all()
	i := slices.IndexFunc(ps, func(p Proc) bool { return p.PID == pid })
	if i < 0 {
		return Proc{}, false
	}
	ps[i].Start = startOf(pid)
	return ps[i], true
}

func children(parent int) []Proc {
	var kids []Proc
	for _, p := range all() {
		if p.Parent == parent && p.PID > 0 {
			p.Start = startOf(p.PID)
			kids = append(kids, p)
		}
	}
	return kids
}

func args(int) []string { return nil }

func cwd(int) string { return "" }

func memory(int) (int, int64) { return 0, 0 }

// job：Windows 上没有前台进程组，算 shell 底下最深一层的那个进程（控制台自己的宿主不算）。
func job(shell int) string {
	under := map[int][]Proc{}
	for _, p := range all() {
		if n := strings.ToLower(p.Name); n != "conhost.exe" && n != "openconsole.exe" {
			under[p.Parent] = append(under[p.Parent], p)
		}
	}
	last, seen := "", map[int]bool{shell: true}
	for level := []int{shell}; len(level) > 0; {
		var next []int
		for _, pid := range level {
			for _, p := range under[pid] {
				if !seen[p.PID] { // 进程号会重用，父子可能绕成圈
					seen[p.PID], last = true, p.Name
					next = append(next, p.PID)
				}
			}
		}
		level = next
	}
	if last == "" {
		return ""
	}
	return jobName(last, nil)
}
