package lsp

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/textenc"
)

func pos(l, c int) Position { return Position{Line: l, Character: c} }

func rng(l1, c1, l2, c2 int) Range { return Range{Start: pos(l1, c1), End: pos(l2, c2)} }

func TestParseWorkspaceEditShapes(t *testing.T) {
	// changes：路径排序、每个文件里的改动按位置排序（同一处的插入保持数组顺序）
	pe, err := parseWorkspaceEdit(json.RawMessage(`{"changes":{
		"file:///r/b.go":[{"range":{"start":{"line":2,"character":0},"end":{"line":2,"character":1}},"newText":"z"},
		                  {"range":{"start":{"line":0,"character":1},"end":{"line":0,"character":1}},"newText":"x"},
		                  {"range":{"start":{"line":0,"character":1},"end":{"line":0,"character":1}},"newText":"y"}],
		"file:///r/a%20b.go":[]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(pe.files) != 2 || pe.files[0].path != "/r/a b.go" || pe.files[1].path != "/r/b.go" || pe.files[0].version != nil {
		t.Fatalf("%+v", pe.files)
	}
	var texts []string
	for _, e := range pe.files[1].edits {
		texts = append(texts, e.NewText)
	}
	if !slices.Equal(texts, []string{"x", "y", "z"}) {
		t.Fatal(texts)
	}

	// documentChanges：带版本、版本为 null、AnnotatedTextEdit；有 documentChanges 时不看 changes
	pe, err = parseWorkspaceEdit(json.RawMessage(`{"changes":{"file:///r/ignored.go":[]},"documentChanges":[
		{"textDocument":{"uri":"file:///r/a.go","version":7},"edits":[{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":3}},"newText":"bar","annotationId":"x"}]},
		{"textDocument":{"uri":"file:///s/c.go","version":null},"edits":[{"range":{"start":{"line":1,"character":0},"end":{"line":1,"character":0}},"newText":""}]}
	],"changeAnnotations":{"x":{"label":"Rename"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(pe.files) != 2 || pe.files[0].path != "/r/a.go" || pe.files[0].version == nil || *pe.files[0].version != 7 ||
		pe.files[1].path != "/s/c.go" || pe.files[1].version != nil || pe.files[0].edits[0].NewText != "bar" || len(pe.ops) != 0 {
		t.Fatalf("%+v", pe)
	}

	// 建、改名、删文件：变成描述
	pe, err = parseWorkspaceEdit(json.RawMessage(`{"documentChanges":[
		{"kind":"create","uri":"file:///r/n.go"},
		{"kind":"rename","oldUri":"file:///r/a.go","newUri":"file:///r/b.go","options":{"overwrite":true}},
		{"kind":"delete","uri":"file:///r/old.go"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"create /r/n.go", "rename /r/a.go → /r/b.go", "delete /r/old.go"}; !slices.Equal(pe.ops, want) || len(pe.files) != 0 {
		t.Fatalf("%+v", pe)
	}

	// null 是空编辑
	if pe, err := parseWorkspaceEdit(json.RawMessage(`null`)); err != nil || len(pe.files) != 0 || len(pe.ops) != 0 {
		t.Fatal(pe, err)
	}
}

func TestParseWorkspaceEditErrors(t *testing.T) {
	edit := func(r string) string { return `{"range":` + r + `,"newText":"x"}` }
	r00 := `{"start":{"line":0,"character":0},"end":{"line":0,"character":2}}`
	r01 := `{"start":{"line":0,"character":1},"end":{"line":0,"character":3}}`
	for name, js := range map[string]string{
		"不是 JSON":         `{`,
		"http URI":        `{"changes":{"http://example.com/a.go":[]}}`,
		"untitled URI":    `{"changes":{"untitled:Untitled-1":[]}}`,
		"别的主机":            `{"changes":{"file://host/a.go":[]}}`,
		"相对路径":            `{"changes":{"file:a.go":[]}}`,
		"缺 newText":       `{"changes":{"file:///r/a.go":[{"range":` + r00 + `}]}}`,
		"缺 range":         `{"changes":{"file:///r/a.go":[{"newText":"x"}]}}`,
		"负数":              `{"changes":{"file:///r/a.go":[` + edit(`{"start":{"line":-1,"character":0},"end":{"line":0,"character":0}}`) + `]}}`,
		"开头在结尾后面":         `{"changes":{"file:///r/a.go":[` + edit(`{"start":{"line":1,"character":0},"end":{"line":0,"character":0}}`) + `]}}`,
		"重叠":              `{"changes":{"file:///r/a.go":[` + edit(r00) + `,` + edit(r01) + `]}}`,
		"同一文件两次":          `{"documentChanges":[{"textDocument":{"uri":"file:///r/a.go","version":1},"edits":[]},{"textDocument":{"uri":"file:///r/a.go","version":2},"edits":[]}]}`,
		"不认识的操作":          `{"documentChanges":[{"kind":"chmod","uri":"file:///r/a.go"}]}`,
		"资源操作的 URI 不对":    `{"documentChanges":[{"kind":"create","uri":"https://x/a"}]}`,
		"改名的 URI 不对":      `{"documentChanges":[{"kind":"rename","oldUri":"file:///r/a.go","newUri":"vscode://x"}]}`,
		"没有 textDocument": `{"documentChanges":[{"edits":[]}]}`,
	} {
		if _, err := parseWorkspaceEdit(json.RawMessage(js)); err == nil {
			t.Errorf("%s：应该出错", name)
		}
	}
	// 首尾相接不算重叠
	if _, err := parseWorkspaceEdit(json.RawMessage(`{"changes":{"file:///r/a.go":[` + edit(r00) + `,` +
		edit(`{"start":{"line":0,"character":2},"end":{"line":0,"character":4}}`) + `]}}`)); err != nil {
		t.Fatal(err)
	}
}

func TestResolveEdits(t *testing.T) {
	line := "x中😀y" // 中 3 字节 1 个 UTF-16 码元；😀 4 字节 2 个码元
	for _, c := range []struct {
		name    string
		content string
		enc     Encoding
		edits   []TextEdit
		want    []Edit
	}{
		{"utf-16 CJK 和 emoji", line + "\n", UTF16,
			[]TextEdit{{Range: rng(0, 2, 0, 4), NewText: "E"}, {Range: rng(0, 1, 0, 2), NewText: "C"}},
			[]Edit{{Start: 1, End: 4, NewText: "C"}, {Start: 4, End: 8, NewText: "E"}}},
		{"utf-8 CJK 和 emoji", line + "\n", UTF8,
			[]TextEdit{{Range: rng(0, 1, 0, 4), NewText: "C"}, {Range: rng(0, 8, 0, 9), NewText: "Y"}},
			[]Edit{{Start: 1, End: 4, NewText: "C"}, {Start: 8, End: 9, NewText: "Y"}}},
		{"utf-16 代理对中间退到字符开头", line, UTF16,
			[]TextEdit{{Range: rng(0, 3, 0, 3), NewText: "|"}},
			[]Edit{{Start: 4, End: 4, NewText: "|"}}},
		{"utf-8 多字节中间退到字符开头", line, UTF8,
			[]TextEdit{{Range: rng(0, 2, 0, 2), NewText: "|"}},
			[]Edit{{Start: 1, End: 1, NewText: "|"}}},
		{"CRLF：列不算换行符，超过行尾截到 \\r 之前", "ab\r\ncd\r\n", UTF16,
			[]TextEdit{{Range: rng(0, 9, 1, 1), NewText: "-"}, {Range: rng(2, 0, 2, 0), NewText: "end"}},
			[]Edit{{Start: 2, End: 5, NewText: "-"}, {Start: 8, End: 8, NewText: "end"}}},
		{"单独的 \\r 也算换行", "ab\rcd", UTF8,
			[]TextEdit{{Range: rng(1, 0, 1, 2), NewText: "X"}},
			[]Edit{{Start: 3, End: 5, NewText: "X"}}},
		{"最后一行之后一行是文件末尾", "ab", UTF8,
			[]TextEdit{{Range: rng(1, 0, 1, 0), NewText: "\n"}},
			[]Edit{{Start: 2, End: 2, NewText: "\n"}}},
	} {
		got, err := ResolveEdits(c.content, c.edits, c.enc)
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s：%v %v，要 %v", c.name, got, err, c.want)
		}
	}
	for name, es := range map[string][]TextEdit{
		"行在文件外":   {{Range: rng(5, 0, 5, 0)}},
		"开头在结尾后面": {{Range: rng(0, 2, 0, 1)}},
		"重叠":      {{Range: rng(0, 0, 0, 2)}, {Range: rng(0, 1, 0, 3)}},
		"负数":      {{Range: rng(0, -1, 0, 0)}},
	} {
		if got, err := ResolveEdits("ab\ncd\n", es, UTF16); err == nil {
			t.Errorf("%s：应该出错，得到 %v", name, got)
		}
	}
	// 入参不被改
	in := []TextEdit{{Range: rng(1, 0, 1, 1)}, {Range: rng(0, 0, 0, 1)}}
	ResolveEdits("ab\ncd", in, UTF8)
	if in[0].Range.Start.Line != 1 {
		t.Fatal("ResolveEdits 改了入参")
	}
}

func TestContentText(t *testing.T) {
	ct := newContentText("a\r\nbb\rc\n")
	if ct.LineCount() != 4 || ct.LineStart(1) != 3 || ct.LineEnd(1) != 5 || ct.LineStart(2) != 6 || ct.LineEnd(0) != 1 ||
		ct.LineOf(4) != 1 || ct.LineOf(6) != 2 || ct.LineStart(3) != 8 || ct.LineEnd(3) != 8 || ct.Slice(3, 5) != "bb" {
		t.Fatalf("%+v", ct)
	}
}

// contentText 为了保住磁盘内容上的字节位置另认一遍换行：切出来的行（[LineStart, LineEnd)）和 textenc.LF 之后按 \n 切的一样
// （生成的文字里 \n、\r\n、单独的 \r、空行、没有最后的换行混着）。
func TestContentTextLikeLF(t *testing.T) {
	texts := testutil.BreakTexts(3000)
	for _, s := range texts {
		ct := newContentText(s)
		var got []string
		for i := range ct.LineCount() {
			got = append(got, ct.Slice(ct.LineStart(i), ct.LineEnd(i)))
		}
		if want := strings.Split(textenc.LF(s), "\n"); !slices.Equal(got, want) {
			t.Fatalf("%q：contentText 的行是 %q，textenc.LF 切出来是 %q", s, got, want)
		}
	}
	t.Logf("比了 %d 段", len(texts))
}

func TestDecodePrepareRename(t *testing.T) {
	text := "var 名字x = 1\n"
	d := Doc{Holder: "h", Version: 3, Text: TextOf(text)}
	off := strings.Index(text, "字")
	for name, c := range map[string]struct {
		js       string
		ok, def  bool
		a, z     int
		holderTx string
	}{
		"Range":       {`{"start":{"line":0,"character":4},"end":{"line":0,"character":7}}`, true, false, 4, 11, "名字x"},
		"placeholder": {`{"range":{"start":{"line":0,"character":4},"end":{"line":0,"character":7}},"placeholder":"P"}`, true, false, 4, 11, "P"},
		"default":     {`{"defaultBehavior":true}`, true, true, 4, 11, "名字x"},
		"null":        {`null`, false, false, 0, 0, ""},
	} {
		pr, err := decodePrepareRename(json.RawMessage(c.js), d, off, UTF16)
		if err != nil || pr.OK != c.ok || pr.Default != c.def || pr.Start != c.a || pr.End != c.z || pr.Placeholder != c.holderTx || pr.Holder != "h" || pr.Version != 3 {
			t.Errorf("%s：%+v %v", name, pr, err)
		}
	}
	// defaultBehavior 但那里没有标识符
	if pr, err := decodePrepareRename(json.RawMessage(`{"defaultBehavior":true}`), d, strings.Index(text, "="), UTF16); err != nil || pr.OK {
		t.Fatalf("%+v %v", pr, err)
	}
	if _, err := decodePrepareRename(json.RawMessage(`{"foo":1}`), d, 0, UTF16); err == nil {
		t.Fatal("不认识的形状应该出错")
	}
	// identAt：$ 和 _ 算标识符，光标在词尾也算
	if a, z := identAt(TextOf("x = $a_b;"), 8); a != 4 || z != 8 {
		t.Fatal(a, z)
	}
}

func TestDecodeCodeAction(t *testing.T) {
	allowed := []string{"ok.cmd"}
	// 光秃秃的 Command
	a, pe, err := decodeCodeAction(json.RawMessage(`{"title":"Run","command":"ok.cmd","arguments":[1]}`), allowed)
	if err != nil || !a.IsCommand || a.Command != "ok.cmd" || !a.Allowed || a.Title != "Run" || pe != nil || string(a.cmd.Arguments) != "[1]" {
		t.Fatalf("%+v %v", a, err)
	}
	// CodeAction 带命令（不在白名单里）、禁用
	a, _, err = decodeCodeAction(json.RawMessage(`{"title":"T","kind":"refactor","isPreferred":true,"disabled":{"reason":"no"},
		"command":{"title":"T","command":"go.tidy"}}`), allowed)
	if err != nil || a.IsCommand || a.Command != "go.tidy" || a.Allowed || a.Disabled != "no" || !a.Preferred || a.Kind != "refactor" {
		t.Fatalf("%+v %v", a, err)
	}
	// 编辑解不开：HasEdit 但 EditErr
	a, pe, err = decodeCodeAction(json.RawMessage(`{"title":"T","edit":{"changes":{"untitled:x":[]}}}`), allowed)
	if err != nil || !a.HasEdit || a.EditErr == nil || pe != nil {
		t.Fatalf("%+v %v", a, err)
	}
}

func TestClientCapabilities(t *testing.T) {
	var m map[string]any
	if err := json.Unmarshal(clientCapabilities, &m); err != nil {
		t.Fatal(err)
	}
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
		"workspace.applyEdit":                        true, // 只在 ExecuteCommand 的令牌内接受（见 write.go）
		"workspace.workspaceEdit.documentChanges":    true,
		"workspace.workspaceEdit.failureHandling":    "abort",
		"textDocument.rename.prepareSupport":         true,
		"textDocument.codeAction.isPreferredSupport": true,
		"textDocument.codeAction.disabledSupport":    true,
		"textDocument.codeAction.dataSupport":        true,
	} {
		if got := get(path); got != want {
			t.Errorf("%s = %v，要 %v", path, got, want)
		}
	}
	if ops := get("workspace.workspaceEdit.resourceOperations").([]any); len(ops) != 0 {
		t.Errorf("resourceOperations = %v", ops)
	}
	if p := get("textDocument.codeAction.resolveSupport.properties").([]any); len(p) != 1 || p[0] != "edit" {
		t.Errorf("resolveSupport = %v", p)
	}
	// additionalTextEdits 不留到 resolve：自动 import 在补全结果里就有
	if slices.Contains(get("textDocument.completion.completionItem.resolveSupport.properties").([]any), any("additionalTextEdits")) {
		t.Error("additionalTextEdits 不该留到 resolve")
	}
	kinds := get("textDocument.codeAction.codeActionLiteralSupport.codeActionKind.valueSet").([]any)
	for _, k := range []string{KindQuickFix, KindRefactor, KindRefactorExtract, KindRefactorInline, KindRefactorRewrite, KindSource, KindSourceOrganizeImports, KindSourceFixAll} {
		if !slices.Contains(kinds, any(k)) {
			t.Errorf("valueSet 里没有 %s", k)
		}
	}
	for _, k := range []string{"textDocument.formatting", "workspace.executeCommand"} {
		if _, ok := get(k).(map[string]any); !ok {
			t.Errorf("没声明 %s", k)
		}
	}
}

// TestEditsPastLastLine：Line == LineCount() 仅允许 Character == 0（文件末尾），Character > 0 报错。
func TestEditsPastLastLine(t *testing.T) {
	txt := TextOf("a\nb") // LineCount() == 2
	okEdits, err := editsOn(txt, []TextEdit{{Range: Range{Start: Position{Line: 2, Character: 0}, End: Position{Line: 2, Character: 0}}, NewText: "\nc"}}, UTF8)
	if err != nil || len(okEdits) != 1 || okEdits[0].Start != txt.Len() {
		t.Fatalf("Line==n,Char==0 应允许：%+v %v", okEdits, err)
	}
	if _, err := editsOn(txt, []TextEdit{{Range: Range{Start: Position{Line: 2, Character: 1}, End: Position{Line: 2, Character: 1}}, NewText: "x"}}, UTF8); err == nil {
		t.Fatal("Line==n,Char>0 应报错")
	}
	if _, err := editsOn(txt, []TextEdit{{Range: Range{Start: Position{Line: 1, Character: 0}, End: Position{Line: 2, Character: 2}}, NewText: "x"}}, UTF8); err == nil {
		t.Fatal("End Line==n,Char>0 应报错")
	}
}
