package lsp

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lemoeade/grove/internal/procs"
	"github.com/lemoeade/grove/internal/safefile"
)

// 孤儿清理：Grove 被强杀（kill -9、崩在 cgo 里）时来不及停语言服务器，它们被 launchd（pid 1）收养后接着跑、占内存。
// 每起一个服务器进程就在 Options.PidDir（app 给 <state>/lsp）下记一份 <pid>.json：进程号、开始时间、可执行文件；
// 正常退出（停、崩、空闲关）后删掉。下次启动时 CleanOrphans 只杀同时满足这几条的进程：进程还在、父进程是 1、
// 开始时间和记录的一样（不是 pid 被重用）、可执行文件在记录里、自己带一个进程组；连同整个进程组。
// 别的都不碰，过时的记录删掉。Windows 上没有进程组，不记也不清。
//
// 局限：认程序看的是 argv[0]（exec 绝对路径时是全路径，按 PATH 找到的只是名字），进程自己能改它；
// 开始时间只记到秒，同一秒里 pid 被重用、又恰好是记录里的程序、父进程又是 1 时会认错（几乎不会发生）。
// 服务器自己 setsid / 换进程组起的孙进程不在组里，杀不到。

// pidRecord 是一个服务器进程的记录。
type pidRecord struct {
	Pid   int      `json:"pid"`
	Start int64    `json:"start"` // 进程开始时间（Unix 秒）
	Exes  []string `json:"exes"`  // 起的程序路径，和它的 argv[0]（exec 过的是最后那个程序的）
	Owner int      `json:"owner"` // 起它的 Grove 的 pid（只供参考）
	Name  string   `json:"name"`  // Spec.Name（只供参考）

	mu   sync.Mutex
	dir  string
	gone bool // 已经删掉：之后不再写
}

// exeOf 是进程 pid 的 argv[0]；读不到（刚起来、正在 exec）为 ""。
func exeOf(pid int) string {
	if args := procs.Args(pid); len(args) > 0 {
		return args[0]
	}
	return ""
}

// addExe 把进程现在的 argv[0] 记进 Exes；有新的返回 true。
func (r *pidRecord) addExe() bool {
	exe := exeOf(r.Pid)
	if exe == "" || slices.Contains(r.Exes, exe) {
		return false
	}
	r.Exes = append(r.Exes, exe)
	return true
}

// isOf 说明 p 就是记录的那个进程：开始时间、可执行文件对得上，自己带一个进程组（ExecSpawner 用 Setpgid 起的都是）。
func (r *pidRecord) isOf(p procs.Proc) bool {
	return p.Start/1e6 == r.Start && p.Group == r.Pid && slices.Contains(r.Exes, exeOf(r.Pid))
}

// recordFile 是 pid 的记录文件。
func recordFile(dir string, pid int) string { return filepath.Join(dir, strconv.Itoa(pid)+".json") }

// newRecord 在 dir 下记下刚起的子进程 pid（path 是起的程序）。dir 为空、它不是本进程的子进程
// （进程内的假服务器，或者已经退了）时什么都不记，返回 nil。
func newRecord(dir string, pid int, path, name string) *pidRecord {
	if dir == "" || runtime.GOOS == "windows" {
		return nil
	}
	p, ok := procs.Get(pid)
	if !ok || p.Parent != os.Getpid() {
		return nil
	}
	r := &pidRecord{Pid: pid, Start: p.Start / 1e6, Exes: []string{path}, Owner: os.Getpid(), Name: name, dir: dir}
	r.addExe()
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.writeLocked(); err != nil {
		return nil
	}
	return r
}

// refresh 再读一次 argv[0]（initialize 回复之后：exec 过的脚本这时是最后的程序，如 env → node），有新的就写回记录。
func (r *pidRecord) refresh() {
	if r == nil {
		return
	}
	if p, ok := procs.Get(r.Pid); !ok || p.Start/1e6 != r.Start {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.gone && r.addExe() {
		r.writeLocked()
	}
}

// writeLocked 写记录：改名换上去，别的 Grove 读不到写了一半的。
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
	return safefile.ReplaceNoSync(recordFile(r.dir, r.Pid), b, 0o600)
}

// remove 删掉记录（进程已经退出、被 Wait 收走之后，或者清理孤儿时调）：文件里还是这个进程（pid 和开始时间都对）时才删，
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
// 只杀同时满足这几条的：进程还在、父进程是 1（原来的 Grove 已经不在了）、是记录的那个（isOf）；连同整个进程组。
// 先 SIGTERM，orphanGrace 后还在就 SIGKILL。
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
	var recs []*pidRecord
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
		r.dir = dir
		recs = append(recs, r)
	}
	// 并发执行每个孤儿的宽限等待和清理，多个不理 SIGTERM 的孤儿不再串行叠加耗时
	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)
	for _, r := range recs {
		wg.Go(func() {
			switch killOrphan(r) {
			case orphanKilled:
				mu.Lock()
				killed = append(killed, r.Pid)
				mu.Unlock()
				r.remove()
			case orphanStale:
				r.remove()
			}
		})
	}
	wg.Wait()
	slices.Sort(killed)
	return killed, nil
}

type orphanVerdict int

const (
	orphanStale  orphanVerdict = iota // 进程不在了或不是它：删记录
	orphanAlive                       // 还有父进程（别的 Grove 的）：留着
	orphanKilled                      // 杀掉了
)
