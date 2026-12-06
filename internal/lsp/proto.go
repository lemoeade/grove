package lsp

import (
	"bytes"
	"encoding/json"
	"strings"
)

// 手写的 LSP 协议子集：只有用到的消息和字段（initialize / shutdown / exit、文档同步、诊断、定义、悬停、
// workspace folder，以及服务器发来的几种请求）。联合类型用自定义 UnmarshalJSON 归一成一种形状。

// 方法名。
const (
	MethodInitialize             = "initialize"
	MethodInitialized            = "initialized"
	MethodShutdown               = "shutdown"
	MethodExit                   = "exit"
	MethodCancelRequest          = "$/cancelRequest"
	MethodDidOpen                = "textDocument/didOpen"
	MethodDidChange              = "textDocument/didChange"
	MethodDidSave                = "textDocument/didSave"
	MethodDidClose               = "textDocument/didClose"
	MethodPublishDiagnostics     = "textDocument/publishDiagnostics"
	MethodDefinition             = "textDocument/definition"
	MethodHover                  = "textDocument/hover"
	MethodDidChangeFolders       = "workspace/didChangeWorkspaceFolders"
	MethodDidChangeConfiguration = "workspace/didChangeConfiguration"
	MethodConfiguration          = "workspace/configuration"
	MethodWorkspaceFolders       = "workspace/workspaceFolders"
	MethodApplyEdit              = "workspace/applyEdit"
	MethodWorkDoneProgressCreate = "window/workDoneProgress/create"
	MethodRegisterCapability     = "client/registerCapability"
	MethodUnregisterCapability   = "client/unregisterCapability"
	MethodShowMessageRequest     = "window/showMessageRequest"
	MethodShowMessage            = "window/showMessage"
	MethodShowDocument           = "window/showDocument"
	MethodLogMessage             = "window/logMessage"
	MethodProgress               = "$/progress"

	// 第 2 期
	MethodCompletion            = "textDocument/completion"
	MethodCompletionResolve     = "completionItem/resolve"
	MethodSignatureHelp         = "textDocument/signatureHelp"
	MethodDocumentSymbol        = "textDocument/documentSymbol"
	MethodWorkspaceSymbol       = "workspace/symbol"
	MethodReferences            = "textDocument/references"
	MethodDidChangeWatchedFiles = "workspace/didChangeWatchedFiles"

	// 第 3 期
	MethodRename            = "textDocument/rename"
	MethodPrepareRename     = "textDocument/prepareRename"
	MethodCodeAction        = "textDocument/codeAction"
	MethodCodeActionResolve = "codeAction/resolve"
	MethodFormatting        = "textDocument/formatting"
	MethodExecuteCommand    = "workspace/executeCommand"
)

// DocumentURI 是 file:// URI（见 FileURI、DocumentURI.Path）。
type DocumentURI string

// Position 是一行里的位置：行从 0 起，Character 按协商好的编码（Encoding）数。
type Position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

// Range 是 [Start, End)。
type Range struct {
	Start Position `json:"start"`
	End   Position `json:"end"`
}

// Location 是某个文件里的一段。
type Location struct {
	URI   DocumentURI `json:"uri"`
	Range Range       `json:"range"`
}

// LocationLink 是带来源范围的位置；Locations 解码时换成 Location（取 TargetSelectionRange）。
type LocationLink struct {
	OriginSelectionRange *Range      `json:"originSelectionRange,omitempty"`
	TargetURI            DocumentURI `json:"targetUri"`
	TargetRange          Range       `json:"targetRange"`
	TargetSelectionRange Range       `json:"targetSelectionRange"`
}

// Locations 是 definition 的结果：null、单个 Location、[]Location、[]LocationLink 都解成 []Location。
type Locations []Location

