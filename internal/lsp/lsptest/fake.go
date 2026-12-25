// Package lsptest 是测试用的假语言服务器：不需要 gopls 或 node，也不跑用户的登录 shell。
// internal/lsp、internal/app、internal/ui 的测试都能用。
//
// 两种用法：
//   - 进程内：Spawner 实现 lsp.Spawner，每次 Spawn 起一个 goroutine 当服务器（管道相连），Server 记下它收到的东西；
//     配合 Env（一个只放了假可执行文件的 PATH）注入 lsp.Options。
//   - 真进程：在 TestMain 开头调 Main()，用 ExecSpec 得到起测试二进制自己的 Spec，配 lsp.ExecSpawner；
//     用来测真的进程退出、进程组被杀。收到的方法名写进日志文件（ReadLog）。
//
// 行为：initialize 回 hover / definition / 增量同步（Config.FullSync 时全量）/ workspace folder 的能力，以及补全（含 resolve）、
// 签名帮助、文档符号、工作区符号、引用（见 features.go）；记下 didOpen / didChange 的文本和版本
// （增量改动用到自己那份文本上，范围不合法记进 SyncErrors），每次都对含 "BAD" 的行发诊断（带版本）；
// definition 在已知文本（打开着的，和 Index 给的）里找 "func <词>"；hover 回它声明里的名字和参数
// （没有声明就 "func <词>()"；不带返回值，和按名字找的整行声明分得开）的代码块。
// 改名、代码操作、格式化、执行命令见 write.go。
// 模式（Mode）：ok、slow（initialize 之外的每个请求晚 Delay 才回，包括 shutdown）、crash（收到 initialized 就退出）、
// garbage（只往 stdout 写杂行、从不回复；杂行不算坏帧，连接不断，等 initialize 超时）、nofolders（不声明 workspace folder 能力）、
// earlyexit（往 stderr 写 Config.ExitLine 后以退出码 1 退出，不回 initialize，像命令写错、rustup 的代理没装组件）。
package lsptest

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/lsp"
)

// Mode 是假服务器的行为。
type Mode string

const (
	OK        Mode = "ok"
	Slow      Mode = "slow"
	Crash     Mode = "crash"
	Garbage   Mode = "garbage"
	NoFolders Mode = "nofolders"
	// NoFolderChanges 声明支持 workspace folder，但不接受 didChangeWorkspaceFolders。
	NoFolderChanges Mode = "nofolderchanges"
	EarlyExit       Mode = "earlyexit"
)

// DefaultExitLine 是 earlyexit 模式默认往 stderr 写的那行。
const DefaultExitLine = "fake-lsp: error: cannot start"

// 真进程模式的环境变量。
const (
	EnvFake  = "GROVE_FAKE_LSP"       // "1" 时 Main 跑假服务器
	EnvMode  = "GROVE_FAKE_LSP_MODE"  // Mode；进程内的 Spawner 也认（覆盖 Config.Mode）
	EnvDelay = "GROVE_FAKE_LSP_DELAY" // slow 模式的延迟（time.ParseDuration）
	EnvLog   = "GROVE_FAKE_LSP_LOG"   // 收到的方法名一行一个写到这个文件
	EnvChild = "GROVE_FAKE_LSP_CHILD" // "1" 时起一个 sleep 子进程（同一进程组），pid 写进日志 "child <pid>"
	EnvUTF8  = "GROVE_FAKE_LSP_UTF8"  // "1" 时客户端提供 utf-8 就选 utf-8
)

// DefaultDelay 是 slow 模式默认的延迟。
const DefaultDelay = 500 * time.Millisecond

