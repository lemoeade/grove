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

// Op（repo.Op）是排队的一条会改仓库的 git 命令，队列本身是 repo.OpQueue；这里是怎么跑：凭据提示、输出栏、提示。

// opCmdLine 是输出栏里记的那行命令：遮掉地址里的凭据，并省掉防参数注入、防通配用的选项以保持显示简洁。
func opCmdLine(args []string) string {
	shown := make([]string, 0, len(args))
	for _, a := range args {
		if a == "--end-of-options" || a == "--whitespace=nowarn" || a == "--literal-pathspecs" {
			continue
		}
		shown = append(shown, a)
	}
	return gitCmdLine(shown)
}

// opNeedsAskpass 报告这条 git 命令是否可能访问远端需要凭据提示：
// 只对网络子命令（fetch / pull / push / clone / ls-remote / submodule）注入 GIT_ASKPASS / SSH_ASKPASS，
// 本地命令（commit / merge / switch / apply / add 等）绝不注入，防止本地 hook 弹出凭据框或窃取缓存凭据。
func opNeedsAskpass(args []string) bool {
	hasAskAlias := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-c" || a == "-C" || a == "--git-dir" || a == "--work-tree" || a == "--namespace" || a == "--super-prefix":
			if a == "-c" && i+1 < len(args) && strings.HasPrefix(args[i+1], "alias.ask=") {
				hasAskAlias = true
			}
			i++
		case strings.HasPrefix(a, "-"):
			continue
		default:
			switch a {
			case "fetch", "pull", "push", "clone", "ls-remote", "submodule":
				return true
			case "ask":
				return hasAskAlias
			}
			return false
		}
	}
	return false
}

// runOp 是 RunOp 们的底：排进仓库的队列，前面没有在跑的就马上跑。
// input 不空时从标准输入喂给命令（git apply 的补丁），note 跟在输出栏那条命令后面。
func (om OpsMod) runOp(r *Repo, label, input, note string, then func(out string), args ...string) {
	om.enqueue(r, &Op{Label: label, Cmd: opCmdLine(args) + note, Args: args, Input: input, Then: then})
}

// runChecked 同 RunOpThen，跑之前先在后台跑 check（见 Op.Check）：它报错就不跑，按这条失败了提示。
func (om OpsMod) runChecked(r *Repo, label string, check func(ctx context.Context, root string) error, then func(out string), args ...string) {
	om.enqueue(r, &Op{Label: label, Cmd: opCmdLine(args), Args: args, Then: then, Check: check})
}

func (om OpsMod) enqueue(r *Repo, o *Op) {
	if r.Gone() {
		return
	}
	r.Ops.Queue = append(r.Ops.Queue, o)
	om.nextOp(r)
}

// nextOp 在仓库没有在跑的命令时跑队列里的下一条。
func (om OpsMod) nextOp(r *Repo) {
	if r.Gone() {
		return
	}
	o, ctx := r.Ops.Next(r.Ctx())
	if o == nil {
		return
	}
	up := om.a.W.Update
	var ask *askOwner
	if opNeedsAskpass(o.Args) {
		ask = om.askRegister(r, r.Name, up) // 跑起来时登记的凭据提示（askpass.go）
	}
	run := func(ctx context.Context, input string, args []string) (string, error) {
		env, keep := o.Env, &git.Keep{}
		switch {
		case ask != nil && opNeedsAskpass(args):
			env, keep = append(askEnv(ask), o.Env...), ask.keep // 交互式变基的 GIT_SEQUENCE_EDITOR 之类接在后面
		case o.Slow:
			keep.Hold()
		}
		return git.RunOpKeep(ctx, r.Root, input, env, keep, args...)
	}
	type opRun struct {
		out   string
		locks []string
	}
	// 不挂仓库的 scope：命令按自己的 ctx（r.ctx 底下的）取消，跑完 opDone 总要跑（仓库没了也在输出栏记一笔、接着收拾）
	core.Go(keepScope(om.a), func(context.Context) (opRun, error) {
		if o.Check != nil {
			if err := o.Check(ctx, r.Root); err != nil {
				o.Cancel()
				return opRun{}, err
			}
		}
		out, err := run(ctx, o.Input, o.Args)
		if err == nil && o.Rest != nil {
			var rest []string
			if rest, err = o.Rest(ctx, r.Root); err == nil && rest != nil {
				var more string
				more, err = run(ctx, "", rest)
				out = strings.TrimLeft(out+"\n"+more, "\n")
			}
		}
		o.Cancel()
		var locks []string
		if errors.Is(err, git.ErrCanceled) && !r.Gone() {
			locks = git.StaleLocks(r.Root)
		}
		return opRun{out, locks}, err
	}, func(res opRun, err error) {
		om.askDone(ask)
		om.opDone(r, o, ask, res.out, err, res.locks)
	})
}

