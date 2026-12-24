package repo

import (
	"context"
	"slices"

	"github.com/lemoeade/grove/internal/git"
)

// OpKind 是哪一种 git 写命令。
type OpKind uint8

const (
	OtherOp OpKind = iota // 没有谁单独问它
	FetchOp
	PullOp
	PushOp
	CommitOp // 含修改上一次提交
	OptimizeOp
)

// Op 是排队的一条会改仓库的 git 命令。怎么跑（凭据提示）在 app 的 queue.go，跑完怎么说在 ending.go。
type Op struct {
	Kind  OpKind // 哪一种：别处要问"这种在跑或在排队吗"的才标（Repo.Queued），名字是给人看的，随界面语言变
	Label string // 如 "推送"
	Cmd   string // 输出栏里记的那一行，如 "$ git push"

	Args  []string
	Input string           // 不空时从标准输入喂给命令（git apply 的补丁）
	Env   []string         // 接在默认环境和凭据提示的环境后面的（只有交互式变基用，见 git.RunOpKeep）
	Slow  bool             // 可能要跑很久：不限时间，只能取消
	Then  func(out string) // 做成了，说完之后在主线程上跑；仓库已经关了的不跑
	// End 有的话在跑完、还没说结果时（主线程）跑一次：收自己的状态，看输出说清这次算什么（Ending），记和说还是由 app 来。
	// 取消了、还排着就移出队列了、仓库关了也会跑，err 是 git.ErrCanceled
	End func(out string, err error) Ending
	// Check 有的话在排到它、命令跑之前（后台）先跑：返回错误就不跑命令，当作这条失败了。用来核对确认之后、排队期间
	// 可能变了的东西（stash@{n} 还指着那条贮藏、HEAD 还是问的时候那个）
	Check func(ctx context.Context, root string) error
	// Rest 有的话在命令成功之后（后台）跑：返回接着要跑的那条命令的参数（nil 是没有了），两条算一条；返回错误就不跑了，当作这条失败了。
	// 拉取用它在抓取和合并之间核对（git.AfterFetch）
	Rest func(ctx context.Context, root string) ([]string, error)

	// Halts 是可能停在半路的命令（合并、变基、拣选、还原、拉取、继续、跳过、放回贮藏）：跑完看一眼停在哪，写进 Halted
	Halts  bool
	Halted *Halt // 跑完停在了哪，End 里看；没停是 nil

	cancel context.CancelFunc
}

// Halt 是一条命令跑完时仓库停在哪：等不及重读状态，提示里就要说清几个文件有冲突、停在第几步。
type Halt struct {
	Ongoing   git.Ongoing  // 进行到一半的操作；放回贮藏有冲突时是 NoOp
	At        git.Progress // 停在哪一步
	Conflicts []string     // 有冲突的文件，按路径排
	Merged    []string     // 放回贮藏有冲突时，没冲突的里 git 留在暂存区里的（改了、删了的）
	Empty     bool         // 停在的拣选 / 还原没剩下改动
}

// Ending 是一条命令跑完该怎么说和默认的不一样的地方；零值是照默认：取消了、失败了、做成了各说各的。
type Ending struct {
	Stopped string // 停在了半路（冲突、edit、exec 失败）等用户接着处理：不算失败，说这句
	Action  string // 停在了半路、做成了时提示上的按钮（"打开 config.yaml"），空是没有
	Do      func() // 点了 Action 做的
	Done    string // 做成了说的，空是"X完成"
	Err     error  // 代替原来的错误（补一句该怎么办）
	Log     string // 做成了时输出栏里的正文，空是命令的输出
	Mixed   bool   // 做成了，可还有要接着处理的（放回自动贮藏时有冲突）：Done 照 Stopped 的样子说
	Quiet   bool   // 只记进输出栏不说：批量的在汇总里说，git 不肯的接着问要不要强制
	Output  bool   // 用户敲的命令：跑完翻到输出栏给他看，做成了不另说
	Again   func() // 没做成时出错框上多一个"改一改再试"：回到填好的框（克隆）；nil 是没有
	Next    func() // 说完之后跑，成不成都跑（仓库关了也跑）
}

// Cancel 取消这条命令（在跑的话 git 的整个进程组都结束）。
func (o *Op) Cancel() {
	if o.cancel != nil {
		o.cancel()
	}
}

// OpQueue 是一个仓库的 git 写命令：一次跑一条，别的排队。
type OpQueue struct {
	Busy    string // 正在跑的 git 写命令的名字，如 "推送"；空为没有（排着的在 Queue）
	Queue   []*Op  // 排着队、还没跑的 git 写命令
	running *Op    // 正在跑的那条
}

// Next 在没有在跑的命令时把队首那条取出来当作在跑的：返回它和它的 ctx（parent 底下的，Cancel 取消）。
// 有在跑的或队列空着为 nil。
func (q *OpQueue) Next(parent context.Context) (*Op, context.Context) {
	if q.running != nil || len(q.Queue) == 0 {
		return nil, nil
	}
	o := q.Queue[0]
	q.Queue = slices.Delete(q.Queue, 0, 1)
	ctx, cancel := context.WithCancel(parent)
	q.running, q.Busy, o.cancel = o, o.Label, cancel
	return o, ctx
}

// Finish 是 o 跑完了：它还是在跑的那条就清掉。
func (q *OpQueue) Finish(o *Op) {
	if q.running == o {
		q.running, q.Busy = nil, ""
	}
}

// Pending 是有命令在跑或在排队。
func (q *OpQueue) Pending() bool { return q.running != nil || len(q.Queue) > 0 }

// Running 是仓库里正在跑的那条，没有为 nil。
func (r *Repo) Running() *Op { return r.Ops.running }

// Queued 是仓库里有 kind 这种命令在跑或在排队（防止连点两下提交排进两条）。
func (r *Repo) Queued(kind OpKind) bool {
	return r.RunningKind(kind) || slices.ContainsFunc(r.Ops.Queue, func(o *Op) bool { return o.Kind == kind })
}

// RunningKind 是仓库里正在跑的是 kind 这种。
func (r *Repo) RunningKind(kind OpKind) bool {
	return r.Ops.running != nil && r.Ops.running.Kind == kind
}
