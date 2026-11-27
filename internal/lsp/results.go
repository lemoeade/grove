package lsp

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"
)

// 第 2 期请求的结果：线上形状的解码，以及换成调用方好用的样子（范围换成请求那份文本里的字节偏移）。
// 这里都是纯函数，测试直接喂 JSON。

// CompletionItemKind 是补全项的种类（协议里的 1..25）。
type CompletionItemKind int

const (
	CompletionText CompletionItemKind = iota + 1
	CompletionMethod
	CompletionFunction
	CompletionConstructor
	CompletionField
	CompletionVariable
	CompletionClass
	CompletionInterface
	CompletionModule
	CompletionProperty
	CompletionUnit
	CompletionValue
	CompletionEnum
	CompletionKeyword
	CompletionSnippet
	CompletionColor
	CompletionFile
	CompletionReference
	CompletionFolder
	CompletionEnumMember
	CompletionConstant
	CompletionStruct
	CompletionEvent
	CompletionOperator
	CompletionTypeParameter
)

// SymbolKind 是符号的种类（协议里的 1..26）。
type SymbolKind int

const (
	SymbolFile SymbolKind = iota + 1
	SymbolModule
	SymbolNamespace
	SymbolPackage
	SymbolClass
	SymbolMethod
	SymbolProperty
	SymbolField
	SymbolConstructor
	SymbolEnum
	SymbolInterface
	SymbolFunction
	SymbolVariable
	SymbolConstant
	SymbolString
	SymbolNumber
	SymbolBoolean
	SymbolArray
	SymbolObject
	SymbolKey
	SymbolNull
	SymbolEnumMember
	SymbolStruct
	SymbolEvent
	SymbolOperator
	SymbolTypeParameter
)

// tagDeprecated 是 CompletionItemTag / SymbolTag 里的“已弃用”。
const tagDeprecated = 1

// TextEdit 是线上的一处文本改动。
type TextEdit struct {
	Range   Range  `json:"range"`
	NewText string `json:"newText"`
}

// Edit 是换成字节偏移的一处改动：把请求那份文本的 [Start, End) 换成 NewText。
type Edit struct {
	Start, End int
	NewText    string
}

// ---- 补全 ----

// Completion 是补全的结果。
type Completion struct {
	Holder   any
	Version  uint64
	Encoding Encoding
	// Incomplete 是服务器说列表不全：用户接着打字时要重新问（CompletionTrigger.Incomplete），不要只在本地筛。
	Incomplete bool
	Items      []CompletionItem
}

// CompletionItem 是一个补全项。偏移都是请求那份文本（Completion.Holder / Version）里的字节偏移。
type CompletionItem struct {
	Label string
	// LabelDetail 紧跟在 Label 后面（如签名），LabelDescription 靠右显示（如包路径）。
	LabelDetail, LabelDescription string
	Kind                          CompletionItemKind
	Detail                        string
	// Documentation 的 Value 为空是没有文档（可能要 Resolve 才有）。字符串形状的文档算 plaintext。
	Documentation MarkupContent
	// SortText、FilterText 没给时等于 Label。
	SortText, FilterText string
	// InsertText 是要插入的文本：textEdit 的 newText，没有时是 insertText，再没有是 Label。
	InsertText string
	// Snippet 为 true 时 InsertText 是 LSP 片段语法（同 VS Code 片段：$1、${1:默认}、$0、\ 转义；
	// internal/snippets 能展开这些，选项 ${1|a,b|} 和变量 $TM_xxx 它会原样留下）。
	Snippet bool
	// Start、End 是要替换掉的范围（InsertReplaceEdit 时是插入范围）；ReplaceEnd 是替换范围的结尾
	// （InsertReplaceEdit 才有，否则等于 End）。服务器没给 textEdit 时三个都是 -1，调用方自己按光标前的单词替换。
	Start, End, ReplaceEnd int
	// AdditionalEdits 是选中时一起做的别处改动（如自动加 import），不和主改动重叠。
	AdditionalEdits []Edit
	CommitChars     []string
	Preselect       bool
	Deprecated      bool
	// Data 是服务器的 data 原文（Resolve 时带回去）。
	Data json.RawMessage

	raw  json.RawMessage // 线上原样（带上 itemDefaults 的 data），Resolve 发它
	text Text            // 请求那份文本：Resolve 回来的范围按它换算
	enc  Encoding
	ss   *session
}

