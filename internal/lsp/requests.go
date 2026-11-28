package lsp

import (
	"context"
	"encoding/json"
	"slices"
)

// 第 2 期的请求：补全、resolve、签名帮助、文档符号、工作区符号、引用。约定同 Definition / Hover：
//   - 带 ctx：ctx 已经取消时什么都不发，直接返回 ctx.Err()；等回复时取消会给服务器发 $/cancelRequest。
//   - 先把 d 的文本同步给服务器（d.Holder 成为发送者，有排着的改动立刻发），请求排在它后面。
//   - 没就绪返回 ErrNotReady，服务器没声明这项能力返回 ErrUnsupported，d 没登记返回 ErrNotOpen。
//   - 结果带请求时的 Holder 和 Version；范围已经按请求那份文本换成字节偏移（工作区符号、引用指向别的文件，
//     给 LSP 行列和 Encoding）。
// 都会阻塞到回复来或 ctx 取消，不要在主线程上调；Features 不阻塞，可以在主线程上每次按键都问。

// Features 是服务器声明的能力里调用方每次按键都要看的部分。
type Features struct {
	Ready                         bool     // 进程在跑、initialize 完了；为 false 时下面都是零值
	Encoding                      Encoding // 协商好的位置编码
	SyncKind                      int      // textDocumentSync.change：0 不同步、1 全量、2 增量
	Completion, CompletionResolve bool
	SignatureHelp                 bool
	DocumentSymbols               bool
	WorkspaceSymbols              bool
	References                    bool
	Definition, Hover             bool
	// 触发字符。切片和服务器的能力共用，不要改。
	CompletionTriggers                     []string
	SignatureTriggers, SignatureRetriggers []string
	// 第 3 期
	Rename, PrepareRename          bool
	CodeActions, CodeActionResolve bool
	Formatting                     bool
	// Commands 是服务器声明的 workspace/executeCommand 命令（和服务器的能力共用，不要改）；
	// 真正会发出去的只有 Spec.EditCommands 里的。
	Commands []string
}

func featuresOf(c ServerCapabilities, enc Encoding) *Features {
	f := &Features{
		Ready: true, Encoding: enc, SyncKind: c.Sync.Kind,
		Completion: c.CompletionProvider, CompletionResolve: c.CompletionProvider && c.CompletionResolve,
		SignatureHelp: c.SignatureHelpProvider, DocumentSymbols: c.DocumentSymbolProvider,
		WorkspaceSymbols: c.WorkspaceSymbolProvider, References: c.ReferencesProvider,
		Definition: c.DefinitionProvider, Hover: c.HoverProvider,
		CompletionTriggers: c.TriggerCharacters,
		SignatureTriggers:  c.SignatureTriggers, SignatureRetriggers: c.SignatureRetriggers,
		Rename: c.RenameProvider, PrepareRename: c.RenameProvider && c.PrepareRename,
		CodeActions: c.CodeActionProvider, CodeActionResolve: c.CodeActionProvider && c.CodeActionResolve,
		Formatting: c.FormattingProvider,
	}
	if c.ExecuteCommandProvider {
		f.Commands = c.ExecuteCommands
	}
	return f
}

// Features 是现在的能力：不拿锁、不阻塞（原子读一个指针），任何 goroutine 都能调。没就绪时是零值。
func (s *Server) Features() Features {
	if f := s.feats.Load(); f != nil {
		return *f
	}
	return Features{}
}

// begin 是请求的公共开头：查就绪和能力，在锁外按协商的编码算参数（mk 拿到 d 的 URI 和编码），再在锁里同步 d
// （d 为 nil 时同步所有文档）并把请求排进连接。
func (s *Server) begin(ctx context.Context, d *Doc, method string, need func(ServerCapabilities) bool, mk func(DocumentURI, Encoding) any) (*call, *session, Encoding, error) {
	k, ss, enc, _, err := s.beginAt(ctx, d, method, need, mk)
	return k, ss, enc, err
}

// beginAt 同 begin，另外返回请求排进连接时的 s.wire（回复里不带版本的编辑按它找回当时发出去的文本）。
// need 在锁里调。
func (s *Server) beginAt(ctx context.Context, d *Doc, method string, need func(ServerCapabilities) bool, mk func(DocumentURI, Encoding) any) (*call, *session, Encoding, int32, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, "", 0, err // 已经被新请求顶掉了：不发
	}
	s.mu.Lock()
	ss := s.sess
	if ss == nil || !ss.ready {
		s.mu.Unlock()
		return nil, nil, "", 0, ErrNotReady
	}
	enc, ok := ss.enc, need(ss.caps)
	s.mu.Unlock()
	if !ok {
		return nil, nil, "", 0, ErrUnsupported
	}
	var uri DocumentURI
	if d != nil {
		uri = FileURI(d.Path)
	}
	params := mk(uri, enc) // 长行的换算不占锁
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sess != ss {
		return nil, nil, "", 0, ErrNotReady
	}
	if d != nil {
		ds := s.docs[uri]
		if ds == nil || ds.holders[d.Holder] == nil {
			return nil, nil, "", 0, ErrNotOpen
		}
		h := ds.holders[d.Holder]
		h.version, h.text = d.Version, d.Text
		ds.want = d.Holder
		s.syncDocLocked(ss, ds)
	} else {
		s.syncAllLocked()
	}
	return ss.conn.start(method, params), ss, enc, s.wire, nil
}

