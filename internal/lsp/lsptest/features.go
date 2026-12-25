package lsptest

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/lsp"
)

// 假服务器在编辑器里用的部分：补全、resolve、签名帮助、文档符号、工作区符号、引用、增量同步、文件监视、进度，
// 以及按方法的慢 / 出错。都只看文本（打开着的和 Index 过的），按 "func name(a, b)"、"type T struct" 这种行认符号。

// Completion 是补全表里的一项。
type Completion struct {
	Label    string
	Detail   string
	Doc      string // Resolve 时给的文档；为空时给 "doc for <Label>"
	Kind     int    // lsp.CompletionItemKind；0 是 Function
	SortText string // 为空时是 "0" + Label（排在文本里的标识符前面）
	Insert   string // textEdit 的 newText；为空时是 Label
	Snippet  bool   // Insert 是片段语法
	Import   string // 不为空时带一处 additionalTextEdits：在第 1 行（package 那行后面）插入 import "<Import>"
	// LateImport 为 true 时 Import 的那处改动到 completionItem/resolve 才给（像 typescript-language-server）。
	LateImport bool
	Replace    bool // 给 InsertReplaceEdit：插入范围到光标，替换范围接着盖住光标后面的标识符
}

// importEdits 是加上 c.Import 的 additionalTextEdits。
func (c Completion) importEdits() []lsp.TextEdit {
	at := lsp.Position{Line: 1, Character: 0}
	return []lsp.TextEdit{{Range: lsp.Range{Start: at, End: at}, NewText: "import \"" + c.Import + "\"\n"}}
}

// editorCaps 加上补全、签名、符号、引用的能力。
func editorCaps(caps map[string]any) {
	caps["completionProvider"] = map[string]any{"triggerCharacters": []string{"."}, "resolveProvider": true}
	caps["signatureHelpProvider"] = map[string]any{"triggerCharacters": []string{"(", ","}, "retriggerCharacters": []string{")"}}
	caps["documentSymbolProvider"] = true
	caps["workspaceSymbolProvider"] = true
	caps["referencesProvider"] = true
}

// SetSlow 让之后的 method 请求晚 d 才回（0 恢复）。
func (s *Server) SetSlow(method string, d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.slow == nil {
		s.slow = map[string]time.Duration{}
	}
	s.slow[method] = d
}

// SetFail 让之后的 method 请求回 InternalError（false 恢复）。
func (s *Server) SetFail(method string, fail bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail == nil {
		s.fail = map[string]bool{}
	}
	s.fail[method] = fail
}

// RequestIDs 是收到的 method 请求的 id 原文（按顺序）。
func (s *Server) RequestIDs(method string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.ids[method])
}

// Cancelled 是收到的 $/cancelRequest 里的 id 原文（按顺序）。
func (s *Server) Cancelled() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.cancelled)
}

// Watched 是收到的 workspace/didChangeWatchedFiles 里的所有项（按顺序）。
func (s *Server) Watched() []lsp.FileEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.watched)
}

// SyncErrors 是增量改动的范围不合法的记录（切开了字符、超过行尾、开头在结尾后面……）；客户端对的时候为空。
func (s *Server) SyncErrors() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.syncErrs)
}

// Changes 是收到的 didChange 改动数：带范围的、整份的。
func (s *Server) Changes() (ranged, full int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ranged, s.full
}

func (s *Server) client() *lsp.Conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn
}

