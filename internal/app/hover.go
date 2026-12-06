package app

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/text"
)

// 这个文件是悬停提示（指针停在名字上，或命令面板的“显示悬停提示”）：和跳到定义一样按名字找声明（definition.go），
// 找到了就给声明那一行（参数折行的连着几行）、它前面的注释（Python 是后面的文档字符串），和在哪个仓库哪个文件哪一行。
// 停在声明本身上、哪里都找不到的不出提示（检查报的问题照样由编辑器自己出）。设置"悬停时显示定义"关掉。
// 编辑器只认当场给的答复，所以是同步的：开着的文件读缓冲区，别的读磁盘上那个文件（超过 hoverMaxFile 不读，只给位置）。

const (
	hoverMaxFile = 1 << 20 // 不开着的文件超过这么大不读，悬停只写位置
	hoverDecl    = 6       // 声明最多给几行（参数折行的）
	hoverDoc     = 16      // 注释最多给几行
)

// HoverTip 是悬停提示的 Body：盖住那里的诊断，再是名字的声明和注释（都可空）。
type HoverTip struct {
	Diags []text.Diagnostic
	Hover *Hover
}

// Hover 是悬停提示：Start–End 是悬停的那个名字。
type Hover struct {
	Start, End int
	Code       string // 声明那几行（去掉了行首共同的缩进和末尾的 {）
	Doc        string // 声明前面的注释，去掉了注释符；没有为 ""
	Loc        string // "仓库/路径:行"
	More       int    // 别处还有几处同名的
	Source     string // 语言服务器给的提示是它的名字（Loc、More 这时为空）；按名字找的为 ""
	site       defSite
}

// HoverAt 是 d 里 off 处那个名字的悬停提示，没有为 nil。
func (lm LSPMod) HoverAt(d *docs.Doc, off int) *Hover {
	if lm.a.W.Shared.Settings.NoHoverDef || !CanGoToDefinition(d) {
		return nil
	}
	word, from, qual := identAt(d.Buf, off)
	if word == "" {
		return nil
	}
	for _, r := range lm.a.Ws.Repos { // 索引按需建（都读过、建过就什么都不做）；建着时先用已经有的
		lm.tree().EnsureFiles(r)
	}
	lm.refreshSymbols()
	here := d.Buf.Pos(from).Line
	sites := lm.definitions(word)
	for _, s := range sites {
		if s.abs == d.Abs && s.line == here {
			return nil // 这就是声明
		}
	}
	sites = narrowDefs(sites, d, qual)
	if len(sites) == 0 {
		return nil
	}
	s := sites[0]
	h := &Hover{Start: from, End: from + len(word), More: len(sites) - 1, site: s,
		Loc: s.r.Name + "/" + s.rel + ":" + strconv.Itoa(s.line+1)}
	if lines, at := lm.siteLines(s); lines != nil {
		h.Code, h.Doc = declText(lines, at, path.Ext(s.rel))
	}
	if h.Code == "" {
		h.Code = word
	}
	return h
}

// OpenHoverSite 打开悬停提示里写的那一处（点了提示里的位置）。
func (lm LSPMod) OpenHoverSite(h *Hover) {
	s := h.site
	if s.r == nil || lm.a.RepoFor(s.r.Root) != s.r {
		return
	}
	lm.edOpen().OpenAt(s.r, s.rel, docs.Jump{Line: s.line}, true)
	lm.win().RequestFocus(FocusEditor)
}

// siteLines 是那处声明所在文件的行和声明在其中第几行：开着的读缓冲区（没存的改动也算，只取声明上下一段），
// 别的读磁盘；读不了、太大为 nil。
func (lm LSPMod) siteLines(s defSite) ([]string, int) {
	for _, od := range lm.edTabs().AllDocs() {
		if od.IsFile() && od.Abs == s.abs && od.Buf != nil {
			lo, hi := max(0, s.line-2*hoverDoc), min(od.Buf.LineCount(), s.line+hoverDecl+hoverDoc)
			if s.line >= hi {
				return nil, 0
			}
			lines := make([]string, 0, hi-lo)
			for i := lo; i < hi; i++ {
				lines = append(lines, od.Buf.Line(i))
			}
			return lines, s.line - lo
		}
	}
	fi, err := os.Stat(s.abs)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > hoverMaxFile {
		return nil, 0
	}
	key := hoverRead{key: olKey{s.abs, fi.Size(), fi.ModTime().UnixNano()}, line: s.line}
	c := &lm.a.Ws.lsps.hoverRead
	if c.key == key.key && c.line == key.line { // 同一版文件的同一处：停在同一个名字上不再读盘
		return c.lines, c.at
	}
	key.lines, key.at = readAround(s.abs, s.line)
	*c = key
	return c.lines, c.at
}

// hoverRead 是上一次悬停从磁盘读的那段：哪个文件的哪一版、声明在第几行，读到的行和声明在其中第几行。
type hoverRead struct {
	key   olKey
	line  int
	lines []string
	at    int
}

