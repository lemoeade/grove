// Package editorconfig 读 .editorconfig（https://editorconfig.org）：一个文件的缩进、换行、行尾空白和末尾换行按项目写好的来。
// 从文件所在的目录往上一个个读，到写着 root = true 的为止；离得近的说了算，同一个文件里后面的节说了算。
// 编码（charset）和别的编辑器自己加的键不认。
package editorconfig

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/textenc"
)

// Name 是配置文件的名字。
const Name = ".editorconfig"

const (
	maxFile = 1 << 20 // 再大的不是配置
	maxSize = 16      // 缩进和制表符最宽几格，写得更大的当没写
	maxGlob = 1024    // 节名最长，超过的不匹配任何文件
)

// Switch 是一个能写 true、false，也能不写的开关。
type Switch uint8

const (
	Unset Switch = iota // 没写：跟设置
	On
	Off
)

// Or 是开关的值，没写的用 def。
func (s Switch) Or(def bool) bool {
	if s == Unset {
		return def
	}
	return s == On
}

// Rules 是一个文件用的规则，零值是什么都没规定。
type Rules struct {
	Style   string // 缩进用什么："tab"、"space"，"" 没规定
	Size    int    // 缩进一级几格，0 没规定
	Tab     int    // 制表符画几格，0 没规定
	EOL     string // 换行："\n"、"\r\n"，"" 没规定（"cr" 没人用了，不认）
	Trim    Switch // 保存时去掉行尾空白
	Newline Switch // 保存时补上末尾换行
}

type section struct {
	glob  func(rel string) bool
	pairs [][2]string
}

type file struct {
	root     bool
	sections []section
}

// Reader 读一批文件的规则，读过的配置不再读第二遍；只在一个 goroutine 里用，用完就扔（配置改了要用新的）。
type Reader struct {
	files map[string]*file // 目录 → 那里的配置，没有的是 nil
}

func (r *Reader) in(dir string) *file {
	if f, ok := r.files[dir]; ok {
		return f
	}
	if r.files == nil {
		r.files = map[string]*file{}
	}
	var f *file
	if data, _, err := files.ReadRegular(filepath.Join(dir, Name), maxFile); err == nil {
		f = parse(string(data))
	}
	r.files[dir] = f
	return f
}

// For 是绝对路径 abs 的规则。文件不用在磁盘上。
func (r *Reader) For(abs string) Rules {
	type level struct {
		f   *file
		rel string
	}
	var ls []level
	for dir := filepath.Dir(abs); ; {
		if f := r.in(dir); f != nil {
			if rel, err := filepath.Rel(dir, abs); err == nil {
				ls = append(ls, level{f, filepath.ToSlash(rel)})
			}
			if f.root {
				break
			}
		}
		up := filepath.Dir(dir)
		if up == dir {
			break
		}
		dir = up
	}
	kv := map[string]string{}
	for i := len(ls) - 1; i >= 0; i-- { // 远的先放，近的盖上去
		for _, s := range ls[i].f.sections {
			if s.glob(ls[i].rel) {
				for _, p := range s.pairs {
					kv[p[0]] = p[1]
				}
			}
		}
	}
	return rules(kv)
}

func rules(kv map[string]string) (r Rules) {
	size := func(k string) int {
		if n, err := strconv.Atoi(kv[k]); err == nil && n > 0 && n <= maxSize {
			return n
		}
		return 0
	}
	if s := kv["indent_style"]; s == "tab" || s == "space" {
		r.Style = s
	}
	r.Size, r.Tab = size("indent_size"), size("tab_width")
	if kv["indent_size"] == "tab" {
		r.Size = r.Tab
	}
	if r.Tab == 0 {
		r.Tab = r.Size
	}
	switch kv["end_of_line"] {
	case "lf":
		r.EOL = "\n"
	case "crlf":
		r.EOL = "\r\n"
	}
	flag := func(k string) Switch {
		switch kv[k] {
		case "true":
			return On
		case "false":
			return Off
		}
		return Unset
	}
	r.Trim, r.Newline = flag("trim_trailing_whitespace"), flag("insert_final_newline")
	return r
}