// UnmarshalJSON 归一 Location | Location[] | LocationLink[] | null。
func (l *Locations) UnmarshalJSON(b []byte) error {
	*l = nil
	s := bytes.TrimSpace(b)
	if len(s) == 0 || bytes.Equal(s, []byte("null")) {
		return nil
	}
	if s[0] == '{' {
		var one Location
		if err := json.Unmarshal(s, &one); err != nil {
			return err
		}
		*l = Locations{one}
		return nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(s, &items); err != nil {
		return err
	}
	for _, it := range items {
		var probe struct {
			TargetURI *DocumentURI `json:"targetUri"`
		}
		if err := json.Unmarshal(it, &probe); err != nil {
			return err
		}
		if probe.TargetURI != nil {
			var ll LocationLink
			if err := json.Unmarshal(it, &ll); err != nil {
				return err
			}
			*l = append(*l, Location{URI: ll.TargetURI, Range: ll.TargetSelectionRange})
			continue
		}
		var loc Location
		if err := json.Unmarshal(it, &loc); err != nil {
			return err
		}
		*l = append(*l, loc)
	}
	return nil
}

// ---- 文档同步 ----

// TextDocumentIdentifier 指一份文档。
type TextDocumentIdentifier struct {
	URI DocumentURI `json:"uri"`
}

// VersionedTextDocumentIdentifier 指一份文档的某个版本。
type VersionedTextDocumentIdentifier struct {
	URI     DocumentURI `json:"uri"`
	Version int32       `json:"version"`
}

// TextDocumentItem 是 didOpen 发的整份文档。
type TextDocumentItem struct {
	URI        DocumentURI `json:"uri"`
	LanguageID string      `json:"languageId"`
	Version    int32       `json:"version"`
	Text       string      `json:"text"`
}

// DidOpenParams 是 textDocument/didOpen 的参数。
type DidOpenParams struct {
	TextDocument TextDocumentItem `json:"textDocument"`
}

// ContentChange 是 didChange 里的一处改动；Range 为 nil 时 Text 是整份新文本（见 Diff）。
type ContentChange struct {
	Range *Range `json:"range,omitempty"`
	Text  string `json:"text"`
}

// DidChangeParams 是 textDocument/didChange 的参数。
type DidChangeParams struct {
	TextDocument   VersionedTextDocumentIdentifier `json:"textDocument"`
	ContentChanges []ContentChange                 `json:"contentChanges"`
}

// DidSaveParams 是 textDocument/didSave 的参数；第 1 期不带 Text。
type DidSaveParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
	Text         *string                `json:"text,omitempty"`
}

// DidCloseParams 是 textDocument/didClose 的参数。
type DidCloseParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}

// lazyText 编码时才把 Text 拼成字符串：在连接的写 goroutine 里，不在调用方（主线程）上。
type lazyText struct{ t Text }

func (l lazyText) MarshalJSON() ([]byte, error) { return json.Marshal(textString(l.t)) }

// textString 是 t 的全文；有 String() 的（mygo Snapshot、StringText）直接用。
func textString(t Text) string {
	if s, ok := t.(interface{ String() string }); ok {
		return s.String()
	}
	return t.Slice(0, t.Len())
}

// 下面三个是带 lazyText 的线上形状，字段同 DidOpenParams / DidChangeParams。
type didOpenWire struct {
	TextDocument struct {
		URI        DocumentURI `json:"uri"`
		LanguageID string      `json:"languageId"`
		Version    int32       `json:"version"`
		Text       lazyText    `json:"text"`
	} `json:"textDocument"`
}

type didChangeWire struct {
	TextDocument   VersionedTextDocumentIdentifier `json:"textDocument"`
	ContentChanges []changeWire                    `json:"contentChanges"`
}

// ---- 诊断 ----

// 诊断严重程度。
const (
	SeverityError       = 1
	SeverityWarning     = 2
	SeverityInformation = 3
	SeverityHint        = 4
)

// DiagCode 是诊断的 code（协议里是 string | number），统一成字符串。
type DiagCode string