// completionItemWire 是线上的 CompletionItem。
type completionItemWire struct {
	Label        string `json:"label"`
	LabelDetails *struct {
		Detail      string `json:"detail"`
		Description string `json:"description"`
	} `json:"labelDetails"`
	Kind                int             `json:"kind"`
	Tags                []int           `json:"tags"`
	Detail              string          `json:"detail"`
	Documentation       json.RawMessage `json:"documentation"`
	Deprecated          bool            `json:"deprecated"`
	Preselect           bool            `json:"preselect"`
	SortText            string          `json:"sortText"`
	FilterText          string          `json:"filterText"`
	InsertText          *string         `json:"insertText"`
	InsertTextFormat    int             `json:"insertTextFormat"`
	TextEdit            json.RawMessage `json:"textEdit"`
	TextEditText        *string         `json:"textEditText"`
	AdditionalTextEdits []TextEdit      `json:"additionalTextEdits"`
	CommitCharacters    []string        `json:"commitCharacters"`
	Data                json.RawMessage `json:"data"`
}

// editWire 是 TextEdit | InsertReplaceEdit（也用于 itemDefaults.editRange：Range | {insert, replace}）。
type editWire struct {
	Range   *Range `json:"range"`
	Insert  *Range `json:"insert"`
	Replace *Range `json:"replace"`
	NewText string `json:"newText"`
}

// itemDefaults 是 CompletionList.itemDefaults。
type itemDefaults struct {
	CommitCharacters []string        `json:"commitCharacters"`
	EditRange        json.RawMessage `json:"editRange"`
	InsertTextFormat int             `json:"insertTextFormat"`
	Data             json.RawMessage `json:"data"`
}

// isNull 是 JSON 里没有这个值或为 null。
func isNull(b json.RawMessage) bool {
	s := strings.TrimSpace(string(b))
	return s == "" || s == "null"
}

// docOf 解 string | MarkupContent 形状的文档（补全、签名用）：字符串算 plaintext。
func docOf(b json.RawMessage) MarkupContent {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" {
		return MarkupContent{Kind: "plaintext"}
	}
	if s[0] == '"' {
		var v string
		json.Unmarshal(b, &v)
		return MarkupContent{Kind: "plaintext", Value: v}
	}
	var mc MarkupContent
	if json.Unmarshal(b, &mc) != nil || mc.Kind == "" {
		mc.Kind = "plaintext"
	}
	return mc
}

// offs 把 Position 换成 t 里的字节偏移；同一个位置只算一次（补全项的范围大多一样）。
type offs struct {
	t    Text
	enc  Encoding
	memo map[Position]int
}

func (o *offs) of(p Position) int {
	if v, ok := o.memo[p]; ok {
		return v
	}
	if o.memo == nil {
		o.memo = map[Position]int{}
	}
	v := ToOff(o.t, p, o.enc)
	o.memo[p] = v
	return v
}

func (o *offs) edits(in []TextEdit) []Edit {
	if len(in) == 0 {
		return nil
	}
	out := make([]Edit, len(in))
	for i, e := range in {
		a, b := o.of(e.Range.Start), o.of(e.Range.End)
		out[i] = Edit{Start: a, End: max(a, b), NewText: e.NewText}
	}
	return out
}

