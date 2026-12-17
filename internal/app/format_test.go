package app

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
)

// 外部格式化（临时仓库，假的格式化命令，不跑真的 gofmt 那些）：只套改了的地方、光标留着（改了的行里也是）、一步撤销；
// 已经格式好、失败（stderr 第一行）、没找到、超时（连子进程一起杀）、跑的时候改了都不动文字，提示里说；
// {file} 换成路径、工作目录是仓库根；"-" 关掉、纯文本没有命令。
func TestFormatDoc(t *testing.T) {
	repo := testutil.NewRepo(t, "fmt")
	repo.Write("a.go", "package a\n\nvar x  = 1\nvar y = 2\n")
	repo.Write("a.txt", "hi\n")
	repo.Commit("base")
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	t.Cleanup(a.Close)
	a.W.Shared.Settings.Shell = "/bin/sh"
	d := a.Ed().OpenFile(a.Ws.Repos[0], "a.go", true)
	wait("读好", func() bool { return d.Buf != nil && !d.Loading })
	set := func(cmd string) { a.W.Shared.Settings.Formatters = map[string]string{"Go": cmd} }
	run := func(what string) {
		t.Helper()
		a.Ws.Toast = ""
		a.LSP().Format(d)
		if !langclient.FormatOf(d).Running {
			t.Fatalf("%s：没在后台跑", what)
		}
		wait(what, func() bool { return !langclient.FormatOf(d).Running })
	}

	set(`sed 's/x  =/x =/'`)
	at := d.Buf.Offset(text.Pos{Line: 2, Col: 10}) // 改了的那一行的末尾
	d.Select(at, at)
	run("只改一行")
	if got := d.Buf.String(); got != "package a\n\nvar x = 1\nvar y = 2\n" || a.Ws.Toast != "" {
		t.Fatalf("格式化成 %q，提示 %q", got, a.Ws.Toast)
	}
	if p := d.CaretPos(); p != (text.Pos{Line: 2, Col: 9}) {
		t.Errorf("光标跑到了 %+v", p)
	}
	run("再来一次")
	if a.Ws.Toast != "已经是格式好的" {
		t.Errorf("已经格式好：%q", a.Ws.Toast)
	}

	set("tr a-z A-Z")
	before := d.Buf.String()
	at = d.Buf.Offset(text.Pos{Line: 2, Col: 9}) // 连着改的两行里上面那行的末尾
	d.Select(at, at)
	run("全改")
	if d.Buf.String() != strings.ToUpper(before) {
		t.Fatalf("tr：%q", d.Buf.String())
	}
	if p := d.CaretPos(); p != (text.Pos{Line: 2, Col: 9}) {
		t.Errorf("全改：光标跑到了 %+v", p)
	}
	if !d.Buf.Undo() || d.Buf.String() != before {
		t.Fatalf("一步撤销：%q", d.Buf.String())
	}

	for _, c := range []struct{ cmd, toast string }{
		{"echo 'bad thing' >&2; echo second >&2; exit 1", "格式化失败：bad thing"},
		{"exit 3", "格式化失败：退出码 3"},
		{"no-such-formatter-xyz --flag", "没找到 no-such-formatter-xyz：装上，或在设置里改命令"},
		{"cat >/dev/null", "格式化失败：命令什么都没输出"},
		{"cat; head -c 2097152 /dev/zero | tr '\\0' x", "格式化失败：命令的输出太大"}, // 超过上限只留了开头：不能套
	} {
		set(c.cmd)
		run(c.cmd)
		if a.Ws.Toast != c.toast || d.Buf.String() != before {
			t.Errorf("%s：提示 %q，文字 %q", c.cmd, a.Ws.Toast, d.Buf.String())
		}
	}
	if last := a.W.Output[len(a.W.Output)-1]; !last.Failed || !strings.Contains(last.Title, "格式化 a.go") {
		t.Errorf("失败没记进输出栏：%+v", last)
	}

	old := a.W.Proc.FormatTimeout
	a.W.Proc.FormatTimeout = time.Second
	t.Cleanup(func() { a.W.Proc.FormatTimeout = old })
	set("sleep 20; cat")
	start := time.Now()
	run("超时")
	if a.Ws.Toast != "格式化失败：1 秒还没跑完" || d.Buf.String() != before || time.Since(start) > 5*time.Second {
		t.Errorf("超时：提示 %q，用了 %v", a.Ws.Toast, time.Since(start))
	}
	a.W.Proc.FormatTimeout = old

	set("sleep 0.3; tr a-z A-Z")
	a.LSP().Format(d)
	d.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "// 新\n"})
	wait("跑的时候改了", func() bool { return !langclient.FormatOf(d).Running })
	if a.Ws.Toast != "文件改了，没套用格式化" || d.Buf.String() != "// 新\n"+before {
		t.Errorf("跑的时候改了：提示 %q，文字 %q", a.Ws.Toast, d.Buf.String())
	}

	set("cat >/dev/null; pwd; echo {file}")
	run("路径")
	root, _ := filepath.EvalSymlinks(repo.Root)
	if got := d.Buf.String(); got != repo.Root+"\n"+d.Abs+"\n" && got != root+"\n"+d.Abs+"\n" { // pwd 可能写 /private/var
		t.Errorf("工作目录、{file}：%q", got)
	}

	set(langclient.FormatOff)
	a.LSP().Format(d)
	if langclient.FormatOf(d).Running || a.Ws.Toast != "Go 的格式化在设置里关掉了" {
		t.Errorf("关掉了：%v %q", langclient.FormatOf(d).Running, a.Ws.Toast)
	}
	a.W.Shared.Settings.Formatters = nil
	if a.LSP().FormatterOf("Go") != "gofmt" || a.LSP().FormatterOf("Kotlin") != "" {
		t.Errorf("内置默认：%q %q", a.LSP().FormatterOf("Go"), a.LSP().FormatterOf("Kotlin"))
	}
	txt := a.Ed().OpenFile(a.Ws.Repos[0], "a.txt", true)
	wait("读好 a.txt", func() bool { return txt.Buf != nil && !txt.Loading })
	a.LSP().Format(txt)
	if langclient.FormatOf(txt).Running || a.Ws.Toast != "没有 纯文本 的格式化命令（设置里加）" {
		t.Errorf("纯文本：%v %q", langclient.FormatOf(txt).Running, a.Ws.Toast)
	}
}