func (s *Server) call(method string, params any) error {
	c := s.client()
	if c == nil {
		return fmt.Errorf("没连上")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return c.Call(ctx, method, params, nil)
}

// Register 用 client/registerCapability 注册 workspace/didChangeWatchedFiles，patterns 是各个 globPattern
// （字符串或 RelativePattern 形状）。等到客户端回复才返回。
func (s *Server) Register(id string, patterns ...any) error {
	var ws []map[string]any
	for _, p := range patterns {
		ws = append(ws, map[string]any{"globPattern": p})
	}
	opts, _ := json.Marshal(map[string]any{"watchers": ws})
	return s.call(lsp.MethodRegisterCapability, lsp.RegistrationParams{Registrations: []lsp.Registration{
		{ID: id, Method: lsp.MethodDidChangeWatchedFiles, RegisterOptions: opts},
	}})
}

// Unregister 用 client/unregisterCapability 撤掉注册 id。等到客户端回复才返回。
func (s *Server) Unregister(id string) error {
	return s.call(lsp.MethodUnregisterCapability, map[string]any{"unregisterations": []map[string]string{
		{"id": id, "method": lsp.MethodDidChangeWatchedFiles},
	}})
}

// CreateProgress 用 window/workDoneProgress/create 建 token。等到客户端回复才返回。
func (s *Server) CreateProgress(token string) error {
	return s.call(lsp.MethodWorkDoneProgressCreate, map[string]any{"token": token})
}

// Progress 发一条 $/progress（v.Kind 是 begin / report / end）。
func (s *Server) Progress(token string, v lsp.WorkDoneProgress) {
	if c := s.client(); c != nil {
		val, _ := json.Marshal(v)
		tok, _ := json.Marshal(token)
		c.Notify(lsp.MethodProgress, lsp.ProgressParams{Token: tok, Value: val})
	}
}

// intercept 按配置慢一下或回错误；done 为 true 时直接用 res、err 回复。
func (s *Server) intercept(m *lsp.Incoming) (res any, err error, done bool) {
	s.mu.Lock()
	d, fail := s.slow[m.Method], s.fail[m.Method]
	s.mu.Unlock()
	if d > 0 {
		select {
		case <-time.After(d):
		case <-s.quit:
			return nil, fmt.Errorf("killed"), true
		}
	}
	if fail {
		return nil, &lsp.Error{Code: lsp.CodeInternalError, Message: "fake failure: " + m.Method}, true
	}
	return nil, nil, false
}

// applyChanges 把 didChange 的改动按顺序用到自己那份文本上，返回改完的。调用方拿着 s.mu。
func (s *Server) applyChanges(uri lsp.DocumentURI, changes []lsp.ContentChange, version int32) string {
	enc := s.enc()
	text := s.texts[uri]
	for _, c := range changes {
		if c.Range == nil {
			s.full++
			text = c.Text
			continue
		}
		s.ranged++
		t := lsp.TextOf(text)
		if msg := badRange(t, *c.Range, enc); msg != "" {
			s.syncErrs = append(s.syncErrs, fmt.Sprintf("%s v%d %v: %s", uri, version, *c.Range, msg))
		}
		text = lsp.Apply(t, c, enc)
	}
	s.setText(uri, text, version)
	return text
}

// badRange 说明 r 在 t 里为什么不合法；合法时为 ""。
func badRange(t lsp.Text, r lsp.Range, enc lsp.Encoding) string {
	for _, p := range []lsp.Position{r.Start, r.End} {
		if p.Line < 0 || p.Line >= t.LineCount() || p.Character < 0 {
			return fmt.Sprintf("位置 %v 在文本外（%d 行）", p, t.LineCount())
		}
		if back := lsp.ToPos(t, lsp.ToOff(t, p, enc), enc); back != p {
			return fmt.Sprintf("位置 %v 切开了字符或超过行尾（最近的合法位置 %v）", p, back)
		}
	}
	if lsp.ToOff(t, r.Start, enc) > lsp.ToOff(t, r.End, enc) {
		return "开头在结尾后面"
	}
	return ""
}

func (s *Server) editorRequest(m *lsp.Incoming) (any, error) {
	switch m.Method {
	case lsp.MethodCompletion:
		return s.completion(m.Params)
	case lsp.MethodCompletionResolve:
		return s.resolve(m.Params)
	case lsp.MethodSignatureHelp:
		return s.signatureHelp(m.Params)
	case lsp.MethodDocumentSymbol:
		return s.documentSymbol(m.Params)
	case lsp.MethodWorkspaceSymbol:
		return s.workspaceSymbol(m.Params)
	case lsp.MethodReferences:
		return s.references(m.Params)
	case lsp.MethodDidChangeWatchedFiles:
		var p lsp.DidChangeWatchedFilesParams
		json.Unmarshal(m.Params, &p)
		// 像 gopls：建了、改了的 .go 文件从磁盘读进来，删了的忘掉
		var index []func()
		for _, ev := range p.Changes {
			path, ok := ev.URI.Path()
			if !ok || !strings.HasSuffix(path, ".go") {
				continue
			}
			if ev.Type == lsp.FileDeleted {
				index = append(index, func() { delete(s.indexed, ev.URI) })
			} else if b, err := os.ReadFile(path); err == nil {
				index = append(index, func() {
					if s.indexed == nil {
						s.indexed = map[lsp.DocumentURI]string{}
					}
					s.indexed[ev.URI] = string(b)
				})
			}
		}
		s.commit(m.Method, func() {
			s.watched = append(s.watched, p.Changes...)
			for _, f := range index {
				f()
			}
		})
	}
	return nil, nil
}

// known 是所有已知文本（Index 过的，打开着的以客户端给的为准），URI 排好序。
func (s *Server) known() ([]lsp.DocumentURI, map[lsp.DocumentURI]string) {
	s.mu.Lock()
	texts := map[lsp.DocumentURI]string{}
	maps.Copy(texts, s.indexed)
	maps.Copy(texts, s.texts)
	s.mu.Unlock()
	return slices.Sorted(maps.Keys(texts)), texts
}

// ---- 补全 ----

type completionParams struct {
	TextDocument lsp.TextDocumentIdentifier `json:"textDocument"`
	Position     lsp.Position               `json:"position"`
	Context      *struct {
		TriggerKind      int    `json:"triggerKind"`
		TriggerCharacter string `json:"triggerCharacter"`
	} `json:"context"`
}

// identifiers 是 text 里的所有标识符（不以数字开头）。
func identifiers(text string, add func(string)) {
	for i := 0; i < len(text); {
		if !isIdent(text[i]) {
			i++
			continue
		}
		j := i
		for j < len(text) && isIdent(text[j]) {
			j++
		}
		if c := text[i]; !(c >= '0' && c <= '9') {
			add(text[i:j])
		}
		i = j
	}
}

func (s *Server) completion(params json.RawMessage) (any, error) {
	var p completionParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &lsp.Error{Code: lsp.CodeInvalidParams, Message: err.Error()}
	}
	s.mu.Lock()
	text, ok := s.texts[p.TextDocument.URI]
	s.mu.Unlock()
	if !ok {
		return nil, nil
	}
	enc := s.enc()
	t := lsp.TextOf(text)
	off := lsp.ToOff(t, p.Position, enc)
	ws := off
	for ws > 0 && isIdent(text[ws-1]) {
		ws--
	}
	prefix := text[ws:off]
	rng := lsp.Range{Start: lsp.ToPos(t, ws, enc), End: lsp.ToPos(t, off, enc)}
	var items []map[string]any
	seen := map[string]bool{}
	for _, c := range s.cfg.Completions {
		if !strings.HasPrefix(c.Label, prefix) {
			continue
		}
		seen[c.Label] = true
		it := map[string]any{"label": c.Label, "kind": c.Kind, "data": map[string]any{"label": c.Label}}
		if c.Kind == 0 {
			it["kind"] = int(lsp.CompletionFunction)
		}
		if c.Detail != "" {
			it["detail"] = c.Detail
		}
		it["sortText"] = c.SortText
		if c.SortText == "" {
			it["sortText"] = "0" + c.Label
		}
		ins := c.Insert
		if ins == "" {
			ins = c.Label
		}
		it["textEdit"] = map[string]any{"range": rng, "newText": ins}
		if c.Replace {
			we := off
			for we < len(text) && isIdent(text[we]) {
				we++
			}
			it["textEdit"] = map[string]any{"insert": rng, "replace": lsp.Range{Start: rng.Start, End: lsp.ToPos(t, we, enc)}, "newText": ins}
		}
		if c.Snippet {
			it["insertTextFormat"] = 2
		}
		if c.Import != "" && !c.LateImport {
			it["additionalTextEdits"] = c.importEdits()
		}
		items = append(items, it)
	}
	uris, texts := s.known()
	var words []string
	for _, u := range uris {
		identifiers(texts[u], func(w string) {
			if !seen[w] && w != prefix && strings.HasPrefix(w, prefix) {
				seen[w] = true
				words = append(words, w)
			}
		})
	}
	slices.Sort(words)
	for _, w := range words {
		if len(items) >= 200 {
			break
		}
		items = append(items, map[string]any{
			"label": w, "kind": int(lsp.CompletionVariable), "sortText": "1" + w,
			"textEdit": map[string]any{"range": rng, "newText": w}, "data": map[string]any{"label": w},
		})
	}
	if items == nil {
		items = []map[string]any{}
	}
	if s.cfg.Incomplete {
		list := map[string]any{"isIncomplete": true, "items": items}
		if s.cfg.DefaultData && len(items) > 0 {
			list["itemDefaults"] = map[string]any{"data": items[0]["data"]}
			delete(items[0], "data")
		}
		return list, nil
	}
	return items, nil
}