// decodeCompletion 解 textDocument/completion 的回复：null、CompletionItem[]、CompletionList 都行。
// 范围按 t（请求那份文本）和 enc 换成字节偏移。
func decodeCompletion(b json.RawMessage, t Text, enc Encoding) (incomplete bool, items []CompletionItem, err error) {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" {
		return false, nil, nil
	}
	var raws []json.RawMessage
	var defs *itemDefaults
	if s[0] == '[' {
		if err := json.Unmarshal(b, &raws); err != nil {
			return false, nil, err
		}
	} else {
		var list struct {
			IsIncomplete bool              `json:"isIncomplete"`
			ItemDefaults *itemDefaults     `json:"itemDefaults"`
			Items        []json.RawMessage `json:"items"`
		}
		if err := json.Unmarshal(b, &list); err != nil {
			return false, nil, err
		}
		incomplete, raws, defs = list.IsIncomplete, list.Items, list.ItemDefaults
	}
	o := &offs{t: t, enc: enc}
	var defEdit *editWire
	if defs != nil && !isNull(defs.EditRange) {
		var r Range
		var ir editWire
		// editRange 是 Range 或 {insert, replace}
		if json.Unmarshal(defs.EditRange, &ir) == nil && ir.Insert != nil && ir.Replace != nil {
			defEdit = &editWire{Insert: ir.Insert, Replace: ir.Replace}
		} else if json.Unmarshal(defs.EditRange, &r) == nil {
			defEdit = &editWire{Range: &r}
		}
	}
	items = make([]CompletionItem, 0, len(raws))
	for _, raw := range raws {
		var w completionItemWire
		if err := json.Unmarshal(raw, &w); err != nil {
			return false, nil, err
		}
		if defs != nil {
			if w.InsertTextFormat == 0 {
				w.InsertTextFormat = defs.InsertTextFormat
			}
			if w.CommitCharacters == nil {
				w.CommitCharacters = defs.CommitCharacters
			}
			if isNull(w.Data) && !isNull(defs.Data) {
				w.Data = defs.Data
				raw = withField(raw, "data", defs.Data)
			}
			if isNull(w.TextEdit) && defEdit != nil {
				e := *defEdit
				// textEditText，没有时 insertText，再没有用 label
				e.NewText = w.Label
				if w.TextEditText != nil {
					e.NewText = *w.TextEditText
				} else if w.InsertText != nil {
					e.NewText = *w.InsertText
				}
				w.TextEdit, _ = json.Marshal(e)
			}
		}
		it := itemOf(w, o)
		it.raw, it.text, it.enc = raw, t, enc
		items = append(items, it)
	}
	return incomplete, items, nil
}

// withField 给 JSON 对象 raw 加上（或换掉）一个字段。
func withField(raw json.RawMessage, key string, val json.RawMessage) json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return raw
	}
	m[key] = val
	out, err := json.Marshal(m)
	if err != nil {
		return raw
	}
	return out
}

// itemOf 把线上的补全项换成 CompletionItem（不含 raw / text / enc / ss）。
func itemOf(w completionItemWire, o *offs) CompletionItem {
	it := CompletionItem{
		Label: w.Label, Kind: CompletionItemKind(w.Kind), Detail: w.Detail, Documentation: docOf(w.Documentation),
		SortText: w.SortText, FilterText: w.FilterText, Snippet: w.InsertTextFormat == 2,
		Start: -1, End: -1, ReplaceEnd: -1, CommitChars: w.CommitCharacters, Preselect: w.Preselect,
		Deprecated:      w.Deprecated || slices.Contains(w.Tags, tagDeprecated),
		AdditionalEdits: o.edits(w.AdditionalTextEdits),
	}
	if !isNull(w.Data) {
		it.Data = w.Data
	}
	if w.LabelDetails != nil {
		it.LabelDetail, it.LabelDescription = w.LabelDetails.Detail, w.LabelDetails.Description
	}
	if it.SortText == "" {
		it.SortText = w.Label
	}
	if it.FilterText == "" {
		it.FilterText = w.Label
	}
	it.InsertText = w.Label
	if w.InsertText != nil {
		it.InsertText = *w.InsertText
	}
	if !isNull(w.TextEdit) {
		var e editWire
		if json.Unmarshal(w.TextEdit, &e) == nil {
			it.InsertText = e.NewText
			switch {
			case e.Range != nil:
				it.Start, it.End = o.of(e.Range.Start), o.of(e.Range.End)
				it.End = max(it.Start, it.End)
				it.ReplaceEnd = it.End
			case e.Insert != nil && e.Replace != nil:
				it.Start, it.End = o.of(e.Insert.Start), o.of(e.Insert.End)
				it.End = max(it.Start, it.End)
				it.ReplaceEnd = max(it.End, o.of(e.Replace.End))
			}
		}
	}
	return it
}