// 保存时格式化：⌘S 先格式化再存；失败照样存、同一个标签成功前只提示一次；⌥⌘S 一个一个格式化、存；
// 退出确认里的全部保存（SaveAll）不等格式化；格式化着的时候关了标签就不存。
func TestFormatOnSave(t *testing.T) {
	repo := testutil.NewRepo(t, "fmt")
	repo.Write("a.go", "package a\n")
	repo.Write("b.go", "package b\n")
	repo.Commit("base")
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	t.Cleanup(a.Close)
	s := &a.W.Shared.Settings
	s.Shell, s.FormatOnSave = "/bin/sh", true
	s.Formatters = map[string]string{"Go": "tr a-z A-Z"}
	open := func(name string) *docs.Doc {
		d := a.Ed().OpenFile(a.Ws.Repos[0], name, true)
		wait("读好 "+name, func() bool { return d.Buf != nil && !d.Loading })
		return d
	}
	disk := func(name string) string {
		b, _ := os.ReadFile(filepath.Join(repo.Root, name))
		return string(b)
	}
	d := open("a.go")
	edit := func(d *docs.Doc, txt string) {
		d.Buf.Edit(text.Edit{Start: d.Buf.Len(), End: d.Buf.Len(), Text: txt})
	}
	saved := func(d *docs.Doc) func() bool {
		return func() bool { return !langclient.FormatOf(d).Running && !d.Modified() }
	}

	edit(d, "var x = 1\n")
	a.Ed().Save(d)
	if !langclient.FormatOf(d).Running || disk("a.go") != "package a\n" {
		t.Fatal("没先格式化")
	}
	a.Ed().Save(d) // 格式化着再按：不另起
	wait("格式化后存", saved(d))
	if disk("a.go") != "PACKAGE A\nVAR X = 1\n" || a.Ws.Toast != "已保存 a.go" {
		t.Fatalf("存的是 %q，提示 %q", disk("a.go"), a.Ws.Toast)
	}

	s.Formatters["Go"] = "echo nope >&2; exit 1"
	edit(d, "y\n")
	a.Ed().Save(d)
	wait("失败照存", saved(d))
	if disk("a.go") != "PACKAGE A\nVAR X = 1\ny\n" || a.Ws.Toast != "已保存 a.go · 格式化失败：nope" || !langclient.FormatOf(d).Warned {
		t.Fatalf("失败：%q，提示 %q", disk("a.go"), a.Ws.Toast)
	}
	edit(d, "z\n")
	a.Ed().Save(d)
	wait("又失败", saved(d))
	if a.Ws.Toast != "已保存 a.go" {
		t.Errorf("第二次失败还提示：%q", a.Ws.Toast)
	}
	s.Formatters["Go"] = "tr a-z A-Z"
	edit(d, "w\n")
	a.Ed().Save(d)
	wait("好了", saved(d))
	if langclient.FormatOf(d).Warned || disk("a.go") != "PACKAGE A\nVAR X = 1\nY\nZ\nW\n" {
		t.Errorf("成功后：%v %q", langclient.FormatOf(d).Warned, disk("a.go"))
	}

	// ⌥⌘S：两个标签一个一个来
	b := open("b.go")
	edit(d, "q\n")
	edit(b, "r\n")
	a.LSP().SaveEach()
	wait("全部保存", func() bool {
		return a.Ed().DirtyDocs() == 0 && !langclient.FormatOf(d).Running && !langclient.FormatOf(b).Running
	})
	if disk("a.go") != "PACKAGE A\nVAR X = 1\nY\nZ\nW\nQ\n" || disk("b.go") != "PACKAGE B\nR\n" {
		t.Errorf("⌥⌘S：%q %q", disk("a.go"), disk("b.go"))
	}

	// 退出确认的全部保存：马上写，不格式化
	edit(b, "s\n")
	a.Ed().SaveAll()
	if langclient.FormatOf(b).Running || b.Modified() || disk("b.go") != "PACKAGE B\nR\ns\n" {
		t.Errorf("退出时的保存：%v %q", langclient.FormatOf(b).Running, disk("b.go"))
	}

	// 格式化着的时候关了：不存
	s.Formatters["Go"] = "sleep 0.3; cat"
	edit(b, "t\n")
	a.Ed().Save(b)
	a.Ed().RemoveDoc(b)
	wait("关了", func() bool { return !langclient.FormatOf(b).Running })
	if disk("b.go") != "PACKAGE B\nR\ns\n" {
		t.Errorf("关了还存了：%q", disk("b.go"))
	}

	// 格式化着的时候磁盘上被别的程序改了：问要不要覆盖，不悄悄盖掉；点了覆盖才写，只问一次
	outside := func(txt string) {
		t.Helper()
		os.WriteFile(d.Abs, []byte(txt), 0o644)
		later := d.Mtime.Add(time.Second)
		os.Chtimes(d.Abs, later, later)
	}
	edit(d, "mine\n")
	a.Ed().Save(d)
	outside("外面改的\n")
	wait("格式化完", func() bool { return !langclient.FormatOf(d).Running })
	if c := a.Win().Confirming(); c == nil || c.Button != "覆盖" || disk("a.go") != "外面改的\n" || !d.Modified() {
		t.Fatalf("格式化着的时候别处改了：问 %+v，磁盘 %q", c, disk("a.go"))
	}
	a.Win().Cancel()
	a.Ed().Save(d) // 没跑之前就知道改了：先问，点了再格式化、写，中间不再问第二次
	a.Win().Accept()
	wait("覆盖", saved(d))
	if a.Win().Confirming() != nil || !strings.HasSuffix(disk("a.go"), "mine\n") {
		t.Fatalf("点了覆盖：又问 %+v，磁盘 %q", a.Win().Confirming(), disk("a.go"))
	}

	// "格式化文档"跑着的时候按了保存：跑完接着存，不能什么都不说就不存
	edit(d, "then save\n")
	a.LSP().Format(d)
	a.Ed().Save(d)
	wait("格式化完", func() bool { return !langclient.FormatOf(d).Running })
	wait("接着存", saved(d))
	if !strings.HasSuffix(disk("a.go"), "then save\n") {
		t.Fatalf("格式化文档时按的保存丢了：%q", disk("a.go"))
	}
	s.Formatters["Go"] = "sleep 0.2; tr a-z A-Z" // 没改过的文件也一样：格式化改了它，接着存
	a.LSP().Format(d)
	a.LSP().SaveEach()
	wait("接着存没改过的", func() bool { return !langclient.FormatOf(d).Running && strings.HasSuffix(disk("a.go"), "THEN SAVE\n") })
	s.Formatters["Go"] = "sleep 0.2; tr A-Z a-z" // 没按保存就不存
	a.LSP().Format(d)
	wait("只格式化", func() bool { return !langclient.FormatOf(d).Running })
	if !d.Modified() || !strings.HasSuffix(disk("a.go"), "THEN SAVE\n") {
		t.Fatalf("没按保存却存了：%q", disk("a.go"))
	}

	// 没有命令的语言照常存
	s.Formatters["Go"] = langclient.FormatOff
	edit(d, "plain\n")
	a.Ed().Save(d)
	if langclient.FormatOf(d).Running || d.Modified() {
		t.Error("关掉格式化的语言没马上存")
	}
}

