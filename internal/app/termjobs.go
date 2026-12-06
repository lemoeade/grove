package app

import (
	"context"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/lemoeade/grove/internal/core"
)

// 这个文件是"终端的 shell 是哪个进程、前台在跑什么、在哪个目录"：mygo 的终端不给进程号，从应用的子进程里认领
// （pollPids / claimPids）；前台的命令按 ps 读（一次拿到进程组、终端的前台进程组、可执行文件名和命令行）：
// 关格 / 关标签前问一格（TermPane.Job，两次 ps -p），后台轮询 agent 时一次 ps -A 读所有格（foregroundJobs，agents.go），
// 名字都按 jobName 算（node 跑的脚本写的 agent 按脚本名认）；shell 现在的目录按 lsof 读（procCwd）。
// termd 里的 shell 忙不忙由 termd 自己用 TIOCGPGRP 看（termd.proc.busy，"停止终端后台进程"的提示用），
// 那里有不在任何窗口里的会话、应用不知道它们的进程号，所以不走这里。

// 认领 shell 的进程号：mygo 的终端不给进程号，只好看应用的子进程里有终端（tty）的那些
// （git 子进程没有终端），按进程号从小到大分给按启动先后排队的格。认领过的进程号整个进程里不再给别的格
// （测试里一个进程有好几个 App）。还没认领到就关掉的格，closeTerm 等它的 shell 退干净，免得被下一个格认走。
// （试过把记号放进 shell 的环境再用 ps -E 对，本机的 ps 看不到别的进程的环境。）
// 认领过的进程号和排队的格都记在 Process 共用的状态里（procState.claim）：几个窗口的 shell 都是这个进程的子进程，
// 各排各的队的话，一个窗口会把另一个窗口同时起的 shell 认走。哪个窗口轮询到了都按共用的队分，各窗口都在主线程上。

// pollPids 在后台找排队的格的 shell 的进程号，最多找 3 秒。
func (tm TermMod) pollPids() {
	if tm.a.Ws.Term.pidPolling || tm.a.W.Update == nil {
		return
	}
	tm.a.Ws.Term.pidPolling = true
	var done atomic.Bool
	ws := wsScope(tm.a)
	ctx := ws.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	// 不用 core.Go：轮询，每找一次回一次主线程；工作区切换或关窗口后随 ctx 立即停下，不留多余的 ps -A
	core.Spawn(func() {
		for i := 0; i < 20 && !done.Load(); i++ {
			t := time.NewTimer(150 * time.Millisecond)
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-t.C:
			}
			kids := ttyChildren(ctx)
			if ctx.Err() != nil {
				return
			}
			last := i == 19
			ws.Up(func() {
				if !ws.Alive() {
					return
				}
				if tm.claimPids(kids) || last {
					done.Store(true)
					tm.a.Ws.Term.pidPolling = false
				}
			})
		}
	})
}

// pidWaiter 是排队等认领 shell 进程号的一格和它所在的窗口（认领到了让那个窗口换 agent 轮询的表）。
type pidWaiter struct {
	p  *TermPane
	tm TermMod
}

// queuePid 把刚在应用进程里起了 shell 的格 p 排到共用的队尾（重新启动的先拿掉原来的位置）。
func (tm TermMod) queuePid(p *TermPane) {
	cl := &tm.a.W.Proc.shared.claim
	cl.Lock()
	cl.wait = slices.DeleteFunc(cl.wait, func(w pidWaiter) bool { return w.p == p })
	cl.wait = append(cl.wait, pidWaiter{p, tm})
	cl.Unlock()
}