// mergeResolved 把 completionItem/resolve 的回复并进 orig：回复里有的字段换掉，没有的留着。
func mergeResolved(orig CompletionItem, b json.RawMessage) (CompletionItem, error) {
	if isNull(b) {
		return orig, nil
	}
	var w completionItemWire
	if err := json.Unmarshal(b, &w); err != nil {
		return orig, err
	}
	o := &offs{t: orig.text, enc: orig.enc}
	out := orig
	if w.Detail != "" {
		out.Detail = w.Detail
	}
	if !isNull(w.Documentation) {
		out.Documentation = docOf(w.Documentation)
	}
	if w.AdditionalTextEdits != nil {
		out.AdditionalEdits = o.edits(w.AdditionalTextEdits)
	}
	if w.CommitCharacters != nil {
		out.CommitChars = w.CommitCharacters
	}
	if !isNull(w.TextEdit) || w.InsertText != nil {
		n := itemOf(w, o)
		out.InsertText, out.Start, out.End, out.ReplaceEnd = n.InsertText, n.Start, n.End, n.ReplaceEnd
		if !isNull(w.TextEdit) || w.InsertTextFormat != 0 {
			out.Snippet = n.Snippet
		}
		if n.Start < 0 && orig.Start >= 0 {
			// 回复只换了 insertText：范围照旧
			out.Start, out.End, out.ReplaceEnd = orig.Start, orig.End, orig.ReplaceEnd
		}
	}
	if !isNull(w.Data) {
		out.Data = w.Data
	}
	return out, nil
}

// ---- 签名帮助 ----

// SignatureHelp 是签名帮助的结果；Signatures 为空是没有（光标不在调用里）。
type SignatureHelp struct {
	Holder     any
	Version    uint64
	Signatures []Signature
	// Active 是当前的签名（Signatures 的下标）；ActiveParam 是它的当前参数（-1 是没有）。
	Active, ActiveParam int
}

// Signature 是一个签名。
type Signature struct {
	Label         string
	Documentation MarkupContent
	Params        []Parameter
	// ActiveParam 是这个签名的当前参数（Params 的下标），-1 是没有（超出参数个数，或没有参数）。
	ActiveParam int
}

// Parameter 是签名里的一个参数。
type Parameter struct {
	Label string
	// Start、End 是参数在 Signature.Label 里的字节偏移；找不到时都是 -1。
	Start, End    int
	Documentation MarkupContent
}

type signatureHelpWire struct {
	Signatures []struct {
		Label         string          `json:"label"`
		Documentation json.RawMessage `json:"documentation"`
		Parameters    []struct {
			Label         json.RawMessage `json:"label"`
			Documentation json.RawMessage `json:"documentation"`
		} `json:"parameters"`
		ActiveParameter *int `json:"activeParameter"`
	} `json:"signatures"`
	ActiveSignature *int `json:"activeSignature"`
	ActiveParameter *int `json:"activeParameter"`
}

// unitOff 是字符串 s 里第 n 个码元（按 enc 数）处的字节偏移；超过结尾时是 len(s)。
func unitOff(s string, n int, enc Encoding) int {
	if n <= 0 {
		return 0
	}
	if enc == UTF8 {
		n = min(n, len(s))
		for n > 0 && n < len(s) && !utf8.RuneStart(s[n]) {
			n--
		}
		return n
	}
	u := 0
	for i := 0; i < len(s); {
		r, w := utf8.DecodeRuneInString(s[i:])
		if u >= n {
			return i
		}
		u += units16(r)
		i += w
	}
	return len(s)
}