// posParams 是只要位置的请求的参数。
func posParams(d Doc, off int) func(DocumentURI, Encoding) any {
	return func(uri DocumentURI, enc Encoding) any {
		return TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: uri}, Position: ToPos(d.Text, off, enc)}
	}
}

// ---- 补全 ----

// CompletionTrigger 说明补全是怎么触发的。
type CompletionTrigger struct {
	// Character 是触发补全的字符（服务器的触发字符之一）；手动触发或接着打字时为 ""。
	Character string
	// Incomplete 是上次的结果 Incomplete，用户接着打字后重新问。
	Incomplete bool
}

type completionParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
	Position     Position               `json:"position"`
	Context      completionContext      `json:"context"`
}

type completionContext struct {
	TriggerKind      int    `json:"triggerKind"` // 1 手动、2 触发字符、3 接着打字（上次不全）
	TriggerCharacter string `json:"triggerCharacter,omitempty"`
}

// Completion 问 d 里字节 off 处的补全。见文件开头的约定。
func (s *Server) Completion(ctx context.Context, d Doc, off int, tr CompletionTrigger) (Completion, error) {
	var triggers []string
	k, ss, enc, err := s.begin(ctx, &d, MethodCompletion, func(c ServerCapabilities) bool {
		triggers = c.TriggerCharacters
		return c.CompletionProvider
	}, func(uri DocumentURI, enc Encoding) any {
		p := completionParams{TextDocument: TextDocumentIdentifier{URI: uri}, Position: ToPos(d.Text, off, enc)}
		switch {
		case tr.Character != "" && slices.Contains(triggers, tr.Character):
			p.Context = completionContext{TriggerKind: 2, TriggerCharacter: tr.Character}
		case tr.Incomplete:
			p.Context = completionContext{TriggerKind: 3}
		default:
			p.Context = completionContext{TriggerKind: 1}
		}
		return p
	})
	if err != nil {
		return Completion{}, err
	}
	var raw json.RawMessage
	if err := k.wait(ctx, &raw); err != nil {
		return Completion{}, err
	}
	inc, items, err := decodeCompletion(raw, d.Text, enc)
	if err != nil {
		return Completion{}, err
	}
	for i := range items {
		items[i].ss = ss
	}
	return Completion{Holder: d.Holder, Version: d.Version, Encoding: enc, Incomplete: inc, Items: items}, nil
}

// Resolve 用 completionItem/resolve 补全 it 的文档、detail（tsserver 的自动 import 也只在这里给）。
// it 要是这个 Server 现在这个进程的 Completion 给的：进程换过了返回 ErrNotReady。回复里的范围按 it 当时那份文本换算。
// 回复里没有的字段保留 it 原来的。
func (s *Server) Resolve(ctx context.Context, it CompletionItem) (CompletionItem, error) {
	if err := ctx.Err(); err != nil {
		return it, err
	}
	s.mu.Lock()
	ss := s.sess
	if ss == nil || !ss.ready || ss != it.ss || it.raw == nil {
		s.mu.Unlock()
		return it, ErrNotReady
	}
	if !ss.caps.CompletionProvider || !ss.caps.CompletionResolve {
		s.mu.Unlock()
		return it, ErrUnsupported
	}
	k := ss.conn.start(MethodCompletionResolve, it.raw)
	s.mu.Unlock()
	var raw json.RawMessage
	if err := k.wait(ctx, &raw); err != nil {
		return it, err
	}
	return mergeResolved(it, raw)
}

// ---- 签名帮助 ----

// SignatureTrigger 说明签名帮助是怎么触发的。
type SignatureTrigger struct {
	// Character 是触发的字符（服务器的触发或重新触发字符之一）；手动触发、光标移动或改动后为 ""。
	Character string
	// Retrigger 是签名帮助已经在显示。
	Retrigger bool
}

type signatureHelpParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
	Position     Position               `json:"position"`
	Context      signatureHelpContext   `json:"context"`
}

type signatureHelpContext struct {
	TriggerKind      int    `json:"triggerKind"` // 1 手动、2 触发字符、3 光标移动或改动
	TriggerCharacter string `json:"triggerCharacter,omitempty"`
	IsRetrigger      bool   `json:"isRetrigger"`
}