// parse 读一份配置；看不懂的行跳过，不因为一行写错整份不用。
func parse(src string) *file {
	f := &file{}
	src = src[textenc.BOMLen(src):]
	for line := range strings.Lines(src) {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if line[0] == '[' {
			if end := strings.LastIndexByte(line, ']'); end > 0 {
				f.sections = append(f.sections, section{glob: glob(line[1:end])})
			}
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		// 规范里没有行尾的注释，可是写的人不少；认的值里都没有空格，切掉不会错
		for _, c := range []string{" #", " ;", "\t#", "\t;"} {
			v, _, _ = strings.Cut(v, c)
		}
		k, v = strings.ToLower(strings.TrimSpace(k)), strings.ToLower(strings.TrimSpace(v))
		if n := len(f.sections); n > 0 {
			f.sections[n-1].pairs = append(f.sections[n-1].pairs, [2]string{k, v})
		} else if k == "root" {
			f.root = v == "true"
		}
	}
	return f
}

// glob 把节名编成匹配函数。写法和搜索框里的 glob（internal/globs）不是一套：{a,b} 能套着写，{1..9} 是数的范围，
// [!a] 取反，反斜杠转义；带 / 的从配置所在的目录算起，不带的哪一层都行。
func glob(pat string) func(string) bool {
	never := func(string) bool { return false }
	if pat == "" || len(pat) > maxGlob {
		return never
	}
	var b strings.Builder
	b.WriteString("^")
	if i := strings.IndexByte(pat, '/'); i < 0 {
		b.WriteString("(?:.*/)?")
	} else if i == 0 {
		pat = pat[1:]
	}
	var ranges [][2]int
	expr(&b, pat, &ranges)
	b.WriteString("$")
	re, err := regexp.Compile("(?s)" + b.String())
	if err != nil {
		return never
	}
	return func(rel string) bool {
		m := re.FindStringSubmatch(rel)
		if m == nil {
			return false
		}
		for i, r := range ranges {
			if s := m[i+1]; s != "" { // 空的是在 {a,b} 没选中的那一支里
				if n, err := strconv.Atoi(s); err != nil || n < r[0] || n > r[1] {
					return false
				}
			}
		}
		return true
	}
}

// expr 把 p 写成正则；数的范围一处一个捕获组，上下限按顺序记进 ranges。
func expr(b *strings.Builder, p string, ranges *[][2]int) {
	for i := 0; i < len(p); {
		switch c := p[i]; c {
		case '\\':
			i++
			if i < len(p) {
				_, n := utf8.DecodeRuneInString(p[i:])
				b.WriteString(regexp.QuoteMeta(p[i : i+n]))
				i += n
			}
			continue
		case '/':
			if strings.HasPrefix(p[i:], "/**/") { // 中间一层也没有也算
				b.WriteString("/(?:.*/)?")
				i += 4
				continue
			}
			b.WriteByte('/')
		case '*':
			if strings.HasPrefix(p[i:], "**") {
				b.WriteString(".*")
				i++
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		case '[':
			end := strings.IndexByte(p[i+1:], ']')
			if end < 1 || strings.Contains(p[i+1:i+1+end], "/") {
				b.WriteString(`\[`)
				break
			}
			set := p[i+1 : i+1+end]
			b.WriteByte('[')
			if set[0] == '!' && len(set) > 1 {
				b.WriteByte('^')
				set = set[1:]
			}
			b.WriteString(strings.NewReplacer(`\`, `\\`, `[`, `\[`, `^`, `\^`).Replace(set))
			b.WriteByte(']')
			i += end + 1
		case '{':
			alts, end := braces(p[i:])
			switch {
			case end < 0: // 没有合上
				b.WriteString(`\{`)
			case len(alts) == 1:
				lo, hi, ok := strings.Cut(alts[0], "..")
				from, err1 := strconv.Atoi(lo)
				to, err2 := strconv.Atoi(hi)
				if ok && err1 == nil && err2 == nil {
					*ranges = append(*ranges, [2]int{min(from, to), max(from, to)})
					b.WriteString(`([+-]?\d+)`)
				} else { // 只有一样的不是选择，括号照字面
					b.WriteString(`\{`)
					expr(b, alts[0], ranges)
					b.WriteString(`\}`)
				}
				i += end
			default:
				b.WriteString("(?:")
				for j, a := range alts {
					if j > 0 {
						b.WriteByte('|')
					}
					expr(b, a, ranges)
				}
				b.WriteByte(')')
				i += end
			}
		default:
			_, n := utf8.DecodeRuneInString(p[i:])
			b.WriteString(regexp.QuoteMeta(p[i : i+n]))
			i += n
			continue
		}
		i++
	}
}

// braces 拆开头的 {a,b}：每一样，和 } 在哪；没合上的 end 是 -1。
func braces(p string) (alts []string, end int) {
	depth, from := 0, 1
	for i := 0; i < len(p); i++ {
		switch p[i] {
		case '\\':
			i++
		case '{':
			depth++
		case ',':
			if depth == 1 {
				alts, from = append(alts, p[from:i]), i+1
			}
		case '}':
			if depth--; depth == 0 {
				return append(alts, p[from:i]), i
			}
		}
	}
	return nil, -1
}
