package lsptest

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/lsp"
)

// 假服务器的第 3 期部分：改名、prepareRename、代码操作（带编辑、要 resolve、只带命令、光秃秃的命令、禁用的）、
// resolve、格式化、执行命令（CmdApplyEdit 反过来发 workspace/applyEdit），以及测试主动发的 applyEdit。
// 都只看文本（打开着的和 Index 过的）。

// 假服务器声明的命令。
const (
	// CmdApplyEdit 执行时把参数位置上的词改成大写，用 workspace/applyEdit 发回客户端（等到回复才回 executeCommand）。
	// lsptest.Spec 的 EditCommands 里只有它。
	CmdApplyEdit = "fake.applyEdit"
	// CmdRun 像一个会跑外部工具的命令：不在白名单里，客户端永远不该发。
	CmdRun = "fake.run"
)

// 代码操作的标题。
const (
	TitleFixBad    = "Fix BAD"         // quickfix：context 里每条 fake 的诊断一个，编辑把 BAD 换成 GOOD（带版本）
	TitleUpper     = "Uppercase word"  // refactor.rewrite：带编辑（changes 形状），把范围开头的词改成大写
	TitleInline    = "Inline word"     // refactor.inline：不带编辑，resolve 后把词改成 <词>_inlined
	TitleExtract   = "Extract word"    // refactor.extract：只带命令 CmdApplyEdit
	TitleRunTool   = "Run tool"        // 光秃秃的 Command：CmdRun
	TitleDisabled  = "Disabled action" // refactor：disabled
	DisabledReason = "not here"
)

// phase3Caps 加上第 3 期的能力。
func phase3Caps(caps map[string]any) {
	caps["renameProvider"] = map[string]any{"prepareProvider": true}
	caps["codeActionProvider"] = map[string]any{
		"codeActionKinds": []string{lsp.KindQuickFix, lsp.KindRefactor, lsp.KindRefactorInline, lsp.KindRefactorExtract, lsp.KindRefactorRewrite},
		"resolveProvider": true,
	}
	caps["documentFormattingProvider"] = true
	caps["executeCommandProvider"] = map[string]any{"commands": []string{CmdApplyEdit, CmdRun}}
}

// CodeActionContexts 是收到的 codeAction 请求的 context 原文（按顺序）。
func (s *Server) CodeActionContexts() []json.RawMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.actx)
}

// FormatOptions 是收到的 formatting 请求的 options 原文（按顺序）。
func (s *Server) FormatOptions() []json.RawMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.fmtOpts)
}

// Executed 是收到的 workspace/executeCommand 的命令名（按顺序）。
func (s *Server) Executed() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.executed)
}

// ApplyReplies 是它发出的 workspace/applyEdit（执行 CmdApplyEdit 时的和 ApplyEdit 的）收到的回复原文（按顺序）。
func (s *Server) ApplyReplies() []json.RawMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.applied)
}

// PublishRaw 主动给 uri 发一次诊断，每条是原样的 JSON（可以带 data、relatedInformation 等客户端不解的字段）。
func (s *Server) PublishRaw(uri lsp.DocumentURI, version *int32, diags []json.RawMessage) {
	if c := s.client(); c != nil {
		if diags == nil {
			diags = []json.RawMessage{}
		}
		c.Notify(lsp.MethodPublishDiagnostics, map[string]any{"uri": uri, "version": version, "diagnostics": diags})
	}
}

