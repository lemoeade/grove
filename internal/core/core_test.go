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

// Go 在 Scope 取消后仍调 apply(zero, context.Canceled) 以便调用方清理 loading/进行中状态；
// Do 和 GoLatest 在取消后不再唤醒主线程（不调 Up）。
func TestGoCanceled(t *testing.T) {
	// 1. Go：work 跑完前 Scope 就已取消，仍调度 Up 并以零值和 context.Canceled 调 apply
	q := make(queue, 4)
	ctx, stop := context.WithCancel(context.Background())
	s := Scope{Ctx: ctx, Up: q.up}
	release := make(chan struct{})
	var got int = 99
	var gotErr error
	called := false
	Go(s, func(context.Context) (int, error) {
		<-release
		return 7, nil
	}, func(v int, err error) {
		called = true
		got, gotErr = v, err
	})
	stop()
	close(release)
	q.next(t)
	if !called || got != 0 || !errors.Is(gotErr, context.Canceled) {
		t.Fatalf("Go 取消后应以 (0, Canceled) 调 apply：called=%v got=%d err=%v", called, got, gotErr)
	}
	if s.Alive() {
		t.Fatal("取消了还 Alive")
	}

	// 2. Do：Scope 取消后不唤醒主线程
	ctxDo, stopDo := context.WithCancel(context.Background())
	sDo := Scope{Ctx: ctxDo, Up: q.up}
	relDo := make(chan struct{})
	doneDo := make(chan struct{})
	Do(sDo, func(context.Context) { <-relDo; close(doneDo) }, func() { t.Error("Do 取消后调了 then") })
	stopDo()
	close(relDo)
	<-doneDo
	select {
	case <-q:
		t.Fatal("Do 取消后仍调度了 Up")
	case <-time.After(30 * time.Millisecond):
	}

	// 3. GoLatest：父 Scope 取消后不唤醒主线程
	ctxLatest, stopLatest := context.WithCancel(context.Background())
	sLatest := Scope{Ctx: ctxLatest, Up: q.up}
	var l Latest
	relLatest := make(chan struct{})
	doneLatest := make(chan struct{})
	GoLatest(&l, sLatest, func(context.Context) (int, error) {
		<-relLatest
		close(doneLatest)
		return 42, nil
	}, func(int, error) { t.Error("GoLatest 在 Scope 取消后调了 apply") })
	stopLatest()
	close(relLatest)
	<-doneLatest
	select {
	case fn := <-q:
		fn()
		t.Fatal("GoLatest 在 Scope 取消后仍调度了 Up")
	case <-time.After(30 * time.Millisecond):
	}

	// 4. Go 已经排进 Up 之后、主线程执行之前 Scope 才取消：apply 拿到零值和 context.Canceled
	ctx2, stop2 := context.WithCancel(context.Background())
	s2 := Scope{Ctx: ctx2, Up: q.up}
	var got2 int = 99
	var gotErr2 error
	Go(s2, func(context.Context) (int, error) { return 7, nil }, func(v int, err error) { got2, gotErr2 = v, err })
	var fn func()
	select {
	case fn = <-q:
	case <-time.After(5 * time.Second):
		t.Fatal("等不到回调")
	}
	stop2()
	fn()
	if got2 != 0 || !errors.Is(gotErr2, context.Canceled) {
		t.Fatalf("got %d %v", got2, gotErr2)
	}
}

// 后一次 GoLatest 作废并自动取消前一次的后台 ctx：前一次既被取消也不再唤醒主线程。
func TestLatest(t *testing.T) {
	q := make(queue, 4)
	s := Scope{Up: q.up}
	var l Latest
	var got []int
	firstCanceled := make(chan struct{})
	firstDone := make(chan struct{})
	GoLatest(&l, s, func(ctx context.Context) (int, error) {
		defer close(firstDone)
		<-ctx.Done()
		close(firstCanceled)
		return 1, ctx.Err()
	}, func(v int, _ error) { got = append(got, v) })
	GoLatest(&l, s, func(context.Context) (int, error) { return 2, nil }, func(v int, _ error) { got = append(got, v) })
	select {
	case <-firstCanceled:
	case <-time.After(5 * time.Second):
		t.Fatal("第二次 GoLatest 没取消第一次的 ctx")
	}
	<-firstDone
	q.next(t)
	// 被顶掉的第一次不应再唤醒主线程
	select {
	case fn := <-q:
		fn()
		t.Fatalf("被顶掉的 GoLatest 仍调度了 Up（got=%v）", got)
	case <-time.After(30 * time.Millisecond):
	}
	if len(got) != 1 || got[0] != 2 {
		t.Fatalf("got %v", got)
	}
	if l.Count() != 2 {
		t.Fatalf("Count %d", l.Count())
	}
}

// Next 和 Cancel 也作废、取消 GoLatest 起的那一次；号一次加一。
func TestLatestNextCancels(t *testing.T) {
	q := make(queue, 4)
	for name, drop := range map[string]func(l *Latest){
		"Next":   func(l *Latest) { l.Next() },
		"Cancel": func(l *Latest) { l.Cancel() },
	} {
		var l Latest
		canceled := make(chan struct{})
		GoLatest(&l, Scope{Up: q.up}, func(ctx context.Context) (int, error) {
			<-ctx.Done()
			close(canceled)
			return 0, nil
		}, func(int, error) { t.Errorf("%s 作废了的还调 apply", name) })
		if !l.Is(1) {
			t.Errorf("%s：第一次的号不是 1", name)
		}
		drop(&l)
		select {
		case <-canceled:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s 没取消 ctx", name)
		}
		if l.Is(1) || !l.Is(2) || l.Count() != 2 {
			t.Errorf("%s 以后 Count %d", name, l.Count())
		}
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
