package lsp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// 孤儿清理：Grove 被强杀（kill -9、崩在 cgo 里）时来不及停语言服务器，它们被 launchd（pid 1）收养后接着跑、占内存。
// 每起一个服务器进程就在 Options.PidDir（app 给 <state>/lsp）下记一份 <pid>.json：进程号、开始时间、可执行文件；
// 正常退出（停、崩、空闲关）后删掉。下次启动时 CleanOrphans 只杀同时满足这几条的进程：进程还在、父进程是 1、
// 开始时间和记录的一样（不是 pid 被重用）、可执行文件在记录里；进程组号等于它自己的 pid 时连同整个进程组。
// 别的都不碰，过时的记录删掉。进程的这些事实用 /bin/ps 读（不用 cgo、不加依赖）。
//
// 局限：ps 的 comm 在 macOS 上是 argv[0]（exec 绝对路径时是全路径，按 PATH 找到的只是名字），进程自己能改它；
// lstart 只到秒，同一秒里 pid 被重用、又恰好是记录里的程序、父进程又是 1 时会认错（几乎不会发生）。
// 服务器自己 setsid / 换进程组起的孙进程不在组里，杀不到。

// pidRecord 是一个服务器进程的记录。
type pidRecord struct {
	Pid   int      `json:"pid"`
	Start int64    `json:"start"` // 进程开始时间（Unix 秒，ps 的 lstart）
	Exes  []string `json:"exes"`  // 起的程序路径，和 ps 看到的 comm（即 argv[0]；exec 过的是最后那个程序的 argv[0]）
	Owner int      `json:"owner"` // 起它的 Grove 的 pid（只供参考）
	Name  string   `json:"name"`  // Spec.Name（只供参考）

	mu   sync.Mutex
	dir  string
	gone bool // 已经删掉：之后不再写
}

// procInfo 是 ps 读到的一个进程的事实。
type procInfo struct {
	ppid, pgid int
	start      int64
	exe        string
}

var errNoProc = errors.New("lsp: 没有这个进程")

// psPath 是读进程事实用的 ps（测试不换它）。
const psPath = "/bin/ps"

// procFacts 用 ps 读 pid 的父进程、进程组、开始时间和 comm。进程不在时是 errNoProc。
func procFacts(pid int) (procInfo, error) {
	if pid <= 0 {
		return procInfo{}, errNoProc
	}
	cmd := exec.Command(psPath, "-o", "ppid=,pgid=,lstart=,comm=", "-p", strconv.Itoa(pid))
	cmd.Env = []string{"LC_ALL=C", "TZ=UTC", "PATH=/usr/bin:/bin"}
	out, _ := cmd.Output() // 进程不在时 ps 退出码 1、没有输出
	if len(bytes.TrimSpace(out)) == 0 {
		return procInfo{}, errNoProc
	}
	return parsePS(string(out))
}

// parsePS 解析一行 "  1 123 Sat Nov 28 10:00:00 2026     /usr/bin/clangd"（lstart 是 C locale、UTC）。
func parsePS(line string) (procInfo, error) {
	line = strings.TrimRight(line, "\n")
	rest := line
	var f [7]string
	for i := range f {
		rest = strings.TrimLeft(rest, " \t")
		j := strings.IndexAny(rest, " \t")
		if j < 0 {
			return procInfo{}, fmt.Errorf("lsp: ps 的输出不对：%q", line)
		}
		f[i], rest = rest[:j], rest[j:]
	}
	exe := strings.TrimSpace(rest)
	ppid, err1 := strconv.Atoi(f[0])
	pgid, err2 := strconv.Atoi(f[1])
	t, err3 := time.ParseInLocation("Mon Jan 2 15:04:05 2006", strings.Join(f[2:7], " "), time.UTC)
	if err := errors.Join(err1, err2, err3); err != nil || exe == "" {
		return procInfo{}, fmt.Errorf("lsp: ps 的输出不对：%q %v", line, err)
	}
	return procInfo{ppid: ppid, pgid: pgid, start: t.Unix(), exe: exe}, nil
}

// recordFile 是 pid 的记录文件。
func recordFile(dir string, pid int) string { return filepath.Join(dir, strconv.Itoa(pid)+".json") }