// ApplyEdit 主动给客户端发一个 workspace/applyEdit（edit 是线上的 WorkspaceEdit 形状），等到回复（最多 timeout），
// 回复记进 ApplyReplies。
func (s *Server) ApplyEdit(label string, edit any, timeout time.Duration) (lsp.ApplyWorkspaceEditResult, error) {
	c := s.client()
	if c == nil {
		return lsp.ApplyWorkspaceEditResult{}, fmt.Errorf("没连上")
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var raw json.RawMessage
	err := c.Call(ctx, lsp.MethodApplyEdit, map[string]any{"label": label, "edit": edit}, &raw)
	if err != nil {
		raw = json.RawMessage(strconv.Quote("error: " + err.Error()))
	}
	s.mu.Lock()
	s.applied = append(s.applied, raw)
	s.mu.Unlock()
	var res lsp.ApplyWorkspaceEditResult
	if err == nil {
		err = json.Unmarshal(raw, &res)
	}
	return res, err
}

func (s *Server) phase3(m *lsp.Incoming) (any, error) {
	switch m.Method {
	case lsp.MethodPrepareRename:
		return s.prepareRename(m.Params)
	case lsp.MethodRename:
		return s.rename(m.Params)
	case lsp.MethodCodeAction:
		return s.codeAction(m.Params)
	case lsp.MethodCodeActionResolve:
		return s.resolveAction(m.Params)
	case lsp.MethodFormatting:
		return s.formatting(m.Params)
	case lsp.MethodExecuteCommand:
		return s.executeCommand(m.Params)
	}
	return nil, nil
}

// version 是 uri 打开着时的版本。
func (s *Server) version(uri lsp.DocumentURI) (int32, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.texts[uri]; !ok {
		return 0, false
	}
	return s.versions[uri], true
}

func (s *Server) prepareRename(params json.RawMessage) (any, error) {
	var p lsp.TextDocumentPositionParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &lsp.Error{Code: lsp.CodeInvalidParams, Message: err.Error()}
	}
	word, t, start, end := s.wordAt(p.TextDocument.URI, p.Position)
	if word == "" || s.cfg.PrepareShape == "null" {
		return nil, nil
	}
	r := lsp.Range{Start: lsp.ToPos(t, start, s.enc()), End: lsp.ToPos(t, end, s.enc())}
	switch s.cfg.PrepareShape {
	case "placeholder":
		return map[string]any{"range": r, "placeholder": "new_" + word}, nil
	case "default":
		return map[string]any{"defaultBehavior": true}, nil
	}
	return r, nil
}

// occurrences 是 text 里整词 word 出现的范围（按 enc 数）。
func occurrences(text, word string, enc lsp.Encoding) []lsp.Range {
	var out []lsp.Range
	t := lsp.TextOf(text)
	for from := 0; ; {
		i := strings.Index(text[from:], word)
		if i < 0 {
			return out
		}
		i += from
		end := i + len(word)
		from = end
		if i > 0 && isIdent(text[i-1]) || end < len(text) && isIdent(text[end]) {
			continue
		}
		out = append(out, lsp.Range{Start: lsp.ToPos(t, i, enc), End: lsp.ToPos(t, end, enc)})
	}
}

type renameWire struct {
	TextDocument lsp.TextDocumentIdentifier `json:"textDocument"`
	Position     lsp.Position               `json:"position"`
	NewName      string                     `json:"newName"`
}

// rename 把所有已知文本（打开着的、Index 过的，可以在不同的根下）里的整词换成 newName，按 RenameShape 回。
func (s *Server) rename(params json.RawMessage) (any, error) {
	var p renameWire
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &lsp.Error{Code: lsp.CodeInvalidParams, Message: err.Error()}
	}
	word, _, _, _ := s.wordAt(p.TextDocument.URI, p.Position)
	shape := s.cfg.RenameShape
	if word == "" || shape == "null" {
		return nil, nil
	}
	uris, texts := s.known()
	changes := map[lsp.DocumentURI]any{}
	var docChanges []any
	for _, u := range uris {
		rs := occurrences(texts[u], word, s.enc())
		if len(rs) == 0 {
			continue
		}
		var edits []map[string]any
		// 倒着放：客户端要自己排序
		for i := len(rs) - 1; i >= 0; i-- {
			e := map[string]any{"range": rs[i], "newText": p.NewName}
			if shape == "annotated" {
				e["annotationId"] = "rename"
			}
			edits = append(edits, e)
		}
		changes[u] = edits
		var version any // null
		if v, ok := s.version(u); ok && shape != "unversioned" {
			version = v
		}
		docChanges = append(docChanges, map[string]any{"textDocument": map[string]any{"uri": u, "version": version}, "edits": edits})
	}
	switch shape {
	case "changes":
		return map[string]any{"changes": changes}, nil
	case "annotated":
		return map[string]any{"documentChanges": docChanges,
			"changeAnnotations": map[string]any{"rename": map[string]any{"label": "Rename", "needsConfirmation": false}}}, nil
	case "resource":
		docChanges = append(docChanges, map[string]any{"kind": "rename", "oldUri": p.TextDocument.URI, "newUri": string(p.TextDocument.URI) + ".bak"})
	}
	return map[string]any{"documentChanges": docChanges}, nil
}

type codeActionWire struct {
	TextDocument lsp.TextDocumentIdentifier `json:"textDocument"`
	Range        lsp.Range                  `json:"range"`
	Context      struct {
		Diagnostics []lsp.Diagnostic `json:"diagnostics"`
		Only        []string         `json:"only"`
		TriggerKind int              `json:"triggerKind"`
	} `json:"context"`
}

