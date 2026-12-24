package langclient

import (
	"strings"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/lsp"
)

// 这个文件把语言服务器给的说明（悬停、补全、签名的 MarkupContent）拆成界面要的：声明那段代码和说明的原文。
// 排版（标题、列表、代码块、链接）是界面的事，这里不碰 Markdown 的标记。

// lspDocMax 是一段说明最多留多少字节：卡片里能滚，但几百 KB 的（有的包把整本手册写在注释里）不必都排出来。
const lspDocMax = 16 << 10

// DocText 是一段说明：Markdown 为 false 的照原样写（换行也照旧），按名字找到的注释都是。
type DocText struct {
	Text     string
	Markdown bool
}

// docText 是服务器给的 m，去掉两头的空行。
func docText(m lsp.MarkupContent) DocText {
	return DocText{Text: clip(trimBlank(lfOnly(m.Value)), lspDocMax), Markdown: m.Kind == "markdown"}
}

// lfOnly 把 \r\n 换成 \n。
func lfOnly(s string) string {
	if strings.Contains(s, "\r\n") {
		s = strings.ReplaceAll(s, "\r\n", "\n")
	}
	return s
}

// trimBlank 去掉开头的空行和末尾的空白：第一行的缩进留着（缩进四格的是代码块）。
func trimBlank(s string) string {
	s = strings.TrimRight(s, " \t\n")
	for {
		l, rest, ok := strings.Cut(s, "\n")
		if !ok || strings.TrimSpace(l) != "" {
			return s
		}
		s = rest
	}
}

// hoverText 把悬停内容拆成声明（code，lang 是代码块上写的语言，可能是空）和说明。声明是打头的那个代码块，或者前面只有标题、
// 前面就是分隔线的（clangd 把它放在最后）；紧挨着的几个打头的代码块算一段（rust-analyzer 先一块模块路径，再一块声明）。
// 说明中间举例的代码块留在说明里。纯文本的整段算说明。
func hoverText(m lsp.MarkupContent) (code, lang string, doc DocText) {
	if m.Kind != "markdown" {
		return "", "", docText(m)
	}
	lines := strings.Split(lfOnly(m.Value), "\n")
	var rest, decl []string
	lead, ruled := true, false // 到这里为止只有空行、标题和分隔线；上一行有字的是分隔线
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		mark, info := fenceOpen(l)
		if mark == "" {
			t := strings.TrimSpace(l)
			if len(decl) > 0 && t != "" {
				rest = append(rest, lines[i:]...) // 声明后面的都是说明
				break
			}
			if t != "" {
				ruled = isRule(t)
				lead = lead && (ruled || strings.HasPrefix(t, "#"))
			}
			rest = append(rest, l)
			continue
		}
		end := i + 1
		for end < len(lines) && !fenceClose(lines[end], mark) {
			end++
		}
		if !lead && !ruled && len(decl) == 0 {
			rest = append(rest, lines[i:min(end+1, len(lines))]...)
			i = end
			continue
		}
		if lang == "" {
			lang = info
		}
		decl = append(decl, strings.TrimRight(strings.Join(lines[i+1:end], "\n"), " \t\n"))
		i = end
	}
	code = clip(strings.Join(decl, "\n"), lspDocMax)
	return code, lang, DocText{Text: clip(trimRules(rest), lspDocMax-len(code)), Markdown: true}
}

// trimRules 把 lines 连起来，去掉两头的空行和分隔线（声明拿走以后它们什么都不隔了）。
func trimRules(lines []string) string {
	idle := func(l string) bool { t := strings.TrimSpace(l); return t == "" || isRule(t) }
	for len(lines) > 0 && idle(lines[0]) {
		lines = lines[1:]
	}
	for len(lines) > 0 && idle(lines[len(lines)-1]) {
		lines = lines[:len(lines)-1]
	}
	return strings.TrimRight(strings.Join(lines, "\n"), " \t")
}

// isRule 是 t（去掉了两头空白的一行）是不是 Markdown 的分隔线。
func isRule(t string) bool {
	if len(t) < 3 || !strings.ContainsRune("-*_", rune(t[0])) {
		return false
	}
	n := 0
	for i := range len(t) {
		switch t[i] {
		case t[0]:
			n++
		case ' ', '\t':
		default:
			return false
		}
	}
	return n >= 3
}

// fenceOpen 是 l 开了一个代码块：mark 是那串 ``` 或 ~~~，info 是后面写的语言；不是的 mark 为空。
func fenceOpen(l string) (mark, info string) {
	t := strings.TrimLeft(l, " \t")
	if len(t) < 3 || t[0] != '`' && t[0] != '~' {
		return "", ""
	}
	n := len(t) - len(strings.TrimLeft(t, t[:1]))
	info = strings.TrimSpace(t[n:])
	if n < 3 || t[0] == '`' && strings.Contains(info, "`") { // ```x``` 写在一行里的是行内代码
		return "", ""
	}
	info, _, _ = strings.Cut(info, " ")
	return t[:n], info
}

// fenceClose 是 l 收掉用 mark 开的代码块。
func fenceClose(l, mark string) bool {
	t := strings.TrimSpace(l)
	return strings.HasPrefix(t, mark) && strings.Trim(t, mark[:1]) == ""
}

// clip 把 s 截到 n 字节以内（按字符边界，截了的末尾加 …）。
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= len("…") {
		return ""
	}
	s = s[:n-len("…")]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s + "…"
}