// decodeSignatureHelp 解 textDocument/signatureHelp 的回复（null 是没有）。参数标签的 [start, end] 按 enc 数。
func decodeSignatureHelp(b json.RawMessage, enc Encoding) (sigs []Signature, active int, err error) {
	if isNull(b) {
		return nil, 0, nil
	}
	var w signatureHelpWire
	if err := json.Unmarshal(b, &w); err != nil {
		return nil, 0, err
	}
	for _, ws := range w.Signatures {
		sg := Signature{Label: ws.Label, Documentation: docOf(ws.Documentation)}
		from := 0 // 字符串形状的参数标签从上一个参数后面找（同名参数不认错）
		for _, wp := range ws.Parameters {
			p := Parameter{Start: -1, End: -1, Documentation: docOf(wp.Documentation)}
			var str string
			var pair []int
			switch {
			case json.Unmarshal(wp.Label, &str) == nil:
				p.Label = str
				if i := strings.Index(ws.Label[from:], str); str != "" && i >= 0 {
					p.Start, p.End = from+i, from+i+len(str)
					from = p.End
				}
			case json.Unmarshal(wp.Label, &pair) == nil && len(pair) == 2:
				a, z := unitOff(ws.Label, pair[0], enc), unitOff(ws.Label, pair[1], enc)
				if a <= z {
					p.Start, p.End, p.Label = a, z, ws.Label[a:z]
					from = z
				}
			}
			sg.Params = append(sg.Params, p)
		}
		ap := w.ActiveParameter
		if ws.ActiveParameter != nil {
			ap = ws.ActiveParameter
		}
		switch {
		case len(sg.Params) == 0:
			sg.ActiveParam = -1
		case ap == nil:
			sg.ActiveParam = 0
		case *ap < 0 || *ap >= len(sg.Params):
			sg.ActiveParam = -1 // 多打了参数：哪个都不高亮
		default:
			sg.ActiveParam = *ap
		}
		sigs = append(sigs, sg)
	}
	if w.ActiveSignature != nil && *w.ActiveSignature >= 0 && *w.ActiveSignature < len(sigs) {
		active = *w.ActiveSignature
	}
	return sigs, active, nil
}

// ---- 文档符号 ----

// DocumentSymbols 是文档符号的结果：一棵树（扁平的 SymbolInformation 也按范围嵌套成树）。
type DocumentSymbols struct {
	Holder  any
	Version uint64
	Symbols []Symbol
}

// Symbol 是一个符号。偏移是请求那份文本里的字节偏移：[Start, End) 是整个定义，[SelStart, SelEnd) 是名字。
type Symbol struct {
	Name, Detail     string
	Kind             SymbolKind
	Deprecated       bool
	Start, End       int
	SelStart, SelEnd int
	Children         []Symbol
}

type symbolWire struct {
	Name           string       `json:"name"`
	Detail         string       `json:"detail"`
	Kind           int          `json:"kind"`
	Tags           []int        `json:"tags"`
	Deprecated     bool         `json:"deprecated"`
	Range          *Range       `json:"range"`
	SelectionRange *Range       `json:"selectionRange"`
	Children       []symbolWire `json:"children"`
	Location       *struct {
		URI   DocumentURI `json:"uri"`
		Range *Range      `json:"range"`
	} `json:"location"`
	ContainerName string `json:"containerName"`
}

func (w symbolWire) deprecated() bool { return w.Deprecated || slices.Contains(w.Tags, tagDeprecated) }

// decodeDocumentSymbols 解 textDocument/documentSymbol 的回复：DocumentSymbol[]（层级）或 SymbolInformation[]
// （扁平，只留 uri 是 uri 的，按范围包含关系嵌套）。
func decodeDocumentSymbols(b json.RawMessage, uri DocumentURI, t Text, enc Encoding) ([]Symbol, error) {
	if isNull(b) {
		return nil, nil
	}
	var ws []symbolWire
	if err := json.Unmarshal(b, &ws); err != nil {
		return nil, err
	}
	o := &offs{t: t, enc: enc}
	flat := false
	for _, w := range ws {
		if w.Location != nil {
			flat = true
			break
		}
	}
	if !flat {
		return treeOf(ws, o), nil
	}
	var all []Symbol
	for _, w := range ws {
		if w.Location == nil || w.Location.Range == nil || (w.Location.URI != uri && !sameFile(w.Location.URI, uri)) {
			continue
		}
		a, z := o.of(w.Location.Range.Start), o.of(w.Location.Range.End)
		z = max(a, z)
		sym := Symbol{Name: w.Name, Kind: SymbolKind(w.Kind), Deprecated: w.deprecated(), Start: a, End: z, SelStart: a, SelEnd: a}
		// 名字在范围里第一次出现的地方当选中范围
		if i := strings.Index(t.Slice(a, z), w.Name); w.Name != "" && i >= 0 {
			sym.SelStart, sym.SelEnd = a+i, a+i+len(w.Name)
		}
		all = append(all, sym)
	}
	return nest(all), nil
}

