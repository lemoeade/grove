package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// 补全、签名、符号、引用结果的解码：每种形状（包括少见的）一张表。

func TestDecodeCompletion(t *testing.T) {
	// 第 1 行是 "\tfmt.Pr😀x"：😀 在 utf-16 里占两个码元
	text := TextOf("package main\n\tfmt.Pr😀x\n")
	line1 := text.LineStart(1)
	cases := []struct {
		name       string
		json       string
		enc        Encoding
		incomplete bool
		check      func(t *testing.T, items []CompletionItem)
	}{
		{name: "null", json: `null`, check: func(t *testing.T, items []CompletionItem) {
			if len(items) != 0 {
				t.Fatal(items)
			}
		}},
		{name: "数组，只有 label", json: `[{"label":"Println"}]`, check: func(t *testing.T, items []CompletionItem) {
			it := items[0]
			if it.Label != "Println" || it.InsertText != "Println" || it.SortText != "Println" || it.FilterText != "Println" ||
				it.Start != -1 || it.End != -1 || it.ReplaceEnd != -1 || it.Snippet || it.Documentation.Value != "" {
				t.Fatalf("%+v", it)
			}
		}},
		{name: "insertText 和片段", json: `[{"label":"Println","insertText":"Println(${1:a})$0","insertTextFormat":2,"kind":3,"tags":[1]}]`,
			check: func(t *testing.T, items []CompletionItem) {
				it := items[0]
				if it.InsertText != "Println(${1:a})$0" || !it.Snippet || it.Kind != CompletionFunction || !it.Deprecated {
					t.Fatalf("%+v", it)
				}
			}},
		{name: "TextEdit utf-16", enc: UTF16,
			json: `[{"label":"Println","textEdit":{"range":{"start":{"line":1,"character":5},"end":{"line":1,"character":9}},"newText":"Println"}}]`,
			check: func(t *testing.T, items []CompletionItem) {
				it := items[0]
				// 第 5 个码元是 P；第 9 个是 😀 之后（P r 😀😀）
				if it.Start != line1+5 || it.End != line1+5+2+4 || it.ReplaceEnd != it.End || it.InsertText != "Println" {
					t.Fatalf("%+v（行首 %d）", it, line1)
				}
			}},
		{name: "TextEdit utf-8", enc: UTF8,
			json: `[{"label":"x","textEdit":{"range":{"start":{"line":1,"character":5},"end":{"line":1,"character":11}},"newText":"x"}}]`,
			check: func(t *testing.T, items []CompletionItem) {
				if it := items[0]; it.Start != line1+5 || it.End != line1+11 {
					t.Fatalf("%+v", it)
				}
			}},
		{name: "InsertReplaceEdit", enc: UTF8,
			json: `[{"label":"Print","textEdit":{"insert":{"start":{"line":1,"character":5},"end":{"line":1,"character":7}},"replace":{"start":{"line":1,"character":5},"end":{"line":1,"character":11}},"newText":"Print"}}]`,
			check: func(t *testing.T, items []CompletionItem) {
				if it := items[0]; it.Start != line1+5 || it.End != line1+7 || it.ReplaceEnd != line1+11 {
					t.Fatalf("%+v", it)
				}
			}},
		{name: "附加改动、文档、提交字符、data", enc: UTF8,
			json: `[{"label":"Join","detail":"func(...)","documentation":"plain doc","additionalTextEdits":[{"range":{"start":{"line":1,"character":0},"end":{"line":1,"character":0}},"newText":"import \"strings\"\n"}],"commitCharacters":["("],"preselect":true,"data":{"id":7},"labelDetails":{"detail":"(elems []string, sep string)","description":"strings"}}]`,
			check: func(t *testing.T, items []CompletionItem) {
				it := items[0]
				if it.Detail != "func(...)" || it.Documentation != (MarkupContent{Kind: "plaintext", Value: "plain doc"}) ||
					len(it.AdditionalEdits) != 1 || it.AdditionalEdits[0] != (Edit{Start: line1, End: line1, NewText: "import \"strings\"\n"}) ||
					!slices.Equal(it.CommitChars, []string{"("}) || !it.Preselect || string(it.Data) != `{"id":7}` ||
					it.LabelDetail != "(elems []string, sep string)" || it.LabelDescription != "strings" {
					t.Fatalf("%+v", it)
				}
			}},
		{name: "MarkupContent 文档", json: `[{"label":"a","documentation":{"kind":"markdown","value":"**b**"}}]`,
			check: func(t *testing.T, items []CompletionItem) {
				if d := items[0].Documentation; d.Kind != "markdown" || d.Value != "**b**" {
					t.Fatal(d)
				}
			}},
		{name: "CompletionList 不全", incomplete: true, json: `{"isIncomplete":true,"items":[{"label":"a"},{"label":"b"}]}`,
			check: func(t *testing.T, items []CompletionItem) {
				if len(items) != 2 || items[1].Label != "b" {
					t.Fatal(items)
				}
			}},
		{name: "itemDefaults：editRange、格式、提交字符、data", enc: UTF8,
			json: `{"isIncomplete":false,"itemDefaults":{"editRange":{"start":{"line":1,"character":5},"end":{"line":1,"character":7}},"insertTextFormat":2,"commitCharacters":["."],"data":{"d":1}},
			"items":[{"label":"Print"},{"label":"Printf","textEditText":"Printf($1)","data":{"own":true}},{"label":"Sprint","insertTextFormat":1,"commitCharacters":[]}]}`,
			check: func(t *testing.T, items []CompletionItem) {
				a, b, c := items[0], items[1], items[2]
				if a.Start != line1+5 || a.End != line1+7 || a.InsertText != "Print" || !a.Snippet ||
					!slices.Equal(a.CommitChars, []string{"."}) || string(a.Data) != `{"d":1}` {
					t.Fatalf("a %+v", a)
				}
				// 默认的 data 延迟在 resolvePayload 时才并进原文：解码时不逐项重编 JSON
				if string(a.defData) != `{"d":1}` {
					t.Fatalf("a.defData %s", a.defData)
				}
				var raw map[string]json.RawMessage
				json.Unmarshal(a.resolvePayload(), &raw)
				if string(raw["data"]) != `{"d":1}` {
					t.Fatalf("a.resolvePayload %s", a.resolvePayload())
				}
				if b.InsertText != "Printf($1)" || string(b.Data) != `{"own":true}` || len(b.defData) != 0 {
					t.Fatalf("b %+v", b)
				}
				if c.Snippet || len(c.CommitChars) != 0 || c.CommitChars == nil {
					t.Fatalf("c %+v", c)
				}
			}},
		{name: "itemDefaults：insert/replace", enc: UTF8,
			json: `{"itemDefaults":{"editRange":{"insert":{"start":{"line":1,"character":5},"end":{"line":1,"character":6}},"replace":{"start":{"line":1,"character":5},"end":{"line":1,"character":7}}}},"items":[{"label":"P"}]}`,
			check: func(t *testing.T, items []CompletionItem) {
				if it := items[0]; it.Start != line1+5 || it.End != line1+6 || it.ReplaceEnd != line1+7 {
					t.Fatalf("%+v", it)
				}
			}},
		{name: "范围超出文本：截到行尾", enc: UTF16,
			json: `[{"label":"a","textEdit":{"range":{"start":{"line":1,"character":2},"end":{"line":1,"character":99}},"newText":"a"}}]`,
			check: func(t *testing.T, items []CompletionItem) {
				if it := items[0]; it.Start != line1+2 || it.End != text.LineEnd(1) {
					t.Fatalf("%+v", it)
				}
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			enc := c.enc
			if enc == "" {
				enc = UTF16
			}
			inc, items, err := decodeCompletion(json.RawMessage(c.json), text, enc)
			if err != nil {
				t.Fatal(err)
			}
			if inc != c.incomplete {
				t.Fatalf("incomplete %v", inc)
			}
			for _, it := range items {
				if it.raw == nil || it.text == nil {
					t.Fatal("没留原文 / 文本")
				}
			}
			c.check(t, items)
		})
	}
	if _, _, err := decodeCompletion(json.RawMessage(`"nope"`), text, UTF8); err == nil {
		t.Fatal("字符串应该解不开")
	}
}

