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
	if !m.h.ProblemState().replaceFile(lintSet{root, "lsp:" + server}, rel, ps, lspMaxPerSrv) {
		return false
	}
	m.touchProblems(map[string]bool{abs: true})
	return true
}

// LSPAnchor 按服务器算诊断时的那一版内容 txt 给缓冲区 b 记下文件 abs 的问题的锚点，编辑器沿之后的编辑挪过来。
func (m Mod) LSPAnchor(b *text.Buffer, txt, abs string) {
	m.h.ProblemState().anchor(b, docs.StringRev(txt), diagnosticsIn(txt, m.problemsOf(abs)))
}

// LSPDrop 拿掉服务器 server 报的问题；root 不为空时只拿这个仓库的（每个根一个进程的那种），all 为 true 时不管 root。
func (m Mod) LSPDrop(server, root string, all bool) {
	if abs := m.h.ProblemState().drop("lsp:"+server, root, all); len(abs) > 0 {
		m.touchProblems(abs)
	}
}

// FromLSP 把一次诊断换成问题（后台）：有对着的文本时按它换算成字节行列，没有（服务器自己从磁盘读的文件）时
// 行照用、列按字符数近似（UTF-8 时就是字节）。Root、Rel 回主线程再填。
func FromLSP(ev lsp.Diagnostics) []Problem {
	if len(ev.Items) == 0 {
		return nil
	}
	ps := make([]Problem, 0, len(ev.Items))
	at := func(p lsp.Position) (line, col int) {
		if ev.Text == nil {
			return p.Line + 1, p.Character + 1
		}
		off := lsp.ToOff(ev.Text, p, ev.Encoding)
		l := ev.Text.LineOf(off)
		return l + 1, off - ev.Text.LineStart(l) + 1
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
	return ps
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
func dedupeLSP(sets map[lintSet][]Problem) map[lintSet][]Problem {
	type at struct {
		root, rel string
		line      int
	}
	var seen map[at][]string
	for s, ps := range sets {
		if !strings.HasPrefix(s.lang, "lsp:") {
			continue
		}
		if seen == nil {
			seen = map[at][]string{}
		}
		for _, q := range ps {
			k := at{q.Root, q.Rel, q.Line}
			seen[k] = append(seen[k], normMsg(q.Msg))
		}
	}
	if seen == nil {
		return sets
	}
	out := make(map[lintSet][]Problem, len(sets))
	for s, ps := range sets {
		if strings.HasPrefix(s.lang, "lsp:") {
			out[s] = ps
			continue
		}
		out[s] = slices.DeleteFunc(slices.Clone(ps), func(q Problem) bool {
			msgs := seen[at{q.Root, q.Rel, q.Line}]
			m := normMsg(q.Msg)
			return slices.ContainsFunc(msgs, func(o string) bool { return sameMsg(o, m) })
		})
	}
	return out
}
