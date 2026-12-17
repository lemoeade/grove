package repo

import (
	"context"
	"slices"
)

// Op 是排队的一条会改仓库的 git 命令。怎么跑（凭据提示、输出栏、提示）在 app 的 queue.go。
type Op struct {
	Label string // 如 "推送"
	Cmd   string // 输出栏里记的那一行，如 "$ git push"

	Args  []string
	Input string                      // 不空时从标准输入喂给命令（git apply 的补丁）
	Env   []string                    // 接在默认环境和凭据提示的环境后面的（只有交互式变基用，见 git.RunOpKeep）
	Slow  bool                        // 可能要跑很久：不限时间，只能取消
	Then  func(out string)            // 成功后在主线程上跑
	Done  func(out string, err error) // 有的话由它记输出、出提示（命令面板的 git 命令、全部抓取），代替默认的
	// Check 有的话在排到它、命令跑之前（后台）先跑：返回错误就不跑命令，当作这条失败了。用来核对确认之后、排队期间
	// 可能变了的东西（stash@{n} 还指着那条贮藏、HEAD 还是问的时候那个）
	Check func(ctx context.Context, root string) error
	// Rest 有的话在命令成功之后（后台）跑：返回接着要跑的那条命令的参数（nil 是没有了），两条算一条；返回错误就不跑了，当作这条失败了。
	// 拉取用它在抓取和合并之间核对（git.AfterFetch）
	Rest func(ctx context.Context, root string) ([]string, error)

	cancel context.CancelFunc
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

// Queued 是仓库里叫 label 的命令在跑或在排队（防止连点两下提交排进两条）。
func (r *Repo) Queued(label string) bool {
	if r.Ops.running != nil && r.Ops.running.Label == label {
		return true
	}
	return slices.ContainsFunc(r.Ops.Queue, func(o *Op) bool { return o.Label == label })
}
