package core

import (
	"context"
	"errors"
	"testing"
	"time"
)

// queue 是测试用的主线程：Up 把回调排进来，run 跑掉。
type queue chan func()

func (q queue) up(fn func()) { q <- fn }

func (q queue) next(t *testing.T) {
	t.Helper()
	select {
	case fn := <-q:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("等不到回调")
	}
}

func TestGo(t *testing.T) {
	q := make(queue, 4)
	s := Scope{Ctx: context.Background(), Up: q.up}
	var got int
	Go(s, func(context.Context) (int, error) { return 7, nil }, func(v int, err error) { got = v })
	q.next(t)
	if got != 7 {
		t.Fatalf("got %d", got)
	}
}

// Scope 取消了：apply 照样调，err 是 ctx.Err()，值是零值。
func TestGoCanceled(t *testing.T) {
	q := make(queue, 4)
	ctx, stop := context.WithCancel(context.Background())
	s := Scope{Ctx: ctx, Up: q.up}
	release := make(chan struct{})
	var got int
	var gotErr error
	Go(s, func(context.Context) (int, error) { <-release; return 7, nil }, func(v int, err error) { got, gotErr = v, err })
	stop()
	close(release)
	q.next(t)
	if got != 0 || !errors.Is(gotErr, context.Canceled) {
		t.Fatalf("got %d %v", got, gotErr)
	}
	if s.Alive() {
		t.Fatal("取消了还 Alive")
	}
}

// 后一次 GoLatest 作废前一次：前一次的 apply 不调。
func TestLatest(t *testing.T) {
	q := make(queue, 4)
	s := Scope{Up: q.up}
	var l Latest
	var got []int
	first := make(chan struct{})
	GoLatest(&l, s, func(context.Context) (int, error) { <-first; return 1, nil }, func(v int, _ error) { got = append(got, v) })
	GoLatest(&l, s, func(context.Context) (int, error) { return 2, nil }, func(v int, _ error) { got = append(got, v) })
	q.next(t)
	close(first)
	q.next(t)
	if len(got) != 1 || got[0] != 2 {
		t.Fatalf("got %v", got)
	}
	if l.Count() != 2 {
		t.Fatalf("Count %d", l.Count())
	}
}

func TestDoAndRunning(t *testing.T) {
	q := make(queue, 4)
	s := Scope{Up: q.up}
	done := false
	release := make(chan struct{})
	Do(s, func(context.Context) { <-release }, func() { done = true })
	if Running() < 1 {
		t.Fatal("Running 没算上")
	}
	close(release)
	q.next(t)
	if !done {
		t.Fatal("then 没调")
	}
}