// SignatureHelp 问 d 里字节 off 处的签名帮助。见文件开头的约定。
func (s *Server) SignatureHelp(ctx context.Context, d Doc, off int, tr SignatureTrigger) (SignatureHelp, error) {
	k, _, enc, err := s.begin(ctx, &d, MethodSignatureHelp, func(c ServerCapabilities) bool { return c.SignatureHelpProvider },
		func(uri DocumentURI, enc Encoding) any {
			p := signatureHelpParams{TextDocument: TextDocumentIdentifier{URI: uri}, Position: ToPos(d.Text, off, enc)}
			p.Context = signatureHelpContext{TriggerKind: 1, IsRetrigger: tr.Retrigger}
			switch {
			case tr.Character != "":
				p.Context.TriggerKind, p.Context.TriggerCharacter = 2, tr.Character
			case tr.Retrigger:
				p.Context.TriggerKind = 3
			}
			return p
		})
	if err != nil {
		return SignatureHelp{}, err
	}
	var raw json.RawMessage
	if err := k.wait(ctx, &raw); err != nil {
		return SignatureHelp{}, err
	}
	sigs, active, err := decodeSignatureHelp(raw, enc)
	if err != nil {
		return SignatureHelp{}, err
	}
	h := SignatureHelp{Holder: d.Holder, Version: d.Version, Signatures: sigs, Active: active, ActiveParam: -1}
	if len(sigs) > 0 {
		h.ActiveParam = sigs[active].ActiveParam
	}
	return h, nil
}

// ---- 符号 ----

type documentSymbolParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}

// DocumentSymbols 问 d 的符号（大纲）。见文件开头的约定。
func (s *Server) DocumentSymbols(ctx context.Context, d Doc) (DocumentSymbols, error) {
	var uri DocumentURI
	k, _, enc, err := s.begin(ctx, &d, MethodDocumentSymbol, func(c ServerCapabilities) bool { return c.DocumentSymbolProvider },
		func(u DocumentURI, _ Encoding) any {
			uri = u
			return documentSymbolParams{TextDocument: TextDocumentIdentifier{URI: u}}
		})
	if err != nil {
		return DocumentSymbols{}, err
	}
	var raw json.RawMessage
	if err := k.wait(ctx, &raw); err != nil {
		return DocumentSymbols{}, err
	}
	syms, err := decodeDocumentSymbols(raw, uri, d.Text, enc)
	if err != nil {
		return DocumentSymbols{}, err
	}
	return DocumentSymbols{Holder: d.Holder, Version: d.Version, Symbols: syms}, nil
}

type workspaceSymbolParams struct {
	Query string `json:"query"`
}

// WorkspaceSymbols 按 query 搜工作区符号（不做 workspaceSymbol/resolve），最多 1000 个。会先把所有登记文档的
// 改动同步给服务器。见文件开头的约定（没有 ErrNotOpen）。
func (s *Server) WorkspaceSymbols(ctx context.Context, query string) (WorkspaceSymbols, error) {
	k, _, enc, err := s.begin(ctx, nil, MethodWorkspaceSymbol, func(c ServerCapabilities) bool { return c.WorkspaceSymbolProvider },
		func(DocumentURI, Encoding) any { return workspaceSymbolParams{Query: query} })
	if err != nil {
		return WorkspaceSymbols{}, err
	}
	var raw json.RawMessage
	if err := k.wait(ctx, &raw); err != nil {
		return WorkspaceSymbols{}, err
	}
	syms, err := decodeWorkspaceSymbols(raw)
	if err != nil {
		return WorkspaceSymbols{}, err
	}
	return WorkspaceSymbols{Encoding: enc, Symbols: syms}, nil
}

// ---- 引用 ----

// References 是查找引用的结果。
type References struct {
	Holder    any
	Version   uint64
	Encoding  Encoding // Locations 的 Character 的数法：用目标文件的文本 ToOff 换算
	Locations []Location
}

type referenceParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
	Position     Position               `json:"position"`
	Context      struct {
		IncludeDeclaration bool `json:"includeDeclaration"`
	} `json:"context"`
}

// References 问 d 里字节 off 处的符号的引用；includeDecl 为 true 时也包括声明本身。见文件开头的约定。
func (s *Server) References(ctx context.Context, d Doc, off int, includeDecl bool) (References, error) {
	k, _, enc, err := s.begin(ctx, &d, MethodReferences, func(c ServerCapabilities) bool { return c.ReferencesProvider },
		func(uri DocumentURI, enc Encoding) any {
			p := referenceParams{TextDocument: TextDocumentIdentifier{URI: uri}, Position: ToPos(d.Text, off, enc)}
			p.Context.IncludeDeclaration = includeDecl
			return p
		})
	if err != nil {
		return References{}, err
	}
	var locs Locations
	if err := k.wait(ctx, &locs); err != nil {
		return References{}, err
	}
	return References{Holder: d.Holder, Version: d.Version, Encoding: enc, Locations: locs}, nil
}
