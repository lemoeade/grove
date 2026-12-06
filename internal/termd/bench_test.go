package termd

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
)

// BenchmarkProtoFrameStream10MB 通过真实 unix 套接字流式传输 10 MB frameOutput，
// 覆盖服务端 client.send/writeLoop 与客户端 Conn.Read 完整热路径。
func BenchmarkProtoFrameStream10MB(b *testing.B) {
	const totalBytes = 10 << 20
	for _, chunkSize := range []int{16 << 10, 64 << 10} {
		b.Run(fmt.Sprintf("%dKB", chunkSize>>10), func(b *testing.B) {
			sock := SockPath(b.TempDir())
			b.Cleanup(func() { os.Remove(sock) })
			ln, err := net.Listen("unix", sock)
			if err != nil {
				b.Fatal(err)
			}
			defer ln.Close()

			srvCh := make(chan net.Conn, 1)
			go func() {
				if c, err := ln.Accept(); err == nil {
					srvCh <- c
				}
			}()
			cliNet, err := net.Dial("unix", sock)
			if err != nil {
				b.Fatal(err)
			}
			srvNet := <-srvCh

			cl := newClient(srvNet)
			defer cl.close()

			conn := &Conn{
				c:     cliNet,
				r:     bufio.NewReaderSize(cliNet, 64<<10),
				ready: make(chan struct{}),
				out:   make(chan outFrame, sendQueue),
				done:  make(chan struct{}),
			}
			conn.Start()
			defer conn.shut()

			payload := bytes.Repeat([]byte("A"), chunkSize)
			frames := totalBytes / chunkSize
			readBuf := make([]byte, 64<<10)

			startCh := make(chan struct{})
			doneCh := make(chan struct{})
			go func() {
				for range startCh {
					for range frames {
						cl.send(frameOutput, payload)
					}
					doneCh <- struct{}{}
				}
			}()
			defer close(startCh)

			b.SetBytes(totalBytes)
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				startCh <- struct{}{}
				for got := 0; got < totalBytes; {
					n, err := conn.Read(readBuf)
					if err != nil {
						b.Fatal(err)
					}
					got += n
				}
				<-doneCh
			}
			b.StopTimer()
		})
	}
}

// BenchmarkWriteFrameSmall 测量小控制/输入帧（如按键 frameInput）在真实 unix 套接字上的写入开销。
func BenchmarkWriteFrameSmall(b *testing.B) {
	sock := SockPath(b.TempDir())
	b.Cleanup(func() { os.Remove(sock) })
	ln, err := net.Listen("unix", sock)
	if err != nil {
		b.Fatal(err)
	}
	defer ln.Close()

	srvCh := make(chan net.Conn, 1)
	go func() {
		if c, err := ln.Accept(); err == nil {
			srvCh <- c
		}
	}()
	cliNet, err := net.Dial("unix", sock)
	if err != nil {
		b.Fatal(err)
	}
	defer cliNet.Close()
	srvNet := <-srvCh
	defer srvNet.Close()

	drainDone := make(chan struct{})
	go func() {
		defer close(drainDone)
		_, _ = io.Copy(io.Discard, srvNet)
	}()

	key := []byte("\x1b[A")
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if err := writeFrame(cliNet, frameInput, key); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	cliNet.Close()
	<-drainDone
}

// BenchmarkSessionInputUnderFlood 测量在 64 KB 持续输出洪峰与并发 snapshot 期间
// session.input() 的延迟与吞吐。
func BenchmarkSessionInputUnderFlood(b *testing.B) {
	sock := SockPath(b.TempDir())
	b.Cleanup(func() { os.Remove(sock) })
	ln, err := net.Listen("unix", sock)
	if err != nil {
		b.Fatal(err)
	}
	defer ln.Close()

	srvCh := make(chan net.Conn, 1)
	go func() {
		if c, err := ln.Accept(); err == nil {
			srvCh <- c
		}
	}()
	cliNet, err := net.Dial("unix", sock)
	if err != nil {
		b.Fatal(err)
	}
	defer cliNet.Close()
	srvNet := <-srvCh

	drainDone := make(chan struct{})
	go func() {
		defer close(drainDone)
		_, _ = io.Copy(io.Discard, cliNet)
	}()

	inq := make(chan []byte, inputQueue)
	h := &headless{inq: inq, closed: make(chan struct{})}
	term, err := terminal.New(terminal.Options{
		Conn:          h,
		ClipboardRead: terminal.ClipboardForward,
	})
	if err != nil {
		b.Fatal(err)
	}
	term.Resize(80, 24)

	pr, err := startProc(procSpec{
		Path: "/bin/sh",
		Args: []string{"sh", "-c", "exec sleep 60"},
		Env:  []string{"PATH=/usr/bin:/bin"},
		Dir:  b.TempDir(),
		Cols: 80,
		Rows: 24,
	})
	if err != nil {
		term.Close()
		b.Fatal(err)
	}

	s := &session{
		srv:    &Server{sessions: map[string]*session{}},
		info:   Info{Sid: "bench", Pid: pr.pid(), Started: time.Now()},
		term:   term,
		proc:   pr,
		pumped: make(chan struct{}),
		inq:    inq,
		cols:   80,
		rows:   24,
	}

	cl := newClient(srvNet)
	if !s.attach(cl, 80, 24, 0, 0) {
		b.Fatal("attach 失败")
	}

	// 排空 inq，避免测量受限于内核 PTY 缓冲而非 session.input 自身
	inqStop := make(chan struct{})
	inqDone := make(chan struct{})
	go func() {
		defer close(inqDone)
		for {
			select {
			case <-inq:
			case <-inqStop:
				return
			}
		}
	}()

	line := []byte("\x1b[32mbuild\x1b[0m: compiling module/subpackage/file.go line 1234567890\r\n")
	burst := bytes.Repeat(line, (64<<10)/len(line)+1)[:64<<10]

	var stopFlood atomic.Bool
	floodDone := make(chan struct{})
	go func() {
		defer close(floodDone)
		for !stopFlood.Load() {
			s.output(burst)
		}
	}()

	snapDone := make(chan struct{})
	go func() {
		defer close(snapDone)
		for !stopFlood.Load() {
			_ = s.snapshot()
			time.Sleep(2 * time.Millisecond)
		}
	}()

	// 等洪峰真正跑起来再开始计时
	time.Sleep(5 * time.Millisecond)

	const maxSamples = 16384
	samples := make([]int64, 0, maxSamples)
	key := []byte{3} // ⌃C

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		t0 := time.Now()
		s.input(cl, key)
		d := time.Since(t0).Nanoseconds()
		if len(samples) < maxSamples {
			samples = append(samples, d)
		} else {
			samples[i%maxSamples] = d
		}
	}
	b.StopTimer()

	stopFlood.Store(true)
	<-floodDone
	<-snapDone
	s.detach(cl)
	cl.close()
	cliNet.Close()
	<-drainDone
	close(inqStop)
	<-inqDone
	pr.hangup()
	<-pr.done
	term.Close()

	if len(samples) > 0 {
		slices.Sort(samples)
		p99 := samples[(len(samples)*99)/100]
		b.ReportMetric(float64(p99), "p99-ns/op")
	}
}