// crlfFormatProc 是只用来测 lspFormat 去掉 CRLF 里 \r 的进程内最小假语言服务器。
type crlfFormatProc struct {
	inW  *io.PipeWriter
	outR *io.PipeReader
	conn *lsp.Conn
	done chan struct{}
	once sync.Once
}

func (p *crlfFormatProc) Stdin() io.WriteCloser { return p.inW }

func (p *crlfFormatProc) Stdout() io.ReadCloser { return p.outR }

func (p *crlfFormatProc) Pid() int { return 1 }

func (p *crlfFormatProc) Kill() error {
	p.once.Do(func() {
		_ = p.inW.Close()
		_ = p.outR.Close()
		close(p.done)
	})
	return nil
}

func (p *crlfFormatProc) Wait() error {
	<-p.done
	return nil
}

type crlfFormatSpawner struct{}

func (crlfFormatSpawner) Spawn(lsp.Command) (lsp.Process, error) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	p := &crlfFormatProc{inW: inW, outR: outR, done: make(chan struct{})}
	p.conn = lsp.NewConn(inR, outW, io.NopCloser(nil), func(m *lsp.Incoming) (any, error) {
		switch m.Method {
		case lsp.MethodInitialize:
			return map[string]any{
				"capabilities": map[string]any{
					"positionEncoding":           "utf-8",
					"textDocumentSync":           1,
					"documentFormattingProvider": true,
				},
			}, nil
		case lsp.MethodShutdown:
			return nil, nil
		case lsp.MethodExit:
			_ = p.Kill()
			return nil, nil
		case lsp.MethodFormatting:
			// 故意返回带 \r\n 的编辑文本，验证 langclient 的 lspformat.go 剥掉 \r
			return []map[string]any{{
				"range": map[string]any{
					"start": map[string]int{"line": 0, "character": 0},
					"end":   map[string]int{"line": 2, "character": 0},
				},
				"newText": "package a\r\nvar x = 1\r\n",
			}}, nil
		default:
			if m.IsCall() {
				var raw json.RawMessage
				_ = raw
				return nil, nil
			}
			return nil, nil
		}
	}, nil)
	go func() {
		p.conn.Wait()
		_ = outW.Close()
		_ = p.Kill()
	}()
	return p, nil
}

