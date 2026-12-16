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
	if changed {
		m.touchProblems(evicted)
		p.touchFile(abs)
	}
	return changed
}

// LSPAnchor 给缓冲区 b 记下服务器 server 刚在文件（仓库 root 里的 rel）报的问题的锚点：rev 是服务器算诊断时的那一版，
// ds 是 FromLSP 在后台按它算好的位置，编辑器沿之后的编辑挪过来。只记这个服务器的，别的来源的锚点不动；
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

// LSPDrop 拿掉服务器 server 报的问题：all 为 true 时全部，否则只拿仓库 root 的（"" 是不在仓库里的文件）。
func (m Mod) LSPDrop(server, root string, all bool) {
	if abs := m.h.ProblemState().drop("lsp:"+server, root, all); len(abs) > 0 {
		m.touchProblems(abs)
	}
}

// FromLSP 把一次诊断换成问题 ps，和它们在服务器那一版文字里的位置 ds（一一对应）；后台调。没有对着的文本（服务器自己从磁盘
// 读的文件）时行照用、列按字符数近似（UTF-8 时就是字节），ds 为 nil。Root、Rel 回主线程再填。
func FromLSP(ev lsp.Diagnostics) (ps []Problem, ds []text.Diagnostic) {
	if len(ev.Items) == 0 {
		return nil, nil
	}
	at := func(p lsp.Position) (line, col int) { return p.Line + 1, p.Character + 1 }
	if ev.Text != nil {
		m := lsp.NewPosMapper(ev.Text, ev.Encoding)
		at = func(p lsp.Position) (int, int) {
			_, line, col := m.ToOffLineCol(p)
			return line + 1, col + 1
		}
	}
	for _, it := range ev.Items {
		q := Problem{Sev: lspSeverity(it.Severity), Msg: strings.TrimSpace(it.Message), Source: ev.Server}
		q.Line, q.Col = at(it.Range.Start)
		q.EndLine, q.EndCol = at(it.Range.End)
		if q.EndLine < q.Line || q.EndLine == q.Line && q.EndCol <= q.Col {
			q.EndLine, q.EndCol = 0, 0 // 空范围：按标识符尾算
		}
		ps = append(ps, q)
	}
	if ev.Text != nil {
		ds = diagnosticsAt(ev.Text, ps)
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

// lspSaid 是语言服务器在仓库 root 的文件 rel 里报的问题。
func (p *State) lspSaid(root, rel string) (out []Problem) {
	for s, files := range p.byFile {
		if s.root == root && s.isLSP() {
			out = append(out, files[rel]...)
		}
	}
	return out
}

// saidBy 认出检查命令报的问题里语言服务器也报了的：said（服务器在同一个文件里报的）在同一行有同一句。
func saidBy(said []Problem) func(Problem) bool {
	type at struct {
		root string
		line int
	}
	msgs := map[at][]string{}
	for _, q := range said {
		k := at{q.Root, q.Line}
		msgs[k] = append(msgs[k], normMsg(q.Msg))
	}
	return func(q Problem) bool {
		on := msgs[at{q.Root, q.Line}]
		if len(on) == 0 {
			return false
		}
		m := normMsg(q.Msg)
		return slices.ContainsFunc(on, func(o string) bool { return sameMsg(o, m) })
	}
}
