package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// 写操作：改名、代码操作、格式化、执行命令，以及服务器发来的 workspace/applyEdit 的闸门。
//
// 这个包只问、只解析，从不改文件或文本。结果里的编辑都对着请求时（或编辑带的版本）那份文本：
// 打开着的文档是字节偏移，带 Holder、Version，app 要在持有者当前版本还是它时才能用（否则丢掉重新问）。
//
// workspace/applyEdit 的规矩：只有 ExecuteCommand 发出白名单里的命令之后 EditTokenTTL 之内、同一个服务器进程
// 发来的第一个 applyEdit 会交给 Sub.ApplyEdit（只给执行命令的窗口），其余的（没有令牌、过期、用过了、
// 进程换了、窗口没登记回调）都立刻回 applied=false。

// 代码操作的种类（CodeActionKind）。
const (
	KindQuickFix              = "quickfix"
	KindRefactor              = "refactor"
	KindRefactorExtract       = "refactor.extract"
	KindRefactorInline        = "refactor.inline"
	KindRefactorRewrite       = "refactor.rewrite"
	KindSource                = "source"
	KindSourceOrganizeImports = "source.organizeImports"
	KindSourceFixAll          = "source.fixAll"
)

// 时长。
const (
	// EditTokenTTL 是 ExecuteCommand 开的令牌的有效期（按 Options.Clock）。
	EditTokenTTL = 10 * time.Second
	// ApplyEditTimeout 是交给 app 的 applyEdit 等回复的上限（按 Options.Clock）；到了回 applied=false。
	ApplyEditTimeout = 2 * time.Minute
)

// ErrCommandNotAllowed 是命令不在 Spec.EditCommands 里：什么都没发。
var ErrCommandNotAllowed = errors.New("lsp: 命令不在白名单里，不执行")

// ---- 改名 ----

// PrepareRename 是 textDocument/prepareRename 的结果。
type PrepareRename struct {
	Holder  any
	Version uint64
	// OK 为 false 是这里不能改名（服务器回了 null）。
	OK bool
	// Default 是服务器回了 {defaultBehavior: true}：范围是本端按标识符字符（字母、数字、_、$）找的 off 处的词。
	Default bool
	// Start、End 是要改的名字在请求那份文本里的字节偏移；Placeholder 是输入框里的初始值（服务器没给时是那段文本）。
	Start, End  int
	Placeholder string
}

type renameParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
	Position     Position               `json:"position"`
	NewName      string                 `json:"newName"`
}

// PrepareRename 问 d 里字节 off 处能不能改名、改哪一段。服务器不支持 prepareRename 时是 ErrUnsupported
// （app 可以直接 Rename）。见 requests.go 开头的约定。
func (s *Server) PrepareRename(ctx context.Context, d Doc, off int) (PrepareRename, error) {
	var raw json.RawMessage
	_, enc, _, err := s.callRaw(ctx, &d, MethodPrepareRename,
		func(c ServerCapabilities) bool { return c.RenameProvider && c.PrepareRename }, posParams(d, off), &raw)
	if err != nil {
		return PrepareRename{}, err
	}
	return decodePrepareRename(raw, d, off, enc)
}

// decodePrepareRename 解 Range | {range, placeholder} | {defaultBehavior} | null。
func decodePrepareRename(raw json.RawMessage, d Doc, off int, enc Encoding) (PrepareRename, error) {
	pr := PrepareRename{Holder: d.Holder, Version: d.Version}
	if isNull(raw) {
		return pr, nil
	}
	var w struct {
		Start           *Position `json:"start"`
		End             *Position `json:"end"`
		Range           *Range    `json:"range"`
		Placeholder     *string   `json:"placeholder"`
		DefaultBehavior bool      `json:"defaultBehavior"`
	}
	if err := json.Unmarshal(raw, &w); err != nil {
		return pr, fmt.Errorf("lsp: prepareRename 的回复解不开：%w", err)
	}
	var r Range
	switch {
	case w.Start != nil && w.End != nil:
		r = Range{Start: *w.Start, End: *w.End}
	case w.Range != nil:
		r = *w.Range
	case w.DefaultBehavior:
		a, z := identAt(d.Text, off)
		if a == z {
			return pr, nil
		}
		pr.OK, pr.Default, pr.Start, pr.End, pr.Placeholder = true, true, a, z, d.Text.Slice(a, z)
		return pr, nil
	default:
		return pr, fmt.Errorf("lsp: prepareRename 的回复不认识：%s", raw)
	}
	a, z := ToOff(d.Text, r.Start, enc), ToOff(d.Text, r.End, enc)
	if z < a {
		return pr, fmt.Errorf("lsp: prepareRename 的范围开头在结尾后面：%v", r)
	}
	pr.OK, pr.Start, pr.End = true, a, z
	if w.Placeholder != nil {
		pr.Placeholder = *w.Placeholder
	} else {
		pr.Placeholder = d.Text.Slice(a, z)
	}
	return pr, nil
}

