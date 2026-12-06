// Package globs 是文件路径的 glob 规则：全文搜索的“包含 / 排除”和文件树的 files.exclude 共用。
// ** 跨目录，* 和 ? 不跨，{a,b} 任选其一，不分大小写；一串规则用逗号分开（花括号里的逗号不算）。
package globs

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/i18n"
)

type globKind uint8

const (
	globRegex         globKind = iota // 通用正则回退
	globExact                         // 纯 ASCII 精确字面量（如 node_modules、docs/a.md）
	globStarSuffix                    // 纯 ASCII *.ext 后缀（不跨 /，如 *.go、*.min.js）
	globAnyExact                      // **/ + 纯 ASCII 单段字面量（如 **/node_modules、**/.DS_Store）
	globAnyStarSuffix                 // **/* + 纯 ASCII 单段后缀（如 **/*.lock、**/*.log）
	globPrefixAny                     // 纯 ASCII 路径前缀 + /**（如 dist/**、repo-a/build/**）
)

// Glob 是一条规则。
type Glob struct {
	re       *regexp.Regexp
	lit      string   // 快路径比对用的小写 ASCII 字面量/后缀/前缀（globPrefixAny 含末尾 '/'）
	firstSeg string   // 路径规则首个纯 ASCII 字面量目录段（小写），用于跳过不可能匹配的 repo+"/"+rel 构造
	ksExtra  int      // lit 含 's'(+1)/'k'(+2) 时 RE2 (?i) 匹配非 ASCII 'ſ'/'K' 的最大额外字节数
	firstKS  int      // firstSeg 的 ksExtra
	kind     globKind // 快路径类型
	segment  bool     // 不带 /：Match 时比文件名和每一级目录名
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
		compileFast(&g, p)
		out = append(out, g)
	}
	return out, nil
}

// compileFast 给常见纯 ASCII 规则编译零正则快路径与首段字面量预筛；其余复杂规则仍走 g.re。
func compileFast(g *Glob, p string) {
	if !g.segment {
		if slash := strings.IndexByte(p, '/'); slash > 0 && isPlainASCII(p[:slash]) {
			g.firstSeg, g.firstKS = asciiLowerAndKS(p[:slash])
		}
	}
	switch {
	case isPlainASCII(p):
		g.kind = globExact
		g.lit, g.ksExtra = asciiLowerAndKS(p)
	case len(p) >= 1 && p[0] == '*' && isPlainASCII(p[1:]) && strings.IndexByte(p[1:], '/') < 0:
		g.kind = globStarSuffix
		g.lit, g.ksExtra = asciiLowerAndKS(p[1:])
	case len(p) > 3 && strings.HasPrefix(p, "**/") && isPlainASCII(p[3:]) && strings.IndexByte(p[3:], '/') < 0:
		g.kind = globAnyExact
		g.lit, g.ksExtra = asciiLowerAndKS(p[3:])
	case strings.HasPrefix(p, "**/*") && isPlainASCII(p[4:]) && strings.IndexByte(p[4:], '/') < 0:
		g.kind = globAnyStarSuffix
		g.lit, g.ksExtra = asciiLowerAndKS(p[4:])
	case len(p) > 3 && strings.HasSuffix(p, "/**") && isPlainASCII(p[:len(p)-3]):
		g.kind = globPrefixAny
		g.lit, g.ksExtra = asciiLowerAndKS(p[:len(p)-2]) // 含末尾 '/'
	}
}

func isPlainASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= utf8.RuneSelf || c == '*' || c == '?' || c == '{' || c == '}' {
			return false
		}
	}
	return true
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// asciiLowerAndKS 把纯 ASCII 字符串转小写，并统计 RE2 (?i) 下 's'→'ſ'(+1) 与 'k'→'K'(+2) 的最大额外字节数。
func asciiLowerAndKS(s string) (string, int) {
	hasUpper := false
	ksExtra := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if 'A' <= c && c <= 'Z' {
			hasUpper = true
			c += 'a' - 'A'
		}
		switch c {
		case 's':
			ksExtra++
		case 'k':
			ksExtra += 2
		}
	}
	if !hasUpper {
		return s, ksExtra
	}
	b := make([]byte, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		b[i] = c
	}
	return string(b), ksExtra
}

func caseMask(want byte) byte {
	if want-'a' <= 'z'-'a' {
		return 0x20
	}
	return 0
}

func equalFoldASCII(s, low string) bool {
	if len(s) != len(low) {
		return false
	}
	for i := 0; i < len(low); i++ {
		want := low[i]
		if (s[i] | caseMask(want)) != want {
			return false
		}
	}
	return true
}