// Config 是一个假服务器的配置。
type Config struct {
	Mode  Mode
	Delay time.Duration // slow 模式每个请求（initialize 除外）晚多久回；0 是 DefaultDelay
	// UTF8 为 true 时客户端提供 utf-8 就选它（像 gopls）；否则不声明 positionEncoding（默认 utf-16，像 tsserver）。
	UTF8 bool
	// AskClient 为 true 时收到 initialized 后反过来问客户端：workspace/configuration（section "fake"）、
	// window/workDoneProgress/create、client/registerCapability、window/showDocument、workspace/applyEdit，
	// 回复记进 Server.Replies。
	AskClient bool

	// FullSync 为 true 时声明全量同步（textDocumentSync.change 1），否则增量（2）。
	FullSync bool
	// Completions 是补全表：和打开着、Index 过的文本里的标识符一起按光标前的前缀筛。
	Completions []Completion
	// Incomplete 为 true 时补全回 CompletionList{isIncomplete: true}；否则回 CompletionItem[]。
	Incomplete bool
	// DefaultData 为 true 时 Incomplete 的列表把第一项的 data 放进 itemDefaults，别的项写自己的。
	DefaultData bool
	// Hovers 是悬停某个词时回的 Markdown；没写的回它声明的那一行。
	Hovers map[string]string
	// Overloads 为 true 时签名帮助多回一个重载（参数后面多一个 "opts ...any"），第一个是当前的。
	Overloads bool
	// FlatSymbols 为 true 时文档符号回扁平的 SymbolInformation[]；否则回层级的 DocumentSymbol[]。
	FlatSymbols bool
	// Watch 不为空时收到 initialized 就注册 workspace/didChangeWatchedFiles（id "fake-watch"），
	// 每项是一个 globPattern：字符串，或 lsp 的 RelativePattern 形状（map{"baseUri":…, "pattern":…}）。
	Watch []any
	// Slow 是按方法的延迟（请求晚这么久才回）；Fail 里的方法回 InternalError。也可以之后用 SetSlow / SetFail 改。
	Slow map[string]time.Duration
	Fail map[string]bool
	// Without 里的能力不声明（initialize 的 capabilities 键，如 "documentSymbolProvider"；"a.b" 是对象 a 里的键 b，
	// 如 "renameProvider.prepareProvider"）：测客户端在服务器不支持时退回。
	Without []string

	// 写操作（见 write.go）
	// RenameShape 是 rename 回复的形状：""（documentChanges，打开着的带版本、Index 过的版本为 null）、"changes"、
	// "unversioned"（documentChanges，版本都是 null）、"annotated"（AnnotatedTextEdit + changeAnnotations）、
	// "resource"（再加一个改文件名的操作）、"null"。
	RenameShape string
	// PrepareShape 是 prepareRename 回复的形状：""（Range）、"placeholder"（{range, placeholder}）、
	// "default"（{defaultBehavior: true}）、"null"。
	PrepareShape string
	// SpreadCommand 为 true 时执行 CmdApplyEdit 把所有知道的文本（打开着的和 Index 过的）里的那个词都改成大写
	// （像 rename，打开着的带版本），不只是参数位置上的那一处：测多个文件的 applyEdit 走预览。
	SpreadCommand bool
	// PlainCommandEdit 为 true 时 CmdApplyEdit 发的是不带版本的 changes（像有的服务器），不是 documentChanges。
	PlainCommandEdit bool
	// CommandGate 不为 nil 时 CmdApplyEdit 算好编辑后先往里送一个（测试收到就知道编辑是按那时的文本算的），
	// 再等测试往里送一个才发 applyEdit：测服务器算完编辑、发出来之前用户又打了字。
	CommandGate chan struct{}

	// 进程一起来就退出
	// ExitLine 是 earlyexit 模式往 stderr 写的内容（可以多行）；空是 DefaultExitLine。
	ExitLine string
}

// Server 是一个假服务器进程收到的东西。
type Server struct {
	Cmd lsp.Command
	cfg Config
	pid int

	mu       sync.Mutex
	init     lsp.InitializeParams
	encoding lsp.Encoding // initialize 时定下的位置编码，之后不变
	methods  []string
	texts    map[lsp.DocumentURI]string
	versions map[lsp.DocumentURI]int32
	langIDs  map[lsp.DocumentURI]string // didOpen 带的 languageId
	indexed  map[lsp.DocumentURI]string // Index 给的：客户端没打开、服务器自己知道的文件（模块缓存、标准库）
	folders  []string
	replies  map[string]json.RawMessage
	exited   bool
	exitCode int
	log      io.Writer
	conn     *lsp.Conn
	out      io.Writer // stdout：Raw 直接往里写
	quit     chan struct{}
	exitFn   func(code int)

	// 编辑器里用的
	slow      map[string]time.Duration
	fail      map[string]bool
	ids       map[string][]string // 方法 → 收到的请求 id 原文
	cancelled []string            // $/cancelRequest 里的 id 原文
	watched   []lsp.FileEvent
	syncErrs  []string
	ranged    int // 收到的带范围的改动
	full      int // 收到的整份改动（didChange 里 range 为空的）

	// 写操作
	actx     []json.RawMessage // 收到的 codeAction 的 context
	fmtOpts  []json.RawMessage // 收到的 formatting 的 options
	executed []string          // 收到的 executeCommand 的命令名
	applied  []json.RawMessage // 自己发出的 workspace/applyEdit 收到的回复（出错时是 "error: …" 字符串）
}

// Pid 是假进程号（进程内的假服务器）或真进程号。
func (s *Server) Pid() int { return s.pid }

// Mode 是它跑的模式。
func (s *Server) Mode() Mode { return s.cfg.Mode }