// opDone 是一条命令跑完（主线程）：记输出、出提示，重读状态，跑下一条。
func (om OpsMod) opDone(r *Repo, o *Op, ask *askOwner, out string, err error, locks []string) {
	r.Ops.Finish(o)
	if ask != nil && ask.canceled && err != nil { // 凭据框里点了取消：git 是没拿到凭据失败的，当作取消
		err = git.ErrCanceled
	}
	canceled := errors.Is(err, git.ErrCanceled)
	batched := om.a.Ws.Net.Batch != nil && om.a.Ws.Net.Batch.op == o // 全部拉取：汇总里说，不一个个弹
	if r.Gone() {                                                    // 切了工作区或关了窗口：只在输出栏记一笔
		if o.Done != nil {
			o.Done(out, err)
		} else {
			om.a.Log(r, o.Cmd, canceledText(out, o.Label, locks), canceled || err != nil)
		}
		return
	}
	switch {
	case o.Done != nil:
		o.Done(out, err)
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
		if o.Then != nil {
			o.Then(out)
		}
	}
	if err == nil && autostashKept(out) && !batched {
		om.a.Fail(i18n.Tf("%s完成，没提交的改动放回时有冲突", o.Label),
			humanErr(i18n.T("同一处两边都改了，文件里留着冲突标记，在 Git 栏里解决。改动原样的一份还在贮藏里（autostash），解决完可以删掉它。")))
	}
	om.a.Repos().RefreshRepo(r, WhyOp)
	om.nextOp(r)
	om.a.Space().writesStopped()
}

// autostashKept 是 out 里 git 说 --autostash 贮藏的改动放回时有冲突、留在贮藏里了。命令本身成功了（退出码是 0），
// 不看输出就当一切都好，编辑着的文件里却多了冲突标记。git 2.55 换了说法，两种都认（macOS 自带的还是旧的，Homebrew 的是新的）。
func autostashKept(out string) bool {
	return strings.Contains(out, "Applying autostash resulted in conflicts") ||
		strings.Contains(out, "Your local changes are stashed, however applying them")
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
	if o := r.Running(); o != nil {
		o.Cancel()
	}
}

// Dequeue 把仓库队列里第 i 条（还没跑的）移出队列。
func (om OpsMod) Dequeue(r *Repo, i int) {
	if i < 0 || i >= len(r.Ops.Queue) {
		return
	}
	o := r.Ops.Queue[i]
	r.Ops.Queue = slices.Delete(r.Ops.Queue, i, i+1)
	if o.Done != nil {
		o.Done("", git.ErrCanceled)
	} else {
		om.a.Log(r, o.Cmd, i18n.Tf("已移出队列：%s", o.Label), false)
	}
}

// WritesRunning 是还在跑或在排队的写命令，"仓库：名字"（克隆是"克隆 目录名"，后台写盘的替换是"替换 N 个文件"），退出和切工作区前问用。
func (om OpsMod) WritesRunning() []string {
	var ops []string
	for _, r := range om.a.Ws.Repos {
		if o := r.Running(); o != nil {
			ops = append(ops, r.Name+i18n.Colon()+o.Label)
		}
		for _, o := range r.Ops.Queue {
			ops = append(ops, r.Name+i18n.Colon()+o.Label)
		}
	}
	for _, cl := range om.a.Ws.Net.Clones {
		ops = append(ops, i18n.Tf("克隆 %s", cl.Name))
	}
	if s := om.a.Search().replacing(); s != "" { // 不取消：写了一半的文件没法撤销，等它写完（几秒）
		ops = append(ops, s)
	}
	return ops
}

