package problems

import (
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/text"
)

// 这个文件是语言服务器报的诊断进问题面板的那一段：换成 Problem、按 lintSet{仓库, "lsp:"+服务器名} 存、
// 记锚点、服务器停了时拿掉，以及和检查命令报的去重。internal/app 的语言服务模块收到诊断、服务器状态变了时调这里。

const lspMaxPerSrv = 10000 // 一个服务器的问题最多留这么多（一个文件 1000 条 Manager 已经截了）

// LSPReplace 换掉服务器 server 在文件 abs（仓库 root 里的 rel）报的问题；回 false 是本来就没有、现在也没有。
func (m Mod) LSPReplace(server, abs, root, rel string, ps []Problem) bool {
	set, p := lintSet{root, "lsp:" + server}, m.h.ProblemState()
	if p.sameFile(set, rel, ps, lspMaxPerSrv) {
		// 一样的又报了一遍（gopls、tsc 每次改动后都重报）：列表不用重新去重、排序；编辑器换成这一版的锚点（调用方接着记）
		p.touchFile(abs)
		return true
	}
	changed, evicted := p.replaceFile(set, rel, ps, lspMaxPerSrv)
	if !changed {
		return false
	}
	if len(evicted) == 0 {
		m.touchOne(abs)
		return true
	}
	evicted[abs] = true
	m.touchProblems(evicted)
	return true
}

// LSPAnchor 给缓冲区 b 记下服务器 server 刚在文件（仓库 root 里的 rel）报的问题的锚点：rev 是服务器算诊断时的那一版，
// ds 是 FromLSPWithDiags / LSPDiagnostics 在后台按它算好的位置，编辑器沿之后的编辑挪过来。只记这个服务器的，别的来源的锚点不动；
// 主线程上不拷缓冲区、不扫文字。
func (m Mod) LSPAnchor(b *text.Buffer, server, root, rel string, rev docs.Revision, ds []text.Diagnostic) {
	lang := "lsp:" + server
	p := m.h.ProblemState()
	qs := p.byFile[lintSet{root, lang}][rel]
	if len(qs) != len(ds) {
		return // 超过上限截掉了一部分：SyncProblems 按现在的文字算
	}
	p.anchor(b, lang, lintAnchor{rev, qs, ds})
}

// LSPDiagnostics 是 FromLSP 换出来的 ps 在服务器那一版文字里的位置（后台；和 ps 一一对应）；没有对着的文本时为 nil。
func LSPDiagnostics(ev lsp.Diagnostics, ps []Problem) []text.Diagnostic {
	if ev.Text == nil || len(ps) == 0 {
		return nil
	}
	return diagnosticsAt(ev.Text, ps)
}

// LSPDrop 拿掉服务器 server 报的问题：all 为 true 时全部，否则只拿仓库 root 的（"" 是不在仓库里的文件）。
func (m Mod) LSPDrop(server, root string, all bool) {
	if abs := m.h.ProblemState().drop("lsp:"+server, root, all); len(abs) > 0 {
		m.touchProblems(abs)
	}
}

// FromLSP 把一次诊断换成问题（后台）：有对着的文本时按它换算成字节行列，没有（服务器自己从磁盘读的文件）时
// 行照用、列按字符数近似（UTF-8 时就是字节）。Root、Rel 回主线程再填。
func FromLSP(ev lsp.Diagnostics) []Problem {
	ps, _ := fromLSP(ev, false)
	return ps
}

// FromLSPWithDiags 一次遍历同时把诊断换成 Problem 与编辑器里的 text.Diagnostic（后台），
// 共用 lsp.PosMapper 避免重复定位与行列回查；没有对着的文本时 ds 为 nil。
func FromLSPWithDiags(ev lsp.Diagnostics) ([]Problem, []text.Diagnostic) {
	return fromLSP(ev, true)
}

func fromLSP(ev lsp.Diagnostics, wantDiags bool) ([]Problem, []text.Diagnostic) {
	if len(ev.Items) == 0 {
		return nil, nil
	}
	ps := make([]Problem, 0, len(ev.Items))
	if ev.Text == nil {
		for _, it := range ev.Items {
			q := Problem{
				Line:   it.Range.Start.Line + 1,
				Col:    it.Range.Start.Character + 1,
				Sev:    lspSeverity(it.Severity),
				Msg:    strings.TrimSpace(it.Message),
				Source: ev.Server,
			}
			el, ec := it.Range.End.Line+1, it.Range.End.Character+1
			if el > q.Line || el == q.Line && ec > q.Col {
				q.EndLine, q.EndCol = el, ec
			}
			ps = append(ps, q)
		}
		return ps, nil
	}

	m := lsp.NewPosMapper(ev.Text, ev.Encoding)
	var ds []text.Diagnostic
	var n int
	var ch textChunker
	var sc *identScanner
	if wantDiags {
		ds = make([]text.Diagnostic, 0, len(ev.Items))
		n = ev.Text.Len()
		ch, _ = ev.Text.(textChunker)
	}
	for _, it := range ev.Items {
		sOff, sLine, sCol := m.ToOffLineCol(it.Range.Start)
		eOff, eLine, eCol := m.ToOffLineCol(it.Range.End)
		q := Problem{
			Line:   sLine + 1,
			Col:    sCol + 1,
			Sev:    lspSeverity(it.Severity),
			Msg:    strings.TrimSpace(it.Message),
			Source: ev.Server,
		}
		el, ec := eLine+1, eCol+1
		if el > q.Line || el == q.Line && ec > q.Col {
			q.EndLine, q.EndCol = el, ec
		}
		ps = append(ps, q)
		if wantDiags {
			e := eOff
			if e <= sOff {
				if ch != nil {
					if sc == nil {
						sc = newIdentScanner()
					}
					e = sOff + sc.scan(ch, sOff, n)
				} else {
					le := ev.Text.LineEnd(sLine)
					e = sOff + identTailBytes(ev.Text.Slice(sOff, le))
				}
			}
			e = min(max(e, sOff+1), n)
			ds = append(ds, text.Diagnostic{Start: sOff, End: e, Severity: q.Sev, Message: q.Msg, Source: q.Source})
		}
	}
	return ps, ds
}