// Methods 是按顺序收到的方法名（请求和通知）。
func (s *Server) Methods() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.methods)
}

// Count 是收到 method 的次数。
func (s *Server) Count(method string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, m := range s.methods {
		if m == method {
			n++
		}
	}
	return n
}

// Text 是 uri 最近一次 didOpen / didChange 的文本和版本；没打开（或关了）时 ok 为 false。
func (s *Server) Text(uri lsp.DocumentURI) (text string, version int32, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	text, ok = s.texts[uri]
	return text, s.versions[uri], ok
}

// Index 让服务器知道一个客户端没打开的文件（像 gopls 读过的模块缓存、标准库）：definition 也在它里面找，
// 但它不算打开着（Text、Open 里没有，didClose 也不忘掉）。
func (s *Server) Index(uri lsp.DocumentURI, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.indexed == nil {
		s.indexed = map[lsp.DocumentURI]string{}
	}
	s.indexed[uri] = text
}

// Open 是现在打开着的 URI（排好序）。
func (s *Server) Open() []lsp.DocumentURI {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []lsp.DocumentURI
	for u := range s.texts {
		out = append(out, u)
	}
	slices.Sort(out)
	return out
}

// LanguageID 是 uri 最近一次 didOpen 带的 languageId；没打开过时为 ""。
func (s *Server) LanguageID(uri lsp.DocumentURI) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.langIDs[uri]
}

// Root 是 initialize 的 rootUri 的路径（每个根一个进程时就是那个根）；没给时为 ""。
func (s *Server) Root() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.init.RootURI == nil {
		return ""
	}
	p, _ := s.init.RootURI.Path()
	return p
}

// Folders 是现在的 workspace folder 路径（initialize 带的加上 didChangeWorkspaceFolders 的增减，排好序）。
func (s *Server) Folders() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.folders)
}

// Init 是 initialize 的参数。
func (s *Server) Init() lsp.InitializeParams {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.init
}

// Replies 是 AskClient 时客户端对各个请求的回复（method → result 原文；回错误时是 "error: …"）。
func (s *Server) Replies() map[string]json.RawMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]json.RawMessage{}
	for k, v := range s.replies {
		out[k] = v
	}
	return out
}

// Exited 说明进程退了；code 是退出码（被杀是 -1）。
func (s *Server) Exited() (exited bool, code int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exited, s.exitCode
}

// Publish 主动给 uri 发一次诊断（version 为 nil 时不带版本）：测试服务器自己报的诊断。
func (s *Server) Publish(uri lsp.DocumentURI, version *int32, diags []lsp.Diagnostic) {
	s.mu.Lock()
	c := s.conn
	s.mu.Unlock()
	if c != nil {
		if diags == nil {
			diags = []lsp.Diagnostic{}
		}
		c.Notify(lsp.MethodPublishDiagnostics, lsp.PublishDiagnosticsParams{URI: uri, Version: version, Diagnostics: diags})
	}
}

// Raw 绕过分帧直接往 stdout 写字节（测坏帧、日志行）；还没连上时不写。
func (s *Server) Raw(b string) {
	s.mu.Lock()
	w := s.out
	s.mu.Unlock()
	if w != nil {
		io.WriteString(w, b)
	}
}

// Crash 让它立刻以退出码 2 退出（模拟崩溃）。
func (s *Server) Crash() { s.exitFn(2) }

// Hangup 关掉它这头的 stdin 和 stdout，进程不退（模拟服务器或包着它的脚本把协议的管道关了、自己还活着）；还没连上时什么都不做。
func (s *Server) Hangup() {
	s.mu.Lock()
	c := s.conn
	s.mu.Unlock()
	if c != nil {
		c.Close()
	}
}

func (s *Server) record(method string) { s.commit(method, nil) }

// commit 在同一把锁里改状态（change，拿着 s.mu 调；没有就是 nil）并记下收到了 method。测试等到 Count 到了数
// 就去看 Text、Folders、Watched、RequestIDs……：先记数、后改状态的话，机器一忙它看到的就是改之前的。
func (s *Server) commit(method string, change func()) {
	s.mu.Lock()
	if change != nil {
		change()
	}
	s.methods = append(s.methods, method)
	w := s.log
	s.mu.Unlock()
	if w != nil {
		fmt.Fprintln(w, method)
	}
}

// commits 是 handle 里用 commit 连状态一起记的通知；别的一收到就记（请求要在慢下来之前记）。
func commits(method string) bool {
	switch method {
	case lsp.MethodDidOpen, lsp.MethodDidChange, lsp.MethodDidClose, lsp.MethodDidChangeFolders,
		lsp.MethodCancelRequest, lsp.MethodDidChangeWatchedFiles:
		return true
	}
	return false
}