// close 取消仓库所有在跑的 git 命令（读的和写的）、清空队列、关掉它的终端和监听，并回收常驻 cat-file 进程池。
func closeRepo(r *Repo, proc *Process) {
	queued := r.Ops.Queue
	r.Ops.Queue = nil
	r.Cancel()
	git.ClosePool(r.Root)
	for _, o := range queued {
		if o.Done != nil { // 全部抓取里排着的：算没跑，接着排下一个（下一个多半也关了，跳过）
			o.Done("", git.ErrCanceled)
		}
	}
	closeTerms(r, proc)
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
	Kept    []string // 成功了、但自动贮藏的改动放回时有冲突的仓库名
	Skipped []string // 跳过的仓库名（拉取时没有上游的）
	Stopped bool     // 用户点了停止：后面的不跑了

	repos []*Repo
	next  func(r *Repo) (o *Op, skip string)
	op    *Op
	ws    core.Scope
}

// batchRunning 是有正在跑的全部抓取 / 全部拉取。
func (om OpsMod) batchRunning() bool { return om.a.Ws.Net.Batch != nil }

// FetchAll 是全部抓取：每个仓库 git fetch --prune。
func (om OpsMod) FetchAll() {
	om.runAll(i18n.T("抓取"), func(*Repo) (*Op, string) {
		args := []string{"fetch", "--prune"}
		return &Op{Label: i18n.T("抓取"), Cmd: opCmdLine(args), Args: args}, ""
	})
}

// PullAll 是全部拉取：每个有上游分支的仓库按设置里的拉取方式拉（和单个仓库的拉取一样，默认 --ff-only）；
// 没有上游的跳过。只快进、合并时改到同一个文件的 git 自己会拒绝，算失败；变基的会先贮藏（PullArgs），
// 放回时有冲突的在汇总里点名。
func (om OpsMod) PullAll() {
	om.runAll(i18n.T("拉取"), func(r *Repo) (*Op, string) {
		if Upstream(r) == "" {
			return nil, i18n.T("没有上游分支，跳过")
		}
		return om.pullOp(), ""
	})
}

func (om OpsMod) runAll(label string, next func(r *Repo) (*Op, string)) {
	if om.a.Ws.Net.Batch != nil {
		om.a.Ws.Toast = i18n.Tf("正在全部%s（%d/%d）", om.a.Ws.Net.Batch.Label, om.a.Ws.Net.Batch.Done+1, om.a.Ws.Net.Batch.Total)
		return
	}
	repos := slices.DeleteFunc(slices.Clone(om.a.Ws.Repos), func(r *Repo) bool { return r.Plain }) // 普通文件夹没有远程
	if len(repos) == 0 {
		return
	}
	b := &Batch{Label: label, Total: len(repos), repos: repos, next: next, ws: wsScope(om.a)}
	om.a.Ws.Net.Batch = b
	om.batchNext(b)
}

// batchNext 排下一个仓库；都跑完了出汇总的 toast。
func (om OpsMod) batchNext(b *Batch) {
	if !b.ws.Alive() {
		return
	}
	for b.Done < b.Total {
		r := b.repos[b.Done]
		var o *Op
		skip := ""
		switch {
		case b.Stopped:
			om.batchEnd(b)
			return
		case r.Gone() || !slices.Contains(om.a.Ws.Repos, r):
			skip = i18n.T("已经不在列表里，跳过")
		default:
			o, skip = b.next(r)
		}
		if skip != "" {
			om.a.Log(r, i18n.Tf("全部%s", b.Label), skip, false)
			b.Skipped = append(b.Skipped, r.Name)
			b.Done++
			continue
		}
		b.Cur = r
		o.Done = func(out string, err error) {
			if !b.ws.Alive() {
				b.Cur, b.op = nil, nil
				return
			}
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
				if autostashKept(out) {
					b.Kept = append(b.Kept, r.Name)
				}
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
	if !b.ws.Alive() {
		return
	}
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
	if len(b.Kept) > 0 {
		om.a.Fail(i18n.Tf("全部%s：有仓库没提交的改动放回时有冲突", b.Label),
			humanErr(i18n.Tf("%s：文件里留着冲突标记，在 Git 栏里解决。改动原样的一份还在各自的贮藏里（autostash），解决完可以删掉它。", i18n.List(b.Kept))))
	}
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
	case r.Running() == o:
		om.CancelOp(r) // 跑完的回调接着走 batchNext，看到 Stopped 就收尾
	default:
		if i := slices.Index(r.Ops.Queue, o); i >= 0 {
			om.Dequeue(r, i)
		}
	}
}
