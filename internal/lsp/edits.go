package lsp

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// 第 3 期：WorkspaceEdit 的解析（rename、代码操作、服务器发来的 applyEdit 共用）。这个包只解析、换算、校验，
// 从不改任何文件或文本：怎么预览、怎么应用由 app 决定。

// WorkspaceEdit 是解析好的 WorkspaceEdit。
type WorkspaceEdit struct {
	Server   string   // Spec.Name
	Encoding Encoding // FileEdit.Positions 的 Character 的数法
	// Files 是每个文件的改动，按路径排序；同一个文件只出现一次。
	Files []FileEdit
	// ResourceOps 不为空时编辑里有建、改名、删文件的操作（Grove 不做，app 该整个拒绝）：每项一句描述，
	// 如 "create /r/a.go"、"rename /r/a.go → /r/b.go"、"delete /r/a.go"。
	ResourceOps []string
}

// Empty 说明编辑什么都不改（rename 回了 null、代码操作的 edit 是空的）。
func (w WorkspaceEdit) Empty() bool { return len(w.Files) == 0 && len(w.ResourceOps) == 0 }

// FileEdit 是一个文件的改动。
type FileEdit struct {
	URI  DocumentURI
	Path string // 绝对路径
	// HasVersion 是服务器给了版本（documentChanges 里的 version 不为 null）；WireVersion 是那个线上的版本号。
	// 打开着的文档按它找回当时发出去的文本；没打开的文件 Grove 没发过版本，它只供参考。
	HasVersion  bool
	WireVersion int32
	// Open 是这个服务器打开着这份文档（发过 didOpen）。这时 Holder、Version、Text 是编辑对着的那份文本
	// （带版本时按版本找，没带时是发请求时服务器手里的那份），Edits 是它里面的字节偏移，排好序、互不重叠。
	// app 要在 Holder 的当前版本还是 Version 时才能直接用。
	Open    bool
	Holder  any
	Version uint64
	Text    Text
	Edits   []Edit
	// Positions 是没打开的文件的改动（LSP 行列，按 WorkspaceEdit.Encoding 数），按位置排好序、互不重叠；
	// 用 ResolveEdits 按文件内容换成字节偏移。Open 时为空。
	Positions []TextEdit
}

// ErrEditVersion 是编辑对着的文档版本已经找不回来了（文档在那之后又改过好几次，或服务器给的版本 Grove 没发过）。
var ErrEditVersion = errors.New("lsp: 编辑对着的文档版本已经变了")

// parsedEdit 是线上 WorkspaceEdit 解出来、还没和文档状态对上的样子。
type parsedEdit struct {
	files []parsedFile
	ops   []string
}

type parsedFile struct {
	uri     DocumentURI
	path    string
	version *int32
	edits   []TextEdit // 按位置排好序、互不重叠
}

type workspaceEditWire struct {
	Changes         map[DocumentURI][]json.RawMessage `json:"changes"`
	DocumentChanges []json.RawMessage                 `json:"documentChanges"`
}

// textEditWire 是 TextEdit / AnnotatedTextEdit（annotationId 不管）。
type textEditWire struct {
	Range   *Range  `json:"range"`
	NewText *string `json:"newText"`
}

// filePath 是 file:// URI 的路径；别的 URI 是错误。
func filePath(u DocumentURI) (string, error) {
	p, ok := u.Path()
	if !ok {
		return "", fmt.Errorf("lsp: 编辑里的 %q 不是本机文件的 file:// URI", string(u))
	}
	return p, nil
}