// matchExactOrRe 比对纯 ASCII 小写字面量 low；若目标长度落入 'ſ'/'K' 折叠范围且含非 ASCII，则回退到 re。
func matchExactOrRe(part, full, low string, ksExtra int, re *regexp.Regexp) bool {
	if len(part) == len(low) {
		return equalFoldASCII(part, low)
	}
	if ksExtra > 0 && len(part) > len(low) && len(part) <= len(low)+ksExtra && !isASCII(part) {
		return re.MatchString(full)
	}
	return false
}

// hasSuffixFoldOrRe 比对纯 ASCII 小写后缀 low（先看末字节快速淘汰，含 'ſ'/'K' 折叠可能时回退到 re）。
func hasSuffixFoldOrRe(base, full, low string, ksExtra int, re *regexp.Regexp) bool {
	n := len(low)
	if n == 0 {
		return true
	}
	if len(base) < n {
		return false
	}
	lastWant := low[n-1]
	last := base[len(base)-1]
	if (last | caseMask(lastWant)) != lastWant {
		if ksExtra > 0 && last >= utf8.RuneSelf && (lastWant == 's' || lastWant == 'k') {
			return re.MatchString(full)
		}
		return false
	}
	if equalFoldASCII(base[len(base)-n:len(base)-1], low[:n-1]) {
		return true
	}
	if ksExtra > 0 {
		tailStart := max(0, len(base)-n-ksExtra)
		if !isASCII(base[tailStart:]) {
			return re.MatchString(full)
		}
	}
	return false
}

// hasPrefixFold 比对纯 ASCII 小写前缀 low；含 'ſ'/'K' 折叠可能时回退到 re。
func hasPrefixFold(q, low string, ksExtra int, re *regexp.Regexp) bool {
	n := len(low)
	if len(q) < n {
		return false
	}
	if equalFoldASCII(q[:n], low) {
		return true
	}
	if ksExtra > 0 && !isASCII(q[:min(len(q), n+ksExtra)]) {
		return re.MatchString(q)
	}
	return false
}

// matchFirstSeg 检查单段仓库名 repo 是否可能（含 RE2 Unicode 折叠）匹配纯 ASCII 小写首段 firstSeg。
func matchFirstSeg(repo, firstSeg string, firstKS int) bool {
	if len(repo) == len(firstSeg) {
		return equalFoldASCII(repo, firstSeg)
	}
	if firstKS > 0 && len(repo) > len(firstSeg) && len(repo) <= len(firstSeg)+firstKS && !isASCII(repo) {
		return true
	}
	return false
}