// isJSONIntBytes 判断 s 是否为无小数点/指数的十进制 JSON 整数（供 DiagCode 快速路径使用）。
func isJSONIntBytes(s []byte) bool {
	if len(s) == 0 {
		return false
	}
	i := 0
	if s[0] == '-' {
		i = 1
		if len(s) == 1 {
			return false
		}
	}
	if s[i] == '0' && len(s) > i+1 {
		return false
	}
	for ; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// UnmarshalJSON 收 string 或 number，按首字节分流，避免数字诊断码触发失败的 string Unmarshal 分配。
func (c *DiagCode) UnmarshalJSON(b []byte) error {
	s := bytes.TrimSpace(b)
	if len(s) == 0 {
		*c = ""
		return nil
	}
	switch {
	case s[0] == '"':
		if len(s) >= 2 && s[len(s)-1] == '"' {
			inner := s[1 : len(s)-1]
			if bytes.IndexByte(inner, '\\') < 0 && bytes.IndexByte(inner, '"') < 0 {
				*c = DiagCode(inner)
				return nil
			}
		}
		var v string
		if json.Unmarshal(s, &v) == nil {
			*c = DiagCode(v)
			return nil
		}
		*c = ""
		return nil
	case (s[0] >= '0' && s[0] <= '9') || s[0] == '-':
		if isJSONIntBytes(s) {
			*c = DiagCode(s)
			return nil
		}
		var n json.Number
		if json.Unmarshal(s, &n) == nil {
			*c = DiagCode(n.String())
			return nil
		}
		*c = ""
		return nil
	default:
		*c = ""
		return nil
	}
}

// Diagnostic 是服务器报的一个问题；Range 按 Diagnostics.Encoding 数，对着 Diagnostics.Text。
type Diagnostic struct {
	Range    Range    `json:"range"`
	Severity int      `json:"severity,omitempty"`
	Code     DiagCode `json:"code,omitempty"`
	Source   string   `json:"source,omitempty"`
	Message  string   `json:"message"`
	Tags     []int    `json:"tags,omitempty"`
}

// PublishDiagnosticsParams 是 textDocument/publishDiagnostics 的参数；Version 是诊断对着的文档版本（线上的版本号）。
type PublishDiagnosticsParams struct {
	URI         DocumentURI  `json:"uri"`
	Version     *int32       `json:"version,omitempty"`
	Diagnostics []Diagnostic `json:"diagnostics"`
}

// ---- 请求 ----

// TextDocumentPositionParams 是 definition / hover 的参数。
type TextDocumentPositionParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
	Position     Position               `json:"position"`
}

// MarkupContent 是悬停内容；Kind 是 "markdown" 或 "plaintext"。
type MarkupContent struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// HoverResult 是线上的 hover 回复：Contents 的各种形状（MarkupContent、MarkedString、MarkedString[]）都归一成 MarkupContent。
type HoverResult struct {
	Contents MarkupContent `json:"contents"`
	Range    *Range        `json:"range,omitempty"`
}