func identRune(r rune) bool {
	return r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// identAt 是 off 处（或紧挨在 off 前面）的标识符的字节范围；没有时 a == z。只看 off 所在的那一行。
func identAt(t Text, off int) (a, z int) {
	off = min(max(off, 0), t.Len())
	line := t.LineOf(off)
	ls, le := t.LineStart(line), t.LineEnd(line)
	s := t.Slice(ls, le)
	i := min(off-ls, len(s))
	a, z = i, i
	for a > 0 {
		r, w := utf8.DecodeLastRuneInString(s[:a])
		if !identRune(r) {
			break
		}
		a -= w
	}
	for z < len(s) {
		r, w := utf8.DecodeRuneInString(s[z:])
		if !identRune(r) {
			break
		}
		z += w
	}
	return ls + a, ls + z
}

// Rename 把 d 里字节 off 处的符号改名为 newName，返回服务器给的编辑（没打开的文件只给行列，见 FileEdit）。
// 服务器回 null 时是空编辑（WorkspaceEdit.Empty）。编辑对着的打开文档的版本找不回来是 ErrEditVersion。
// 见 requests.go 开头的约定。
func (s *Server) Rename(ctx context.Context, d Doc, off int, newName string) (WorkspaceEdit, error) {
	var raw json.RawMessage
	ss, _, at, err := s.callRaw(ctx, &d, MethodRename, func(c ServerCapabilities) bool { return c.RenameProvider },
		func(uri DocumentURI, enc Encoding) any {
			return renameParams{TextDocument: TextDocumentIdentifier{URI: uri}, Position: ToPos(d.Text, off, enc), NewName: newName}
		}, &raw)
	if err != nil {
		return WorkspaceEdit{}, err
	}
	pe, err := parseWorkspaceEdit(raw)
	if err != nil {
		return WorkspaceEdit{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sess != ss {
		return WorkspaceEdit{}, ErrNotReady
	}
	return s.toWorkspaceEditLocked(ss, pe, at)
}

// ---- 代码操作 ----

// CodeActionOptions 是 CodeActions 的选项。
type CodeActionOptions struct {
	// Only 只要这些种类（及其子种类，如 "refactor" 包括 "refactor.extract"）；空是都要。
	Only []string
	// Automatic 是自动触发（光标停下、保存前）；false 是用户手动要的（菜单、快捷键）。
	Automatic bool
}

// CodeActions 是 textDocument/codeAction 的结果。
type CodeActions struct {
	Holder  any
	Version uint64
	Actions []CodeAction
}

// CodeAction 是一个代码操作（服务器回的 CodeAction 或光秃秃的 Command）。
type CodeAction struct {
	Title     string
	Kind      string // 可能为 ""
	Preferred bool
	// Disabled 不为空时这个操作现在不能用，是给用户看的原因（列表里灰着显示）。
	Disabled string
	// HasEdit 是带了编辑：EditErr 为 nil 时 Edit 是解好的；不为 nil 时编辑不能用（解不开、对着的版本找不回来）。
	HasEdit bool
	Edit    WorkspaceEdit
	EditErr error
	// NeedsResolve 是没带编辑、带了 data、服务器支持 codeAction/resolve：选中后先 ResolveCodeAction 拿编辑
	// （resolve 之后可能还带着命令）。
	NeedsResolve bool
	// Command 是要执行的命令名（没有时 ""）；IsCommand 是服务器回的是光秃秃的 Command 而不是 CodeAction。
	// Allowed 是 Command 在 Spec.EditCommands 里：只有这时 ExecuteCommand 才会发。有编辑又有命令时先应用编辑再执行。
	Command   string
	IsCommand bool
	Allowed   bool

	raw   json.RawMessage // 原样（resolve 时发回去）
	data  bool            // 带了 data（服务器留给 resolve 用的）
	cmd   commandWire
	ss    *session
	owner any
}

type commandWire struct {
	Title     string          `json:"title"`
	Command   string          `json:"command"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

type codeActionWire struct {
	Title       string                   `json:"title"`
	Kind        string                   `json:"kind"`
	IsPreferred bool                     `json:"isPreferred"`
	Disabled    *struct{ Reason string } `json:"disabled"`
	Edit        json.RawMessage          `json:"edit"`
	Command     json.RawMessage          `json:"command"`
	Data        json.RawMessage          `json:"data"`
}

type codeActionParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
	Range        Range                  `json:"range"`
	Context      codeActionContext      `json:"context"`
}

type codeActionContext struct {
	Diagnostics []json.RawMessage `json:"diagnostics"`
	Only        []string          `json:"only,omitempty"`
	TriggerKind int               `json:"triggerKind"` // 1 手动、2 自动
}

// rawDiag 是服务器报的一条诊断：范围（解好的）加原样。
type rawDiag struct {
	r   Range
	raw json.RawMessage
}

// CodeActions 问 d 里字节 [from, to] 的代码操作。context.diagnostics 是这个服务器最近给这份文档报的、和范围
// （按行列）相交的诊断，原样发回去。见 requests.go 开头的约定。
func (s *Server) CodeActions(ctx context.Context, d Doc, from, to int, o CodeActionOptions) (CodeActions, error) {
	if to < from {
		from, to = to, from
	}
	var diags []rawDiag
	var allowed []string
	var raws []json.RawMessage
	ss, _, at, err := s.callRaw(ctx, &d, MethodCodeAction, func(c ServerCapabilities) bool {
		// 在锁里：拿这份文档现在的诊断（切片整个换、不原地改，拿走引用就行）
		if ds := s.docs[FileURI(d.Path)]; ds != nil {
			diags = ds.diags
		}
		allowed = s.spec.EditCommands
		return c.CodeActionProvider
	}, func(uri DocumentURI, enc Encoding) any {
		r := Range{Start: ToPos(d.Text, from, enc), End: ToPos(d.Text, to, enc)}
		p := codeActionParams{TextDocument: TextDocumentIdentifier{URI: uri}, Range: r}
		p.Context.Diagnostics = []json.RawMessage{}
		for _, dg := range diags {
			if !posLess(r.End, dg.r.Start) && !posLess(dg.r.End, r.Start) {
				p.Context.Diagnostics = append(p.Context.Diagnostics, dg.raw)
			}
		}
		p.Context.Only = o.Only
		p.Context.TriggerKind = 1
		if o.Automatic {
			p.Context.TriggerKind = 2
		}
		return p
	}, &raws)
	if err != nil {
		return CodeActions{}, err
	}
	type pending struct {
		a  CodeAction
		pe *parsedEdit
	}
	ps := make([]pending, 0, len(raws))
	for _, raw := range raws {
		a, pe, err := decodeCodeAction(raw, allowed)
		if err != nil {
			return CodeActions{}, err
		}
		a.ss, a.owner = ss, d.Owner
		ps = append(ps, pending{a, pe})
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sess != ss {
		return CodeActions{}, ErrNotReady
	}
	out := CodeActions{Holder: d.Holder, Version: d.Version, Actions: make([]CodeAction, len(ps))}
	for i, p := range ps {
		a := p.a
		if p.pe != nil {
			a.Edit, a.EditErr = s.toWorkspaceEditLocked(ss, p.pe, at)
		}
		a.NeedsResolve = !a.HasEdit && !a.IsCommand && a.data && a.Disabled == "" && ss.caps.CodeActionResolve
		out.Actions[i] = a
	}
	return out, nil
}

// decodeCodeAction 解一项 (Command | CodeAction)。带编辑时 pe 是解好的（解不开时 a.EditErr 不为 nil、pe 为 nil）。
func decodeCodeAction(raw json.RawMessage, allowed []string) (a CodeAction, pe *parsedEdit, err error) {
	var w codeActionWire
	if err := json.Unmarshal(raw, &w); err != nil {
		return a, nil, fmt.Errorf("lsp: 代码操作解不开：%w", err)
	}
	a.raw = raw
	if c := bytes.TrimSpace(w.Command); len(c) > 0 && c[0] == '"' {
		// 光秃秃的 Command：{title, command: string, arguments}
		if err := json.Unmarshal(raw, &a.cmd); err != nil {
			return a, nil, fmt.Errorf("lsp: 命令解不开：%w", err)
		}
		a.Title, a.Command, a.IsCommand = a.cmd.Title, a.cmd.Command, true
		a.Allowed = slices.Contains(allowed, a.Command)
		return a, nil, nil
	}
	a.Title, a.Kind, a.Preferred, a.data = w.Title, w.Kind, w.IsPreferred, !isNull(w.Data)
	if w.Disabled != nil {
		a.Disabled = w.Disabled.Reason
		if a.Disabled == "" {
			a.Disabled = "不可用"
		}
	}
	if !isNull(w.Command) {
		if err := json.Unmarshal(w.Command, &a.cmd); err != nil {
			return a, nil, fmt.Errorf("lsp: 代码操作的命令解不开：%w", err)
		}
		a.Command = a.cmd.Command
		a.Allowed = a.Command != "" && slices.Contains(allowed, a.Command)
	}
	if !isNull(w.Edit) {
		a.HasEdit = true
		if pe, err = parseWorkspaceEdit(w.Edit); err != nil {
			a.EditErr = err
			return a, nil, nil
		}
	}
	return a, pe, nil
}

// ResolveCodeAction 用 codeAction/resolve 补上 a 的编辑（a.NeedsResolve 时用）。a 要是这个 Server 现在这个进程的
// CodeActions 给的：进程换过了是 ErrNotReady。不支持 resolve 是 ErrUnsupported。回复里没有的字段保留 a 原来的。
func (s *Server) ResolveCodeAction(ctx context.Context, a CodeAction) (CodeAction, error) {
	if err := ctx.Err(); err != nil {
		return a, err
	}
	s.mu.Lock()
	ss := s.sess
	if ss == nil || !ss.ready || ss != a.ss || a.raw == nil || a.IsCommand {
		s.mu.Unlock()
		return a, ErrNotReady
	}
	if !ss.caps.CodeActionProvider || !ss.caps.CodeActionResolve {
		s.mu.Unlock()
		return a, ErrUnsupported
	}
	s.syncAllLocked() // 防抖里还没发的改动先发：服务器按它手里的文本算编辑
	at := s.wire
	k := s.requestLocked(ss, MethodCodeActionResolve, a.raw)
	allowed := s.spec.EditCommands
	s.mu.Unlock()
	defer s.reqDone(ss)
	var raw json.RawMessage
	if err := k.wait(ctx, &raw); err != nil {
		return a, err
	}
	if isNull(raw) {
		return a, nil
	}
	r, pe, err := decodeCodeAction(raw, allowed)
	if err != nil {
		return a, err
	}
	out := a
	out.raw, out.NeedsResolve = raw, false
	if r.Title != "" {
		out.Title = r.Title
	}
	if r.Kind != "" {
		out.Kind = r.Kind
	}
	out.Preferred = out.Preferred || r.Preferred
	if r.Disabled != "" {
		out.Disabled = r.Disabled
	}
	if r.Command != "" {
		out.cmd, out.Command, out.Allowed = r.cmd, r.Command, r.Allowed
	}
	if r.HasEdit {
		out.HasEdit, out.EditErr = true, r.EditErr
		if pe != nil {
			s.mu.Lock()
			if s.sess != ss {
				s.mu.Unlock()
				return a, ErrNotReady
			}
			out.Edit, out.EditErr = s.toWorkspaceEditLocked(ss, pe, at)
			s.mu.Unlock()
		}
	}
	return out, nil
}

// ---- 格式化 ----

// FormatOptions 是 textDocument/formatting 的 FormattingOptions。
type FormatOptions struct {
	TabSize                int
	InsertSpaces           bool
	TrimTrailingWhitespace bool
	InsertFinalNewline     bool
	TrimFinalNewlines      bool
}

// Formatting 是格式化的结果：Edits 是请求那份文本（Holder 的 Version）里的字节偏移，排好序、互不重叠。
type Formatting struct {
	Holder  any
	Version uint64
	Edits   []Edit
}

type formattingParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
	Options      formattingOptionsWire  `json:"options"`
}

type formattingOptionsWire struct {
	TabSize                int  `json:"tabSize"`
	InsertSpaces           bool `json:"insertSpaces"`
	TrimTrailingWhitespace bool `json:"trimTrailingWhitespace,omitempty"`
	InsertFinalNewline     bool `json:"insertFinalNewline,omitempty"`
	TrimFinalNewlines      bool `json:"trimFinalNewlines,omitempty"`
}

// formats 说明服务器能不能格式化缓冲区里的文字：不收改动（同步方式 0）的按旧的文字算，它给的改动用到缓冲区上就错位了。
func (c ServerCapabilities) formats() bool { return c.FormattingProvider && c.Sync.Kind > 0 }

// Formatting 格式化 d（整份）。服务器回 null 或空数组是不用改。见 requests.go 开头的约定。
func (s *Server) Formatting(ctx context.Context, d Doc, o FormatOptions) (Formatting, error) {
	if o.TabSize <= 0 {
		o.TabSize = 4
	}
	var raws []json.RawMessage
	_, enc, _, err := s.callRaw(ctx, &d, MethodFormatting, ServerCapabilities.formats,
		func(uri DocumentURI, _ Encoding) any {
			return formattingParams{TextDocument: TextDocumentIdentifier{URI: uri}, Options: formattingOptionsWire(o)}
		}, &raws)
	if err != nil {
		return Formatting{}, err
	}
	tes, err := parseTextEdits(raws)
	if err != nil {
		return Formatting{}, fmt.Errorf("lsp: 格式化的改动：%w", err)
	}
	edits, err := editsOn(d.Text, tes, enc)
	if err != nil {
		return Formatting{}, err
	}
	return Formatting{Holder: d.Holder, Version: d.Version, Edits: edits}, nil
}

// ---- 执行命令和 applyEdit 的闸门 ----

// editToken 是 ExecuteCommand 开的一次性令牌。
type editToken struct {
	expires time.Time
	owner   any
	command string
	title   string
	at      int32 // 发 executeCommand 时的 s.wire：applyEdit 里不带版本的编辑按服务器那时手里的文本解析
}

type executeCommandParams struct {
	Command   string          `json:"command"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

// ExecuteCommand 用 workspace/executeCommand 执行代码操作 a 的命令，等服务器回复。只发 Spec.EditCommands 里的命令：
// 别的是 ErrCommandNotAllowed，a 没有命令也是错误，都什么都不发。a 要是这个 Server 现在这个进程给的（否则
// ErrNotReady）；服务器没声明 executeCommandProvider、或声明的命令里没有它是 ErrUnsupported。
//
// 发之前开一个 EditTokenTTL 的令牌（换掉之前的）：这期间这个进程发来的第一个 workspace/applyEdit 交给
// a 来自的窗口的 Sub.ApplyEdit。ctx 取消时令牌一起作废。
func (s *Server) ExecuteCommand(ctx context.Context, a CodeAction) error {
	if a.Command == "" {
		return fmt.Errorf("lsp: 代码操作 %q 没有命令", a.Title)
	}
	if !slices.Contains(s.spec.EditCommands, a.Command) {
		return fmt.Errorf("%w：%s", ErrCommandNotAllowed, a.Command)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	ss := s.sess
	if ss == nil || !ss.ready || ss != a.ss {
		s.mu.Unlock()
		return ErrNotReady
	}
	if !ss.caps.ExecuteCommandProvider || len(ss.caps.ExecuteCommands) > 0 && !slices.Contains(ss.caps.ExecuteCommands, a.Command) {
		s.mu.Unlock()
		return ErrUnsupported
	}
	s.syncAllLocked()
	now := s.m.o.Clock.Now()
	ss.tokens = slices.DeleteFunc(ss.tokens, func(x *editToken) bool { return !now.Before(x.expires) })
	tok := &editToken{expires: now.Add(EditTokenTTL), owner: a.owner, command: a.Command, title: a.Title, at: s.wire}
	ss.tokens = append(ss.tokens, tok)
	k := s.requestLocked(ss, MethodExecuteCommand, executeCommandParams{Command: a.Command, Arguments: a.cmd.Arguments})
	s.mu.Unlock()
	defer s.reqDone(ss)
	var raw json.RawMessage
	err := k.wait(ctx, &raw)
	if ctx.Err() != nil {
		s.removeToken(ss, tok)
	} else {
		// 服务器在回复 executeCommand 之前发出的 applyEdit 已经排进 conn.in；
		// 经派发屏障清理未消费的令牌，既不和在途 applyEdit 竞争，也不让未触发 applyEdit 的令牌残留
		ss.conn.afterDispatch(func() { s.removeToken(ss, tok) })
	}
	return err
}

func (s *Server) removeToken(ss *session, tok *editToken) {
	s.mu.Lock()
	ss.tokens = slices.DeleteFunc(ss.tokens, func(x *editToken) bool { return x == tok })
	s.mu.Unlock()
}

// ApplyEditRequest 是交给 app 的一次 workspace/applyEdit（见 Sub.ApplyEdit）。
type ApplyEditRequest struct {
	Server  string // Spec.Name
	Label   string // 服务器给的说明（撤销栏、预览标题用；可能为 ""）
	Command string // 引出它的命令
	Title   string // 那个代码操作的标题
	Edit    WorkspaceEdit

	once sync.Once
	ch   chan ApplyWorkspaceEditResult
}

// Reply 把 app 的结论回给服务器：applied 为 false 时 reason 是给服务器的原因（空时填“用户取消”）。
// 只有第一次有效（超时、连接断了之后再调什么都不做）；任何 goroutine 都能调，不阻塞。
func (r *ApplyEditRequest) Reply(applied bool, reason string) {
	r.once.Do(func() {
		res := ApplyWorkspaceEditResult{Applied: applied}
		if !applied {
			res.FailureReason = reason
			if reason == "" {
				res.FailureReason = "用户取消"
			}
		}
		r.ch <- res
	})
}

// 拒绝 applyEdit 的原因。
const (
	refuseUnsolicited = "Grove 不接受语言服务器主动改文件"
	refuseNoHandler   = "Grove 现在不能应用这个编辑"
	refuseTimeout     = "等用户确认超时"
)

func refuse(why string) ApplyWorkspaceEditResult {
	return ApplyWorkspaceEditResult{Applied: false, FailureReason: why}
}

// onApplyEdit 处理服务器发来的 workspace/applyEdit（在派发 goroutine 上，不能阻塞）：没有有效令牌时立刻拒绝；
// 有时用掉令牌、解析编辑，交给窗口的 Sub.ApplyEdit，返回等 app 回复的 Deferred。
func (s *Server) onApplyEdit(ss *session, params json.RawMessage) any {
	var p struct {
		Label string          `json:"label"`
		Edit  json.RawMessage `json:"edit"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return refuse("参数解不开：" + err.Error())
	}
	pe, parseErr := parseWorkspaceEdit(p.Edit)
	s.mu.Lock()
	if s.sess != ss || len(ss.tokens) == 0 {
		s.mu.Unlock()
		return refuse(refuseUnsolicited)
	}
	clock := s.m.o.Clock
	now := clock.Now()
	var expiredCmd string
	var valid []*editToken
	for _, x := range ss.tokens {
		if now.Before(x.expires) {
			valid = append(valid, x)
		} else {
			expiredCmd = x.command
		}
	}
	ss.tokens = valid
	if len(ss.tokens) == 0 {
		s.mu.Unlock()
		if expiredCmd != "" {
			s.logf("workspace/applyEdit 来晚了（%s 的令牌已过期），拒绝", expiredCmd)
		}
		return refuse(refuseUnsolicited)
	}
	// 多窗口并发执行命令时，优先挑持有编辑涉及文件的窗口令牌，否则按先进先出取队首
	pick := 0
	if parseErr == nil && len(ss.tokens) > 1 {
		pick = max(0, slices.IndexFunc(ss.tokens, func(x *editToken) bool {
			return slices.ContainsFunc(pe.files, func(f parsedFile) bool { return slices.Contains(s.ownersLocked(f.uri, f.path), x.owner) })
		}))
	}
	tok := ss.tokens[pick]
	ss.tokens = slices.Delete(ss.tokens, pick, pick+1) // 一次性：不管后面成不成
	var we WorkspaceEdit
	err := parseErr
	if err == nil {
		// 不是现在的 s.wire：等用户确认、服务器算编辑时用户可能又打了字，按现在的文本解析就改错地方
		we, err = s.toWorkspaceEditLocked(ss, pe, tok.at)
	}
	s.mu.Unlock()
	if err != nil {
		s.logf("workspace/applyEdit（%s）：%v", tok.command, err)
		return refuse(err.Error())
	}
	var handle func(*ApplyEditRequest)
	for _, sub := range s.m.subsOf([]any{tok.owner}) {
		handle = sub.ApplyEdit
	}
	if handle == nil {
		return refuse(refuseNoHandler)
	}
	req := &ApplyEditRequest{Server: s.spec.Name, Label: p.Label, Command: tok.command, Title: tok.title, Edit: we,
		ch: make(chan ApplyWorkspaceEditResult, 1)}
	timer := clock.AfterFunc(ApplyEditTimeout, func() { req.Reply(false, refuseTimeout) })
	s.mu.Lock()
	s.emitLocked(func() { handle(req) })
	s.mu.Unlock()
	return Deferred(func(done <-chan struct{}) (any, error) {
		defer timer.Stop()
		select {
		case res := <-req.ch:
			return res, nil
		case <-done:
			req.Reply(false, "连接已关闭")
			return nil, ErrClosed
		}
	})
}