// 服务器给的改动带 \r\n：格式化进缓冲区时去掉 \r。
func TestLSPFormatStripsCR(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("f.go", "package a\nvar x  = 1\n")
	alpha.Commit("init")

	env := lsptest.Env(t, langserver.Gopls)
	oldOpt := System.LSPOptions
	System.LSPOptions = func() lsp.Options {
		return lsp.Options{
			Spawner:     crlfFormatSpawner{},
			Env:         env,
			Debounce:    -1,
			StopTimeout: 200 * time.Millisecond,
			InitTimeout: 2 * time.Second,
		}
	}
	t.Cleanup(func() { System.LSPOptions = oldOpt })

	a, wait := lspApp(t, ws)
	a.W.Shared.Settings.Formatters = map[string]string{"Go": langclient.FormatLSP}
	d := openSynced(t, a, wait, a.Ws.Repos[0], "f.go")
	wait("gopls 就绪", func() bool { return srvState(a, d) == lsp.Ready })
	a.LSP().Format(d)
	wait("LSP 格式化完成", func() bool { return !langclient.FormatOf(d).Running })
	if got := d.Buf.String(); got != "package a\nvar x = 1\n" || strings.Contains(got, "\r") {
		t.Fatalf("lspFormat 未剥离 CRLF 中的 \\r：%q", got)
	}
}
