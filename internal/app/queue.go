package app

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是 git 写命令的队列：每个仓库一条队列，同一个仓库里一条跑完再跑下一条，不同仓库各跑各的。
// 正在跑的可以取消（整个进程组结束，见 git.RunOp），排着的可以移出队列；取消之后重读状态，
// 留下了锁文件（index.lock 之类）就提醒一声，不删。全部抓取 / 全部拉取按 Git 栏的顺序一个仓库一个仓库地排进来。

// Op 是排队的一条会改仓库的 git 命令。
type Op struct {
	Label string // 如 "推送"
	Cmd   string // 输出栏里记的那一行，如 "$ git push"

	args   []string
	input  string                      // 不空时从标准输入喂给命令（git apply 的补丁）
	env    []string                    // 接在默认环境和凭据提示的环境后面的（只有交互式变基用，见 git.RunOpEnv）
	then   func(out string)            // 成功后在主线程上跑
	done   func(out string, err error) // 有的话由它记输出、出提示（命令面板的 git 命令、全部抓取），代替默认的
	cancel context.CancelFunc
	ask    *askOwner // 跑起来时登记的凭据提示（askpass.go）
}

// Running 是仓库里正在跑的那条，没有为 nil。
func (r *Repo) Running() *Op { return r.Ops.running }

// Queued 是仓库里叫 label 的命令在跑或在排队（防止连点两下提交排进两条）。
func (r *Repo) Queued(label string) bool {
	if r.Ops.running != nil && r.Ops.running.Label == label {
		return true
	}
	return slices.ContainsFunc(r.Ops.Queue, func(o *Op) bool { return o.Label == label })
}

// runOp 是 RunOp 们的底：排进仓库的队列，前面没有在跑的就马上跑。
// input 不空时从标准输入喂给命令（git apply 的补丁），note 跟在输出栏那条命令后面。
func (om OpsMod) runOp(r *Repo, label, input, note string, then func(out string), args ...string) {
	om.enqueue(r, &Op{Label: label, Cmd: "$ git " + strings.Join(args, " ") + note, args: args, input: input, then: then})
}

func (om OpsMod) enqueue(r *Repo, o *Op) {
	if r.gone() {
		return
	}
	r.Ops.Queue = append(r.Ops.Queue, o)
	om.nextOp(r)
}

// nextOp 在仓库没有在跑的命令时跑队列里的下一条。
func (om OpsMod) nextOp(r *Repo) {
	if r.Ops.running != nil || len(r.Ops.Queue) == 0 || r.gone() {
		return
	}
	o := r.Ops.Queue[0]
	r.Ops.Queue = slices.Delete(r.Ops.Queue, 0, 1)
	ctx, cancel := context.WithCancel(r.bg.ctx)
	r.Ops.running, r.Ops.Busy, o.cancel = o, o.Label, cancel
	up := om.a.W.Update
	o.ask = om.askRegister(r, r.Name, up)
	env := append(askEnv(o.ask), o.env...) // 交互式变基的 GIT_SEQUENCE_EDITOR 之类接在后面
	type opRun struct {
		out   string
		locks []string
	}
	// 不挂仓库的 scope：命令按自己的 ctx（r.ctx 底下的）取消，跑完 opDone 总要跑（仓库没了也在输出栏记一笔、接着收拾）
	core.Go(keepScope(om.a), func(context.Context) (opRun, error) {
		out, err := git.RunOpKeep(ctx, r.Root, o.input, env, o.ask.keep, o.args...)
		cancel()
		var locks []string
		if errors.Is(err, git.ErrCanceled) {
			locks = git.StaleLocks(r.Root)
		}
		return opRun{out, locks}, err
	}, func(res opRun, err error) {
		om.askDone(o.ask)
		om.opDone(r, o, res.out, err, res.locks)
	})
}