// readAround 读 abs 里第 line 行上下一段（和开着的文件取的一样多）：只读到那段的末尾、只留那几行，
// 不把整个文件切成行；经 OpenRegular + LimitReader 避开 FIFO 与超大文件，单行缓冲封顶防超长行耗尽内存；
// 读不了、不是普通文件、太大、是二进制、没有那一行为 nil。
func readAround(abs string, line int) ([]string, int) {
	f, fi, err := files.OpenRegular(abs)
	if err != nil {
		return nil, 0
	}
	defer f.Close()
	if fi.Size() > hoverMaxFile {
		return nil, 0
	}
	br := bufio.NewReaderSize(io.LimitReader(f, hoverMaxFile), 64<<10)
	if head, _ := br.Peek(8000); bytes.IndexByte(head, 0) >= 0 {
		return nil, 0
	}
	const maxLineBytes = 256 << 10
	lo, hi := max(0, line-2*hoverDoc), line+hoverDecl+hoverDoc
	var lines []string
	for i := 0; i < hi; i++ {
		l, err := br.ReadSlice('\n')
		if err == bufio.ErrBufferFull { // 很长的一行：拼起来（只在那段里的才留，单行封顶）
			var buf []byte
			if i >= lo {
				buf = slices.Clone(l[:min(len(l), maxLineBytes)])
			}
			for err == bufio.ErrBufferFull {
				l, err = br.ReadSlice('\n')
				if i >= lo && len(buf) < maxLineBytes {
					buf = append(buf, l[:min(len(l), maxLineBytes-len(buf))]...)
				}
			}
			l = buf
		}
		if i >= lo {
			lines = append(lines, strings.TrimSuffix(strings.TrimSuffix(string(l), "\n"), "\r"))
		}
		if err != nil {
			break
		}
	}
	if line-lo >= len(lines) {
		return nil, 0
	}
	return lines, line - lo
}

// declText 是 lines 里第 line 行开始的声明（参数没写完接着往下，最多 hoverDecl 行）和它的注释。
func declText(lines []string, line int, ext string) (code, doc string) {
	if line < 0 || line >= len(lines) {
		return "", ""
	}
	// 括号外的第一个 { 是函数体、类型体的开始，从那里截掉（写在一行里的 `func A() int { return 1 }` 也只剩签名）
	var decl []string
	depth := 0
scan:
	for i := line; i < len(lines) && len(decl) < hoverDecl; i++ {
		l := lines[i]
		for j, ch := range l {
			switch ch {
			case '(', '[':
				depth++
			case ')', ']':
				depth--
			case '{':
				if depth <= 0 {
					decl = append(decl, strings.TrimRight(l[:j], " \t"))
					break scan
				}
			}
		}
		decl = append(decl, strings.TrimRight(l, " \t"))
		if depth <= 0 {
			break
		}
	}
	code = strings.Join(dedent(decl), "\n")
	if ext == ".py" || ext == ".pyi" {
		if d := pyDocstring(lines, line+len(decl)); d != "" {
			return code, d
		}
	}
	return code, commentAbove(lines, line)
}

// commentAbove 是 lines 里第 line 行上面紧挨着的注释（中间不隔空行；注解、装饰器跳过），去掉注释符。
func commentAbove(lines []string, line int) string {
	var out []string
	inBlock := false
	for i := line - 1; i >= 0 && len(out) < hoverDoc; i-- {
		t := strings.TrimSpace(lines[i])
		switch {
		case t == "" && !inBlock:
			i = -1
			continue
		case !inBlock && (strings.HasPrefix(t, "@") || strings.HasPrefix(t, "#[")):
			continue // 注解、装饰器、Rust 的属性
		case strings.HasSuffix(t, "*/"):
			inBlock = !strings.HasPrefix(t, "/*") || t == "*/"
			t = strings.TrimSpace(strings.TrimSuffix(t, "*/"))
			if !inBlock {
				t = strings.TrimSpace(strings.TrimLeft(t, "/*!"))
			}
		case inBlock:
			if strings.HasPrefix(t, "/*") {
				inBlock = false
				t = strings.TrimSpace(strings.TrimLeft(t, "/*!"))
			} else {
				t = strings.TrimPrefix(strings.TrimPrefix(t, "*"), " ")
			}
		default:
			p := commentPrefix(t)
			if p == "" {
				i = -1
				continue
			}
			t = strings.TrimPrefix(strings.TrimPrefix(t, p), " ")
		}
		out = append(out, strings.TrimRight(t, " \t"))
	}
	for l, r := 0, len(out)-1; l < r; l, r = l+1, r-1 {
		out[l], out[r] = out[r], out[l]
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// commentPrefix 是 t 开头的行注释符，不是注释为 ""。
func commentPrefix(t string) string {
	for _, p := range []string{"///", "//!", "//", "#", "--", ";;", ";"} {
		if strings.HasPrefix(t, p) && !strings.HasPrefix(t, "#!") && !strings.HasPrefix(t, "#include") && !strings.HasPrefix(t, "#define") {
			return p
		}
	}
	return ""
}

// pyDocstring 是 Python 声明后面第 at 行开始的文档字符串（三引号），没有为 ""。
func pyDocstring(lines []string, at int) string {
	if at >= len(lines) {
		return ""
	}
	t := strings.TrimSpace(lines[at])
	q := ""
	for _, p := range []string{`"""`, `'''`} {
		if strings.HasPrefix(t, p) {
			q = p
		}
	}
	if q == "" {
		return ""
	}
	t = t[len(q):]
	if i := strings.Index(t, q); i >= 0 {
		return strings.TrimSpace(t[:i])
	}
	out := []string{t}
	for i := at + 1; i < len(lines) && len(out) < hoverDoc; i++ {
		l := strings.TrimSpace(lines[i])
		if j := strings.Index(l, q); j >= 0 {
			out = append(out, l[:j])
			break
		}
		out = append(out, l)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// dedent 去掉 lines 共同的行首缩进。
func dedent(lines []string) []string {
	cut := -1
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		n := len(l) - len(strings.TrimLeft(l, " \t"))
		if cut < 0 || n < cut {
			cut = n
		}
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		if len(l) >= cut && cut > 0 {
			l = l[cut:]
		}
		out[i] = l
	}
	return out
}