func (s *Server) enc() lsp.Encoding { return s.encoding }

// sleep 在 slow 模式下等 Delay（进程被杀时提前返回 false）。
func (s *Server) sleep() bool {
	if s.cfg.Mode != Slow {
		return true
	}
	d := s.cfg.Delay
	if d <= 0 {
		d = DefaultDelay
	}
	select {
	case <-time.After(d):
		return true
	case <-s.quit:
		return false
	}
}

// serve 在 r / w 上跑假服务器，直到连接断开。exit 让进程以某个退出码结束（关掉管道）。
func (s *Server) serve(r io.Reader, w io.Writer, closer io.Closer, stderr io.Writer) {
	if s.cfg.Mode == EarlyExit {
		line := s.cfg.ExitLine
		if line == "" {
			line = DefaultExitLine
		}
		if stderr != nil {
			fmt.Fprintln(stderr, line)
		}
		s.exitFn(1)
		return
	}
	if stderr != nil {
		fmt.Fprintf(stderr, "fake-lsp: start mode=%s\n", s.cfg.Mode)
	}
	if s.cfg.Mode == Garbage {
		fmt.Fprint(w, "hello from .zshrc\r\nlast login: today\r\n")
		io.Copy(io.Discard, r) // 从不回复
		return
	}
	c := lsp.NewConn(r, w, closer, s.handle, nil)
	s.mu.Lock()
	s.conn, s.out = c, w
	s.mu.Unlock()
	<-c.Done()
}

func (s *Server) handle(m *lsp.Incoming) (any, error) {
	switch {
	case m.IsCall():
		s.commit(m.Method, func() {
			if s.ids == nil {
				s.ids = map[string][]string{}
			}
			s.ids[m.Method] = append(s.ids[m.Method], string(m.ID))
		})
	case !commits(m.Method):
		s.record(m.Method)
	}
	if m.IsCall() && m.Method != lsp.MethodInitialize && !s.sleep() {
		return nil, errors.New("killed")
	}
	if m.IsCall() {
		if res, err, done := s.intercept(m); done {
			return res, err
		}
	}
	switch m.Method {
	case lsp.MethodInitialize:
		return s.initialize(m.Params)
	case lsp.MethodInitialized:
		if s.cfg.Mode == Crash {
			go s.exitFn(2)
			return nil, nil
		}
		if s.cfg.AskClient {
			go s.askClient()
		}
		if len(s.cfg.Watch) > 0 {
			go s.Register("fake-watch", s.cfg.Watch...)
		}
	case lsp.MethodShutdown:
		return nil, nil
	case lsp.MethodExit:
		go s.exitFn(0)
	case lsp.MethodDidOpen:
		var p lsp.DidOpenParams
		json.Unmarshal(m.Params, &p)
		d := p.TextDocument
		s.commit(m.Method, func() {
			if s.langIDs == nil {
				s.langIDs = map[lsp.DocumentURI]string{}
			}
			s.langIDs[d.URI] = d.LanguageID
			s.setText(d.URI, d.Text, d.Version)
		})
		s.diagnose(d.URI, d.Text, d.Version)
	case lsp.MethodDidChange:
		var p lsp.DidChangeParams
		json.Unmarshal(m.Params, &p)
		var text string
		s.commit(m.Method, func() { text = s.applyChanges(p.TextDocument.URI, p.ContentChanges, p.TextDocument.Version) })
		s.diagnose(p.TextDocument.URI, text, p.TextDocument.Version)
	case lsp.MethodDidClose:
		var p lsp.DidCloseParams
		json.Unmarshal(m.Params, &p)
		s.commit(m.Method, func() {
			delete(s.texts, p.TextDocument.URI)
			delete(s.versions, p.TextDocument.URI)
		})
		s.Publish(p.TextDocument.URI, nil, nil)
	case lsp.MethodDidChangeFolders:
		s.commit(m.Method, func() { s.changeFolders(m.Params) })
	case lsp.MethodDefinition:
		return s.locate(m.Params, func(word string) string { return "func " + word })
	case lsp.MethodImplementation: // 假的：同名的方法
		return s.locate(m.Params, func(word string) string { return ") " + word })
	case lsp.MethodTypeDefinition: // 假的：首字母大写的同名类型（store 的类型是 Store）
		return s.locate(m.Params, func(word string) string { return "type " + strings.ToUpper(word[:1]) + word[1:] })
	case lsp.MethodHover:
		return s.hover(m.Params)
	case lsp.MethodCancelRequest:
		var p struct {
			ID json.RawMessage `json:"id"`
		}
		json.Unmarshal(m.Params, &p)
		s.commit(m.Method, func() { s.cancelled = append(s.cancelled, string(p.ID)) })
	case lsp.MethodCompletion, lsp.MethodCompletionResolve, lsp.MethodSignatureHelp, lsp.MethodDocumentSymbol,
		lsp.MethodWorkspaceSymbol, lsp.MethodReferences, lsp.MethodDidChangeWatchedFiles:
		return s.editorRequest(m)
	case lsp.MethodRename, lsp.MethodPrepareRename, lsp.MethodCodeAction, lsp.MethodCodeActionResolve,
		lsp.MethodFormatting, lsp.MethodExecuteCommand:
		return s.writeRequest(m)
	default:
		if m.IsCall() {
			return nil, &lsp.Error{Code: lsp.CodeMethodNotFound, Message: m.Method}
		}
	}
	return nil, nil
}

