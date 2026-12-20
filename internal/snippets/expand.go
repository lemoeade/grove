package snippets

import (
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Stop 是一个跳位：N 是号（0 是最后那个），Ranges 是它在文字里的几处 [起, 止)（字节；同号的几处一起改）。
type Stop struct {
	N      int
	Ranges [][2]int
}

// Expansion 是一条片段展开后的样子：插进去的文字和跳位（偏移从文字开头算）。
type Expansion struct {
	Text  string
	Stops []Stop
}

// node 是解析出来的一段：文字，或一个占位符（n ≥ 0，kids 是它的默认值，nil 是没写默认）。
type node struct {
	text string
	n    int
	kids []node
}

// maxNest 是占位符的默认值里最多套几层占位符，再深的那个 ${n: 照原样当文字。parse 一层套一层是递归的：
// 语言服务器给的一条补全里套上七十万层（不到 3 MB），栈就超了 Go 的上限，整个进程退出，拦不住。
// 手写的片段套不过三四层。
const maxNest = 100

// parse 把 body 拆成文字和占位符，接在 out 后面。depth 是套在几层占位符的默认值里：不是 0 时遇到没转义的 } 就停，
// 返回停在哪。
func parse(s string, i, depth int, out []node) ([]node, int) {
	var b strings.Builder
	flush := func() {
		if b.Len() > 0 {
			out = append(out, node{text: b.String(), n: -1})
			b.Reset()
		}
	}
	for i < len(s) {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s) && strings.IndexByte(`$}\`, s[i+1]) >= 0:
			b.WriteByte(s[i+1])
			i += 2
		case c == '}' && depth > 0:
			flush()
			return out, i
		case c == '$' && i+1 < len(s) && isDigit(s[i+1]):
			j := i + 1
			for j < len(s) && isDigit(s[j]) {
				j++
			}
			n, _ := strconv.Atoi(s[i+1 : j])
			flush()
			out = append(out, node{n: n})
			i = j
		case c == '$' && i+2 < len(s) && s[i+1] == '{' && isDigit(s[i+2]):
			j := i + 2
			for j < len(s) && isDigit(s[j]) {
				j++
			}
			n, _ := strconv.Atoi(s[i+2 : j])
			switch {
			case j < len(s) && s[j] == '}':
				flush()
				out = append(out, node{n: n})
				i = j + 1
				continue
			case j < len(s) && s[j] == ':' && depth < maxNest:
				// 先当它没有收尾的 }（记号照原样），默认值接着往 out 里拆：真没有收尾时后面的已经拆好、就在 out 里
				// （不再拆一遍，一层套一层时会越拆越多；也不把它们再抄一遍，几千层没收尾的要抄几秒）
				b.WriteString(s[i : j+1])
				flush()
				mark := len(out)
				var k int
				if out, k = parse(s, j+1, depth+1, out); k == len(s) {
					return out, k
				}
				kids := append([]node{}, out[mark:]...)
				out = out[:mark]
				if t := &out[mark-1].text; len(*t) > j+1-i { // 记号前面的字留着，记号换成占位符
					*t = (*t)[:len(*t)-(j+1-i)]
				} else {
					out = out[:mark-1]
				}
				out = append(out, node{n: n, kids: kids})
				i = k + 1
				continue
			}
			b.WriteByte(c) // ${1|a,b|}、套得太深的 ${1:：照原样
			i++
		default:
			b.WriteByte(c)
			i++
		}
	}
	flush()
	return out, i
}

// maxCopied 是跟着别处的默认值抄来的字（和占位符）最多多少，再多的当空的：${1:$2$2}${2:$3$3}… 每层翻一倍，
// 不限的话语言服务器给的一条短片段就能把界面卡住、把内存占满。
const maxCopied = 64 << 10

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// defaults 是每个号头一处写了默认值的占位符的默认值，按出现的先后找，套在里面的也算。
func defaults(ns []node) map[int][]node {
	defs := map[int][]node{}
	var find func([]node)
	find = func(ns []node) {
		for _, n := range ns {
			if n.n >= 0 && n.kids != nil {
				if _, ok := defs[n.n]; !ok {
					defs[n.n] = n.kids
				}
				find(n.kids)
			}
		}
	}
	find(ns)
	return defs
}

// indenter 攒展开出来的字：第二行起补 indent，行首的 Tab 换成 unit。
type indenter struct {
	strings.Builder
	indent, unit string
	lineStart    bool // 刚换行、还没补缩进
	leading      bool // 还在行首的 Tab 里
}

// pad 补上这一行还没补的缩进。
func (w *indenter) pad() {
	if w.lineStart {
		w.WriteString(w.indent)
		w.lineStart, w.leading = false, true
	}
}

func (w *indenter) text(s string) {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\n' {
			w.WriteByte(c)
			w.lineStart, w.leading = true, false
			continue
		}
		w.pad()
		if c == '\t' && w.leading {
			w.WriteString(w.unit)
			continue
		}
		w.leading = false
		w.WriteByte(c)
	}
}

// Expand 展开 body：占位符换成默认值（同号没写默认的跟着写了默认的那处），第二行起补 indent（当前行的缩进），
// 行首的 Tab 换成 unit（文档的一级缩进），\r\n 换成 \n（和插进缓冲区以后一样）。跳位按号从小到大，$0 最后；没写 $0 的在末尾补一个。
func Expand(body, indent, unit string) Expansion {
	nodes, _ := parse(strings.ReplaceAll(body, "\r\n", "\n"), 0, 0, nil)
	defs := defaults(nodes)
	out := indenter{indent: indent, unit: unit}
	ranges := map[int][][2]int{}
	// open 是正在展开默认值的号：${1:$1}、${1:$2} ${2:$1} 这样引用回自己的，里面那处当空的，不再展开（不然无限递归）
	open := map[int]bool{}
	copied := 0
	var emit func(ns []node, record bool)
	emit = func(ns []node, record bool) {
		for _, n := range ns {
			if !record {
				if copied >= maxCopied {
					return
				}
				copied += 1 + len(n.text)
			}
			if n.n < 0 {
				out.text(n.text)
				continue
			}
			out.pad() // 占位符在行首时缩进算在它前面
			start := out.Len()
			self := open[n.n]
			switch {
			case self:
			case n.kids != nil:
				open[n.n] = true
				emit(n.kids, record)
				delete(open, n.n)
			case defs[n.n] != nil:
				open[n.n] = true
				emit(defs[n.n], false) // 跟着的那几处只要文字，里面套的不算跳位
				delete(open, n.n)
			}
			// 套在自己默认值里的同号那处（${1:${1:y}}）不算一处：它跟外面那处重叠，同步时会切反
			if record && !self {
				ranges[n.n] = append(ranges[n.n], [2]int{start, out.Len()})
			}
		}
	}
	emit(nodes, true)

	end := ranges[0]
	if end == nil {
		end = [][2]int{{out.Len(), out.Len()}}
	}
	delete(ranges, 0)
	var stops []Stop
	for _, n := range slices.Sorted(maps.Keys(ranges)) {
		stops = append(stops, Stop{N: n, Ranges: ranges[n]})
	}
	stops = append(stops, Stop{N: 0, Ranges: end[:1]})
	return Expansion{Text: out.String(), Stops: stops}
}
