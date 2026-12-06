// Package core 是 app 和逻辑包共用的几个小类型：后台活儿怎么起、怎么回主线程、怎么作废。只有类型和函数，不认识 App。
package core

import (
	"context"
	"sync"
)

// Scope 是一件后台活儿挂在谁身上：Ctx 取消了（仓库移除、换工作区、关窗口）它的结果就作废，Up 在主线程上跑回调。
// 零值的 Ctx 当 context.Background()，零值的 Up 直接跑（测试、窗口建好之前）。
type Scope struct {
	Ctx context.Context
	Up  func(func())
}

func (s Scope) ctx() context.Context {
	if s.Ctx == nil {
		return context.Background()
	}
	return s.Ctx
}

func (s Scope) up(fn func()) {
	if s.Up == nil {
		fn()
		return
	}
	s.Up(fn)
}

// Alive 是 s 还没取消。
func (s Scope) Alive() bool { return s.ctx().Err() == nil }

// Go 在后台跑 work，跑完后在主线程上调 apply：如果这期间 Scope 取消了，apply 拿到的 err 是 ctx.Err()、值是零值
// （仍会调 apply，让调用方清掉 loading / 进行中状态）。apply 为 nil 是只在后台跑、不回主线程。
func Go[T any](s Scope, work func(ctx context.Context) (T, error), apply func(T, error)) {
	ctx := s.ctx()
	track(1)
	go func() {
		defer track(-1)
		v, err := work(ctx)
		if apply == nil {
			return
		}
		s.up(func() {
			if e := ctx.Err(); e != nil {
				var zero T
				apply(zero, e)
				return
			}
			apply(v, err)
		})
	}()
}

// goDropCanceled 与 Go 类似，但 work 结束时若 ctx 已取消则不再唤醒主线程（给 GoLatest 用：被顶掉或 Scope 取消后没有状态要收拾）。
func goDropCanceled[T any](s Scope, work func(ctx context.Context) (T, error), apply func(T, error)) {
	ctx := s.ctx()
	track(1)
	go func() {
		defer track(-1)
		v, err := work(ctx)
		if apply == nil || ctx.Err() != nil {
			return
		}
		s.up(func() {
			if ctx.Err() != nil {
				return
			}
			apply(v, err)
		})
	}()
}

// Do 是没有返回值的 Go：work 在后台跑，跑完后若 Scope 仍未取消再在主线程上调 then（已取消则不唤醒主线程）。then 为 nil 是只在后台跑。
func Do(s Scope, work func(ctx context.Context), then func()) {
	ctx := s.ctx()
	track(1)
	go func() {
		defer track(-1)
		work(ctx)
		if then == nil || ctx.Err() != nil {
			return
		}
		s.up(func() {
			if ctx.Err() == nil {
				then()
			}
		})
	}()
}

// Spawn 起一个长期的后台循环（监听、轮询、读终端输出）：不回主线程，退出自己管（看 ctx、读到 EOF、通道关了）。
// 和 Go 一样算进 Running。
func Spawn(fn func()) {
	track(1)
	go func() {
		defer track(-1)
		fn()
	}()
}

// Latest 是"只认最后一次"：每次 GoLatest / Next / NextCtx 作废并取消之前还没回来的那些，作废的不调 apply（新的一次接管了状态）。
// Scope 取消了也不调（没有要收拾的：要么有新的一次，要么这份状态没人要了）。零值可用；只在主线程上用。
type Latest struct {
	n      uint64
	cancel context.CancelFunc
}

// Next 作废还没回来的（若上一次经 NextCtx 起过子 ctx 也一并取消），返回这一次的号（自己起 goroutine、走回调的地方用，配 Is）。
func (l *Latest) Next() int {
	if l.cancel != nil {
		l.cancel()
		l.cancel = nil
	}
	l.n++
	return int(l.n)
}

// NextCtx 作废并取消上一次还没回来的子 ctx，从 parent 派生新的子 ctx，返回本次序号和子 ctx。
func (l *Latest) NextCtx(parent context.Context) (uint64, context.Context) {
	if l.cancel != nil {
		l.cancel()
		l.cancel = nil
	}
	l.n++
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	l.cancel = cancel
	return l.n, ctx
}

// Is 是 n 还是最后一次。
func (l *Latest) Is(n int) bool { return n >= 0 && l.n == uint64(n) }

// Cancel 作废并取消还没回来的。
func (l *Latest) Cancel() {
	if l.cancel != nil {
		l.cancel()
		l.cancel = nil
	}
	l.n++
}

// Count 是一共起过几次（Cancel 也算）。
func (l *Latest) Count() int { return int(l.n) }

// GoLatest 是挂在 l 上的异步调用：新的一次会自动取消上一次还在跑的后台 ctx；
// 被顶掉或 Scope 取消时不再唤醒主线程，apply 只在这一次还是 l 的最后一次、Scope 也没取消时调。
func GoLatest[T any](l *Latest, s Scope, work func(ctx context.Context) (T, error), apply func(T, error)) {
	n, ctx := l.NextCtx(s.ctx())
	sub := Scope{Ctx: ctx, Up: s.Up}
	goDropCanceled(sub, work, func(v T, err error) {
		if l.n == n {
			if l.cancel != nil {
				l.cancel()
				l.cancel = nil
			}
			if s.Alive() && apply != nil {
				apply(v, err)
			}
		}
	})
}

var (
	mu      sync.Mutex
	running int
)

func track(d int) {
	mu.Lock()
	running += d
	mu.Unlock()
}

// Running 是正在跑的后台活儿（Go、Do、Spawn 起的）个数，测试和日志用。
func Running() int {
	mu.Lock()
	defer mu.Unlock()
	return running
}