// initialize 记下客户端说的，回自己的能力。
func (s *Server) initialize(params json.RawMessage) (any, error) {
	var p lsp.InitializeParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &lsp.Error{Code: lsp.CodeInvalidParams, Message: err.Error()}
	}
	var caps struct {
		General struct{ PositionEncodings []lsp.Encoding }
	}
	if err := json.Unmarshal(p.Capabilities, &caps); err != nil {
		return nil, &lsp.Error{Code: lsp.CodeInvalidParams, Message: err.Error()}
	}
	s.mu.Lock()
	s.init, s.encoding = p, lsp.UTF16
	if s.cfg.UTF8 && slices.Contains(caps.General.PositionEncodings, lsp.UTF8) {
		s.encoding = lsp.UTF8
	}
	s.folders = nil
	for _, f := range p.WorkspaceFolders {
		if path, ok := f.URI.Path(); ok {
			s.folders = append(s.folders, path)
		}
	}
	slices.Sort(s.folders)
	s.mu.Unlock()
	return map[string]any{"capabilities": s.capabilities(), "serverInfo": map[string]any{"name": "fake-lsp"}}, nil
}

// capabilities 是这个服务器说它会的：全套，减去配置里不要的（Without）。
func (s *Server) capabilities() map[string]any {
	change := 2
	if s.cfg.FullSync {
		change = 1
	}
	caps := map[string]any{
		"textDocumentSync":   map[string]any{"openClose": true, "change": change, "save": map[string]any{"includeText": false}},
		"hoverProvider":      true,
		"definitionProvider": true,

		"implementationProvider": true,
		"typeDefinitionProvider": true,
	}
	editorCaps(caps)
	writeCaps(caps)
	for _, k := range s.cfg.Without {
		// "a.b" 去掉 caps["a"] 这个对象里的 b（如 "codeActionProvider.resolveProvider"）
		if top, sub, ok := strings.Cut(k, "."); ok {
			if m, ok := caps[top].(map[string]any); ok {
				delete(m, sub)
			}
			continue
		}
		delete(caps, k)
	}
	if s.enc() == lsp.UTF8 {
		caps["positionEncoding"] = "utf-8"
	}
	switch s.cfg.Mode {
	case NoFolders:
	case NoFolderChanges:
		caps["workspace"] = map[string]any{"workspaceFolders": map[string]any{"supported": true}}
	default:
		caps["workspace"] = map[string]any{"workspaceFolders": map[string]any{"supported": true, "changeNotifications": true}}
	}
	return caps
}

func (s *Server) changeFolders(params json.RawMessage) {
	var p lsp.DidChangeWorkspaceFoldersParams
	json.Unmarshal(params, &p)
	for _, f := range p.Event.Removed {
		path, _ := f.URI.Path()
		s.folders = slices.DeleteFunc(s.folders, func(x string) bool { return x == path })
	}
	for _, f := range p.Event.Added {
		if path, ok := f.URI.Path(); ok && !slices.Contains(s.folders, path) {
			s.folders = append(s.folders, path)
		}
	}
	slices.Sort(s.folders)
}

func (s *Server) setText(uri lsp.DocumentURI, text string, version int32) {
	if s.texts == nil {
		s.texts = map[lsp.DocumentURI]string{}
		s.versions = map[lsp.DocumentURI]int32{}
	}
	s.texts[uri], s.versions[uri] = text, version
}

