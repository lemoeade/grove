package app

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/cli"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
)

// waitSock 是 grove --wait 那头：返回套接字和读到的（断开时关上）。
func waitSock(t *testing.T) (string, <-chan string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "gw") // t.TempDir 的路径可能超过套接字的长度上限
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close(); os.RemoveAll(dir) })
	got := make(chan string, 1)
	go func() {
		defer close(got)
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		b := make([]byte, 16)
		n, _ := c.Read(b)
		got <- string(b[:n])
	}()
	return filepath.Join(dir, "s"), got
}

func said(t *testing.T, got <-chan string) string {
	t.Helper()
	select {
	case s := <-got:
		return s
	case <-time.After(5 * time.Second):
		t.Fatal("一直没回")
		return ""
	}
}

func waiting(got <-chan string) bool {
	select {
	case <-got:
		return false
	default:
		return true
	}
}

// grove 交进来的：文件进有它仓库的窗口、跳到行列；--wait 等标签关掉；没保存就关了窗口的不算完；--diff 开比较标签。
func TestWindowsHand(t *testing.T) {
	ws, roots := winWorkspaces(t, "甲", "乙")
	h := newWinHarness(t, t.TempDir())
	h.w.Restore(ws[0])
	a := h.w.Apps[0]
	b := h.w.Open(ws[1], a)
	h.idle()
	file := func(root, rel, s string) string {
		p := filepath.Join(root, rel)
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	x := file(roots[1], "x.txt", "1\n2\nabc\n")
	y := file(roots[1], "y.txt", "y\n")

	h.w.Focus(a)
	sock, got := waitSock(t)
	h.w.Hand(cli.Request{Files: []cli.File{{Path: y}, {Path: x, Line: 3, Col: 2}}, Wait: sock})
	h.q.Drain()
	d := b.Ed().CurrentDoc()
	if h.w.Focused() != b || d == nil || d.Rel != "x.txt" || !d.Pinned || len(b.Ed().AllDocs()) != 2 {
		t.Fatalf("该开在乙里：%+v", d)
	}
	h.wait("读好 x", func() bool { return d.Buf != nil && !d.Loading })
	if p, _ := d.Cursor(); p.Line != 2 || p.Col != 1 {
		t.Errorf("光标在 %+v", p)
	}
	b.BeginFrame()
	b.Ed().CloseDoc(d)
	b.BeginFrame()
	if !waiting(got) {
		t.Fatal("还有一个开着就说完了")
	}
	b.Ed().CloseDoc(b.Ed().CurrentDoc())
	b.BeginFrame()
	if s := said(t, got); s != "done\n" {
		t.Fatalf("都关了：%q", s)
	}

	// 比较
	sock, got = waitSock(t)
	h.w.Hand(cli.Request{Files: []cli.File{{Path: x}, {Path: y}}, Diff: true, Wait: sock})
	h.q.Drain()
	c := b.Ed().CurrentDoc()
	if c == nil || c.Kind != docs.Compare {
		t.Fatalf("没开比较标签：%+v", c)
	}
	b.BeginFrame()
	if !waiting(got) {
		t.Fatal("比较还开着就说完了")
	}
	b.Ed().CloseDoc(c)
	b.BeginFrame()
	if s := said(t, got); s != "done\n" {
		t.Fatalf("比较关了：%q", s)
	}

	// 给 Git 当编辑器：.git 里的提交说明也开在有它仓库的窗口里，存了、关了才算完
	h.w.Focus(a)
	sock, got = waitSock(t)
	msg := file(roots[1], ".git/COMMIT_EDITMSG", "\n# 说明\n")
	h.w.Hand(cli.Request{Files: []cli.File{{Path: msg}}, Wait: sock})
	h.q.Drain()
	m := b.Ed().CurrentDoc()
	if h.w.Focused() != b || m == nil || !strings.HasSuffix(m.Rel, "COMMIT_EDITMSG") {
		t.Fatalf("提交说明没开在乙里：%+v", m)
	}
	h.wait("读好提交说明", func() bool { return m.Buf != nil && !m.Loading })
	m.Buf.Edit(text.Edit{Text: "feat: x"})
	b.BeginFrame()
	b.Exec("file.save")
	h.wait("存好", func() bool { return !unsaved(m) })
	if !waiting(got) {
		t.Fatal("存了还没关就说完了")
	}
	b.Ed().CloseDoc(m)
	b.BeginFrame()
	if s := said(t, got); s != "done\n" {
		t.Fatalf("提交说明关了：%q", s)
	}
	if s, _ := os.ReadFile(msg); string(s) != "feat: x\n# 说明\n" {
		t.Errorf("存成了 %q", s)
	}

	// 改了没存，窗口关了（改动留着）：等着的那边算没做成
	sock, got = waitSock(t)
	h.w.Hand(cli.Request{Files: []cli.File{{Path: x}}, Wait: sock})
	h.q.Drain()
	d = b.Ed().CurrentDoc()
	h.wait("再读 x", func() bool { return d.Buf != nil && !d.Loading })
	d.Buf.Edit(text.Edit{Text: "!"})
	b.Close()
	if s := said(t, got); s != "" {
		t.Fatalf("没保存就关了窗口：%q", s)
	}
}

func TestInstallCommand(t *testing.T) {
	a, wait := newTestApp(t, testutil.Workspace(t, testutil.NewRepo(t, "r").Root))
	t.Cleanup(a.Close)
	for _, c := range []struct {
		path string
		on   bool
		err  error
		want string
	}{
		{"/usr/local/bin/grove", true, nil, "装好了 /usr/local/bin/grove，"},
		{"/h/.local/bin/grove", false, nil, "把 /h/.local/bin 加进 PATH"},
		{"", false, cli.ErrTaken{Path: "/opt/homebrew/bin/grove"}, "/opt/homebrew/bin/grove 是别的程序"},
		{"", false, cli.ErrMoved, "应用程序"},
	} {
		a.Say("")
		a.W.Proc.InstallCLI = func(context.Context, string) (string, bool, error) { return c.path, c.on, c.err }
		a.Exec("app.installCLI")
		wait("说一声", func() bool { return a.Said().Text != "" })
		if !strings.Contains(a.Said().Text, c.want) {
			t.Errorf("说的是 %q，应有 %q", a.Said().Text, c.want)
		}
	}
	a.W.Proc.InstallCLI = func(context.Context, string) (string, bool, error) { return "", false, errors.New("disk full") }
	a.Exec("app.installCLI")
	wait("报错", func() bool { return len(a.Win().Dialogs()) > 0 })
}