// claimPids 把 kids 里没认领过的按共用的队分给排队的格（哪个窗口的都分），返回还有没有格在等。
// 认领到之前 shell 就退出了的格（rc 出错、命令一跑就完）也出队：留在队首会把下一个格的 shell 认走，
// 后面的格一个个错位拿到前一个格的进程号。关掉了的、终端已经结束了的（退出的回调还没回到主线程）也算。
// kids 是后台读的，读完到这里之间退出的 shell 也跳过（pidAlive）。
func (tm TermMod) claimPids(kids []int) bool {
	cl := &tm.a.W.Proc.shared.claim
	cl.Lock()
	for pid := range cl.pids {
		if !pidAlive(pid) {
			delete(cl.pids, pid)
		}
	}
	cl.wait = slices.DeleteFunc(cl.wait, func(w pidWaiter) bool { return w.p.pidDone() })
	others := map[*App]TermMod{}
	for _, k := range kids {
		if len(cl.wait) == 0 {
			break
		}
		if !cl.pids[k] && pidAlive(k) {
			cl.pids[k] = true
			w := cl.wait[0]
			w.p.pid = k
			cl.wait = cl.wait[1:]
			if w.tm.a != tm.a {
				others[w.tm.a] = w.tm
			}
		}
	}
	left := len(cl.wait)
	cl.Unlock()
	tm.syncAgents()
	for _, o := range others {
		o.syncAgents()
	}
	return left == 0
}

// pidDone 是这一格不用再等认领进程号了：认领到了、关了、shell 退了（Done 关上了也算：回调可能还在路上）。
func (p *TermPane) pidDone() bool {
	if p.Term == nil || p.Exited || p.pid != 0 {
		return true
	}
	select {
	case <-p.Term.Done():
		return true
	default:
		return false
	}
}

// Job 是这一格前台在跑的命令的名字：没在跑为 ""，不知道 shell 的进程号（还没认领到）为 "?"。
func (p *TermPane) Job() string {
	if p.Term == nil || p.Exited {
		return ""
	}
	if p.pid == 0 {
		return "?"
	}
	return foregroundJob(p.pid)
}

// proc 是 ps 的一行。
type proc struct {
	pgid, tpgid int      // 进程组；它终端的前台进程组（没有终端为 0）
	comm        string   // 可执行文件的名字（ucomm：不带目录，最多 16 字节）
	args        []string // 命令行按空白切开（路径带空格会被切断，所以名字先看 comm）
}

// procCols 是 readProcs 要 ps 打的列（带表头：parseProcs 按表头切）。
const procCols = "pid,pgid,tpgid,ucomm,args"

// readProcs 跑一次 ps，sel 选进程（"-A" 或 "-p", "1,2"），按进程号返回；ps 失败（-p 的进程都没了也算）为 nil。
func readProcs(sel ...string) map[int]proc {
	out, err := exec.Command("ps", append(sel, "-o", procCols)...).Output()
	if err != nil {
		return nil
	}
	return parseProcs(string(out))
}

// parseProcs 读 ps -o procCols 带表头的输出。ucomm 可能带空格（"Claude Helper (R"），ps 把不是最后一列的文字列
// 补成同宽，所以按表头里 UCOMM、ARGS 的位置切；对不上的行（名字里有多字节字符时补齐可能按字宽算）退回按空白切。
func parseProcs(out string) map[int]proc {
	head, rest, _ := strings.Cut(out, "\n")
	cs, as := strings.Index(head, "UCOMM"), strings.Index(head, "ARGS")
	if cs < 0 || as <= cs {
		return nil
	}
	rows := map[int]proc{}
	for len(rest) > 0 {
		var line string
		line, rest, _ = strings.Cut(rest, "\n")
		if line == "" {
			continue
		}
		var comm string
		var args []string
		num := strings.Fields(line[:min(cs, len(line))])
		if len(num) == 3 && len(line) > as && line[as-1] == ' ' && line[cs-1] == ' ' {
			comm, args = strings.TrimSpace(line[cs:as]), strings.Fields(line[as:])
		} else if f := strings.Fields(line); len(f) >= 4 {
			num, comm, args = f[:3], f[3], f[4:]
		} else {
			continue
		}
		pid, err := strconv.Atoi(num[0])
		if err != nil {
			continue
		}
		pgid, _ := strconv.Atoi(num[1])
		tpgid, _ := strconv.Atoi(num[2])
		rows[pid] = proc{pgid, tpgid, comm, args}
	}
	return rows
}