// diagnose 给 uri 这一版的文本报诊断：含 BAD 的行各报一个错误。
func (s *Server) diagnose(uri lsp.DocumentURI, text string, version int32) {
	t := lsp.TextOf(text)
	diags := []lsp.Diagnostic{}
	for i := 0; i < t.LineCount(); i++ {
		ls := t.LineStart(i)
		line := t.Slice(ls, t.LineEnd(i))
		if j := strings.Index(line, "BAD"); j >= 0 {
			diags = append(diags, lsp.Diagnostic{
				Range:    lsp.Range{Start: lsp.ToPos(t, ls+j, s.enc()), End: lsp.ToPos(t, ls+j+3, s.enc())},
				Severity: lsp.SeverityError, Source: "fake", Message: "bad line", Code: "BAD1",
			})
		}
	}
	v := version
	s.Publish(uri, &v, diags)
}

func isIdent(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// wordAt 是 uri 文本里 pos 处的标识符和它的字节范围。
func (s *Server) wordAt(uri lsp.DocumentURI, pos lsp.Position) (word string, t *lsp.StringText, start, end int) {
	s.mu.Lock()
	text, ok := s.texts[uri]
	s.mu.Unlock()
	if !ok {
		return "", nil, 0, 0
	}
	t = lsp.TextOf(text)
	off := lsp.ToOff(t, pos, s.enc())
	start, end = off, off
	for start > 0 && isIdent(text[start-1]) {
		start--
	}
	for end < len(text) && isIdent(text[end]) {
		end++
	}
	return text[start:end], t, start, end
}

// locate 在知道的文件里找光标处那个词的 decl(词)，位置是其中名字那一段。
func (s *Server) locate(params json.RawMessage, decl func(word string) string) (any, error) {
	var p lsp.TextDocumentPositionParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &lsp.Error{Code: lsp.CodeInvalidParams, Message: err.Error()}
	}
	word, _, _, _ := s.wordAt(p.TextDocument.URI, p.Position)
	if word == "" {
		return nil, nil
	}
	uris, texts := s.known()
	var locs []lsp.Location
	needle := decl(word)
	for _, u := range uris {
		text := texts[u]
		for from := 0; ; {
			i := strings.Index(text[from:], needle)
			if i < 0 {
				break
			}
			i += from
			end := i + len(needle)
			from = end
			if end < len(text) && isIdent(text[end]) {
				continue
			}
			t := lsp.TextOf(text)
			locs = append(locs, lsp.Location{URI: u, Range: lsp.Range{
				Start: lsp.ToPos(t, end-len(word), s.enc()), End: lsp.ToPos(t, end, s.enc()),
			}})
		}
	}
	if len(locs) == 0 {
		return nil, nil
	}
	return locs, nil
}

func (s *Server) hover(params json.RawMessage) (any, error) {
	var p lsp.TextDocumentPositionParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &lsp.Error{Code: lsp.CodeInvalidParams, Message: err.Error()}
	}
	word, t, start, end := s.wordAt(p.TextDocument.URI, p.Position)
	if word == "" {
		return nil, nil
	}
	decl := "func " + word + "()"
	uris, texts := s.known()
	for _, u := range uris {
		for line := range strings.Lines(texts[u]) {
			if head, _, ok := strings.Cut(line, ")"); ok && strings.HasPrefix(head, "func "+word+"(") {
				decl = head + ")"
			}
		}
	}
	md, ok := s.cfg.Hovers[word]
	if !ok {
		md = "```go\n" + decl + "\n```"
	}
	return map[string]any{
		"contents": map[string]any{"kind": "markdown", "value": md},
		"range":    lsp.Range{Start: lsp.ToPos(t, start, s.enc()), End: lsp.ToPos(t, end, s.enc())},
	}, nil
}

func (s *Server) askClient() {
	s.mu.Lock()
	c := s.conn
	s.mu.Unlock()
	ask := func(method string, params any) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var raw json.RawMessage
		err := c.Call(ctx, method, params, &raw)
		if err != nil {
			raw = json.RawMessage(strconv.Quote("error: " + err.Error()))
		} else if raw == nil {
			raw = json.RawMessage("null")
		}
		s.mu.Lock()
		if s.replies == nil {
			s.replies = map[string]json.RawMessage{}
		}
		s.replies[method] = raw
		s.mu.Unlock()
	}
	ask(lsp.MethodConfiguration, lsp.ConfigurationParams{Items: []lsp.ConfigurationItem{{Section: "fake"}, {Section: "fake.nested"}, {Section: "nope"}}})
	ask(lsp.MethodWorkDoneProgressCreate, map[string]any{"token": "t1"})
	ask(lsp.MethodRegisterCapability, lsp.RegistrationParams{Registrations: []lsp.Registration{{ID: "w1", Method: "workspace/didChangeWatchedFiles"}}})
	ask(lsp.MethodShowMessageRequest, map[string]any{"type": 3, "message": "enable telemetry?", "actions": []map[string]string{{"title": "Yes"}}})
	ask(lsp.MethodShowDocument, lsp.ShowDocumentParams{URI: "https://example.com", External: true})
	ask(lsp.MethodApplyEdit, map[string]any{"edit": map[string]any{"changes": map[string]any{}}})
	ask("fake/unknown", nil)
	c.Notify(lsp.MethodLogMessage, lsp.LogMessageParams{Type: lsp.MessageInfo, Message: "fake log line"})
	ask("fake/done", nil) // 上一条通知到了之后再标记完成：Replies 里有 "fake/done" 就说明都问完了
}

