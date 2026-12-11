package app

import (
	"runtime"
	"runtime/debug"
	"testing"
	"time"
)

// 闲下来才收：画了几帧（光标闪）照收；一直在画就往后推，推满 memTrimMaxWait 也收一次；收完这一轮，下一帧重新约。
func TestMemTrimWaitsWhileBusy(t *testing.T) {
	var m memTrimmer
	start := time.Now()
	arm := func() { m.armed, m.n = start, 0 }

	arm()
	m.n = 10 // 光标闪 5 秒
	if m.again(start.Add(MemTrimDelay)) {
		t.Error("只有光标在闪，却又推了一次")
	}
	if !m.armed.IsZero() {
		t.Error("这一轮完了，没有放开下一次")
	}

	arm()
	for at := MemTrimDelay; at < memTrimMaxWait; at += MemTrimDelay {
		m.n = 300
		if !m.again(start.Add(at)) {
			t.Fatalf("一直在画，%v 时就收了", at)
		}
		if m.n != 0 || m.armed != start {
			t.Fatalf("推一次之后：n=%d armed 变了=%v", m.n, m.armed != start)
		}
	}
	m.n = 300
	if m.again(start.Add(memTrimMaxWait)) {
		t.Errorf("一直在画，过了 %v 还不收", memTrimMaxWait)
	}
}

// 几个窗口的帧共用一次检查；时限是 0（测试）时不约。
func TestMemTrimArmsOnce(t *testing.T) {
	var m memTrimmer
	m.drawn(0)
	if !m.armed.IsZero() || m.n != 0 {
		t.Fatal("时限是 0 也约了")
	}
	m.drawn(time.Hour)
	first := m.armed
	m.drawn(time.Hour)
	m.drawn(time.Hour)
	if first.IsZero() || m.armed != first || m.n != 2 {
		t.Errorf("画了三帧：armed 变了=%v n=%d", m.armed != first, m.n)
	}
}

// 留下一大块垃圾后 reclaimable 看得见，收完就没了（Go 换版本改了 metrics 的名字时这里先报）。
func TestReclaimable(t *testing.T) {
	debug.FreeOSMemory()
	defer debug.SetGCPercent(debug.SetGCPercent(-1)) // 别在量之前自己收了
	const size = 64 << 20
	junk := make([]byte, size)
	for i := 0; i < size; i += 4096 {
		junk[i] = 1
	}
	runtime.KeepAlive(junk)
	junk = nil
	if got := reclaimable(); got < size {
		t.Errorf("刚扔了 %d MB，reclaimable 说 %d MB", size>>20, got>>20)
	}
	debug.FreeOSMemory()
	if got := reclaimable(); got >= memTrimMin {
		t.Errorf("收完还说能还 %d MB", got>>20)
	}
}