// opDone 是一条命令跑完（主线程）：记输出、出提示，重读状态，跑下一条。
func (om OpsMod) opDone(r *Repo, o *Op, out string, err error, locks []string) {
	if r.Ops.running == o {
		r.Ops.running, r.Ops.Busy = nil, ""
	}
	if o.ask != nil && o.ask.canceled && err != nil { // 凭据框里点了取消：git 是没拿到凭据失败的，当作取消
		err = git.ErrCanceled
	}
	canceled := errors.Is(err, git.ErrCanceled)
	if r.gone() { // 切了工作区或关了窗口：只在输出栏记一笔
		if o.done != nil {
			o.done(out, err)
		} else {
			om.a.Log(r, o.Cmd, canceledText(out, o.Label, locks), canceled || err != nil)
		}
		return
	}
	switch {
	case o.done != nil:
		o.done(out, err)
		if canceled && len(locks) > 0 {
			om.a.Fail(i18n.T("取消后留下了锁文件"), humanErr(locksText(locks)))
		}
	case canceled:
		om.a.Log(r, o.Cmd, canceledText(out, o.Label, locks), true)
		if len(locks) > 0 {
			om.a.Fail(i18n.T("取消后留下了锁文件"), humanErr(locksText(locks)))
		} else {
			om.a.Ws.Toast = i18n.Tf("已取消：%s", o.Label)
		}
	case err != nil:
		om.a.Log(r, o.Cmd, logText(out, err), true)
		om.a.Fail(i18n.Tf("%s失败", o.Label), err)
	default:
		om.a.Log(r, o.Cmd, logText(out, nil), false)
		om.a.Ws.Toast = i18n.Tf("%s完成", o.Label)
		if o.then != nil {
			o.then(out)
		}
	}
	om.a.Repos().RefreshRepo(r, WhyOp)
	om.nextOp(r)
	om.a.Space().writesStopped()
}

// canceledText 是取消了的命令在输出栏里的正文：命令已经输出的、"已取消：…"、留下的锁文件。
func canceledText(out, label string, locks []string) string {
	text := strings.TrimRight(out, "\n")
	if text != "" {
		text += "\n"
	}
	text += i18n.Tf("已取消：%s", label)
	if len(locks) > 0 {
		text += "\n" + locksText(locks)
	}
	return text
}

// locksText 是取消后留下锁文件的提醒。
func locksText(locks []string) string {
	return i18n.Tf("仓库里有锁文件：%s。如果确定没有别的 git 在跑，手动删掉它再继续；Grove 不会替你删。",
		i18n.List(locks))
}

// CancelOp 取消仓库里正在跑的命令（git 的整个进程组都结束）；跑完的回调照常走，记"已取消"并重读状态。
func (om OpsMod) CancelOp(r *Repo) {
	if o := r.Ops.running; o != nil && o.cancel != nil {
		o.cancel()
	}
}

// Dequeue 把仓库队列里第 i 条（还没跑的）移出队列。
func (om OpsMod) Dequeue(r *Repo, i int) {
	if i < 0 || i >= len(r.Ops.Queue) {
		return
	}
	o := r.Ops.Queue[i]
	r.Ops.Queue = slices.Delete(r.Ops.Queue, i, i+1)
	if o.done != nil {
		o.done("", git.ErrCanceled)
	} else {
		om.a.Log(r, o.Cmd, i18n.Tf("已移出队列：%s", o.Label), false)
	}
}

// WritesRunning 是还在跑或在排队的写命令，"仓库：名字"（克隆是"克隆 目录名"），退出和切工作区前问用。
func (om OpsMod) WritesRunning() []string {
	var ops []string
	for _, r := range om.a.Ws.Repos {
		if o := r.Ops.running; o != nil {
			ops = append(ops, r.Name+i18n.Colon()+o.Label)
		}
		for _, o := range r.Ops.Queue {
			ops = append(ops, r.Name+i18n.Colon()+o.Label)
		}
	}
	for _, cl := range om.a.Ws.Net.Clones {
		ops = append(ops, i18n.Tf("克隆 %s", cl.Name))
	}
	return ops
}

// gone 是仓库已经不在用了（移除、切工作区、关窗口）：它的读命令和写命令都取消了。
func (r *Repo) gone() bool { return r.bg.ctx.Err() != nil }

// close 取消仓库所有在跑的 git 命令（读的和写的）、清空队列、关掉它的终端和监听。
func (r *Repo) close(proc *Process) {
	queued := r.Ops.Queue
	r.Ops.Queue = nil
	r.bg.stop()
	for _, o := range queued {
		if o.done != nil { // 全部抓取里排着的：算没跑，接着排下一个（下一个多半也关了，跳过）
			o.done("", git.ErrCanceled)
		}
	}
	r.closeTerms(proc)
}

// NetJobs 是工作区里和远端打交道、跨仓库的那些：全部抓取 / 拉取、这次记住的凭据、正在跑的克隆。
type NetJobs struct {
	Batch  *Batch // 正在跑的全部抓取 / 全部拉取，nil 为没有
	creds  map[string]credPass
	Clones []*Clone // 正在跑的克隆（clone.go），侧栏顶上一个一行
}

// Batch 是正在跑的全部抓取 / 全部拉取：按 Git 栏的顺序一个仓库跑完再排下一个，失败的不挡后面的。
type Batch struct {
	Label   string // "抓取" / "拉取"
	Total   int
	Done    int   // 跑完（或跳过）的仓库数
	Cur     *Repo // 正在跑（或排着）的那个仓库
	OK      int
	Failed  []string // 失败的仓库名
	Skipped []string // 跳过的仓库名（拉取时没有上游的）
	Stopped bool     // 用户点了停止：后面的不跑了

	repos []*Repo
	args  func(r *Repo) (args []string, skip string)
	op    *Op
}