// ---- 进程内 ----

// Spawner 是进程内的 lsp.Spawner：每次 Spawn 起一个假服务器 goroutine。并发安全。
type Spawner struct {
	mu      sync.Mutex
	cfg     Config
	servers []*Server
	fail    error
	nextPid int
}

// NewSpawner 用 cfg 起之后的假服务器。
func NewSpawner(cfg Config) *Spawner { return &Spawner{cfg: cfg, nextPid: 900000} }

// SafeOptions 是测试里默认的语言服务器选项（各包的 TestMain 装上）：起不来任何进程，PATH 里什么都没有，
// 不跑用户的登录 shell。要假服务器的测试自己换掉。只写这一份：哪个包的那份改松了，那个包的测试就会去起开发机上真的服务器。
func SafeOptions() lsp.Options {
	sp := NewSpawner(Config{})
	sp.FailWith(errors.New("测试里不起语言服务器"))
	return lsp.Options{Spawner: sp, Debounce: -1, StopTimeout: 200 * time.Millisecond,
		Env: func(context.Context) ([]string, error) { return []string{"PATH=/nonexistent"}, nil }}
}

// SetConfig 改之后起的假服务器的配置。
func (f *Spawner) SetConfig(cfg Config) {
	f.mu.Lock()
	f.cfg = cfg
	f.mu.Unlock()
}

// SetMode 只改模式。
func (f *Spawner) SetMode(m Mode) {
	f.mu.Lock()
	f.cfg.Mode = m
	f.mu.Unlock()
}

// FailWith 让之后的 Spawn 直接返回 err（nil 恢复）。
func (f *Spawner) FailWith(err error) {
	f.mu.Lock()
	f.fail = err
	f.mu.Unlock()
}

// Servers 是起过的所有假服务器，按起的顺序。
func (f *Spawner) Servers() []*Server {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.servers)
}

// Named 是还没退出的、命令是 name（Command.Path 的最后一段）的假服务器，按起的顺序：
// 一个 Spawner 起好几种服务器（内置的、自定义的）时按命令分开看。
func (f *Spawner) Named(name string) []*Server {
	var out []*Server
	for _, s := range f.Live() {
		if filepath.Base(s.Cmd.Path) == name {
			out = append(out, s)
		}
	}
	return out
}

// Live 是还没退出的假服务器。
func (f *Spawner) Live() []*Server {
	var out []*Server
	for _, s := range f.Servers() {
		if ex, _ := s.Exited(); !ex {
			out = append(out, s)
		}
	}
	return out
}

// Spawn 起一个假服务器。cmd.Env 里的 GROVE_FAKE_LSP_MODE 覆盖配置的模式。
func (f *Spawner) Spawn(cmd lsp.Command) (lsp.Process, error) {
	f.mu.Lock()
	if f.fail != nil {
		err := f.fail
		f.mu.Unlock()
		return nil, err
	}
	cfg := f.cfg
	if m := lsp.Getenv(cmd.Env, EnvMode); m != "" {
		cfg.Mode = Mode(m)
	}
	f.nextPid++
	p := &proc{done: make(chan struct{})}
	p.inR, p.inW = io.Pipe()
	p.outR, p.outW = io.Pipe()
	s := &Server{Cmd: cmd, cfg: cfg, pid: f.nextPid, quit: make(chan struct{}), slow: maps.Clone(cfg.Slow), fail: maps.Clone(cfg.Fail)}
	s.exitFn = func(code int) { p.exit(s, code) }
	p.srv = s
	f.servers = append(f.servers, s)
	f.mu.Unlock()
	go s.serve(p.inR, p.outW, closeFunc(func() { p.inR.Close(); p.outW.Close() }), cmd.Stderr)
	return p, nil
}

type closeFunc func()

func (f closeFunc) Close() error { f(); return nil }

// ExitError 是进程内假服务器的非零退出码。
type ExitError struct{ Code int }

func (e *ExitError) Error() string { return fmt.Sprintf("exit status %d", e.Code) }

type proc struct {
	srv       *Server
	inR, outR *io.PipeReader
	inW, outW *io.PipeWriter
	done      chan struct{}
	once      sync.Once
	err       error
}