// fgJob 是 shell sh 前台在跑的命令：shell 的进程组不是它终端的前台进程组时，前台那一组组长（在 rows 里找）的名字，
// 组长已经没了为 "?"；在提示符那里等着、只有后台任务（&）的为 ""。
func fgJob(rows map[int]proc, sh proc) string {
	if sh.tpgid <= 0 || sh.tpgid == sh.pgid {
		return ""
	}
	lead, ok := rows[sh.tpgid]
	if !ok {
		return "?"
	}
	return jobName(lead.comm, lead.args)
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

// formatPIDs 把正整数 pid 列表拼成逗号分隔的字符串（供 ps -p 使用）。
func formatPIDs(pids []int) string {
	var buf [64]byte
	b := buf[:0]
	for _, pid := range pids {
		if pid <= 0 {
			continue
		}
		if len(b) > 0 {
			b = append(b, ',')
		}
		b = strconv.AppendInt(b, int64(pid), 10)
	}
	return string(b)
}

// parseShellPGIDs 解析 ps -p <pids> -o pid,pgid,tpgid 的轻量输出。
func parseShellPGIDs(out string) map[int]proc {
	_, rest, ok := strings.Cut(out, "\n")
	if !ok {
		return nil
	}
	rows := map[int]proc{}
	for len(rest) > 0 {
		var line string
		line, rest, _ = strings.Cut(rest, "\n")
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		pid, err := strconv.Atoi(f[0])
		if err != nil {
			continue
		}
		pgid, _ := strconv.Atoi(f[1])
		tpgid, _ := strconv.Atoi(f[2])
		rows[pid] = proc{pgid: pgid, tpgid: tpgid}
	}
	return rows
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

// isInterpreter 是跑脚本的解释器：前台是它们时按脚本的名字算（脚本写的 agent：node / bun / python 跑的）。
func isInterpreter(name string) bool {
	switch name {
	case "node", "bun", "deno", "python", "python3", "ruby":
		return true
	}
	return false
}

// jobName 是进程的命令名，comm 是可执行文件名（ucomm），args 是按空白切开的命令行；登录 shell 的 - 去掉。
//   - comm 或 argv[0] 是解释器时：改过进程名的（argv[0] 不是解释器，比如把 process.title 设成 claude 的）取 argv[0]，
//     否则取跑的脚本的名字（跳过 - 开头的参数和 run，去掉扩展名），没有脚本就是解释器的名字；
//   - 否则取 comm（路径带空格时 argv[0] 被切断了，comm 不会）；comm 被截到 16 字节、argv[0] 是它加长的样子时取 argv[0]；
//   - comm 为空时按 argv[0] 算，都没有为 "?"。
func jobName(comm string, args []string) string {
	a0 := ""
	if len(args) > 0 {
		a0 = strings.TrimPrefix(filepath.Base(args[0]), "-")
	}
	name := a0
	if comm != "" {
		name = strings.TrimPrefix(filepath.Base(comm), "-")
	}
	if name == "" {
		return "?"
	}
	if isInterpreter(name) || isInterpreter(a0) {
		if a0 != "" && !isInterpreter(a0) {
			return a0
		}
		for _, arg := range args[min(1, len(args)):] {
			if strings.HasPrefix(arg, "-") || arg == "run" {
				continue
			}
			base := filepath.Base(arg)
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

// procCwd 是进程现在的工作目录（lsof），读不到为 ""。
func procCwd(pid int) string { return procCwds([]int{pid})[pid] }

// procCwds 是几个进程现在的工作目录，一次 lsof 读完（关窗口、换工作区时在主线程上读每个终端：一格一次 lsof 就卡）；
// 读不到的不在表里。
func procCwds(pids []int) map[int]string {
	if len(pids) == 0 {
		return nil
	}
	ps := make([]string, len(pids))
	for i, pid := range pids {
		ps[i] = strconv.Itoa(pid)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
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