// FetchAll 是全部抓取：每个仓库 git fetch --prune。
func (om OpsMod) FetchAll() {
	om.runAll(i18n.T("抓取"), func(*Repo) ([]string, string) { return []string{"fetch", "--prune"}, "" })
}

// PullAll 是全部拉取：每个有上游分支的仓库按设置里的拉取方式拉（和单个仓库的拉取一样，默认 --ff-only）；
// 没有上游的跳过。不自动贮藏：有冲突的改动时 git 自己会拒绝，算失败。
func (om OpsMod) PullAll() {
	om.runAll(i18n.T("拉取"), func(r *Repo) ([]string, string) {
		if Upstream(r) == "" {
			return nil, i18n.T("没有上游分支，跳过")
		}
		return PullArgs(om.a.W.Shared.Settings.PullMode), ""
	})
}

func (om OpsMod) runAll(label string, args func(r *Repo) ([]string, string)) {
	if om.a.Ws.Net.Batch != nil {
		om.a.Ws.Toast = i18n.Tf("正在全部%s（%d/%d）", om.a.Ws.Net.Batch.Label, om.a.Ws.Net.Batch.Done+1, om.a.Ws.Net.Batch.Total)
		return
	}
	repos := slices.DeleteFunc(slices.Clone(om.a.Ws.Repos), func(r *Repo) bool { return r.Plain }) // 普通文件夹没有远程
	if len(repos) == 0 {
		return
	}
	b := &Batch{Label: label, Total: len(repos), repos: repos, args: args}
	om.a.Ws.Net.Batch = b
	om.batchNext(b)
}

// batchNext 排下一个仓库；都跑完了出汇总的 toast。
func (om OpsMod) batchNext(b *Batch) {
	for b.Done < b.Total {
		r := b.repos[b.Done]
		var args []string
		skip := ""
		switch {
		case b.Stopped:
			om.batchEnd(b)
			return
		case r.gone() || !slices.Contains(om.a.Ws.Repos, r):
			skip = i18n.T("已经不在列表里，跳过")
		default:
			args, skip = b.args(r)
		}
		if skip != "" {
			om.a.Log(r, i18n.Tf("全部%s", b.Label), skip, false)
			b.Skipped = append(b.Skipped, r.Name)
			b.Done++
			continue
		}
		b.Cur = r
		o := &Op{Label: b.Label, Cmd: "$ git " + strings.Join(args, " "), args: args}
		o.done = func(out string, err error) {
			switch {
			case errors.Is(err, git.ErrCanceled):
				om.a.Log(r, o.Cmd, canceledText(out, o.Label, nil), true)
				b.Skipped = append(b.Skipped, r.Name)
			case err != nil:
				om.a.Log(r, o.Cmd, logText(out, err), true)
				b.Failed = append(b.Failed, r.Name)
			default:
				om.a.Log(r, o.Cmd, logText(out, nil), false)
				b.OK++
			}
			b.Done++
			b.Cur, b.op = nil, nil
			om.batchNext(b)
		}
		b.op = o
		om.enqueue(r, o)
		return
	}
	om.batchEnd(b)
}

func (om OpsMod) batchEnd(b *Batch) {
	if om.a.Ws.Net.Batch == b {
		om.a.Ws.Net.Batch = nil
	}
	head := i18n.Tf("全部%s完成", b.Label)
	if b.Stopped {
		head = i18n.Tf("全部%s已停止", b.Label)
	}
	msg := head + i18n.Tf("：成功 %d 个", b.OK)
	if n := len(b.Failed); n > 0 {
		msg += i18n.Tf("，失败 %d 个（%s）", n, i18n.List(b.Failed))
	}
	if n := len(b.Skipped); n > 0 {
		msg += i18n.Tf("，跳过 %d 个", n)
	}
	if rest := b.Total - b.Done; rest > 0 {
		msg += i18n.Tf("，没跑 %d 个", rest)
	}
	om.a.Ws.Toast = msg
}

// StopBatch 停止全部抓取 / 全部拉取：正在跑的那个仓库取消，后面的不跑了。
func (om OpsMod) StopBatch() {
	b := om.a.Ws.Net.Batch
	if b == nil {
		return
	}
	b.Stopped = true
	r, o := b.Cur, b.op
	switch {
	case r == nil || o == nil:
		om.batchNext(b)
	case r.Ops.running == o:
		om.CancelOp(r) // 跑完的回调接着走 batchNext，看到 Stopped 就收尾
	default:
		if i := slices.Index(r.Ops.Queue, o); i >= 0 {
			om.Dequeue(r, i)
		}
	}
}
