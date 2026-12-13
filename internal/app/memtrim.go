package app

import (
	"runtime/debug"
	"runtime/metrics"
	"sync"
	"time"
)

// 这个文件是闲下来之后把 Go 堆里用不着的还给系统。
//
// 搜索、开一批文件、算几十个工作树的状态会留下几十 MB 垃圾。应用一闲就没有新的分配去触发 GC，要等 Go 每 2 分钟一次的
// 强制 GC 才收；收完的空闲页运行时还留一部分不还，都算在 footprint 里。以前是搜索、工作树各自在干完之后调
// debug.FreeOSMemory，漏一处就多占一处。现在统一看 BeginFrame（界面的一跳，见 frame.go）：后台活儿干完总要
// 跳一次，跳了就约一次检查（每次约只有一个
// 计时器，完全闲着时一个都没有），值得收才收。

const (
	// MemTrimDelay 是跳了一次之后隔多久看一次有没有内存可还。
	MemTrimDelay = 5 * time.Second
	// memTrimMaxWait 是一直在跳（打字）时最多推多久：到了就收一次，不等停手。
	memTrimMaxWait = 30 * time.Second
	// memBusyFrames 是 MemTrimDelay 里跳了这么多次算正忙着。光标闪、终端出字、滚动不跳，不算。
	memBusyFrames = 25
	// memTrimMin 是能还这么多才收：一次完整 GC 加还页要十几毫秒的后台 CPU，几 MB 不值得。
	memTrimMin = 12 << 20
)

// memTrimmer 数所有窗口跳了几次，闲下来时还内存。drawn 在主线程上调，check 在计时器的 goroutine 上。
type memTrimmer struct {
	mu    sync.Mutex
	armed time.Time // 这一轮检查第一次约的时间；零值是没约
	n     int       // 上次约了之后跳了几次
}

// drawn 在每次跳的开头调：没约着就约 delay 之后检查一次；delay 是 0 时什么都不做。
func (m *memTrimmer) drawn(delay time.Duration) {
	if delay <= 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.n++; !m.armed.IsZero() {
		return
	}
	m.armed, m.n = time.Now(), 0
	time.AfterFunc(delay, func() { m.check(delay) })
}

// check 在约的时间到了之后跑：正忙着就再推一次（最多推到 memTrimMaxWait），不然值得收就收。
func (m *memTrimmer) check(delay time.Duration) {
	if m.again(time.Now()) {
		time.AfterFunc(delay, func() { m.check(delay) })
		return
	}
	if reclaimable() >= memTrimMin {
		debug.FreeOSMemory()
	}
}

// again 是 now 这次检查要不要再推一次；不推就算这一轮完了，下一帧重新约。
func (m *memTrimmer) again(now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	busy := m.n >= memBusyFrames && now.Sub(m.armed) < memTrimMaxWait
	m.n = 0
	if !busy {
		m.armed = time.Time{}
	}
	return busy
}

// reclaimable 是现在收一次大约能还给系统多少字节：空闲却没还的页，加上次 GC 之后新分配的（多半已经是垃圾）。
// 只读运行时的计数，不停世界。
func reclaimable() uint64 {
	s := []metrics.Sample{
		{Name: "/memory/classes/heap/free:bytes"},
		{Name: "/memory/classes/heap/objects:bytes"},
		{Name: "/gc/heap/live:bytes"},
	}
	metrics.Read(s)
	for _, x := range s {
		if x.Value.Kind() != metrics.KindUint64 { // 哪个 Go 版本改了名字：当没有可还的（TestReclaimable 会报）
			return 0
		}
	}
	free, objects, live := s[0].Value.Uint64(), s[1].Value.Uint64(), s[2].Value.Uint64()
	return free + objects - min(live, objects)
}
