// Package globs 是文件路径的 glob 规则：全文搜索的“包含 / 排除”和文件树的 files.exclude 共用。
// ** 跨目录，* 和 ? 不跨，{a,b} 任选其一，不分大小写；一串规则用逗号分开（花括号里的逗号不算）。
package globs

import (
	"errors"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/i18n"
)

// Glob 是一条规则。
type Glob struct {
	re *regexp.Regexp
	// head、tail 是规则开头、结尾没有通配符的那段：对不上的路径不用跑正则（十万个文件 × 几条规则，几乎都对不上）。
	head, tail string
	segment    bool // 不带 /：Match 时比文件名和每一级目录名
}

// Set 是一组规则，合任一条就算。
type Set []Glob

// Compile 编译逗号分开的一串规则（空的、只有空白的跳过；开头的 ./ 和 /、结尾的 / 去掉）。
func Compile(list string) (Set, error) {
	return CompileList(Split(list))
}

// CompileList 编译一条条规则（files.exclude 的键是一条一条的，不再按逗号拆）。
func CompileList(pats []string) (Set, error) {
	var out Set
	for _, p := range pats {
		p = strings.TrimSpace(p)
		p = strings.TrimPrefix(p, "./")
		if p == "" {
			continue
		}
		g := Glob{segment: !strings.Contains(strings.TrimSuffix(p, "/"), "/")}
		p = strings.TrimSuffix(strings.TrimPrefix(p, "/"), "/")
		re, err := regexp.Compile("(?i)^" + expr(p) + "$")
		if err != nil {
			return nil, errors.New(i18n.Tf("glob 写错了：%s", p))
		}
		g.re = re
		g.head, g.tail = literalEnds(p)
		out = append(out, g)
	}
	return out, nil
}

// literalEnds 是 p 第一个通配符之前和最后一个之后的部分。
func literalEnds(p string) (head, tail string) {
	const wild = "*?{},"
	i := strings.IndexAny(p, wild)
	if i < 0 {
		return p, p
	}
	return p[:i], strings.TrimPrefix(p[strings.LastIndexAny(p, wild)+1:], "/") // **/x 也配最上层的 x
}

// match 是 q 自己合这条规则（不看它的上级目录）。
func (g *Glob) match(q string) bool {
	return len(q) >= len(g.head) && strings.EqualFold(q[:len(g.head)], g.head) &&
		len(q) >= len(g.tail) && strings.EqualFold(q[len(q)-len(g.tail):], g.tail) &&
		g.re.MatchString(q)
}

// Split 按逗号拆开一串 glob，花括号里的逗号不算。
func Split(list string) []string {
	var out []string
	depth, from := 0, 0
	for i := 0; i < len(list); i++ {
		switch list[i] {
		case '{':
			depth++
		case '}':
			depth = max(0, depth-1)
		case ',':
			if depth == 0 {
				out = append(out, list[from:i])
				from = i + 1
			}
		}
	}
	return append(out, list[from:])
}

// expr 把 glob 转成正则：** 跨目录，* 和 ? 不跨，{a,b} 任选其一。
func expr(p string) string {
	var b strings.Builder
	depth := 0
	for i := 0; i < len(p); i++ {
		switch c := p[i]; {
		case c == '*' && strings.HasPrefix(p[i:], "**/"):
			b.WriteString("(?:.*/)?")
			i += 2
		case c == '*' && strings.HasPrefix(p[i:], "**"):
			b.WriteString(".*")
			i++
		case c == '*':
			b.WriteString("[^/]*")
		case c == '?':
			b.WriteString("[^/]")
		case c == '{':
			b.WriteString("(?:")
			depth++
		case c == '}' && depth > 0:
			b.WriteString(")")
			depth--
		case c == ',' && depth > 0:
			b.WriteString("|")
		case c >= utf8.RuneSelf:
			// 非 ASCII UTF-8 字节直接原样写入（RE2 元字符均为 ASCII），避免 string(byte) 把字节错编成 Latin-1 乱码
			b.WriteByte(c)
		default:
			b.WriteString(regexp.QuoteMeta(p[i : i+1]))
		}
	}
	for ; depth > 0; depth-- {
		b.WriteString(")")
	}
	return b.String()
}

