// Package cli 是终端里的 grove 命令：`grove a.go:12:5`、`grove --wait 文件`、`grove --diff 左 右`、`命令 | grove -`。
//
// 装好的 grove 是个三行脚本（Script），exec "Grove cli <参数…>"；main 第一行就分到 Main，不碰界面。Main 认参数、把路径写成绝对的，
// 装进一个参数 --cli=<JSON>（Request.Arg）：Grove 开着就经单实例锁交过去，没开就带着它启动（Host，在 cmd/workbench）；
// 应用那边用 FromArgs 认出来，交给 app.Windows.Hand。
//
// --wait（当 Git 的编辑器用）：Main 先在私有临时目录里监听一个 unix 套接字，路径随请求过去；应用连上来（Attach），文件的标签都关了
// 回一行 done。连接没说 done 就断了（Grove 退出时有没保存的、崩了）算失败，Git 就不会拿半截的说明去提交。
//
// 这里的话写给终端看，一律英文：设置里的语言要读 state.json 才知道。
package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/lemoeade/grove/internal/peer"
)

// File 是要打开的一个文件、目录或工作区文件；Line、Col 从 1 数，0 是没写。
type File struct {
	Path string `json:"path"`
	Line int    `json:"line,omitempty"`
	Col  int    `json:"col,omitempty"`
}

// Request 是交给应用的一次打开。
type Request struct {
	Files []File `json:"files,omitempty"`
	Diff  bool   `json:"diff,omitempty"` // Files 正好两个：左、右
	Wait  string `json:"wait,omitempty"` // 等着的套接字，"" 是不等
}

const argPrefix = "--cli="

// Arg 把请求写成一个命令行参数；以 - 开头，AppKit 不会当成文件再交一遍。
func (r Request) Arg() string {
	b, _ := json.Marshal(r)
	return argPrefix + string(b)
}

// FromArgs 从应用的启动参数里认出 Arg 写的请求。
func FromArgs(args []string) (r Request, ok bool) {
	for _, a := range args {
		if s, is := strings.CutPrefix(a, argPrefix); is {
			return r, json.Unmarshal([]byte(s), &r) == nil
		}
	}
	return r, false
}

// Host 是 Main 要应用这个可执行文件做的事。
type Host struct {
	Version string
	Send    func(arg string) bool  // 交给开着的 Grove；没开着为 false
	Start   func(arg string) error // 带着 arg 启动 Grove
}

const usage = `Usage: grove [options] [path[:line[:column]] ...]

Opens files, folders and .code-workspace files in Grove.

  -d, --diff LEFT RIGHT   compare two files
  -w, --wait              return only after the files are closed
  -                       open what comes in on standard input
  -h, --help              show this help
  -v, --version           show the version

As Git's editor:  git config --global core.editor "grove --wait"
`

// connectWait 是启动、交过去以后等应用连上来的时间：刚启动要先还原窗口。
var connectWait = time.Minute

// options 是认出来的参数。
type options struct {
	req                        Request
	wait, stdin, help, version bool
}

// Main 跑一次 grove，返回退出码：0 好了，1 没做成，2 参数不对。
func Main(args []string, h Host, in io.Reader, out, errw io.Writer) int {
	fail := func(code int, err error) int {
		fmt.Fprintf(errw, "grove: %v\n", err)
		return code
	}
	o, err := parse(args)
	switch {
	case err != nil:
		return fail(2, err)
	case o.help:
		fmt.Fprint(out, usage)
		return 0
	case o.version:
		fmt.Fprintf(out, "Grove %s\n", h.Version)
		return 0
	}
	if o.stdin {
		dir, err := saveStdin(in)
		if err != nil {
			return fail(1, err)
		}
		if o.wait { // 不等的留着给 Grove 读，系统清临时目录时一起清
			defer os.RemoveAll(dir)
		}
		o.req.Files = append(o.req.Files, File{Path: filepath.Join(dir, stdinName)})
	}
	var w *waiting
	if o.wait {
		if w, err = listen(); err != nil {
			return fail(1, err)
		}
		defer w.close()
		o.req.Wait = w.sock
	}
	if arg := o.req.Arg(); !h.Send(arg) {
		if err := h.Start(arg); err != nil {
			return fail(1, err)
		}
	}
	if w != nil {
		if err := w.wait(); err != nil {
			return fail(1, err)
		}
	}
	return 0
}

// parse 认参数；路径都查过在不在、写成绝对的。
func parse(args []string) (o options, err error) {
	rest := false // 见过 -- 了：后面的都是路径
	for _, a := range args {
		switch {
		case rest || a != "-" && !strings.HasPrefix(a, "-"):
			f, err := file(a)
			if err != nil {
				return o, err
			}
			o.req.Files = append(o.req.Files, f)
		case a == "--":
			rest = true
		case a == "-":
			o.stdin = true
		case a == "-w" || a == "--wait":
			o.wait = true
		case a == "-d" || a == "--diff":
			o.req.Diff = true
		case a == "-h" || a == "--help":
			return options{help: true}, nil
		case a == "-v" || a == "--version":
			return options{version: true}, nil
		default:
			return o, fmt.Errorf("unknown option %s (see grove --help)", a)
		}
	}
	if o.req.Diff && (len(o.req.Files) != 2 || o.stdin) {
		return o, errors.New("--diff needs two files")
	}
	if o.wait && len(o.req.Files) == 0 && !o.stdin {
		return o, errors.New("--wait needs a file")
	}
	for _, f := range o.req.Files {
		if !o.wait && !o.req.Diff {
			break
		}
		if info, err := os.Stat(f.Path); err == nil && (info.IsDir() || filepath.Ext(f.Path) == ".code-workspace") {
			return o, fmt.Errorf("%s: --wait and --diff take files only", f.Path)
		}
	}
	return o, nil
}