// parseWorkspaceEdit 解线上的 WorkspaceEdit：有 documentChanges 时只看它（TextDocumentEdit 和建、改名、删文件），
// 否则看 changes。URI 不是 file://、改动缺字段、位置为负、开头在结尾后面、同一文件里的改动重叠、同一个文件
// 出现两次（documentChanges 是按顺序应用的，后一处的位置对着前一处改完的文本，这里不做）都是错误。
// changeAnnotations 不管。null 是空编辑。
func parseWorkspaceEdit(b json.RawMessage) (*parsedEdit, error) {
	pe := &parsedEdit{}
	if isNull(b) {
		return pe, nil
	}
	var w workspaceEditWire
	if err := json.Unmarshal(b, &w); err != nil {
		return nil, fmt.Errorf("lsp: WorkspaceEdit 解不开：%w", err)
	}
	seen := map[string]bool{}
	add := func(u DocumentURI, version *int32, raws []json.RawMessage) error {
		path, err := filePath(u)
		if err != nil {
			return err
		}
		if seen[path] {
			return fmt.Errorf("lsp: 编辑里 %s 出现了不止一次", path)
		}
		seen[path] = true
		edits, err := parseTextEdits(raws)
		if err != nil {
			return fmt.Errorf("lsp: %s 的改动：%w", path, err)
		}
		pe.files = append(pe.files, parsedFile{uri: u, path: path, version: version, edits: edits})
		return nil
	}
	if w.DocumentChanges != nil {
		for _, raw := range w.DocumentChanges {
			var probe struct {
				Kind         string `json:"kind"`
				URI          DocumentURI
				OldURI       DocumentURI `json:"oldUri"`
				NewURI       DocumentURI `json:"newUri"`
				TextDocument *struct {
					URI     DocumentURI `json:"uri"`
					Version *int32      `json:"version"`
				} `json:"textDocument"`
				Edits []json.RawMessage `json:"edits"`
			}
			if err := json.Unmarshal(raw, &probe); err != nil {
				return nil, fmt.Errorf("lsp: documentChanges 里的一项解不开：%w", err)
			}
			switch probe.Kind {
			case "create", "delete":
				p, err := filePath(probe.URI)
				if err != nil {
					return nil, err
				}
				pe.ops = append(pe.ops, probe.Kind+" "+p)
			case "rename":
				from, err := filePath(probe.OldURI)
				if err != nil {
					return nil, err
				}
				to, err := filePath(probe.NewURI)
				if err != nil {
					return nil, err
				}
				pe.ops = append(pe.ops, "rename "+from+" → "+to)
			case "":
				if probe.TextDocument == nil {
					return nil, fmt.Errorf("lsp: documentChanges 里的一项没有 textDocument")
				}
				if err := add(probe.TextDocument.URI, probe.TextDocument.Version, probe.Edits); err != nil {
					return nil, err
				}
			default:
				return nil, fmt.Errorf("lsp: documentChanges 里有不认识的操作 %q", probe.Kind)
			}
		}
	} else {
		for u, raws := range w.Changes {
			if err := add(u, nil, raws); err != nil {
				return nil, err
			}
		}
	}
	slices.SortFunc(pe.files, func(a, b parsedFile) int { return strings.Compare(a.path, b.path) })
	return pe, nil
}

// posLess 是 a 在 b 前面。
func posLess(a, b Position) bool {
	return a.Line < b.Line || a.Line == b.Line && a.Character < b.Character
}

// parseTextEdits 解一个文件的改动并按位置排序（开头相同的保持原来的先后：同一处的几个插入按数组顺序），
// 查缺字段、负数、开头在结尾后面、互相重叠。
func parseTextEdits(raws []json.RawMessage) ([]TextEdit, error) {
	out := make([]TextEdit, 0, len(raws))
	for _, raw := range raws {
		var w textEditWire
		if err := json.Unmarshal(raw, &w); err != nil {
			return nil, err
		}
		if w.Range == nil || w.NewText == nil {
			return nil, fmt.Errorf("改动缺 range 或 newText：%s", raw)
		}
		r := *w.Range
		if r.Start.Line < 0 || r.Start.Character < 0 || r.End.Line < 0 || r.End.Character < 0 {
			return nil, fmt.Errorf("改动的位置是负数：%v", r)
		}
		if posLess(r.End, r.Start) {
			return nil, fmt.Errorf("改动的开头在结尾后面：%v", r)
		}
		out = append(out, TextEdit{Range: r, NewText: *w.NewText})
	}
	sortTextEdits(out)
	for i := 1; i < len(out); i++ {
		if posLess(out[i].Range.Start, out[i-1].Range.End) {
			return nil, fmt.Errorf("改动互相重叠：%v 和 %v", out[i-1].Range, out[i].Range)
		}
	}
	return out, nil
}

func sortTextEdits(es []TextEdit) {
	slices.SortStableFunc(es, func(a, b TextEdit) int {
		switch {
		case posLess(a.Range.Start, b.Range.Start):
			return -1
		case posLess(b.Range.Start, a.Range.Start):
			return 1
		case posLess(a.Range.End, b.Range.End):
			return -1
		case posLess(b.Range.End, a.Range.End):
			return 1
		}
		return 0
	})
}

// editsOn 把按位置排好序的改动换成 t 里的字节偏移。行超过最后一行之后一行是错误（服务器看到的文本和 t 不一样）；
// 列超过行尾截到行尾（协议这么规定），落在字符中间退到字符开头（同 ToOff）。换算后再查一次重叠。
func editsOn(t Text, in []TextEdit, enc Encoding) ([]Edit, error) {
	if len(in) == 0 {
		return nil, nil
	}
	var pm PosMapper
	pm.init(t, enc)
	n := pm.lineCount
	out := make([]Edit, len(in))
	for i, e := range in {
		if e.Range.Start.Line > n || (e.Range.Start.Line == n && e.Range.Start.Character > 0) ||
			e.Range.End.Line > n || (e.Range.End.Line == n && e.Range.End.Character > 0) {
			return nil, fmt.Errorf("lsp: 改动 %v 在文本外（共 %d 行）", e.Range, n)
		}
		a, z := pm.ToOff(e.Range.Start), pm.ToOff(e.Range.End)
		if z < a {
			return nil, fmt.Errorf("lsp: 改动 %v 换算后开头在结尾后面", e.Range)
		}
		out[i] = Edit{Start: a, End: z, NewText: e.NewText}
		if i > 0 && a < out[i-1].End {
			return nil, fmt.Errorf("lsp: 改动 %v 换算后和前一处重叠", e.Range)
		}
	}
	return out, nil
}