func (s *Server) resolve(params json.RawMessage) (any, error) {
	var it map[string]any
	if err := json.Unmarshal(params, &it); err != nil {
		return nil, &lsp.Error{Code: lsp.CodeInvalidParams, Message: err.Error()}
	}
	label, _ := it["label"].(string)
	if d, ok := it["data"].(map[string]any); !ok || d["label"] != label {
		return nil, &lsp.Error{Code: lsp.CodeInvalidParams, Message: "resolve 没带回 data"}
	}
	doc := "doc for " + label
	for _, c := range s.cfg.Completions {
		if c.Label == label && c.Doc != "" {
			doc = c.Doc
		}
		if c.Label == label && c.LateImport {
			it["additionalTextEdits"] = c.importEdits()
		}
	}
	it["documentation"] = map[string]any{"kind": "markdown", "value": doc}
	if _, ok := it["detail"]; !ok {
		it["detail"] = "detail for " + label
	}
	return it, nil
}

// ---- 签名帮助 ----

// funcParams 在 texts 里找 "func name(…)"，返回括号里按逗号分开的参数。
func funcParams(uris []lsp.DocumentURI, texts map[lsp.DocumentURI]string, name string) ([]string, bool) {
	needle := "func " + name + "("
	for _, u := range uris {
		text := texts[u]
		i := strings.Index(text, needle)
		if i < 0 {
			continue
		}
		rest := text[i+len(needle):]
		j := strings.IndexByte(rest, ')')
		if j < 0 {
			continue
		}
		var out []string
		for _, a := range strings.Split(rest[:j], ",") {
			if a = strings.TrimSpace(a); a != "" {
				out = append(out, a)
			}
		}
		return out, true
	}
	return nil, false
}

