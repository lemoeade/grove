package app

import (
	"net"
	"os"
	"path/filepath"
	"strings"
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

// 上次存下的回滚（关窗口时本地的终端写进 termhist）在后台模式下开新会话时随请求交给 termd、喂在 shell 前面：
// 以前读了文件就删、接上 termd 后又把它丢了，开了"后台运行"之后上次的输出就没了。
func TestTermHistIntoTermd(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	stateDir := t.TempDir()
	a, wait := newTestAppIn(t, ws, stateDir)
	var srv *termd.Server
	a.W.Proc.TermdStart = func(_ *Process, sock string) error {
		s := &termd.Server{Sock: sock, Idle: -1}
		if err := s.Listen(); err != nil {
			return err
		}
		go s.Serve()
		srv = s
		return nil
	}
	t.Cleanup(func() {
		if srv != nil {
			srv.Stop()
			<-srv.Done()
		}
	})
	a.W.Shared.Settings.TermDaemon = true
	a.W.Shared.Settings.Shell = "/bin/sh"
	a.Ws.Term.agents = &agentPoller{quit: true}
	r := a.Ws.Repos[0]
	tm := a.Term()
	_, _, p := tm.ActivePane()
	dir := tm.termHistDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "1-1.vt"), []byte("saved-line-1\r\nsaved-line-2\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p.hist = "1-1.vt"
	tm.StartPane(r, p)
	wait("接上 termd", func() bool { return p.Daemon() || p.Err != nil })
	if p.Err != nil {
		t.Fatal(p.Err)
	}
	wait("上次的输出", func() bool { return strings.Contains(p.Term.Text(), "saved-line-2") })
	if _, err := os.Stat(filepath.Join(dir, "1-1.vt")); err == nil {
		t.Error("用过的回滚文件还在")
	}
	tm.killPane(p)
}
