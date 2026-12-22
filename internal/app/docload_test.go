package app

import (
	"testing"
	"testing/synctest"
	"time"
)

// 后台读完时主线程可能还没开始等（文件很小、主线程正好被调度走）：内容照样在打开的这一下放上，
// 不排进队列让主线程白等满 QuickLoad、编辑区空一帧。
func TestQuickLoadReadBeforeWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var placed, queued bool
		ld := quickLoad(40*time.Millisecond, func(func()) { queued = true })
		go ld.hand(func() { placed = true })
		synctest.Wait() // 后台已经读完、要交了，主线程这时才来等
		start := time.Now()
		ld.waitQuick()
		if !placed || queued {
			t.Fatalf("先读完的：当场放上 %v，排进队列 %v", placed, queued)
		}
		if took := time.Since(start); took != 0 {
			t.Fatalf("已经读完了还等了 %v", took)
		}
	})
}

// 主线程等满 QuickLoad 就走，之后读完的排进队列：不丢，后台也不一直等着交。
func TestQuickLoadReadAfterWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var placed bool
		var queue []func()
		ld := quickLoad(40*time.Millisecond, func(f func()) { queue = append(queue, f) })
		go func() {
			time.Sleep(time.Second)
			ld.hand(func() { placed = true })
		}()
		start := time.Now()
		ld.waitQuick()
		if took := time.Since(start); took != 40*time.Millisecond || placed {
			t.Fatalf("读得慢的：等了 %v，放上 %v", took, placed)
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if len(queue) != 1 || placed {
			t.Fatalf("等过之后读完的：排了 %d 个，放上 %v", len(queue), placed)
		}
		if queue[0](); !placed {
			t.Fatal("排进队列的那一下没放上")
		}
	})
}

// quickLoad 是一次主线程会等 wait 的读取，up 收排进队列的。
func quickLoad(wait time.Duration, up func(func())) *docLoad {
	a := &App{W: &Window{Proc: &Process{QuickLoad: wait}}}
	ld := &docLoad{em: EdMod{a: a}, up: up}
	ld.willWait()
	return ld
}