// parentDir 返回 slash 路径 q 的上一级目录，零分配，覆盖 ""、"."、"a"、"a/b"、末尾 "/" 及 "/a"。
func parentDir(q string) string {
	i := strings.LastIndexByte(q, '/')
	if i < 0 {
		return "."
	}
	for i > 0 && q[i-1] == '/' {
		i--
	}
	if i == 0 {
		return "/"
	}
	return q[:i]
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

// match 判断单个路径或段 q 是否精确匹配该规则（与 g.re.MatchString(q) 等价）。
func (g *Glob) match(q string) bool {
	switch g.kind {
	case globExact:
		return matchExactOrRe(q, q, g.lit, g.ksExtra, g.re)
	case globStarSuffix:
		if strings.IndexByte(q, '/') >= 0 {
			return false
		}
		return hasSuffixFoldOrRe(q, q, g.lit, g.ksExtra, g.re)
	case globAnyExact:
		base := q
		if i := strings.LastIndexByte(q, '/'); i >= 0 {
			base = q[i+1:]
		}
		return matchExactOrRe(base, q, g.lit, g.ksExtra, g.re)
	case globAnyStarSuffix:
		base := q
		if i := strings.LastIndexByte(q, '/'); i >= 0 {
			base = q[i+1:]
		}
		return hasSuffixFoldOrRe(base, q, g.lit, g.ksExtra, g.re)
	case globPrefixAny:
		return hasPrefixFold(q, g.lit, g.ksExtra, g.re)
	default:
		return g.re.MatchString(q)
	}
}

// matchSegments 无分配遍历 rel 的每一段（按 '/' 分隔），检查是否命中段级规则。
func (g *Glob) matchSegments(rel string) bool {
	for {
		i := strings.IndexByte(rel, '/')
		seg := rel
		if i >= 0 {
			seg = rel[:i]
		}
		var hit bool
		switch g.kind {
		case globExact:
			hit = matchExactOrRe(seg, seg, g.lit, g.ksExtra, g.re)
		case globStarSuffix:
			hit = hasSuffixFoldOrRe(seg, seg, g.lit, g.ksExtra, g.re)
		default:
			hit = g.re.MatchString(seg)
		}
		if hit {
			return true
		}
		if i < 0 {
			return false
		}
		rel = rel[i+1:]
	}
}

// Match 是全文搜索的比法：rel（仓库 repo 里的路径）合不合任一条——不带 / 的比每一级名字，
// 带 / 的比路径和它的每一级目录（也试试带仓库名开头的）。
func (s Set) Match(repo, rel string) bool {
	for i := range s {
		g := &s[i]
		if g.segment {
			if g.matchSegments(rel) {
				return true
			}
			continue
		}
		if g.under(rel) {
			return true
		}
		if g.underWithRepo(repo, rel) {
			return true
		}
	}
	return false
}

// underWithRepo 等价于 g.under(repo + "/" + rel)，尽量在不分配拼接字符串的前提下判定。
func (g *Glob) underWithRepo(repo, rel string) bool {
	if repo != "" && strings.IndexByte(repo, '/') < 0 && rel != "." && rel != "/" {
		switch g.kind {
		case globAnyExact, globAnyStarSuffix:
			if rel == "" && g.lit == "" {
				return true
			}
			return repo != "." && g.match(repo)
		case globStarSuffix:
			return repo != "." && hasSuffixFoldOrRe(repo, repo, g.lit, g.ksExtra, g.re)
		case globPrefixAny:
			if !matchFirstSeg(repo, g.firstSeg, g.firstKS) {
				return false
			}
			if len(repo) == len(g.firstSeg) {
				rest := g.lit[len(g.firstSeg)+1:]
				if rest == "" {
					return true
				}
				if len(rel) >= len(rest) && equalFoldASCII(rel[:len(rest)], rest) {
					return true
				}
				restKS := g.ksExtra - g.firstKS
				if restKS > 0 && len(rel) >= len(rest) && !isASCII(rel[:min(len(rel), len(rest)+restKS)]) {
					return g.under(repo + "/" + rel)
				}
				return false
			}
		case globExact:
			if g.firstSeg == "" {
				return repo != "." && g.match(repo)
			}
			if !matchFirstSeg(repo, g.firstSeg, g.firstKS) {
				return false
			}
			if len(repo) == len(g.firstSeg) {
				rest := g.lit[len(g.firstSeg)+1:]
				restKS := g.ksExtra - g.firstKS
				for q := rel; q != "." && q != "/" && q != ""; q = parentDir(q) {
					if len(q) == len(rest) && equalFoldASCII(q, rest) {
						return true
					}
					if restKS > 0 && len(q) > len(rest) && len(q) <= len(rest)+restKS && !isASCII(q) {
						return g.under(repo + "/" + rel)
					}
				}
				return false
			}
		default:
			if g.firstSeg != "" && !matchFirstSeg(repo, g.firstSeg, g.firstKS) {
				return false
			}
		}
	}
	return g.under(repo + "/" + rel)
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
	switch g.kind {
	case globPrefixAny:
		if p == "." || p == "/" || p == "" {
			return false
		}
		return hasPrefixFold(p, g.lit, g.ksExtra, g.re)
	case globAnyExact:
		for q := p; q != "." && q != "/" && q != ""; {
			i := strings.LastIndexByte(q, '/')
			base := q
			if i >= 0 {
				base = q[i+1:]
			}
			if matchExactOrRe(base, q, g.lit, g.ksExtra, g.re) {
				return true
			}
			if i < 0 {
				break
			}
			for i > 0 && q[i-1] == '/' {
				i--
			}
			if i == 0 {
				break
			}
			q = q[:i]
		}
		return false
	case globAnyStarSuffix:
		for q := p; q != "." && q != "/" && q != ""; {
			i := strings.LastIndexByte(q, '/')
			base := q
			if i >= 0 {
				base = q[i+1:]
			}
			if hasSuffixFoldOrRe(base, q, g.lit, g.ksExtra, g.re) {
				return true
			}
			if i < 0 {
				break
			}
			for i > 0 && q[i-1] == '/' {
				i--
			}
			if i == 0 {
				break
			}
			q = q[:i]
		}
		return false
	default:
		for q := p; q != "." && q != "/" && q != ""; q = parentDir(q) {
			if g.match(q) {
				return true
			}
		}
		return false
	}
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
	if d := parentDir(rel); d != "." && d != "/" && m.dir(d) {
		return true
	}
	return m.s.self(rel)
}

func (m *Matcher) dir(d string) bool {
	if v, ok := m.dirs[d]; ok {
		return v
	}
	p := parentDir(d)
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
