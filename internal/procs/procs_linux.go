package procs

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// userHZ 是 /proc 里时间的单位（一秒多少下）：给用户态看的一直是 100。
const userHZ = 100

// bootTime 是开机的时候，Unix 秒（进程的开始时间是从开机算的）。
var bootTime = sync.OnceValue(func() int64 {
	b, _ := os.ReadFile("/proc/stat")
	_, rest, _ := bytes.Cut(b, []byte("\nbtime "))
	line, _, _ := bytes.Cut(rest, []byte("\n"))
	n, _ := strconv.ParseInt(string(line), 10, 64)
	return n
})

// stat 读 /proc/<pid>/stat（man 5 proc）：名字在括号里、可能带空格和括号，后面的一项项用空格分开。
func stat(pid int) (p Proc, rss int64, ok bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return Proc{}, 0, false
	}
	s := string(b)
	from, to := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if from < 0 || to < from {
		return Proc{}, 0, false
	}
	f := strings.Fields(s[to+1:])
	if len(f) < 22 || f[0] == "Z" || f[0] == "X" {
		return Proc{}, 0, false
	}
	num := func(i int) int64 { n, _ := strconv.ParseInt(f[i], 10, 64); return n }
	p = Proc{PID: pid, Parent: int(num(1)), Group: int(num(2)), TTY: int(num(4)), Front: int(max(0, num(5))),
		Name: s[from+1 : to], Start: (bootTime()*userHZ + num(19)) * (1e6 / userHZ)}
	return p, num(21) * int64(os.Getpagesize()), true
}

func get(pid int) (Proc, bool) {
	p, _, ok := stat(pid)
	return p, ok
}

// each 对每个进程调 fn。
func each(fn func(p Proc, rss int64)) {
	ents, _ := os.ReadDir("/proc")
	for _, e := range ents {
		if pid, err := strconv.Atoi(e.Name()); err == nil {
			if p, rss, ok := stat(pid); ok {
				fn(p, rss)
			}
		}
	}
}

func children(parent int) []Proc {
	var kids []Proc
	each(func(p Proc, _ int64) {
		if p.Parent == parent {
			kids = append(kids, p)
		}
	})
	return kids
}

func args(pid int) []string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil || len(b) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
}

func cwd(pid int) string {
	dir, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/cwd")
	if err != nil || !filepath.IsAbs(dir) || strings.HasSuffix(dir, " (deleted)") {
		return ""
	}
	return dir
}

func memory(group int) (n int, rss int64) {
	each(func(p Proc, r int64) {
		if p.Group == group {
			n, rss = n+1, rss+r
		}
	})
	return n, rss
}
