package app

import (
	"net"
	"sync"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/termd"
	"github.com/lemoeade/grove/internal/testutil"
)

// "停止终端后台进程…"：termd 卡住（连上了不回话）的时候，点菜单不卡界面，问 termd 在后台；
// 问不出来（连接断了）说没有会话。
func TestStopTermDaemonStuck(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	stateDir := t.TempDir()
	ln, err := net.Listen("unix", termd.SockPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var mu sync.Mutex
	var held []net.Conn
	go func() { // 卡住的 termd：收下连接，一个字也不回
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			held = append(held, c)
			mu.Unlock()
		}
	}()
	a, wait := newTestAppIn(t, ws, stateDir)
	a.Ws.Toast = ""

	start := time.Now()
	a.Term().StopTermDaemon()
	if d := time.Since(start); d > testutil.Budget(200*time.Millisecond) {
		t.Fatalf("主线程等 termd 等了 %v", d)
	}
	if a.Win().Confirming() != nil || a.Ws.Toast != "" {
		t.Fatalf("还没问到 termd 就问了 / 报了：%q", a.Ws.Toast)
	}
	wait("连上卡住的 termd", func() bool { mu.Lock(); defer mu.Unlock(); return len(held) > 0 })
	mu.Lock()
	for _, c := range held {
		c.Close()
	}
	mu.Unlock()
	wait("问完", func() bool { return a.Ws.Toast == "终端后台进程里没有会话" })
}