// 先当只写了行，再当行列都写了：名字里有冒号的文件（x:3）后面也能跟行号。
var posRes = []*regexp.Regexp{regexp.MustCompile(`^(.+):(\d+)()$`), regexp.MustCompile(`^(.+):(\d+):(\d+)$`)}

// file 认一个 path[:line[:column]]；名字里真有冒号的文件在的话就是它。编译器打出来的 a.go:3:5: 末尾多个冒号也认。
func file(arg string) (File, error) {
	if arg == "" {
		return File{}, errors.New("empty path")
	}
	abs, err := filepath.Abs(arg)
	if err != nil {
		return File{}, err
	}
	_, err = os.Stat(abs)
	if err == nil {
		return File{Path: abs}, nil
	}
	for _, re := range posRes {
		m := re.FindStringSubmatch(strings.TrimSuffix(arg, ":"))
		if m == nil {
			continue
		}
		if p, perr := filepath.Abs(m[1]); perr == nil {
			if _, serr := os.Stat(p); serr == nil {
				line, _ := strconv.Atoi(m[2])
				col, _ := strconv.Atoi(m[3])
				return File{Path: p, Line: line, Col: col}, nil
			}
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		return File{}, fmt.Errorf("%s: no such file or folder", arg)
	}
	return File{}, err
}

const stdinName = "stdin.txt"

// saveStdin 把标准输入收进一个私有临时目录里的 stdin.txt，返回那个目录。
func saveStdin(in io.Reader) (string, error) {
	dir, err := os.MkdirTemp("", "grove-stdin-")
	if err != nil {
		return "", err
	}
	f, err := os.OpenFile(filepath.Join(dir, stdinName), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err == nil {
		_, err = io.Copy(f, in)
		err = errors.Join(err, f.Close())
	}
	if err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

// waiting 是 --wait 这边的套接字。
type waiting struct {
	dir, sock string
	ln        *net.UnixListener
}

func listen() (*waiting, error) {
	dir, err := os.MkdirTemp("", "grove-wait-") // 0700
	if err != nil {
		return nil, err
	}
	w := &waiting{dir: dir, sock: filepath.Join(dir, "s")}
	if w.ln, err = net.ListenUnix("unix", &net.UnixAddr{Name: w.sock, Net: "unix"}); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	return w, nil
}

func (w *waiting) close() {
	w.ln.Close()
	os.RemoveAll(w.dir)
}

// wait 等应用连上来、说 done。按了 ⌃C 也从这里回去，好把临时目录收拾掉。
func (w *waiting) wait() error {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stop)
	done := make(chan error, 1)
	go func() { done <- w.answer() }()
	select {
	case err := <-done:
		return err
	case <-stop:
		return errors.New("interrupted")
	}
}

func (w *waiting) answer() error {
	w.ln.SetDeadline(time.Now().Add(connectWait))
	conn, err := w.ln.AcceptUnix()
	if err != nil {
		return errors.New("Grove did not answer")
	}
	defer conn.Close()
	if err := peer.Check(conn); err != nil {
		return err
	}
	line, _ := bufio.NewReader(io.LimitReader(conn, 64)).ReadString('\n')
	if line != doneLine {
		return errors.New("Grove quit before the files were closed")
	}
	return nil
}

const doneLine = "done\n"

// Waiter 是应用这边：连着一个在等的 grove，等 left 个标签关掉。nil 是没有人等；只在主线程上用。
type Waiter struct {
	conn net.Conn
	left int
}

// Attach 连上请求 r 里的套接字；r 不等为 nil。
func Attach(r Request) (*Waiter, error) {
	if r.Wait == "" {
		return nil, nil
	}
	conn, err := net.DialTimeout("unix", r.Wait, time.Second)
	if err != nil {
		return nil, err
	}
	if err := peer.Check(conn); err != nil {
		conn.Close()
		return nil, err
	}
	n := len(r.Files)
	if r.Diff { // 两个文件一个标签
		n = 1
	}
	return &Waiter{conn, n}, nil
}

// Closed 是又关掉了一个；都关了就告诉等着的。
func (w *Waiter) Closed() {
	if w == nil {
		return
	}
	if w.left--; w.left == 0 {
		w.conn.SetWriteDeadline(time.Now().Add(time.Second))
		io.WriteString(w.conn, doneLine)
		w.conn.Close()
	}
}

// Drop 不说 done 就断开：等着的当失败。
func (w *Waiter) Drop() {
	if w != nil {
		w.left = 0
		w.conn.Close()
	}
}