// units 是 s 按 enc 数有几个码元。
func units(s string, enc lsp.Encoding) int {
	if enc == lsp.UTF8 {
		return len(s)
	}
	return lsp.ToPos(lsp.TextOf(s), len(s), enc).Character
}

func (s *Server) signatureHelp(params json.RawMessage) (any, error) {
	var p lsp.TextDocumentPositionParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &lsp.Error{Code: lsp.CodeInvalidParams, Message: err.Error()}
	}
	s.mu.Lock()
	text, ok := s.texts[p.TextDocument.URI]
	s.mu.Unlock()
	if !ok {
		return nil, nil
	}
	enc := s.enc()
	off := lsp.ToOff(lsp.TextOf(text), p.Position, enc)
	// 往回找没配对的 (，数中间同一层的逗号
	depth, commas, open := 0, 0, -1
	for i := off - 1; i >= 0 && open < 0; i-- {
		switch text[i] {
		case ')':
			depth++
		case '(':
			if depth == 0 {
				open = i
			} else {
				depth--
			}
		case ',':
			if depth == 0 {
				commas++
			}
		case '\n', '{', '}':
			if depth == 0 {
				return nil, nil
			}
		}
	}
	if open < 0 {
		return nil, nil
	}
	ns := open
	for ns > 0 && isIdent(text[ns-1]) {
		ns--
	}
	name := text[ns:open]
	if name == "" {
		return nil, nil
	}
	uris, texts := s.known()
	args, ok := funcParams(uris, texts, name)
	if !ok {
		return nil, nil
	}
	label := "func " + name + "("
	var ps []map[string]any
	for i, a := range args {
		if i > 0 {
			label += ", "
		}
		start := units(label, enc)
		label += a
		ps = append(ps, map[string]any{"label": []int{start, units(label, enc)}, "documentation": "param " + a})
	}
	sigs := []map[string]any{{"label": label + ")", "documentation": map[string]any{"kind": "markdown", "value": "doc for " + name}, "parameters": ps}}
	if s.cfg.Overloads {
		more := label
		if len(args) > 0 {
			more += ", "
		}
		start := units(more, enc)
		more += "opts ...any"
		ps2 := append(slices.Clone(ps), map[string]any{"label": []int{start, units(more, enc)}, "documentation": "param opts"})
		sigs = append(sigs, map[string]any{"label": more + ")", "documentation": "overload of " + name, "parameters": ps2})
	}
	return map[string]any{
		"signatures":      sigs,
		"activeSignature": 0,
		"activeParameter": commas,
	}, nil
}

