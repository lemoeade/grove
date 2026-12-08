package app

import (
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/shellrun"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是设置页"语言服务器"那一页要的两样：改命令（LSPSetCommand）和量内存（LSPMemory）。

// LSPSetCommand 把名为 name 的语言服务器的命令换成 cmd（空是用内置的）：换一份新的 map（设置在窗口间共用，不能就地改），
// 存进 state.json，各窗口按新命令重新登记。设置页在回车或失焦时才调，打字中间不调（不然半截命令也会被当成服务器起）。
func (lm LSPMod) LSPSetCommand(name, cmd string) {
	if _, ok := lm.a.W.Proc.lspBuiltin(name); !ok {
		return // 自定义的命令用 LSPEditCustom 改
	}
	cmd = strings.TrimSpace(cmd)
	if strings.ContainsAny(cmd, "\x00\r\n") || len(cmd) > workspace.MaxLangServerCmd {
		// 不截短了存：半截的命令（砍掉的参数、路径）起服务器时的毛病很难查。同自定义服务器，说清楚让人改
		lm.a.Ws.Toast = LSPCustomErrorText(ErrLSPCommandLong)
		return
	}
	s := &lm.a.W.Shared.Settings
	if s.LangServers[name].Cmd == cmd {
		return
	}
	_ = lm.mutateLangServers(func(m map[string]workspace.LangServer) error {
		e := m[name]
		e.Cmd = cmd
		if e.IsZero() {
			delete(m, name)
		} else {
			m[name] = e
		}
		return nil
	})
	if cmd == "" {
		lm.a.Ws.Toast = i18n.Tf("%s 改回内置的命令", name)
	} else {
		lm.a.Ws.Toast = i18n.Tf("%s 的命令改成了 %s", name, cmd)
	}
}

// LSPMem 是一个语言服务器占的内存：它所有的进程（每个根一个），连同各自进程组里它起的子进程（tsserver 之类）。
type LSPMem struct {
	Procs int   // 进程数
	RSS   int64 // 常驻内存合计，字节
}

// sampleLSPMem 量每个进程组（组号就是语言服务器的进程号：起的时候 Setpgid）里的进程数和常驻内存；
// 跑一次 ps，在后台 goroutine 里调（System.LSPSampleMem；测试换成假的）。
func sampleLSPMem(pgids []int) map[int]LSPMem {
	cmd := exec.Command("ps", "-A", "-o", "pgid=,rss=")
	shellrun.HideConsole(cmd)
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	want := map[int]bool{}
	for _, g := range pgids {
		want[g] = true
	}
	by := map[int]LSPMem{}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		g, err1 := strconv.Atoi(f[0])
		kb, err2 := strconv.ParseInt(f[1], 10, 64)
		if err1 != nil || err2 != nil || !want[g] {
			continue
		}
		m := by[g]
		m.Procs++
		m.RSS += kb << 10
		by[g] = m
	}
	return by
}

// LSPMemEvery 是设置页开着时多久重新量一次内存。
const LSPMemEvery = 5 * time.Second

// LSPMemory 是每个在跑的语言服务器（名字 → 合计）的内存；记下的旧了（LSPMemEvery）在后台重新量，量完调 redraw
// （任意 goroutine 里；设置窗口给它自己的 Invalidate），LSPMemEvery 之后再调一次好接着量。只有设置页画着时调，
// 所以页面关了就不再量。主线程上调。
func (lm LSPMod) LSPMemory(redraw func()) map[string]LSPMem {
	pids := map[string][]int{}
	var all []int
	for _, sp := range lm.lsp().ServerPids() {
		pids[sp.Name] = append(pids[sp.Name], sp.Pid)
		all = append(all, sp.Pid)
	}
	m := &lm.a.W.Proc.shared.lspMem
	m.Lock()
	defer m.Unlock()
	if len(all) > 0 && time.Since(m.at) >= LSPMemEvery && !m.asking {
		m.asking = true
		sample := lm.a.W.Proc.LSPSampleMem
		core.Spawn(func() { // 不回主线程：结果放进进程共用的 lspMem，重画交给 redraw
			by := sample(all)
			m.Lock()
			m.by, m.at, m.asking = by, time.Now(), false
			m.Unlock()
			if redraw != nil {
				redraw()
				time.AfterFunc(LSPMemEvery, redraw) // 到时候页面还画着就再量一次；关了就不再调 LSPMemory，到此为止
			}
		})
	}
	out := map[string]LSPMem{}
	for name, ps := range pids {
		var sum LSPMem
		seen := false
		for _, p := range ps {
			if v, ok := m.by[p]; ok {
				sum.Procs += v.Procs
				sum.RSS += v.RSS
				seen = true
			}
		}
		if seen {
			out[name] = sum
		}
	}
	return out
}

// lastLSPMem 是上一次量到的每个进程组（进程号）的内存（不触发量；没量过为 nil）。
func (p *Process) lastLSPMem() map[int]LSPMem {
	m := &p.shared.lspMem
	m.Lock()
	defer m.Unlock()
	return m.by
}

// ForgetLSPMem 让下一次 LSPMemory 马上重新量（测试用）。
func (p *Process) ForgetLSPMem() {
	m := &p.shared.lspMem
	m.Lock()
	m.at, m.by = time.Time{}, nil
	m.Unlock()
}