// sameFile 是两个 file URI 指同一个路径（转义写法不同时）。
func sameFile(a, b DocumentURI) bool {
	pa, ok1 := a.Path()
	pb, ok2 := b.Path()
	return ok1 && ok2 && pa == pb
}

func treeOf(ws []symbolWire, o *offs) []Symbol {
	if len(ws) == 0 {
		return nil
	}
	out := make([]Symbol, 0, len(ws))
	for _, w := range ws {
		var r, sel Range
		if w.Range != nil {
			r = *w.Range
		}
		sel = r
		if w.SelectionRange != nil {
			sel = *w.SelectionRange
		}
		a, z := o.of(r.Start), o.of(r.End)
		sa, sz := o.of(sel.Start), o.of(sel.End)
		out = append(out, Symbol{
			Name: w.Name, Detail: w.Detail, Kind: SymbolKind(w.Kind), Deprecated: w.deprecated(),
			Start: a, End: max(a, z), SelStart: sa, SelEnd: max(sa, sz), Children: treeOf(w.Children, o),
		})
	}
	slices.SortStableFunc(out, func(x, y Symbol) int { return x.Start - y.Start })
	return out
}

// nest 把扁平的符号按范围包含关系嵌套：先按开头升序、结尾降序排，再用栈。
func nest(all []Symbol) []Symbol {
	slices.SortStableFunc(all, func(x, y Symbol) int {
		if x.Start != y.Start {
			return x.Start - y.Start
		}
		return y.End - x.End
	})
	type frame struct {
		sym  Symbol
		kids []Symbol
	}
	var roots []Symbol
	var stack []frame
	pop := func() {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		f.sym.Children = f.kids
		if len(stack) == 0 {
			roots = append(roots, f.sym)
		} else {
			stack[len(stack)-1].kids = append(stack[len(stack)-1].kids, f.sym)
		}
	}
	for _, s := range all {
		for len(stack) > 0 && !(s.Start >= stack[len(stack)-1].sym.Start && s.End <= stack[len(stack)-1].sym.End) {
			pop()
		}
		stack = append(stack, frame{sym: s})
	}
	for len(stack) > 0 {
		pop()
	}
	return roots
}

// ---- 工作区符号 ----

// WorkspaceSymbols 是 workspace/symbol 的结果。
type WorkspaceSymbols struct {
	// Encoding 是 Range 的 Character 的数法：目标文件可能没打开，用它的文本 ToOff 换算。
	Encoding Encoding
	Symbols  []WorkspaceSymbol
}

// WorkspaceSymbol 是一个工作区符号。
type WorkspaceSymbol struct {
	Name      string
	Kind      SymbolKind
	Container string
	URI       DocumentURI
	Path      string // URI 的路径；不是 file URI 时为 ""
	// Range 是符号的位置（LSP 的行列）；HasRange 为 false 时服务器只给了文件（WorkspaceSymbol 的 location 可以只有 uri）。
	Range      Range
	HasRange   bool
	Deprecated bool
}

// maxWorkspaceSymbols 是 workspace/symbol 最多留几个（空查询时服务器可能给很多）。
const maxWorkspaceSymbols = 1000

// decodeWorkspaceSymbols 解 workspace/symbol 的回复：null、SymbolInformation[]、WorkspaceSymbol[]。
func decodeWorkspaceSymbols(b json.RawMessage) ([]WorkspaceSymbol, error) {
	if isNull(b) {
		return nil, nil
	}
	var ws []symbolWire
	if err := json.Unmarshal(b, &ws); err != nil {
		return nil, err
	}
	out := make([]WorkspaceSymbol, 0, min(len(ws), maxWorkspaceSymbols))
	for _, w := range ws {
		if len(out) == maxWorkspaceSymbols {
			break
		}
		if w.Location == nil {
			continue
		}
		s := WorkspaceSymbol{Name: w.Name, Kind: SymbolKind(w.Kind), Container: w.ContainerName, URI: w.Location.URI, Deprecated: w.deprecated()}
		if p, ok := s.URI.Path(); ok {
			s.Path = p
		}
		if w.Location.Range != nil {
			s.Range, s.HasRange = *w.Location.Range, true
		}
		out = append(out, s)
	}
	return out, nil
}