// ---- 符号 ----

type fakeSymbol struct {
	name, detail, recv string
	kind               lsp.SymbolKind
	start, end         int // 整个定义（字节）
	selStart, selEnd   int // 名字
	children           []*fakeSymbol
}

// symbolsOf 按行认 text 里的 func / type：func 和 type 到配对的列 0 的 "}"（同一行收尾的就是那一行）；
// 方法挂在同一个文件里的接收者类型下面。
func symbolsOf(text string) []*fakeSymbol {
	t := lsp.TextOf(text)
	var top []*fakeSymbol
	types := map[string]*fakeSymbol{}
	var methods []*fakeSymbol
	for i := 0; i < t.LineCount(); i++ {
		ls, le := t.LineStart(i), t.LineEnd(i)
		line := text[ls:le]
		var sym *fakeSymbol
		switch {
		case strings.HasPrefix(line, "func "):
			rest, at := line[5:], ls+5
			recv := ""
			if strings.HasPrefix(rest, "(") {
				j := strings.IndexByte(rest, ')')
				if j < 0 {
					continue
				}
				fs := strings.Fields(strings.Trim(rest[:j+1], "()"))
				if len(fs) > 0 {
					recv = strings.TrimLeft(fs[len(fs)-1], "*")
				}
				k := j + 1
				for k < len(rest) && rest[k] == ' ' {
					k++
				}
				rest, at = rest[k:], at+k
			}
			n := 0
			for n < len(rest) && isIdent(rest[n]) {
				n++
			}
			if n == 0 {
				continue
			}
			sym = &fakeSymbol{name: rest[:n], recv: recv, kind: lsp.SymbolFunction, selStart: at, selEnd: at + n}
			if recv != "" {
				sym.kind = lsp.SymbolMethod
			}
		case strings.HasPrefix(line, "type "):
			rest := line[5:]
			n := 0
			for n < len(rest) && isIdent(rest[n]) {
				n++
			}
			if n == 0 {
				continue
			}
			sym = &fakeSymbol{name: rest[:n], kind: lsp.SymbolClass, selStart: ls + 5, selEnd: ls + 5 + n}
			switch {
			case strings.Contains(rest, " struct"):
				sym.kind = lsp.SymbolStruct
			case strings.Contains(rest, " interface"):
				sym.kind = lsp.SymbolInterface
			}
		default:
			continue
		}
		sym.detail = strings.TrimSpace(strings.TrimSuffix(line, "{"))
		sym.start, sym.end = ls, le
		if strings.HasSuffix(line, "{") {
			for j := i + 1; j < t.LineCount(); j++ {
				if strings.HasPrefix(text[t.LineStart(j):t.LineEnd(j)], "}") {
					sym.end = t.LineEnd(j)
					break
				}
			}
		}
		if sym.recv != "" {
			methods = append(methods, sym)
			continue
		}
		if sym.kind != lsp.SymbolFunction {
			types[sym.name] = sym
		}
		top = append(top, sym)
	}
	for _, m := range methods {
		if ty := types[m.recv]; ty != nil {
			ty.children = append(ty.children, m)
		} else {
			top = append(top, m)
		}
	}
	slices.SortFunc(top, func(a, b *fakeSymbol) int { return a.start - b.start })
	return top
}