// UnmarshalJSON 归一 contents。
func (h *HoverResult) UnmarshalJSON(b []byte) error {
	var raw struct {
		Contents json.RawMessage `json:"contents"`
		Range    *Range          `json:"range"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	h.Range = raw.Range
	mc, err := markupOf(raw.Contents)
	h.Contents = mc
	return err
}

// markupOf 把 MarkupContent | MarkedString | MarkedString[] 归一：MarkedString 是 markdown，
// {language, value} 写成代码块，数组用空行连起来；一个也没有时 Kind 是 "plaintext"、Value 为空。
func markupOf(b json.RawMessage) (MarkupContent, error) {
	s := bytes.TrimSpace(b)
	if len(s) == 0 || bytes.Equal(s, []byte("null")) {
		return MarkupContent{Kind: "plaintext"}, nil
	}
	switch s[0] {
	case '"':
		var v string
		if err := json.Unmarshal(s, &v); err != nil {
			return MarkupContent{}, err
		}
		return MarkupContent{Kind: "markdown", Value: v}, nil
	case '{':
		var obj struct {
			Kind     *string `json:"kind"`
			Language *string `json:"language"`
			Value    string  `json:"value"`
		}
		if err := json.Unmarshal(s, &obj); err != nil {
			return MarkupContent{}, err
		}
		if obj.Kind != nil {
			return MarkupContent{Kind: *obj.Kind, Value: obj.Value}, nil
		}
		lang := ""
		if obj.Language != nil {
			lang = *obj.Language
		}
		return MarkupContent{Kind: "markdown", Value: "```" + lang + "\n" + obj.Value + "\n```"}, nil
	case '[':
		var items []json.RawMessage
		if err := json.Unmarshal(s, &items); err != nil {
			return MarkupContent{}, err
		}
		var parts []string
		for _, it := range items {
			mc, err := markupOf(it)
			if err != nil {
				return MarkupContent{}, err
			}
			if mc.Value != "" {
				parts = append(parts, mc.Value)
			}
		}
		if len(parts) == 0 {
			return MarkupContent{Kind: "plaintext"}, nil
		}
		return MarkupContent{Kind: "markdown", Value: strings.Join(parts, "\n\n")}, nil
	}
	return MarkupContent{Kind: "plaintext"}, nil
}

// CancelParams 是 $/cancelRequest 的参数。
type CancelParams struct {
	ID any `json:"id"`
}

// ---- 初始化 ----

// WorkspaceFolder 是一个工作区文件夹（Grove 里是一个仓库根）。
type WorkspaceFolder struct {
	URI  DocumentURI `json:"uri"`
	Name string      `json:"name"`
}

// ClientInfo 是 initialize 里的客户端名字。
type ClientInfo struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
}

// InitializeParams 是 initialize 的参数。RootURI 是第一个文件夹（老服务器只认它）。
type InitializeParams struct {
	ProcessID             int                `json:"processId"`
	ClientInfo            *ClientInfo        `json:"clientInfo,omitempty"`
	Locale                string             `json:"locale,omitempty"`
	RootURI               *DocumentURI       `json:"rootUri"`
	Capabilities          ClientCapabilities `json:"capabilities"`
	InitializationOptions any                `json:"initializationOptions,omitempty"`
	WorkspaceFolders      []WorkspaceFolder  `json:"workspaceFolders"`
}

// ClientCapabilities 是 Grove 声明的能力。第 3 期起声明 workspaceEdit 和 applyEdit，但不建、改名、删文件
// （resourceOperations 为空），服务器发来的 applyEdit 只在用户执行白名单命令后的令牌有效期内接受（见 ExecuteCommand）。
type ClientCapabilities struct {
	General      GeneralClientCapabilities      `json:"general"`
	TextDocument TextDocumentClientCapabilities `json:"textDocument"`
	Workspace    WorkspaceClientCapabilities    `json:"workspace"`
	Window       WindowClientCapabilities       `json:"window"`
}

// GeneralClientCapabilities 声明能用的位置编码。
type GeneralClientCapabilities struct {
	PositionEncodings []Encoding `json:"positionEncodings"`
}

// TextDocumentClientCapabilities 是文档相关的能力。
type TextDocumentClientCapabilities struct {
	Synchronization    SyncClientCapabilities           `json:"synchronization"`
	PublishDiagnostics PublishDiagnosticsCapability     `json:"publishDiagnostics"`
	Hover              HoverClientCapabilities          `json:"hover"`
	Definition         DefinitionClientCapabilities     `json:"definition"`
	Completion         CompletionClientCapabilities     `json:"completion"`
	SignatureHelp      SignatureHelpClientCapabilities  `json:"signatureHelp"`
	DocumentSymbol     DocumentSymbolClientCapabilities `json:"documentSymbol"`
	References         struct{}                         `json:"references"`
	// 第 3 期
	Rename     RenameClientCapabilities     `json:"rename"`
	CodeAction CodeActionClientCapabilities `json:"codeAction"`
	Formatting struct{}                     `json:"formatting"`
}

// RenameClientCapabilities 声明支持 prepareRename，以及它回 {defaultBehavior: true}（PrepareSupportDefaultBehavior 1：按标识符）。
type RenameClientCapabilities struct {
	PrepareSupport                bool `json:"prepareSupport"`
	PrepareSupportDefaultBehavior int  `json:"prepareSupportDefaultBehavior,omitempty"`
}

// CodeActionClientCapabilities 声明能收 CodeAction 字面量（不只是 Command）、isPreferred、disabled、data，
// 以及 edit 可以留到 codeAction/resolve。
type CodeActionClientCapabilities struct {
	CodeActionLiteralSupport struct {
		CodeActionKind struct {
			ValueSet []string `json:"valueSet"`
		} `json:"codeActionKind"`
	} `json:"codeActionLiteralSupport"`
	IsPreferredSupport bool `json:"isPreferredSupport"`
	DisabledSupport    bool `json:"disabledSupport"`
	DataSupport        bool `json:"dataSupport"`
	ResolveSupport     struct {
		Properties []string `json:"properties"`
	} `json:"resolveSupport"`
}

// CompletionClientCapabilities 是补全能力（第 2 期）。
type CompletionClientCapabilities struct {
	CompletionItem     CompletionItemClientCaps `json:"completionItem"`
	CompletionItemKind ValueSet                 `json:"completionItemKind"`
	ContextSupport     bool                     `json:"contextSupport"`
	CompletionList     struct {
		ItemDefaults []string `json:"itemDefaults"`
	} `json:"completionList"`
}

// CompletionItemClientCaps 是补全项能处理的字段。SnippetSupport：LSP 的片段语法就是 VS Code 的片段语法，
// internal/snippets 认其中的 $n、${n}、${n:默认}、$0 和转义（服务器实际发的就是这些），见 CompletionItem.Snippet。
type CompletionItemClientCaps struct {
	SnippetSupport          bool     `json:"snippetSupport"`
	CommitCharactersSupport bool     `json:"commitCharactersSupport"`
	DocumentationFormat     []string `json:"documentationFormat"`
	DeprecatedSupport       bool     `json:"deprecatedSupport"`
	PreselectSupport        bool     `json:"preselectSupport"`
	InsertReplaceSupport    bool     `json:"insertReplaceSupport"`
	LabelDetailsSupport     bool     `json:"labelDetailsSupport"`
	TagSupport              ValueSet `json:"tagSupport"`
	ResolveSupport          struct {
		Properties []string `json:"properties"`
	} `json:"resolveSupport"`
}

// ValueSet 是 "{valueSet: [...]}" 形状的能力。
type ValueSet struct {
	ValueSet []int `json:"valueSet"`
}

// SignatureHelpClientCapabilities 是签名帮助能力。
type SignatureHelpClientCapabilities struct {
	SignatureInformation struct {
		DocumentationFormat  []string `json:"documentationFormat"`
		ParameterInformation struct {
			LabelOffsetSupport bool `json:"labelOffsetSupport"`
		} `json:"parameterInformation"`
		ActiveParameterSupport bool `json:"activeParameterSupport"`
	} `json:"signatureInformation"`
	ContextSupport bool `json:"contextSupport"`
}

// DocumentSymbolClientCapabilities 是文档符号能力：能收层级的 DocumentSymbol。
type DocumentSymbolClientCapabilities struct {
	HierarchicalDocumentSymbolSupport bool     `json:"hierarchicalDocumentSymbolSupport"`
	SymbolKind                        ValueSet `json:"symbolKind"`
	TagSupport                        ValueSet `json:"tagSupport"`
}

// span 是 1..n 的整数表（valueSet 用）。
func span(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i + 1
	}
	return out
}

// SyncClientCapabilities 是文档同步能力。
type SyncClientCapabilities struct {
	DynamicRegistration bool `json:"dynamicRegistration"`
	WillSave            bool `json:"willSave"`
	WillSaveWaitUntil   bool `json:"willSaveWaitUntil"`
	DidSave             bool `json:"didSave"`
}

// PublishDiagnosticsCapability 声明诊断带版本。
type PublishDiagnosticsCapability struct {
	RelatedInformation bool `json:"relatedInformation"`
	VersionSupport     bool `json:"versionSupport"`
}

// HoverClientCapabilities 声明悬停内容的格式。
type HoverClientCapabilities struct {
	ContentFormat []string `json:"contentFormat"`
}

// DefinitionClientCapabilities 声明能收 LocationLink。
type DefinitionClientCapabilities struct {
	LinkSupport bool `json:"linkSupport"`
}

// WorkspaceClientCapabilities 是工作区能力。ApplyEdit 为 true（第 3 期；有令牌才真的接受），ResourceOperations 为空。
type WorkspaceClientCapabilities struct {
	ApplyEdit        bool                   `json:"applyEdit"`
	WorkspaceEdit    WorkspaceEditClientCap `json:"workspaceEdit"`
	WorkspaceFolders bool                   `json:"workspaceFolders"`
	Configuration    bool                   `json:"configuration"`
	// DidChangeWatchedFiles：服务器用 client/registerCapability 告诉要看哪些文件（第 2 期）。
	DidChangeWatchedFiles struct {
		DynamicRegistration    bool `json:"dynamicRegistration"`
		RelativePatternSupport bool `json:"relativePatternSupport"`
	} `json:"didChangeWatchedFiles"`
	// Symbol 是 workspace/symbol（不做 workspaceSymbol/resolve）。
	Symbol struct {
		SymbolKind ValueSet `json:"symbolKind"`
		TagSupport ValueSet `json:"tagSupport"`
	} `json:"symbol"`
	// ExecuteCommand：只发 Spec.EditCommands 里的命令（第 3 期）。
	ExecuteCommand struct{} `json:"executeCommand"`
}

// WorkspaceEditClientCap 声明能收带版本的 documentChanges、不支持建、改名、删文件，有一处不行就整个不做（abort）。
type WorkspaceEditClientCap struct {
	DocumentChanges    bool     `json:"documentChanges"`
	ResourceOperations []string `json:"resourceOperations"`
	FailureHandling    string   `json:"failureHandling,omitempty"`
}

// WindowClientCapabilities 是窗口能力：接受进度，不打开文档。
type WindowClientCapabilities struct {
	WorkDoneProgress bool                   `json:"workDoneProgress"`
	ShowDocument     ShowDocumentClientCaps `json:"showDocument"`
}

// ShowDocumentClientCaps 声明不支持 window/showDocument。
type ShowDocumentClientCaps struct {
	Support bool `json:"support"`
}

// clientCapabilities 是 initialize 里发的能力。
func clientCapabilities() ClientCapabilities {
	formats := []string{"markdown", "plaintext"}
	c := ClientCapabilities{
		General: GeneralClientCapabilities{PositionEncodings: []Encoding{UTF8, UTF16}},
		TextDocument: TextDocumentClientCapabilities{
			Synchronization:    SyncClientCapabilities{DidSave: true},
			PublishDiagnostics: PublishDiagnosticsCapability{VersionSupport: true},
			Hover:              HoverClientCapabilities{ContentFormat: formats},
			Definition:         DefinitionClientCapabilities{LinkSupport: true},
			DocumentSymbol: DocumentSymbolClientCapabilities{
				HierarchicalDocumentSymbolSupport: true,
				SymbolKind:                        ValueSet{span(26)},
				TagSupport:                        ValueSet{[]int{1}},
			},
		},
		Workspace: WorkspaceClientCapabilities{
			ApplyEdit:        true,
			WorkspaceEdit:    WorkspaceEditClientCap{DocumentChanges: true, ResourceOperations: []string{}, FailureHandling: "abort"},
			WorkspaceFolders: true,
			Configuration:    true,
		},
		Window: WindowClientCapabilities{WorkDoneProgress: true},
	}
	ci := &c.TextDocument.Completion
	ci.CompletionItem = CompletionItemClientCaps{
		SnippetSupport: true, CommitCharactersSupport: true, DocumentationFormat: formats, DeprecatedSupport: true,
		PreselectSupport: true, InsertReplaceSupport: true, LabelDetailsSupport: true, TagSupport: ValueSet{[]int{1}},
	}
	// 只让服务器把文档和 detail 留到 resolve：additionalTextEdits（自动加 import）照常在补全结果里给
	ci.CompletionItem.ResolveSupport.Properties = []string{"documentation", "detail"}
	ci.CompletionItemKind = ValueSet{span(25)}
	ci.ContextSupport = true
	ci.CompletionList.ItemDefaults = []string{"editRange", "insertTextFormat", "commitCharacters", "data"}
	sh := &c.TextDocument.SignatureHelp
	sh.SignatureInformation.DocumentationFormat = formats
	sh.SignatureInformation.ParameterInformation.LabelOffsetSupport = true
	sh.SignatureInformation.ActiveParameterSupport = true
	sh.ContextSupport = true
	c.Workspace.DidChangeWatchedFiles.DynamicRegistration = true
	c.Workspace.DidChangeWatchedFiles.RelativePatternSupport = true
	c.Workspace.Symbol.SymbolKind = ValueSet{span(26)}
	c.Workspace.Symbol.TagSupport = ValueSet{[]int{1}}
	// 第 3 期
	c.TextDocument.Rename = RenameClientCapabilities{PrepareSupport: true, PrepareSupportDefaultBehavior: 1}
	ca := &c.TextDocument.CodeAction
	ca.CodeActionLiteralSupport.CodeActionKind.ValueSet = []string{
		KindQuickFix, KindRefactor, KindRefactorExtract, KindRefactorInline, KindRefactorRewrite,
		KindSource, KindSourceOrganizeImports, KindSourceFixAll,
	}
	ca.IsPreferredSupport, ca.DisabledSupport, ca.DataSupport = true, true, true
	ca.ResolveSupport.Properties = []string{"edit"}
	return c
}

// InitializeResult 是 initialize 的回复。
type InitializeResult struct {
	Capabilities ServerCapabilities `json:"capabilities"`
	ServerInfo   *struct {
		Name    string `json:"name"`
		Version string `json:"version,omitempty"`
	} `json:"serverInfo,omitempty"`
}

// ServerCapabilities 是服务器能力里第 1 期要看的部分；Raw 是整份原文，后面几期要别的字段时从它解。
type ServerCapabilities struct {
	PositionEncoding   Encoding
	Sync               TextDocumentSync
	HoverProvider      bool
	DefinitionProvider bool
	// Folders 是服务器支持多个 workspace folder；FolderChanges 是它接受 didChangeWorkspaceFolders。
	Folders, FolderChanges bool
	// TriggerCharacters 是补全的触发字符。
	TriggerCharacters []string
	// 第 2 期的请求：CompletionResolve 是补全项可以 resolve；SignatureTriggers / SignatureRetriggers 是签名帮助的
	// 触发字符和重新触发字符。
	CompletionProvider, CompletionResolve      bool
	SignatureHelpProvider                      bool
	SignatureTriggers, SignatureRetriggers     []string
	ReferencesProvider, DocumentSymbolProvider bool
	WorkspaceSymbolProvider                    bool
	// 第 3 期：PrepareRename 是 renameProvider.prepareProvider；CodeActionKinds 是服务器说会给的种类（没说时为空）；
	// ExecuteCommands 是 executeCommandProvider.commands（ExecuteCommandProvider 为 false 时为空）。
	RenameProvider, PrepareRename         bool
	CodeActionProvider, CodeActionResolve bool
	CodeActionKinds                       []string
	FormattingProvider                    bool
	ExecuteCommandProvider                bool
	ExecuteCommands                       []string
	Raw                                   json.RawMessage
}

// TextDocumentSync 是服务器要的同步方式：Kind 0 不同步、1 全量、2 增量；Save 是要不要 didSave。
type TextDocumentSync struct {
	OpenClose bool
	Kind      int
	Save      bool
}

// boolOrObject 是 "bool | Options" 形状的能力：true 或任何对象都算支持。
func boolOrObject(b json.RawMessage) bool {
	s := bytes.TrimSpace(b)
	return bytes.Equal(s, []byte("true")) || (len(s) > 0 && s[0] == '{')
}

// UnmarshalJSON 只解要看的字段。
func (c *ServerCapabilities) UnmarshalJSON(b []byte) error {
	var raw struct {
		PositionEncoding   Encoding        `json:"positionEncoding"`
		TextDocumentSync   json.RawMessage `json:"textDocumentSync"`
		HoverProvider      json.RawMessage `json:"hoverProvider"`
		DefinitionProvider json.RawMessage `json:"definitionProvider"`
		CompletionProvider *struct {
			TriggerCharacters []string `json:"triggerCharacters"`
			ResolveProvider   bool     `json:"resolveProvider"`
		} `json:"completionProvider"`
		SignatureHelpProvider *struct {
			TriggerCharacters   []string `json:"triggerCharacters"`
			RetriggerCharacters []string `json:"retriggerCharacters"`
		} `json:"signatureHelpProvider"`
		ReferencesProvider      json.RawMessage `json:"referencesProvider"`
		DocumentSymbolProvider  json.RawMessage `json:"documentSymbolProvider"`
		WorkspaceSymbolProvider json.RawMessage `json:"workspaceSymbolProvider"`
		RenameProvider          json.RawMessage `json:"renameProvider"`
		CodeActionProvider      json.RawMessage `json:"codeActionProvider"`
		FormattingProvider      json.RawMessage `json:"documentFormattingProvider"`
		ExecuteCommandProvider  *struct {
			Commands []string `json:"commands"`
		} `json:"executeCommandProvider"`
		Workspace *struct {
			WorkspaceFolders *struct {
				Supported           bool            `json:"supported"`
				ChangeNotifications json.RawMessage `json:"changeNotifications"`
			} `json:"workspaceFolders"`
		} `json:"workspace"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*c = ServerCapabilities{
		PositionEncoding:   raw.PositionEncoding,
		HoverProvider:      boolOrObject(raw.HoverProvider),
		DefinitionProvider: boolOrObject(raw.DefinitionProvider),
		Raw:                append(json.RawMessage(nil), b...),

		ReferencesProvider:      boolOrObject(raw.ReferencesProvider),
		DocumentSymbolProvider:  boolOrObject(raw.DocumentSymbolProvider),
		WorkspaceSymbolProvider: boolOrObject(raw.WorkspaceSymbolProvider),

		RenameProvider:     boolOrObject(raw.RenameProvider),
		CodeActionProvider: boolOrObject(raw.CodeActionProvider),
		FormattingProvider: boolOrObject(raw.FormattingProvider),
	}
	if c.RenameProvider {
		if rp := bytes.TrimSpace(raw.RenameProvider); len(rp) > 0 && rp[0] == '{' {
			var o struct {
				PrepareProvider bool `json:"prepareProvider"`
			}
			json.Unmarshal(rp, &o)
			c.PrepareRename = o.PrepareProvider
		}
	}
	if c.CodeActionProvider {
		if cp := bytes.TrimSpace(raw.CodeActionProvider); len(cp) > 0 && cp[0] == '{' {
			var o struct {
				CodeActionKinds []string `json:"codeActionKinds"`
				ResolveProvider bool     `json:"resolveProvider"`
			}
			json.Unmarshal(cp, &o)
			c.CodeActionKinds, c.CodeActionResolve = o.CodeActionKinds, o.ResolveProvider
		}
	}
	if raw.ExecuteCommandProvider != nil {
		c.ExecuteCommandProvider = true
		c.ExecuteCommands = raw.ExecuteCommandProvider.Commands
	}
	if c.PositionEncoding == "" {
		c.PositionEncoding = UTF16 // 协议的默认
	}
	if raw.CompletionProvider != nil {
		c.CompletionProvider = true
		c.TriggerCharacters = raw.CompletionProvider.TriggerCharacters
		c.CompletionResolve = raw.CompletionProvider.ResolveProvider
	}
	if raw.SignatureHelpProvider != nil {
		c.SignatureHelpProvider = true
		c.SignatureTriggers = raw.SignatureHelpProvider.TriggerCharacters
		c.SignatureRetriggers = raw.SignatureHelpProvider.RetriggerCharacters
	}
	if raw.Workspace != nil && raw.Workspace.WorkspaceFolders != nil {
		wf := raw.Workspace.WorkspaceFolders
		c.Folders = wf.Supported
		cn := bytes.TrimSpace(wf.ChangeNotifications)
		c.FolderChanges = wf.Supported && (bytes.Equal(cn, []byte("true")) || (len(cn) > 0 && cn[0] == '"'))
	}
	s := bytes.TrimSpace(raw.TextDocumentSync)
	switch {
	case len(s) == 0 || bytes.Equal(s, []byte("null")):
		c.Sync = TextDocumentSync{}
	case s[0] == '{':
		var o struct {
			OpenClose bool            `json:"openClose"`
			Change    int             `json:"change"`
			Save      json.RawMessage `json:"save"`
		}
		if err := json.Unmarshal(s, &o); err != nil {
			return err
		}
		c.Sync = TextDocumentSync{OpenClose: o.OpenClose, Kind: o.Change, Save: boolOrObject(o.Save)}
	default:
		var k int
		if err := json.Unmarshal(s, &k); err != nil {
			return err
		}
		// 只给一个数字时：openClose 和 change 都按它来，不要 didSave
		c.Sync = TextDocumentSync{OpenClose: k > 0, Kind: k}
	}
	return nil
}

// DidChangeWorkspaceFoldersParams 是 workspace/didChangeWorkspaceFolders 的参数。
type DidChangeWorkspaceFoldersParams struct {
	Event WorkspaceFoldersChangeEvent `json:"event"`
}

// WorkspaceFoldersChangeEvent 是加了和去掉的文件夹。
type WorkspaceFoldersChangeEvent struct {
	Added   []WorkspaceFolder `json:"added"`
	Removed []WorkspaceFolder `json:"removed"`
}

// DidChangeConfigurationParams 是 workspace/didChangeConfiguration 的参数。
type DidChangeConfigurationParams struct {
	Settings any `json:"settings"`
}

// ---- 服务器发来的请求 ----

// ConfigurationParams 是 workspace/configuration 的参数。
type ConfigurationParams struct {
	Items []ConfigurationItem `json:"items"`
}

// ConfigurationItem 是要的一节设置。
type ConfigurationItem struct {
	ScopeURI DocumentURI `json:"scopeUri,omitempty"`
	Section  string      `json:"section,omitempty"`
}

// RegistrationParams 是 client/registerCapability 的参数。
type RegistrationParams struct {
	Registrations []Registration `json:"registrations"`
}

// Registration 是一项动态注册。
type Registration struct {
	ID              string          `json:"id"`
	Method          string          `json:"method"`
	RegisterOptions json.RawMessage `json:"registerOptions,omitempty"`
}

// 消息类型（window/logMessage、showMessage）。
const (
	MessageError   = 1
	MessageWarning = 2
	MessageInfo    = 3
	MessageLog     = 4
)

// LogMessageParams 是 window/logMessage、window/showMessage 的参数。
type LogMessageParams struct {
	Type    int    `json:"type"`
	Message string `json:"message"`
}

// ShowDocumentParams 是 window/showDocument 的参数。
type ShowDocumentParams struct {
	URI       string `json:"uri"`
	External  bool   `json:"external,omitempty"`
	TakeFocus bool   `json:"takeFocus,omitempty"`
}

// ShowDocumentResult 是 window/showDocument 的回复。
type ShowDocumentResult struct {
	Success bool `json:"success"`
}

// ApplyWorkspaceEditResult 是 workspace/applyEdit 的回复：没有有效令牌时总是 Applied=false（见 ApplyEditRequest）。
type ApplyWorkspaceEditResult struct {
	Applied       bool   `json:"applied"`
	FailureReason string `json:"failureReason,omitempty"`
}