// kindIn 是 kind 在 only 里（或是其中某个的子种类）；only 为空时都算。
func kindIn(kind string, only []string) bool {
	if len(only) == 0 {
		return true
	}
	for _, o := range only {
		if kind == o || strings.HasPrefix(kind, o+".") {
			return true
		}
	}
	return false
}

// wordEdit 是把 uri 里 pos 处的词改成 f(词) 的编辑（documentChanges，带版本）；没有词时为 nil。
// spreadEdit 把所有知道的文本里整词出现的 word 换成 to（documentChanges，打开着的带版本，Index 过的为 null）。
func (s *Server) spreadEdit(word, to string) map[string]any {
	uris, texts := s.known()
	var docChanges []any
	for _, u := range uris {
		rs := occurrences(texts[u], word, s.enc())
		if len(rs) == 0 {
			continue
		}
		var edits []any
		for _, r := range rs {
			edits = append(edits, map[string]any{"range": r, "newText": to})
		}
		var version any
		if v, ok := s.version(u); ok {
			version = v
		}
		docChanges = append(docChanges, map[string]any{"textDocument": map[string]any{"uri": u, "version": version}, "edits": edits})
	}
	return map[string]any{"documentChanges": docChanges}
}

func (s *Server) wordEdit(uri lsp.DocumentURI, pos lsp.Position, f func(string) string) map[string]any {
	word, t, start, end := s.wordAt(uri, pos)
	if word == "" {
		return nil
	}
	v, _ := s.version(uri)
	r := lsp.Range{Start: lsp.ToPos(t, start, s.enc()), End: lsp.ToPos(t, end, s.enc())}
	return map[string]any{"documentChanges": []any{map[string]any{
		"textDocument": map[string]any{"uri": uri, "version": v},
		"edits":        []any{map[string]any{"range": r, "newText": f(word)}},
	}}}
}

func (s *Server) codeAction(params json.RawMessage) (any, error) {
	var p codeActionWire
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &lsp.Error{Code: lsp.CodeInvalidParams, Message: err.Error()}
	}
	var ctx struct {
		Context json.RawMessage `json:"context"`
	}
	json.Unmarshal(params, &ctx)
	s.mu.Lock()
	s.actx = append(s.actx, ctx.Context)
	s.mu.Unlock()
	uri, only := p.TextDocument.URI, p.Context.Only
	out := []any{}
	if kindIn(lsp.KindQuickFix, only) {
		v, _ := s.version(uri)
		for _, d := range p.Context.Diagnostics {
			if d.Source != "fake" {
				continue
			}
			out = append(out, map[string]any{
				"title": TitleFixBad, "kind": lsp.KindQuickFix, "isPreferred": true, "diagnostics": []any{d},
				"edit": map[string]any{"documentChanges": []any{map[string]any{
					"textDocument": map[string]any{"uri": uri, "version": v},
					"edits":        []any{map[string]any{"range": d.Range, "newText": "GOOD"}},
				}}},
			})
		}
	}
	word, t, start, end := s.wordAt(uri, p.Range.Start)
	if word != "" {
		r := lsp.Range{Start: lsp.ToPos(t, start, s.enc()), End: lsp.ToPos(t, end, s.enc())}
		if kindIn(lsp.KindRefactorRewrite, only) {
			out = append(out, map[string]any{"title": TitleUpper, "kind": lsp.KindRefactorRewrite,
				"edit": map[string]any{"changes": map[lsp.DocumentURI]any{uri: []any{map[string]any{"range": r, "newText": strings.ToUpper(word)}}}}})
		}
		if kindIn(lsp.KindRefactorInline, only) {
			out = append(out, map[string]any{"title": TitleInline, "kind": lsp.KindRefactorInline,
				"data": map[string]any{"uri": uri, "pos": p.Range.Start}})
		}
		if kindIn(lsp.KindRefactorExtract, only) {
			out = append(out, map[string]any{"title": TitleExtract, "kind": lsp.KindRefactorExtract,
				"command": map[string]any{"title": TitleExtract, "command": CmdApplyEdit, "arguments": []any{uri, p.Range.Start}}})
		}
	}
	if kindIn(lsp.KindRefactor, only) {
		out = append(out, map[string]any{"title": TitleDisabled, "kind": lsp.KindRefactor, "disabled": map[string]any{"reason": DisabledReason}})
	}
	if len(only) == 0 {
		out = append(out, map[string]any{"title": TitleRunTool, "command": CmdRun, "arguments": []any{"--all"}})
	}
	return out, nil
}