// lspSeverity 是协议里的级别（1 错误、2 警告、3 信息、4 提示，没写算错误）。
func lspSeverity(s int) text.Severity {
	switch s {
	case 2:
		return text.SeverityWarning
	case 3:
		return text.SeverityInfo
	case 4:
		return text.SeverityHint
	}
	return text.SeverityError
}

// normMsg 是比较问题用的信息：小写、空白并成一个。
func normMsg(s string) string { return strings.Join(strings.Fields(strings.ToLower(s)), " ") }

// sameMsg 是两句信息算同一个问题：一样，或者短的那句（至少 8 个字节）是长的那句的一部分（"vet: "、"error TS2304: " 这种前缀）。
func sameMsg(x, y string) bool {
	if x == y {
		return true
	}
	if len(x) > len(y) {
		x, y = y, x
	}
	return len(x) >= 8 && strings.Contains(y, x)
}

// dedupeLSP 去掉检查命令报的、语言服务器在同一个文件同一行也报了同一句的问题（ProblemList 里）。
// 只有语言服务器或只有检查命令时直接零分配返回。
func dedupeLSP(byFile map[lintSet]map[string][]Problem) map[lintSet]map[string][]Problem {
	hasLSP, hasLint := false, false
	for s := range byFile {
		if strings.HasPrefix(s.lang, "lsp:") {
			hasLSP = true
		} else {
			hasLint = true
		}
		if hasLSP && hasLint {
			break
		}
	}
	if !hasLSP || !hasLint {
		return byFile
	}
	type at struct {
		root, rel string
		line      int
	}
	seen := map[at][]string{}
	for s, files := range byFile {
		if !strings.HasPrefix(s.lang, "lsp:") {
			continue
		}
		for _, ps := range files {
			for _, q := range ps {
				k := at{q.Root, q.Rel, q.Line}
				seen[k] = append(seen[k], normMsg(q.Msg))
			}
		}
	}
	out := make(map[lintSet]map[string][]Problem, len(byFile))
	for s, files := range byFile {
		if strings.HasPrefix(s.lang, "lsp:") {
			out[s] = files
			continue
		}
		fOut := make(map[string][]Problem, len(files))
		for rel, ps := range files {
			kept := slices.DeleteFunc(slices.Clone(ps), func(q Problem) bool {
				msgs := seen[at{q.Root, q.Rel, q.Line}]
				if len(msgs) == 0 {
					return false
				}
				m := normMsg(q.Msg)
				return slices.ContainsFunc(msgs, func(o string) bool { return sameMsg(o, m) })
			})
			if len(kept) > 0 {
				fOut[rel] = kept
			}
		}
		if len(fOut) > 0 {
			out[s] = fOut
		}
	}
	return out
}

// dedupeFileLSP 只对单个文件里的多来源问题做 LSP vs 检查命令去重（SyncProblems 用），返回去重后各问题出现次数。
func dedupeFileLSP(fp map[string][]Problem) map[Problem]int {
	type at struct {
		root, rel string
		line      int
	}
	seen := map[at][]string{}
	total := 0
	for lang, ps := range fp {
		total += len(ps)
		if !strings.HasPrefix(lang, "lsp:") {
			continue
		}
		for _, q := range ps {
			k := at{q.Root, q.Rel, q.Line}
			seen[k] = append(seen[k], normMsg(q.Msg))
		}
	}
	shown := make(map[Problem]int, total)
	for lang, ps := range fp {
		isLSP := strings.HasPrefix(lang, "lsp:")
		for _, q := range ps {
			if !isLSP {
				msgs := seen[at{q.Root, q.Rel, q.Line}]
				if len(msgs) > 0 {
					m := normMsg(q.Msg)
					if slices.ContainsFunc(msgs, func(o string) bool { return sameMsg(o, m) }) {
						continue
					}
				}
			}
			shown[q]++
		}
	}
	return shown
}