// newRecord 在 dir 下记下刚起的子进程 pid（path 是起的程序）。dir 为空、ps 读不到、它不是本进程的子进程
// （进程内的假服务器，或者已经退了）时什么都不记，返回 nil。
func newRecord(dir string, pid int, path, name string) *pidRecord {
	if dir == "" {
		return nil
	}
	pi, err := procFacts(pid)
	if err != nil || pi.ppid != os.Getpid() {
		return nil
	}
	r := &pidRecord{Pid: pid, Start: pi.start, Exes: []string{path}, Owner: os.Getpid(), Name: name, dir: dir}
	if !slices.Contains(r.Exes, pi.exe) {
		r.Exes = append(r.Exes, pi.exe)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.writeLocked(); err != nil {
		return nil
	}
	return r
}

// refresh 再读一次 comm（initialize 回复之后：exec 过的脚本这时是最后的程序，如 env → node），有新的就写回记录。
func (r *pidRecord) refresh() {
	if r == nil {
		return
	}
	pi, err := procFacts(r.Pid)
	if err != nil || pi.start != r.Start {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.gone || slices.Contains(r.Exes, pi.exe) {
		return
	}
	r.Exes = append(r.Exes, pi.exe)
	r.writeLocked()
}

// writeLocked 原子地写记录（临时文件再改名：别的 Grove 读不到写了一半的文件）。
func (r *pidRecord) writeLocked() error {
	if r.gone {
		return nil
	}
	if err := os.MkdirAll(r.dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(r.dir, "."+strconv.Itoa(r.Pid)+".*.tmp")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), recordFile(r.dir, r.Pid))
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// remove 删掉记录（进程已经退出、被 Wait 收走之后调）：文件里还是这个进程（pid 和开始时间都对）时才删，
// 免得删掉别的 Grove 给重用了这个 pid 的新进程写的记录。可以多次调。
func (r *pidRecord) remove() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.gone {
		return
	}
	r.gone = true
	p := recordFile(r.dir, r.Pid)
	if cur, err := readRecord(p); err == nil && cur.Pid == r.Pid && cur.Start == r.Start {
		os.Remove(p)
	}
}

// readRecord 读一份记录。
func readRecord(path string) (*pidRecord, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var r pidRecord
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// orphanGrace 是 SIGTERM 之后等多久再 SIGKILL。staleTmp 是多久以前的临时文件算没写完就死了的（删掉）。
const (
	orphanGrace = 500 * time.Millisecond
	staleTmp    = time.Minute
)

// CleanOrphans 清理 dir（app 给 <state>/lsp）下记录的、上次没停掉的语言服务器进程，返回杀掉的 pid。
// 只杀同时满足这几条的：进程还在、父进程是 1（原来的 Grove 已经不在了）、开始时间和记录的一样、可执行文件在记录里；
// 进程组号等于它的 pid 时（ExecSpawner 用 Setpgid 起的）连同整个进程组。先 SIGTERM，orphanGrace 后还在就 SIGKILL。
//
// 记录的处理：进程不在了、开始时间或可执行文件对不上（pid 被重用了）、文件坏了的，删掉记录、不碰进程；
// 父进程不是 1 的（另一个在跑的 Grove 的服务器）留着记录、不碰进程。dir 为空或不存在时什么都不做。
// 几个 Grove 同时清同一个目录也没关系（删不存在的文件不算错）。返回的 err 是读目录出的错（别的问题跳过）。
func CleanOrphans(dir string) (killed []int, err error) {
	if dir == "" {
		return nil, nil
	}
	ents, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range ents {
		name := e.Name()
		path := filepath.Join(dir, name)
		if e.IsDir() {
			continue
		}
		if strings.HasSuffix(name, ".tmp") {
			if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > staleTmp {
				os.Remove(path)
			}
			continue
		}
		pidText, ok := strings.CutSuffix(name, ".json")
		if !ok {
			continue
		}
		r, err := readRecord(path)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				os.Remove(path) // 坏了（写了一半、被改坏）
			}
			continue
		}
		if strconv.Itoa(r.Pid) != pidText || r.Pid <= 1 {
			os.Remove(path)
			continue
		}
		switch killOrphan(r) {
		case orphanKilled:
			killed = append(killed, r.Pid)
			removeIf(path, r)
		case orphanStale:
			removeIf(path, r)
		}
	}
	return killed, nil
}

// removeIf 在 path 还是 r 那份记录时删掉它（别的 Grove 可能刚给重用的 pid 写了新记录）。
func removeIf(path string, r *pidRecord) {
	if cur, err := readRecord(path); err == nil && cur.Pid == r.Pid && cur.Start == r.Start {
		os.Remove(path)
	}
}

type orphanVerdict int

const (
	orphanStale  orphanVerdict = iota // 进程不在了或不是它：删记录
	orphanAlive                       // 还有父进程（别的 Grove 的）：留着
	orphanKilled                      // 杀掉了
)

// isOrphanOf 说明 pi 是记录 r 的那个进程（开始时间、可执行文件对得上）。
func isOrphanOf(r *pidRecord, pi procInfo) bool {
	return pi.start == r.Start && slices.Contains(r.Exes, pi.exe)
}

func killOrphan(r *pidRecord) orphanVerdict {
	if err := syscall.Kill(r.Pid, 0); errors.Is(err, syscall.ESRCH) || errors.Is(err, syscall.EPERM) {
		return orphanStale // 不在了，或者是别的用户的进程
	}
	pi, err := procFacts(r.Pid)
	if err != nil || !isOrphanOf(r, pi) {
		return orphanStale
	}
	if pi.ppid != 1 {
		return orphanAlive
	}
	target := r.Pid
	if pi.pgid == r.Pid {
		target = -r.Pid
	}
	syscall.Kill(target, syscall.SIGTERM)
	for end := time.Now().Add(orphanGrace); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if syscall.Kill(target, 0) != nil {
			return orphanKilled
		}
	}
	if target < 0 {
		// 进程组：组号在组里还有进程时不会被重用，直接杀整个组
		syscall.Kill(target, syscall.SIGKILL)
	} else if pi2, err := procFacts(r.Pid); err == nil && isOrphanOf(r, pi2) && pi2.ppid == 1 {
		syscall.Kill(r.Pid, syscall.SIGKILL)
	}
	return orphanKilled
}