func (p *proc) Stdin() io.WriteCloser { return p.inW }
func (p *proc) Stdout() io.ReadCloser { return p.outR }
func (p *proc) Pid() int              { return p.srv.pid }
func (p *proc) Kill() error           { p.exit(p.srv, -1); return nil }

func (p *proc) Wait() error {
	<-p.done
	return p.err
}

func (p *proc) exit(s *Server, code int) {
	p.once.Do(func() {
		if code > 0 {
			p.err = &ExitError{Code: code}
		} else if code < 0 {
			p.err = errors.New("signal: killed")
		}
		s.mu.Lock()
		s.exited, s.exitCode = true, code
		s.mu.Unlock()
		close(s.quit)
		p.inR.CloseWithError(io.ErrClosedPipe)
		p.inW.Close()
		p.outW.Close()
		p.outR.Close()
		close(p.done)
	})
}

// Env 建一个只有假可执行文件的环境：names 是要能被 lsp.LookPath 找到的命令（空文件，有执行权限），
// 放在 tb.TempDir() 里；HOME 也指到临时目录。给 lsp.Options.Env 用，测试就不会跑用户的登录 shell。
func Env(tb testing.TB, names ...string) func(context.Context) ([]string, error) {
	tb.Helper()
	dir := tb.TempDir()
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
			tb.Fatal(err)
		}
	}
	env := []string{"PATH=" + dir, "HOME=" + tb.TempDir()}
	return func(context.Context) ([]string, error) { return slices.Clone(env), nil }
}

// Spec 是给假服务器用的 Spec：管 .go 文件（languageId "go"），命令就是 name，Settings 里有一节 "fake"，
// 命令白名单只有 CmdApplyEdit。
func Spec(name string, folders bool) lsp.Spec {
	return lsp.Spec{
		Name:         name,
		Langs:        []string{"Go"},
		Cmd:          []string{name},
		LangIDs:      map[string]string{".go": "go"},
		Folders:      folders,
		Settings:     map[string]any{"fake": map[string]any{"answer": 42, "nested": "yes"}},
		EditCommands: []string{CmdApplyEdit},
	}
}

// ---- 真进程 ----

// Main 在环境变量 GROVE_FAKE_LSP=1 时把这个进程当假服务器跑（stdin/stdout），跑完退出；否则直接返回。
// 在测试的 TestMain 开头调。
func Main() {
	if os.Getenv(EnvFake) != "1" {
		return
	}
	cfg := Config{Mode: Mode(os.Getenv(EnvMode)), UTF8: os.Getenv(EnvUTF8) == "1"}
	if cfg.Mode == "" {
		cfg.Mode = OK
	}
	if d, err := time.ParseDuration(os.Getenv(EnvDelay)); err == nil {
		cfg.Delay = d
	}
	s := &Server{cfg: cfg, pid: os.Getpid(), quit: make(chan struct{})}
	var logf *os.File
	if p := os.Getenv(EnvLog); p != "" {
		if f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
			logf = f
			s.log = f
		}
	}
	if os.Getenv(EnvChild) == "1" {
		child := exec.Command("/bin/sleep", "300") // 继承进程组：杀进程组时一起死
		if child.Start() == nil && logf != nil {
			fmt.Fprintf(logf, "child %d\n", child.Process.Pid)
		}
	}
	var once sync.Once
	s.exitFn = func(code int) {
		once.Do(func() {
			if logf != nil {
				fmt.Fprintf(logf, "exit %d\n", code)
				logf.Close()
			}
			os.Exit(code)
		})
	}
	if cfg.Mode == Crash {
		fmt.Fprintln(os.Stderr, "fake-lsp: will crash after initialized")
	}
	s.serve(os.Stdin, os.Stdout, closeFunc(func() { os.Stdin.Close() }), os.Stderr)
	s.exitFn(1) // stdin EOF 而没收到 exit
}

// ExecSpec 是起测试二进制自己当假服务器的 Spec（测试的 TestMain 要先调 Main）。日志写到 logPath（可以为 ""）。
func ExecSpec(name string, folders bool, mode Mode, logPath string, extraEnv ...string) lsp.Spec {
	exe, _ := os.Executable()
	sp := Spec(name, folders)
	sp.Cmd = []string{exe}
	sp.Env = append([]string{EnvFake + "=1", EnvMode + "=" + string(mode), EnvLog + "=" + logPath}, extraEnv...)
	return sp
}

// ReadLog 读真进程假服务器的日志：一行一条（方法名，或 "child <pid>"、"exit <code>"）。
func ReadLog(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		out = append(out, sc.Text())
	}
	return out
}