func TestMergeResolved(t *testing.T) {
	text := TextOf("package main\nfoo\n")
	_, items, err := decodeCompletion(json.RawMessage(`[{"label":"foo","textEdit":{"range":{"start":{"line":1,"character":0},"end":{"line":1,"character":3}},"newText":"foo"},"data":1}]`), text, UTF16)
	if err != nil {
		t.Fatal(err)
	}
	orig := items[0]
	got, err := mergeResolved(orig, json.RawMessage(`{"label":"foo","detail":"d","documentation":{"kind":"markdown","value":"doc"},
		"additionalTextEdits":[{"range":{"start":{"line":1,"character":0},"end":{"line":1,"character":0}},"newText":"import \"x\"\n"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got.Detail != "d" || got.Documentation.Value != "doc" || len(got.AdditionalEdits) != 1 ||
		got.AdditionalEdits[0].Start != text.LineStart(1) || got.Start != orig.Start || got.End != orig.End || got.InsertText != "foo" {
		t.Fatalf("%+v", got)
	}
	// 回复只换了 insertText：范围照旧
	got, _ = mergeResolved(orig, json.RawMessage(`{"label":"foo","insertText":"foo()"}`))
	if got.InsertText != "foo()" || got.Start != orig.Start || got.End != orig.End {
		t.Fatalf("%+v", got)
	}
	// null：原样
	if got, _ := mergeResolved(orig, nil); got.Detail != "" || got.Label != "foo" {
		t.Fatalf("%+v", got)
	}
}

func TestDecodeSignatureHelp(t *testing.T) {
	cases := []struct {
		name   string
		json   string
		enc    Encoding
		active int
		check  func(t *testing.T, sigs []Signature)
	}{
		{name: "null", json: `null`, check: func(t *testing.T, sigs []Signature) {
			if sigs != nil {
				t.Fatal(sigs)
			}
		}},
		{name: "字符串标签", json: `{"signatures":[{"label":"f(a int, b int)","parameters":[{"label":"a int"},{"label":"b int"}]}],"activeSignature":0,"activeParameter":1}`,
			check: func(t *testing.T, sigs []Signature) {
				s := sigs[0]
				if s.ActiveParam != 1 || s.Params[0].Start != 2 || s.Params[0].End != 7 || s.Params[1].Start != 9 || s.Params[1].Label != "b int" {
					t.Fatalf("%+v", s)
				}
			}},
		{name: "同名参数按顺序找", json: `{"signatures":[{"label":"f(x, x)","parameters":[{"label":"x"},{"label":"x"}]}]}`,
			check: func(t *testing.T, sigs []Signature) {
				s := sigs[0]
				if s.Params[0].Start != 2 || s.Params[1].Start != 5 || s.ActiveParam != 0 {
					t.Fatalf("%+v", s)
				}
			}},
		{name: "偏移 utf-16", enc: UTF16,
			// "f(名前 string, 😀 int)"：名前 是 2 个码元，😀 是 2 个
			json: `{"signatures":[{"label":"f(名前 string, 😀 int)","parameters":[{"label":[2,11]},{"label":[13,19]}],"documentation":"plain"}],"activeParameter":1}`,
			check: func(t *testing.T, sigs []Signature) {
				s := sigs[0]
				if s.Params[0].Label != "名前 string" || s.Params[1].Label != "😀 int" || s.ActiveParam != 1 ||
					s.Documentation != (MarkupContent{Kind: "plaintext", Value: "plain"}) {
					t.Fatalf("%+v", s)
				}
			}},
		{name: "偏移 utf-8", enc: UTF8,
			json: `{"signatures":[{"label":"f(名前 string)","parameters":[{"label":[2,15]}]}]}`,
			check: func(t *testing.T, sigs []Signature) {
				if p := sigs[0].Params[0]; p.Label != "名前 string" || p.Start != 2 || p.End != 15 {
					t.Fatalf("%+v", p)
				}
			}},
		{name: "多个签名、各自的当前参数", active: 1,
			json: `{"signatures":[{"label":"f()","parameters":[]},{"label":"f(a, b)","parameters":[{"label":"a"},{"label":"b"}],"activeParameter":1}],"activeSignature":1,"activeParameter":0}`,
			check: func(t *testing.T, sigs []Signature) {
				if sigs[0].ActiveParam != -1 || sigs[1].ActiveParam != 1 {
					t.Fatalf("%+v", sigs)
				}
			}},
		{name: "超出参数个数", json: `{"signatures":[{"label":"f(a)","parameters":[{"label":"a"}]}],"activeParameter":3}`,
			check: func(t *testing.T, sigs []Signature) {
				if sigs[0].ActiveParam != -1 {
					t.Fatalf("%+v", sigs)
				}
			}},
		{name: "activeSignature 越界当 0", json: `{"signatures":[{"label":"f()"}],"activeSignature":5}`,
			check: func(t *testing.T, sigs []Signature) {}},
		{name: "参数标签找不到", json: `{"signatures":[{"label":"f(a)","parameters":[{"label":"zzz","documentation":{"kind":"markdown","value":"**z**"}}]}]}`,
			check: func(t *testing.T, sigs []Signature) {
				if p := sigs[0].Params[0]; p.Start != -1 || p.End != -1 || p.Label != "zzz" || p.Documentation.Value != "**z**" {
					t.Fatalf("%+v", p)
				}
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			enc := c.enc
			if enc == "" {
				enc = UTF16
			}
			sigs, active, err := decodeSignatureHelp(json.RawMessage(c.json), enc)
			if err != nil {
				t.Fatal(err)
			}
			if active != c.active {
				t.Fatalf("active %d", active)
			}
			c.check(t, sigs)
		})
	}
}

func TestDecodeDocumentSymbols(t *testing.T) {
	src := "package p\n\ntype T struct {\n\tA int\n}\n\nfunc (t T) M() {}\n\nfunc 函数() {}\n"
	text := TextOf(src)
	uri := DocumentURI("file:///x/a.go")
	off := func(sub string) int { return strings.Index(src, sub) }
	t.Run("层级", func(t *testing.T) {
		js := `[{"name":"函数","kind":12,"range":{"start":{"line":8,"character":0},"end":{"line":8,"character":13}},"selectionRange":{"start":{"line":8,"character":5},"end":{"line":8,"character":7}}},
		{"name":"T","detail":"struct{...}","kind":23,"tags":[1],"range":{"start":{"line":2,"character":0},"end":{"line":4,"character":1}},"selectionRange":{"start":{"line":2,"character":5},"end":{"line":2,"character":6}},
		"children":[{"name":"A","kind":8,"range":{"start":{"line":3,"character":1},"end":{"line":3,"character":6}},"selectionRange":{"start":{"line":3,"character":1},"end":{"line":3,"character":2}}}]}]`
		syms, err := decodeDocumentSymbols(json.RawMessage(js), uri, text, UTF16)
		if err != nil {
			t.Fatal(err)
		}
		// 按开头排好
		if len(syms) != 2 || syms[0].Name != "T" || syms[1].Name != "函数" {
			t.Fatalf("%+v", syms)
		}
		ty := syms[0]
		if ty.Kind != SymbolStruct || !ty.Deprecated || ty.Detail != "struct{...}" || ty.Start != off("type T") || ty.SelStart != off("T struct") ||
			ty.End != off("}\n\nfunc (t")+1 || len(ty.Children) != 1 || ty.Children[0].SelStart != off("A int") {
			t.Fatalf("%+v", ty)
		}
		if f := syms[1]; f.SelStart != off("函数") || f.SelEnd != off("函数")+len("函数") {
			t.Fatalf("%+v", f)
		}
	})
	t.Run("扁平", func(t *testing.T) {
		js := `[{"name":"M","kind":6,"location":{"uri":"file:///x/a.go","range":{"start":{"line":6,"character":0},"end":{"line":6,"character":17}}},"containerName":"T"},
		{"name":"T","kind":23,"location":{"uri":"file:///x/a.go","range":{"start":{"line":2,"character":0},"end":{"line":6,"character":17}}}},
		{"name":"A","kind":8,"location":{"uri":"file:///x/a.go","range":{"start":{"line":3,"character":1},"end":{"line":3,"character":6}}}},
		{"name":"Other","kind":12,"location":{"uri":"file:///x/b.go","range":{"start":{"line":0,"character":0},"end":{"line":0,"character":1}}}},
		{"name":"函数","kind":12,"deprecated":true,"location":{"uri":"file:///x/a.go","range":{"start":{"line":8,"character":0},"end":{"line":8,"character":13}}}}]`
		syms, err := decodeDocumentSymbols(json.RawMessage(js), uri, text, UTF16)
		if err != nil {
			t.Fatal(err)
		}
		if len(syms) != 2 || syms[0].Name != "T" || syms[1].Name != "函数" || !syms[1].Deprecated {
			t.Fatalf("%+v", syms)
		}
		ty := syms[0]
		if len(ty.Children) != 2 || ty.Children[0].Name != "A" || ty.Children[1].Name != "M" {
			t.Fatalf("%+v", ty.Children)
		}
		// 选中范围是名字在范围里第一次出现的地方
		if ty.SelStart != off("T struct") || ty.Children[1].SelStart != off("M()") || syms[1].SelStart != off("函数") {
			t.Fatalf("%+v", ty)
		}
	})
	t.Run("null 和空", func(t *testing.T) {
		for _, js := range []string{`null`, `[]`} {
			syms, err := decodeDocumentSymbols(json.RawMessage(js), uri, text, UTF8)
			if err != nil || len(syms) != 0 {
				t.Fatal(js, syms, err)
			}
		}
	})
}

func TestDecodeWorkspaceSymbols(t *testing.T) {
	js := `[{"name":"Helper","kind":12,"containerName":"util","location":{"uri":"file:///r/a.go","range":{"start":{"line":3,"character":5},"end":{"line":3,"character":11}}}},
	{"name":"Lazy","kind":5,"tags":[1],"location":{"uri":"file:///r/b.ts"}},
	{"name":"Remote","kind":12,"location":{"uri":"untitled:x"}}]`
	syms, err := decodeWorkspaceSymbols(json.RawMessage(js))
	if err != nil {
		t.Fatal(err)
	}
	if len(syms) != 3 {
		t.Fatal(syms)
	}
	a, b, c := syms[0], syms[1], syms[2]
	if a.Name != "Helper" || a.Container != "util" || a.Path != "/r/a.go" || !a.HasRange || a.Range.Start != (Position{3, 5}) || a.Kind != SymbolFunction {
		t.Fatalf("%+v", a)
	}
	if b.HasRange || !b.Deprecated || b.Path != "/r/b.ts" || b.Kind != SymbolClass {
		t.Fatalf("%+v", b)
	}
	if c.Path != "" || c.URI != "untitled:x" {
		t.Fatalf("%+v", c)
	}
	// 太多时截到 1000 个
	var many []string
	for range maxWorkspaceSymbols + 10 {
		many = append(many, `{"name":"x","kind":1,"location":{"uri":"file:///r/x"}}`)
	}
	syms, _ = decodeWorkspaceSymbols(json.RawMessage("[" + strings.Join(many, ",") + "]"))
	if len(syms) != maxWorkspaceSymbols {
		t.Fatal(len(syms))
	}
	if syms, err := decodeWorkspaceSymbols(json.RawMessage(`null`)); err != nil || syms != nil {
		t.Fatal(syms, err)
	}
}

func TestServerCapabilitiesComplete(t *testing.T) {
	var c ServerCapabilities
	js := `{"textDocumentSync":{"openClose":true,"change":2},"completionProvider":{"triggerCharacters":["."],"resolveProvider":true},
	"signatureHelpProvider":{"triggerCharacters":["(",","],"retriggerCharacters":[")"]},"referencesProvider":{"workDoneProgress":true},
	"documentSymbolProvider":true,"workspaceSymbolProvider":{"resolveProvider":false}}`
	if err := json.Unmarshal([]byte(js), &c); err != nil {
		t.Fatal(err)
	}
	if !c.CompletionProvider || !c.CompletionResolve || !slices.Equal(c.TriggerCharacters, []string{"."}) || !c.SignatureHelpProvider ||
		!slices.Equal(c.SignatureTriggers, []string{"(", ","}) || !slices.Equal(c.SignatureRetriggers, []string{")"}) ||
		!c.ReferencesProvider || !c.DocumentSymbolProvider || !c.WorkspaceSymbolProvider || c.Sync.Kind != 2 {
		t.Fatalf("%+v", c)
	}
	f := featuresOf(c, UTF8)
	if !f.Ready || !f.Completion || !f.CompletionResolve || f.SyncKind != 2 || f.Encoding != UTF8 || f.Hover {
		t.Fatalf("%+v", f)
	}
	var none ServerCapabilities
	json.Unmarshal([]byte(`{"referencesProvider":false}`), &none)
	if none.CompletionProvider || none.SignatureHelpProvider || none.ReferencesProvider || none.DocumentSymbolProvider {
		t.Fatalf("%+v", none)
	}
}

// 同一项能力有几种写法：bool、对象、null、不写；写得不对的只丢那一项的选项，不丢别的能力。
func TestServerCapabilityForms(t *testing.T) {
	for js, want := range map[string]ServerCapabilities{
		`{}`: {},
		`{"textDocumentSync":null,"hoverProvider":null,"workspace":null}`: {},
		`{"textDocumentSync":0}`:                                                            {},
		`{"textDocumentSync":1}`:                                                            {Sync: TextDocumentSync{OpenClose: true, Kind: 1}},
		`{"textDocumentSync":{"change":2,"save":true}}`:                                     {Sync: TextDocumentSync{Kind: 2, Save: true}},
		`{"textDocumentSync":{"openClose":true,"save":{"includeText":true}}}`:               {Sync: TextDocumentSync{OpenClose: true, Save: true}},
		`{"hoverProvider":false,"definitionProvider":{"workDoneProgress":true}}`:            {DefinitionProvider: true},
		`{"renameProvider":true,"codeActionProvider":{"codeActionKinds":"quickfix"}}`:       {RenameProvider: true, CodeActionProvider: true},
		`{"workspace":{"workspaceFolders":{"supported":true,"changeNotifications":"id"}}}`:  {Folders: true, FolderChanges: true},
		`{"workspace":{"workspaceFolders":{"supported":true,"changeNotifications":false}}}`: {Folders: true},
		`{"workspace":{"workspaceFolders":{"changeNotifications":true}}}`:                   {},
	} {
		var got ServerCapabilities
		if err := json.Unmarshal([]byte(js), &got); err != nil {
			t.Errorf("%s：%v", js, err)
			continue
		}
		want.PositionEncoding = UTF16
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s：\n得 %+v\n要 %+v", js, got, want)
		}
	}
	if err := json.Unmarshal([]byte(`{"textDocumentSync":"x"}`), new(ServerCapabilities)); err == nil {
		t.Error("同步方式看不懂该报错")
	}
}

func TestClientCapabilitiesComplete(t *testing.T) {
	b, _ := json.Marshal(clientCapabilities())
	var m map[string]any
	json.Unmarshal(b, &m)
	get := func(path string) any {
		var cur any = m
		for _, p := range strings.Split(path, ".") {
			cur = cur.(map[string]any)[p]
		}
		return cur
	}
	for path, want := range map[string]any{
		"textDocument.completion.completionItem.snippetSupport":                                   true,
		"textDocument.completion.completionItem.insertReplaceSupport":                             true,
		"textDocument.signatureHelp.signatureInformation.parameterInformation.labelOffsetSupport": true,
		"textDocument.documentSymbol.hierarchicalDocumentSymbolSupport":                           true,
		"workspace.didChangeWatchedFiles.dynamicRegistration":                                     true,
		"workspace.didChangeWatchedFiles.relativePatternSupport":                                  true,
		"workspace.applyEdit": true, // 只在 ExecuteCommand 的令牌内接受（见 write.go）
	} {
		if got := get(path); got != want {
			t.Errorf("%s = %v，要 %v", path, got, want)
		}
	}
	// additionalTextEdits 不留到 resolve：自动 import 在补全结果里就有
	props := get("textDocument.completion.completionItem.resolveSupport.properties").([]any)
	for _, p := range props {
		if p == "additionalTextEdits" {
			t.Fatal("additionalTextEdits 不该留到 resolve")
		}
	}
}

// TestDecodeCompletionLazyDefaults：列表的 itemDefaults 给到每一项，其中 data 到 Server.Resolve 时才写进发回去的那一项。
func TestDecodeCompletionLazyDefaults(t *testing.T) {
	txt := TextOf("package main\n\tfmt.Pr\n")
	raw := json.RawMessage(`{
		"isIncomplete": true,
		"itemDefaults": {
			"editRange": {"start":{"line":1,"character":5},"end":{"line":1,"character":7}},
			"insertTextFormat": 2,
			"commitCharacters": ["."],
			"data": {"fromDefault": 42}
		},
		"items": [
			{"label": "Print"},
			{"label": "Printf", "textEditText": "Printf($1)", "data": {"own": 7}},
			{"label": "Println", "textEdit": {"range":{"start":{"line":1,"character":5},"end":{"line":1,"character":7}},"newText":"Println($1)"}}
		]
	}`)

	inc, items, err := decodeCompletion(raw, txt, UTF16)
	if err != nil || !inc || len(items) != 3 {
		t.Fatalf("inc=%v len=%d err=%v", inc, len(items), err)
	}
	for i, want := range []struct{ insert, data string }{
		{"Print", `{"fromDefault": 42}`}, {"Printf($1)", `{"own": 7}`}, {"Println($1)", `{"fromDefault": 42}`},
	} {
		it := items[i]
		if it.InsertText != want.insert || string(it.Data) != want.data || !it.Snippet || !slices.Equal(it.CommitChars, []string{"."}) ||
			txt.Slice(it.Start, it.End) != "Pr" || it.ReplaceEnd != it.End {
			t.Fatalf("item[%d] = %+v", i, it)
		}
	}

	// 验证 Server.Resolve 真正把延迟注入的 itemDefaults.data 发到线上
	t.Run("Resolve 延迟注入 itemDefaults.data", func(t *testing.T) {
		m := NewManager(Options{Env: func(context.Context) ([]string, error) { return nil, nil }})
		s := newServer(m, "k", Spec{Name: "ts-fake", Folders: true})
		root := t.TempDir()
		docPath := filepath.Join(root, "a.ts")
		uri := FileURI(docPath)

		conn, p := newPair(t, nil)
		ss := &session{
			ready:     true,
			enc:       UTF16,
			caps:      ServerCapabilities{CompletionProvider: true, CompletionResolve: true},
			conn:      conn,
			exited:    make(chan struct{}),
			published: map[DocumentURI]bool{},
		}
		s.mu.Lock()
		s.sess = ss
		s.docs[uri] = &docState{
			uri:     uri,
			path:    docPath,
			langID:  "typescript",
			holders: map[any]*holding{"h1": {owner: "w1", root: root, version: 1, text: txt}},
			want:    "h1",
			sender:  "h1",
			opened:  true,
			sent:    []sentSnap{{wire: 1, holder: "h1", version: 1, text: txt}},
		}
		s.mu.Unlock()

		// 服务端回：Completion 返回带 itemDefaults.data 的列表；Resolve 回显收到的 data 进 detail
		done := make(chan struct{})
		go func() {
			defer close(done)
			req1 := p.next()
			p.send(map[string]any{"jsonrpc": "2.0", "id": req1.ID, "result": raw})
			for range 2 {
				req := p.next()
				if req.Method != MethodCompletionResolve {
					t.Errorf("收到方法 %q，要 %q", req.Method, MethodCompletionResolve)
					return
				}
				var obj map[string]json.RawMessage
				json.Unmarshal(req.Params, &obj)
				p.send(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result":  map[string]any{"label": "ok", "detail": string(obj["data"])},
				})
			}
		}()

		doc := Doc{Owner: "w1", Holder: "h1", Path: docPath, Root: root, Version: 1, Text: txt}
		comp, err := s.Completion(context.Background(), doc, txt.LineStart(1)+7, CompletionTrigger{})
		if err != nil || len(comp.Items) != 3 {
			t.Fatalf("Completion: %+v %v", comp, err)
		}
		// 第 0 项未带自身 data：解码时 raw 里不注入，Resolve 时才带回 {"fromDefault":42}
		if strings.Contains(string(comp.Items[0].raw), "fromDefault") {
			t.Fatalf("解码阶段不应提前改写 raw：%s", comp.Items[0].raw)
		}
		r0, err := s.Resolve(context.Background(), comp.Items[0])
		if err != nil || r0.Detail != `{"fromDefault":42}` {
			t.Fatalf("Resolve 默认 data 失败：detail=%q err=%v", r0.Detail, err)
		}
		// 第 1 项带自身 data：Resolve 保持自身 data
		r1, err := s.Resolve(context.Background(), comp.Items[1])
		if err != nil || r1.Detail != `{"own":7}` {
			t.Fatalf("Resolve 自身 data 失败：detail=%q err=%v", r1.Detail, err)
		}
		<-done
	})

	// 不支持 CompletionResolve 的服务器：Completion 不保留 raw，且 Resolve 仍返回 ErrUnsupported
	t.Run("无 CompletionResolve 仍返 ErrUnsupported", func(t *testing.T) {
		m := NewManager(Options{Env: func(context.Context) ([]string, error) { return nil, nil }})
		s := newServer(m, "k", Spec{Name: "gopls-fake", Folders: true})
		root := t.TempDir()
		docPath := filepath.Join(root, "a.go")
		uri := FileURI(docPath)

		conn, p := newPair(t, nil)
		ss := &session{
			ready:     true,
			enc:       UTF8,
			caps:      ServerCapabilities{CompletionProvider: true, CompletionResolve: false},
			conn:      conn,
			exited:    make(chan struct{}),
			published: map[DocumentURI]bool{},
		}
		s.mu.Lock()
		s.sess = ss
		s.docs[uri] = &docState{
			uri:     uri,
			path:    docPath,
			langID:  "go",
			holders: map[any]*holding{"h1": {owner: "w1", root: root, version: 1, text: txt}},
			want:    "h1",
			sender:  "h1",
			opened:  true,
			sent:    []sentSnap{{wire: 1, holder: "h1", version: 1, text: txt}},
		}
		s.mu.Unlock()

		go func() {
			req := p.next()
			p.send(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": raw})
		}()
		doc := Doc{Owner: "w1", Holder: "h1", Path: docPath, Root: root, Version: 1, Text: txt}
		comp, err := s.Completion(context.Background(), doc, txt.LineStart(1)+7, CompletionTrigger{})
		if err != nil || len(comp.Items) != 3 {
			t.Fatalf("Completion: %+v %v", comp, err)
		}
		if _, err := s.Resolve(context.Background(), comp.Items[0]); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("Resolve err=%v，要 ErrUnsupported", err)
		}
	})
}

func TestDiagCodeUnmarshal(t *testing.T) {
	cases := []struct {
		in   string
		want DiagCode
	}{
		{`"TS2304"`, "TS2304"},
		{`"a\nb"`, "a\nb"},
		{`""`, ""},
		{`2304`, "2304"},
		{`0`, "0"},
		{`-42`, "-42"},
		{`1.5`, "1.5"},
		{`null`, ""},
		{`true`, ""},
		{`{}`, ""},
	}
	for _, tc := range cases {
		var c DiagCode
		if err := json.Unmarshal([]byte(tc.in), &c); err != nil {
			t.Fatalf("%s: %v", tc.in, err)
		}
		if c != tc.want {
			t.Errorf("%s -> %q, want %q", tc.in, c, tc.want)
		}
	}
}

// TestLabelOffsetMidSurrogate：签名参数用标签里的 UTF-16 偏移标出时，落在代理对中间的退回到该字符开头，与 ToOff 一致。
func TestLabelOffsetMidSurrogate(t *testing.T) {
	s := "😀x"
	txt := TextOf(s)
	for ch := 0; ch <= 4; ch++ {
		got, _ := column(s, ch, UTF16)
		want := ToOff(txt, Position{Line: 0, Character: ch}, UTF16)
		if got != want {
			t.Errorf("ch=%d: column=%d, ToOff=%d", ch, got, want)
		}
	}
	if got, _ := column(s, 1, UTF16); got != 0 {
		t.Fatalf("代理对中间 ch=1 应退回 0，得 %d", got)
	}
}

// TestDecodeCompletionItemDefaults：itemDefaults.editRange 不经 JSON 往返也正确产出范围与文本。
func TestDecodeCompletionItemDefaults(t *testing.T) {
	txt := TextOf("foo.ba\n")
	raw := json.RawMessage(`{
		"isIncomplete": false,
		"itemDefaults": {
			"editRange": {"insert":{"start":{"line":0,"character":4},"end":{"line":0,"character":6}},"replace":{"start":{"line":0,"character":4},"end":{"line":0,"character":6}}},
			"insertTextFormat": 2
		},
		"items": [
			{"label": "bar", "textEditText": "bar($1)"},
			{"label": "baz", "insertText": "baz()"},
			{"label": "qux"}
		]
	}`)
	_, items, err := decodeCompletion(raw, txt, UTF8)
	if err != nil || len(items) != 3 {
		t.Fatalf("decodeCompletion: %+v %v", items, err)
	}
	wants := []struct {
		text            string
		start, end, rep int
	}{
		{"bar($1)", 4, 6, 6},
		{"baz()", 4, 6, 6},
		{"qux", 4, 6, 6},
	}
	for i, w := range wants {
		it := items[i]
		if it.InsertText != w.text || it.Start != w.start || it.End != w.end || it.ReplaceEnd != w.rep || !it.Snippet {
			t.Errorf("item[%d] = %+v, want %+v", i, it, w)
		}
	}
}