func (s *Server) resolveAction(params json.RawMessage) (any, error) {
	var a map[string]json.RawMessage
	if err := json.Unmarshal(params, &a); err != nil {
		return nil, &lsp.Error{Code: lsp.CodeInvalidParams, Message: err.Error()}
	}
	var data struct {
		URI lsp.DocumentURI `json:"uri"`
		Pos lsp.Position    `json:"pos"`
	}
	if err := json.Unmarshal(a["data"], &data); err != nil || data.URI == "" {
		return nil, &lsp.Error{Code: lsp.CodeInvalidParams, Message: "resolve 没有 data"}
	}
	edit := s.wordEdit(data.URI, data.Pos, func(w string) string { return w + "_inlined" })
	if edit == nil {
		return nil, &lsp.Error{Code: lsp.CodeInvalidParams, Message: "那里没有词了"}
	}
	b, _ := json.Marshal(edit)
	a["edit"] = b
	return a, nil
}

// formatting 去掉行尾的空格和制表符；insertFinalNewline 时补上结尾的换行。
func (s *Server) formatting(params json.RawMessage) (any, error) {
	var p struct {
		TextDocument lsp.TextDocumentIdentifier `json:"textDocument"`
		Options      json.RawMessage            `json:"options"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &lsp.Error{Code: lsp.CodeInvalidParams, Message: err.Error()}
	}
	s.mu.Lock()
	s.fmtOpts = append(s.fmtOpts, p.Options)
	text, ok := s.texts[p.TextDocument.URI]
	s.mu.Unlock()
	if !ok {
		return nil, &lsp.Error{Code: lsp.CodeInvalidParams, Message: "没打开"}
	}
	var o struct {
		InsertFinalNewline bool `json:"insertFinalNewline"`
	}
	json.Unmarshal(p.Options, &o)
	t, enc := lsp.TextOf(text), s.enc()
	edits := []lsp.TextEdit{}
	for i := 0; i < t.LineCount(); i++ {
		ls, le := t.LineStart(i), t.LineEnd(i)
		line := t.Slice(ls, le)
		trimmed := strings.TrimRight(line, " \t")
		if len(trimmed) < len(line) {
			edits = append(edits, lsp.TextEdit{Range: lsp.Range{Start: lsp.ToPos(t, ls+len(trimmed), enc), End: lsp.ToPos(t, le, enc)}})
		}
	}
	if o.InsertFinalNewline && text != "" && !strings.HasSuffix(text, "\n") {
		end := lsp.ToPos(t, len(text), enc)
		edits = append(edits, lsp.TextEdit{Range: lsp.Range{Start: end, End: end}, NewText: "\n"})
	}
	slices.Reverse(edits) // 倒着给：客户端要自己排序
	return edits, nil
}

func (s *Server) executeCommand(params json.RawMessage) (any, error) {
	var p struct {
		Command   string            `json:"command"`
		Arguments []json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &lsp.Error{Code: lsp.CodeInvalidParams, Message: err.Error()}
	}
	s.mu.Lock()
	s.executed = append(s.executed, p.Command)
	s.mu.Unlock()
	switch p.Command {
	case CmdRun:
		return nil, nil
	case CmdApplyEdit:
		var uri lsp.DocumentURI
		var pos lsp.Position
		if len(p.Arguments) != 2 || json.Unmarshal(p.Arguments[0], &uri) != nil || json.Unmarshal(p.Arguments[1], &pos) != nil {
			return nil, &lsp.Error{Code: lsp.CodeInvalidParams, Message: "参数不对"}
		}
		edit := s.wordEdit(uri, pos, strings.ToUpper)
		if edit != nil && s.cfg.SpreadCommand {
			word, _, _, _ := s.wordAt(uri, pos)
			edit = s.spreadEdit(word, strings.ToUpper(word))
		}
		if edit == nil {
			return nil, &lsp.Error{Code: lsp.CodeInvalidParams, Message: "那里没有词"}
		}
		if s.cfg.PlainCommandEdit {
			dc := edit["documentChanges"].([]any)[0].(map[string]any)
			edit = map[string]any{"changes": map[string]any{string(uri): dc["edits"]}}
		}
		if g := s.cfg.CommandGate; g != nil {
			g <- struct{}{}
			<-g
		}
		// 像 gopls / tsserver：先发 applyEdit、等客户端回复，再回 executeCommand
		if _, err := s.ApplyEdit("fake extract", edit, 5*time.Second); err != nil {
			return nil, &lsp.Error{Code: lsp.CodeInternalError, Message: err.Error()}
		}
		return nil, nil
	}
	return nil, &lsp.Error{Code: lsp.CodeInvalidParams, Message: "不认识的命令 " + p.Command}
}