// Match 是全文搜索的比法：rel（仓库 repo 里的路径）合不合任一条——不带 / 的比每一级名字，
// 带 / 的比路径和它的每一级目录（也试试带仓库名开头的）。
func (s Set) Match(repo, rel string) bool {
	for i := range s {
		g := &s[i]
		if !g.segment {
			if g.under(rel) || g.under(repo+"/"+rel) {
				return true
			}
			continue
		}
		for seg := range strings.SplitSeq(rel, "/") {
			if g.match(seg) {
				return true
			}
		}
	}
	return false
}

// Finder 是带缓存的 Match（全文搜索的比法）：同一个目录底下的文件，上级目录合不合是一样的，每个目录只比一次。
// 整份文件列表过一遍时用——带 / 的规则（"**/node_modules/**"）不记的话，每个文件、每一级目录都跑一遍正则，
// 十万个文件、四条这样的规则，每搜一次先花一秒。可以几个 goroutine 一起用。
type Finder struct {
	s    Set
	mu   sync.Mutex
	dirs map[string]bool // 仓库名 + "\x00" + 目录 → 这个目录（或它的上级、仓库名）合不合
}

// Finder 是这组规则的一个新的带缓存的比法。
func (s Set) Finder() *Finder { return &Finder{s: s, dirs: map[string]bool{}} }

// Match 同 Set.Match。
func (f *Finder) Match(repo, rel string) bool {
	if len(f.s) == 0 {
		return false
	}
	dir := path.Dir(rel)
	key := repo + "\x00" + dir
	f.mu.Lock()
	hit, ok := f.dirs[key]
	f.mu.Unlock()
	if !ok {
		if dir == "." || dir == "/" { // 最上层的文件：上面只剩带仓库名开头的那种比法里的仓库名自己
			hit = slices.ContainsFunc(f.s, func(g Glob) bool { return !g.segment && g.under(repo) })
		} else {
			hit = f.s.Match(repo, dir)
		}
		f.mu.Lock()
		f.dirs[key] = hit
		f.mu.Unlock()
	}
	if hit {
		return true
	}
	base := rel[strings.LastIndexByte(rel, '/')+1:]
	for i := range f.s {
		if g := &f.s[i]; g.segment && g.match(base) || !g.segment && (g.match(rel) || g.match(repo+"/"+rel)) {
			return true
		}
	}
	return false
}

// MatchRoot 是 files.exclude 的比法（VS Code 的）：规则都从仓库根算起，不带 / 的也一样（"node_modules" 只是根下那个，
// 任何一级的要写 "**/node_modules"）；rel 自己或它的哪一级目录合了就算（目录合了，底下整棵都算）。
func (s Set) MatchRoot(rel string) bool {
	for i := range s {
		if s[i].under(rel) {
			return true
		}
	}
	return false
}

// under 是 p 或它的某一级上级目录合这条规则。
func (g *Glob) under(p string) bool {
	for q := p; q != "." && q != "/" && q != ""; q = path.Dir(q) {
		if g.match(q) {
			return true
		}
	}
	return false
}

// self 是 p 自己合不合任一条（不看上级目录）。
func (s Set) self(p string) bool {
	for i := range s {
		if s[i].match(p) {
			return true
		}
	}
	return false
}

// Matcher 是带缓存的 MatchRoot：同一个目录只比一次，整份文件列表过一遍时用。不能几个 goroutine 一起用。
type Matcher struct {
	s    Set
	dirs map[string]bool
}

// Matcher 是这组规则的一个新的带缓存的比法。
func (s Set) Matcher() *Matcher { return &Matcher{s: s, dirs: map[string]bool{}} }

// Match 同 MatchRoot（末尾的 / 不算：ls-files 把未跟踪的嵌套仓库列成 "x/"）。
func (m *Matcher) Match(rel string) bool {
	if len(m.s) == 0 {
		return false
	}
	rel = strings.TrimSuffix(rel, "/")
	if d := path.Dir(rel); d != "." && d != "/" && m.dir(d) {
		return true
	}
	return m.s.self(rel)
}

func (m *Matcher) dir(d string) bool {
	if v, ok := m.dirs[d]; ok {
		return v
	}
	p := path.Dir(d)
	v := (p != "." && p != "/" && m.dir(p)) || m.s.self(d)
	m.dirs[d] = v
	return v
}

// Filter 原地去掉 paths 里合的，返回留下的和去掉了几个。
func (m *Matcher) Filter(paths []string) ([]string, int) {
	if len(m.s) == 0 {
		return paths, 0
	}
	n := len(paths)
	paths = slices.DeleteFunc(paths, m.Match)
	return paths, n - len(paths)
}