// ResolveEdits 把没打开的文件的改动（FileEdit.Positions，按 enc 数）换成 content 里的字节偏移，排好序、互不重叠。
// content 是文件现在的内容（磁盘上读的原样）：\r\n、\r、\n 都算换行，列不算换行符。行在文件外、开头在结尾后面、
// 重叠都是错误。纯函数，任何 goroutine 都能调。
func ResolveEdits(content string, edits []TextEdit, enc Encoding) ([]Edit, error) {
	es := slices.Clone(edits)
	for _, e := range es {
		r := e.Range
		if r.Start.Line < 0 || r.Start.Character < 0 || r.End.Line < 0 || r.End.Character < 0 || posLess(r.End, r.Start) {
			return nil, fmt.Errorf("lsp: 改动的范围不合法：%v", r)
		}
	}
	sortTextEdits(es)
	return editsOn(newContentText(content), es, enc)
}

// contentText 是磁盘内容上的 Text：\r\n、\r、\n 都是换行，LineEnd 在换行符之前。
type contentText struct {
	s            string
	starts, ends []int
}

func newContentText(s string) *contentText {
	est := strings.Count(s, "\n") + 1
	t := &contentText{
		s:      s,
		starts: make([]int, 1, est),
		ends:   make([]int, 0, est),
	}
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\n':
			t.ends = append(t.ends, i)
			t.starts = append(t.starts, i+1)
		case '\r':
			t.ends = append(t.ends, i)
			if i+1 < len(s) && s[i+1] == '\n' {
				i++
			}
			t.starts = append(t.starts, i+1)
		}
	}
	t.ends = append(t.ends, len(s))
	return t
}

func (t *contentText) Len() int       { return len(t.s) }
func (t *contentText) LineCount() int { return len(t.starts) }

func (t *contentText) LineStart(i int) int {
	if i < 0 {
		return 0
	}
	if i >= len(t.starts) {
		return len(t.s)
	}
	return t.starts[i]
}

func (t *contentText) LineEnd(i int) int {
	if i < 0 {
		i = 0
	}
	if i >= len(t.ends) {
		return len(t.s)
	}
	return t.ends[i]
}

func (t *contentText) LineOf(off int) int {
	return max(0, sort.SearchInts(t.starts, off+1)-1)
}

func (t *contentText) Slice(start, end int) string {
	start = min(max(start, 0), len(t.s))
	end = min(max(end, start), len(t.s))
	return t.s[start:end]
}

// Chunks 满足 chunker 接口，零复制交出 [start, end) 切片。
func (t *contentText) Chunks(start, end int, fn func(string) bool) {
	start = min(max(start, 0), len(t.s))
	end = min(max(end, start), len(t.s))
	if start < end {
		fn(t.s[start:end])
	}
}

// toWorkspaceEditLocked 把解好的编辑和文档状态对上：打开着的文档找回编辑对着的那份文本、换成字节偏移；
// 带版本的按版本找，没带的用线上版本号不超过 atWire（发请求时的 s.wire）的最后一份。找不回来是 ErrEditVersion。
func (s *Server) toWorkspaceEditLocked(ss *session, pe *parsedEdit, atWire int32) (WorkspaceEdit, error) {
	we := WorkspaceEdit{Server: s.spec.Name, Encoding: ss.enc, ResourceOps: pe.ops}
	for _, f := range pe.files {
		fe := FileEdit{URI: f.uri, Path: f.path}
		if f.version != nil {
			fe.HasVersion, fe.WireVersion = true, *f.version
		}
		ds := s.docs[FileURI(f.path)]
		if ds == nil || !ds.opened || len(ds.sent) == 0 {
			fe.Positions = f.edits
			we.Files = append(we.Files, fe)
			continue
		}
		i := -1
		if f.version != nil {
			i = slices.IndexFunc(ds.sent, func(x sentSnap) bool { return x.wire == *f.version })
		} else {
			for j := len(ds.sent) - 1; j >= 0; j-- {
				if ds.sent[j].wire <= atWire {
					i = j
					break
				}
			}
		}
		if i < 0 {
			return WorkspaceEdit{}, fmt.Errorf("%w：%s", ErrEditVersion, f.path)
		}
		snap := ds.sent[i]
		edits, err := editsOn(snap.text, f.edits, ss.enc)
		if err != nil {
			return WorkspaceEdit{}, fmt.Errorf("%s：%w", f.path, err)
		}
		fe.Open, fe.Holder, fe.Version, fe.Text, fe.Edits = true, snap.holder, snap.version, snap.text, edits
		we.Files = append(we.Files, fe)
	}
	return we, nil
}
