package cli

import (
	"bytes"
	"errors"

	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func touch(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestParse(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	touch(t, dir, "a.go", "b.go", "x:3", "-odd", "w.code-workspace")
	at := func(n string, line, col int) File { return File{filepath.Join(dir, n), line, col} }
	for _, c := range []struct {
		args string
		want Request
		err  string
	}{
		{"", Request{}, ""},
		{"a.go b.go:12", Request{Files: []File{at("a.go", 0, 0), at("b.go", 12, 0)}}, ""},
		{"a.go:12:5", Request{Files: []File{at("a.go", 12, 5)}}, ""},
		{"a.go:12:5:", Request{Files: []File{at("a.go", 12, 5)}}, ""},
		{"x:3", Request{Files: []File{at("x:3", 0, 0)}}, ""}, // 真有这个名字
		{"x:3:7", Request{Files: []File{at("x:3", 7, 0)}}, ""},
		{"-- -odd", Request{Files: []File{at("-odd", 0, 0)}}, ""},
		{".", Request{Files: []File{{Path: dir}}}, ""},
		{"-d a.go b.go", Request{Diff: true, Files: []File{at("a.go", 0, 0), at("b.go", 0, 0)}}, ""},
		{"-d a.go", Request{}, "two files"},
		{"-d a.go .", Request{}, "files only"},
		{"-w", Request{}, "needs a file"},
		{"-w w.code-workspace", Request{}, "files only"},
		{"no.go", Request{}, "no such file"},
		{"no.go:3", Request{}, "no such file"},
		{"--nope", Request{}, "unknown option"},
	} {
		o, err := parse(strings.Fields(c.args))
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%q：%v，应说 %q", c.args, err, c.err)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(o.req, c.want) {
			t.Errorf("%q：%+v %v", c.args, o.req, err)
		}
		if back, ok := FromArgs([]string{"x", o.req.Arg()}); !ok || !reflect.DeepEqual(back, c.want) {
			t.Errorf("%q 来回一趟成了 %+v", c.args, back)
		}
	}
	if _, ok := FromArgs([]string{"a.go", "--cli={"}); ok {
		t.Error("坏的请求当成好的了")
	}
}

// run 跑一次 Main；app 是交过去时应用做的事，nil 是没开着（走 Start）。
func run(t *testing.T, in string, app func(Request), args ...string) (code int, out, errs string, started bool) {
	t.Helper()
	get := func(arg string) Request {
		r, ok := FromArgs([]string{arg})
		if !ok {
			t.Errorf("认不出 %q", arg)
		}
		return r
	}
	var o, e bytes.Buffer
	code = Main(args, Host{Version: "1.2", Send: func(arg string) bool {
		if app != nil {
			app(get(arg))
		}
		return app != nil
	}, Start: func(arg string) error { started = true; get(arg); return nil }}, strings.NewReader(in), &o, &e)
	return code, o.String(), e.String(), started
}

func TestRun(t *testing.T) {
	dir := t.TempDir()
	touch(t, dir, "a")
	f := filepath.Join(dir, "a")
	if code, out, _, _ := run(t, "", nil, "-v"); code != 0 || out != "Grove 1.2\n" {
		t.Errorf("-v：%d %q", code, out)
	}
	if code, out, _, started := run(t, "", nil, "-h"); code != 0 || !strings.Contains(out, "--wait") || started {
		t.Errorf("-h：%d %q", code, out)
	}
	if code, _, errs, started := run(t, "", nil, "no"); code != 2 || !strings.HasPrefix(errs, "grove: no: no such") || started {
		t.Errorf("找不到：%d %q", code, errs)
	}
	if code, _, _, started := run(t, "", nil, f); code != 0 || !started {
		t.Errorf("没开着该启动：%d", code)
	}
	var got string
	code, _, _, _ := run(t, "hi\n", func(r Request) {
		b, _ := os.ReadFile(r.Files[0].Path)
		got = string(b)
		t.Cleanup(func() { os.RemoveAll(filepath.Dir(r.Files[0].Path)) })
	}, "-")
	if code != 0 || got != "hi\n" {
		t.Errorf("标准输入：%d %q", code, got)
	}
}

func TestWait(t *testing.T) {
	dir := t.TempDir()
	touch(t, dir, "a", "b")
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	with := func(do func(*Waiter)) func(Request) {
		return func(r Request) {
			go func() {
				w, err := Attach(r)
				if err != nil {
					t.Error(err)
					return
				}
				do(w)
			}()
		}
	}
	start := time.Now()
	code, _, errs, _ := run(t, "", with(func(w *Waiter) {
		w.Closed()
		time.Sleep(50 * time.Millisecond)
		w.Closed()
	}), "--wait", a, b)
	if code != 0 || time.Since(start) < 50*time.Millisecond {
		t.Errorf("两个都关了才算完：%d %q", code, errs)
	}
	if code, _, errs, _ := run(t, "", with((*Waiter).Drop), "--wait", a); code != 1 || !strings.Contains(errs, "before") {
		t.Errorf("断开了该算失败：%d %q", code, errs)
	}
	var sock, tmp string
	code, _, _, _ = run(t, "x", func(r Request) {
		sock, tmp = r.Wait, r.Files[0].Path
		with((*Waiter).Closed)(r)
	}, "-w", "-")
	if _, err := os.Stat(filepath.Dir(sock)); code != 0 || err == nil {
		t.Errorf("套接字的目录没删：%d", code)
	}
	if _, err := os.Stat(filepath.Dir(tmp)); err == nil {
		t.Error("标准输入的临时文件没删")
	}
	defer func(d time.Duration) { connectWait = d }(connectWait)
	connectWait = 50 * time.Millisecond
	if code, _, errs, _ := run(t, "", func(Request) {}, "-w", a); code != 1 || !strings.Contains(errs, "did not answer") {
		t.Errorf("没人连上来：%d %q", code, errs)
	}
	(*Waiter)(nil).Closed() // 没有人等
	(*Waiter)(nil).Drop()
}

func TestInstall(t *testing.T) {
	home := t.TempDir()
	local, mine := filepath.Join(home, ".local", "bin"), filepath.Join(home, "bin")
	other := t.TempDir()
	exe := filepath.Join(home, "Gro've.app", "Contents", "MacOS", "Grove")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("#!/bin/sh\necho \"$#:$1:$2:$3\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	p, on, err := Install(exe, []string{other}, home)
	if err != nil || on || p != filepath.Join(local, "grove") {
		t.Fatalf("PATH 里没有常用的目录：%q %v %v", p, on, err)
	}
	if out, err := exec.Command(p, "a b", "-w").CombinedOutput(); err != nil || string(out) != "3:cli:a b:-w\n" {
		t.Errorf("脚本跑出来 %q %v", out, err)
	}
	if err := os.Mkdir(mine, 0o755); err != nil {
		t.Fatal(err)
	}
	if p, on, err := Install(exe, []string{mine, other, local}, home); err != nil || !on || p != filepath.Join(local, "grove") {
		t.Errorf("装过的该原地更新：%q %v %v", p, on, err)
	}
	if err := os.Remove(exe); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(p).CombinedOutput(); err == nil || !strings.Contains(string(out), "is gone") {
		t.Errorf("Grove 没了：%q %v", out, err)
	}

	touch(t, other, "grove") // 别的程序
	var taken ErrTaken
	if _, _, err := Install(exe, []string{other, local}, home); !errors.As(err, &taken) || taken.Path != filepath.Join(other, "grove") {
		t.Errorf("别的程序占着：%v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(other, "grove")); string(b) != "grove" {
		t.Error("动了别的程序")
	}
	if _, _, err := Install("/private/var/folders/x/AppTranslocation/1/d/Grove.app/Contents/MacOS/Grove", []string{mine}, home); !errors.Is(err, ErrMoved) {
		t.Errorf("临时位置：%v", err)
	}
}