func (s *Server) documentSymbol(params json.RawMessage) (any, error) {
	var p struct {
		TextDocument lsp.TextDocumentIdentifier `json:"textDocument"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &lsp.Error{Code: lsp.CodeInvalidParams, Message: err.Error()}
	}
	s.mu.Lock()
	text, ok := s.texts[p.TextDocument.URI]
	s.mu.Unlock()
	if !ok {
		return nil, nil
	}
	enc := s.enc()
	t := lsp.TextOf(text)
	rng := func(a, b int) lsp.Range { return lsp.Range{Start: lsp.ToPos(t, a, enc), End: lsp.ToPos(t, b, enc)} }
	syms := symbolsOf(text)
	if s.cfg.FlatSymbols {
		out := []map[string]any{}
		var walk func(list []*fakeSymbol, container string)
		walk = func(list []*fakeSymbol, container string) {
			for _, sy := range list {
				it := map[string]any{"name": sy.name, "kind": sy.kind, "location": lsp.Location{URI: p.TextDocument.URI, Range: rng(sy.start, sy.end)}}
				if container != "" {
					it["containerName"] = container
				}
				out = append(out, it)
				walk(sy.children, sy.name)
			}
		}
		walk(syms, "")
		return out, nil
	}
	var conv func(list []*fakeSymbol) []map[string]any
	conv = func(list []*fakeSymbol) []map[string]any {
		out := []map[string]any{}
		for _, sy := range list {
			it := map[string]any{"name": sy.name, "detail": sy.detail, "kind": sy.kind,
				"range": rng(sy.start, sy.end), "selectionRange": rng(sy.selStart, sy.selEnd)}
			if len(sy.children) > 0 {
				it["children"] = conv(sy.children)
			}
			out = append(out, it)
		}
		return out
	}
	return conv(syms), nil
}

// packageOf 是 text 的 package 名。
func packageOf(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if name, ok := strings.CutPrefix(line, "package "); ok {
			return strings.TrimSpace(name)
		}
	}
	return ""
}

func (s *Server) workspaceSymbol(params json.RawMessage) (any, error) {
	var p struct {
		Query string `json:"query"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &lsp.Error{Code: lsp.CodeInvalidParams, Message: err.Error()}
	}
	enc := s.enc()
	q := strings.ToLower(p.Query)
	uris, texts := s.known()
	out := []map[string]any{}
	for _, u := range uris {
		text := texts[u]
		t := lsp.TextOf(text)
		pkg := packageOf(text)
		var walk func(list []*fakeSymbol)
		walk = func(list []*fakeSymbol) {
			for _, sy := range list {
				if strings.Contains(strings.ToLower(sy.name), q) {
					out = append(out, map[string]any{"name": sy.name, "kind": sy.kind, "containerName": pkg,
						"location": lsp.Location{URI: u, Range: lsp.Range{Start: lsp.ToPos(t, sy.selStart, enc), End: lsp.ToPos(t, sy.selEnd, enc)}}})
				}
				walk(sy.children)
			}
		}
		walk(symbolsOf(text))
	}
	return out, nil
}

// ---- 引用 ----

func (s *Server) references(params json.RawMessage) (any, error) {
	var p struct {
		lsp.TextDocumentPositionParams
		Context struct {
			IncludeDeclaration bool `json:"includeDeclaration"`
		} `json:"context"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &lsp.Error{Code: lsp.CodeInvalidParams, Message: err.Error()}
	}
	word, _, _, _ := s.wordAt(p.TextDocument.URI, p.Position)
	if word == "" {
		return nil, nil
	}
	enc := s.enc()
	uris, texts := s.known()
	locs := []lsp.Location{}
	for _, u := range uris {
		text := texts[u]
		t := lsp.TextOf(text)
		decls := map[int]bool{}
		for _, sy := range symbolsOf(text) {
			mark := func(sy *fakeSymbol) {
				if sy.name == word {
					decls[sy.selStart] = true
				}
			}
			mark(sy)
			for _, c := range sy.children {
				mark(c)
			}
		}
		for from := 0; ; {
			i := strings.Index(text[from:], word)
			if i < 0 {
				break
			}
			i += from
			end := i + len(word)
			from = end
			if (i > 0 && isIdent(text[i-1])) || (end < len(text) && isIdent(text[end])) {
				continue
			}
			if decls[i] && !p.Context.IncludeDeclaration {
				continue
			}
			locs = append(locs, lsp.Location{URI: u, Range: lsp.Range{Start: lsp.ToPos(t, i, enc), End: lsp.ToPos(t, end, enc)}})
		}
	}
	return locs, nil
}
