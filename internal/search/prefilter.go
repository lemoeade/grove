package search

import (
	"bytes"
	"regexp/syntax"
	"unicode/utf8"
)

// preLit 是正则或跨行字面搜索的必含纯 ASCII 预筛项：
// 只有在目标文件或候选行中存在它时，模式才可能命中（零漏报）。
type preLit struct {
	lit        []byte // 纯 ASCII；fold 为真时已转成小写
	fold       bool   // 是否按 ASCII 折叠大小写匹配
	anchor     int    // fold 为真时的 SIMD 跳扫锚点下标
	anchorFold bool
}

func makePreLitBytes(src []byte, fold bool) preLit {
	b := make([]byte, len(src))
	if !fold {
		copy(b, src)
		return preLit{lit: b}
	}
	for i, c := range src {
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		b[i] = c
	}
	a, af := pickFoldAnchor(b)
	return preLit{lit: b, fold: true, anchor: a, anchorFold: af}
}

func (p preLit) empty() bool { return len(p.lit) == 0 }

func (p preLit) contains(b []byte) bool {
	if len(p.lit) == 0 {
		return true
	}
	if !p.fold {
		return bytes.Contains(b, p.lit)
	}
	fs := newFoldScanner(b, p.lit, p.anchor, p.anchorFold)
	return fs.findFrom(0) >= 0
}

// implies 判断：若输入满足 p，则必然也满足 q。
func (p preLit) implies(q preLit) bool {
	if len(p.lit) < len(q.lit) {
		return false
	}
	if !q.fold {
		return !p.fold && bytes.Contains(p.lit, q.lit)
	}
	return q.contains(p.lit)
}

// isUnsafeFoldASCII 判断不区分大小写时该 ASCII 字节是否会折叠到非 ASCII 字符：
// Go RE2 的 unicode.SimpleFold 中仅 k/K（U+212A 'K'）与 s/S（U+017F 'ſ'）折叠到非 ASCII；
// regexp2 另按 unicode.ToLower 比对，还会把 U+0130 'İ' 折成 'i'。
func isUnsafeFoldASCII(c byte, advFold bool) bool {
	switch c {
	case 'k', 'K', 's', 'S':
		return true
	case 'i', 'I':
		return advFold
	}
	return false
}

// appendPreLits 把必含字符序列 runes 切分成安全的纯 ASCII 预筛段追加到 *dst。
// 不含 ASCII 字母的段直接标为精确匹配（fold=false），避免无意义的折叠扫描。
func appendPreLits(dst *[]preLit, runes []rune, fold, advFold bool) {
	var buf [64]byte
	chunk := buf[:0]
	flush := func() {
		if len(chunk) == 0 {
			return
		}
		hasLetter := false
		for _, c := range chunk {
			if 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' {
				hasLetter = true
				break
			}
		}
		*dst = append(*dst, makePreLitBytes(chunk, fold && hasLetter))
		chunk = chunk[:0]
	}
	for _, r := range runes {
		if r >= utf8.RuneSelf || r == '\n' || r == '\r' {
			flush()
			continue
		}
		c := byte(r)
		if fold && isUnsafeFoldASCII(c, advFold) {
			flush()
			continue
		}
		chunk = append(chunk, c)
	}
	flush()
}

// preRank 给预筛候选打分：优先长度 >= 2 且含非空白字节的精确字面（SIMD bytes.Index 一次跳扫），
// 其次更长且带无大小写锚点的折叠字面。
func preRank(p preLit) int {
	n := len(p.lit)
	if n == 0 {
		return 0
	}
	hasNonSpace, hasDigitPunct := false, false
	for _, c := range p.lit {
		if c != ' ' && c != '\t' {
			hasNonSpace = true
			if !(('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')) {
				hasDigitPunct = true
			}
		}
	}
	if !p.fold {
		if n == 1 && !hasNonSpace {
			return 1
		}
		sc := n * 4
		if n >= 2 && hasNonSpace {
			sc += 40
		}
		if hasDigitPunct {
			sc += 4
		}
		return sc
	}
	if n == 1 {
		return 2
	}
	sc := n * 3
	if !p.anchorFold {
		sc += 6
	}
	return sc
}

// pickTopPre 从候选里去重并挑出至多 2 个互补的最优预筛字面。
func pickTopPre(cands []preLit) (pre1, pre2 preLit) {
	if len(cands) == 0 {
		return preLit{}, preLit{}
	}
	// 去掉被更强候选蕴含的冗余项
	uniq := make([]preLit, 0, len(cands))
	for i, c := range cands {
		if c.empty() {
			continue
		}
		redundant := false
		for j, other := range cands {
			if i == j || other.empty() {
				continue
			}
			if other.implies(c) && (!c.implies(other) || j < i) {
				redundant = true
				break
			}
		}
		if !redundant {
			uniq = append(uniq, c)
		}
	}
	if len(uniq) == 0 {
		return preLit{}, preLit{}
	}
	best1 := 0
	rank1 := preRank(uniq[0])
	for i := 1; i < len(uniq); i++ {
		r := preRank(uniq[i])
		if r > rank1 || (r == rank1 && len(uniq[i].lit) > len(uniq[best1].lit)) {
			best1, rank1 = i, r
		}
	}
	pre1 = uniq[best1]
	best2, rank2 := -1, -1
	for i := range uniq {
		if i == best1 {
			continue
		}
		r := preRank(uniq[i])
		if r > rank2 || (r == rank2 && len(uniq[i].lit) > len(uniq[best2].lit)) {
			best2, rank2 = i, r
		}
	}
	if best2 >= 0 {
		pre2 = uniq[best2]
	}
	return pre1, pre2
}

// analyzeRegex 一次解析 RE2 语法树，同时得出：
//   - needsLeft：是否含依赖左侧字符的断言（^、\A、\b、\B）；
//   - singleLine：模式既不可能匹配 \n 也不含整文锚点（\A、\z、(?-m)^、(?-m)$），可安全按行切分运行；
//   - pre1, pre2：至多两个必含纯 ASCII 预筛字面。
func analyzeRegex(expr string) (needsLeft, singleLine bool, pre1, pre2 preLit) {
	re, err := syntax.Parse(expr, syntax.Perl)
	if err != nil {
		return true, false, preLit{}, preLit{}
	}
	var canMatchNL, hasTextAnchor bool
	var walk func(r *syntax.Regexp) []preLit
	walk = func(r *syntax.Regexp) []preLit {
		switch r.Op {
		case syntax.OpNoMatch, syntax.OpEmptyMatch, syntax.OpAnyCharNotNL, syntax.OpEndLine:
			return nil
		case syntax.OpAnyChar:
			canMatchNL = true
			return nil
		case syntax.OpBeginLine:
			needsLeft = true
			return nil
		case syntax.OpBeginText:
			needsLeft = true
			hasTextAnchor = true
			return nil
		case syntax.OpEndText:
			hasTextAnchor = true
			return nil
		case syntax.OpWordBoundary, syntax.OpNoWordBoundary:
			needsLeft = true
			return nil
		case syntax.OpCharClass:
			for i := 0; i+1 < len(r.Rune); i += 2 {
				if r.Rune[i] <= '\n' && '\n' <= r.Rune[i+1] {
					canMatchNL = true
					break
				}
			}
			return nil
		case syntax.OpLiteral:
			for _, ru := range r.Rune {
				if ru == '\n' {
					canMatchNL = true
					break
				}
			}
			var out []preLit
			appendPreLits(&out, r.Rune, r.Flags&syntax.FoldCase != 0, false)
			return out
		case syntax.OpCapture, syntax.OpPlus:
			if len(r.Sub) == 0 {
				return nil
			}
			return walk(r.Sub[0])
		case syntax.OpStar, syntax.OpQuest:
			for _, sub := range r.Sub {
				_ = walk(sub)
			}
			return nil
		case syntax.OpRepeat:
			if len(r.Sub) == 0 {
				return nil
			}
			sub := walk(r.Sub[0])
			if r.Min >= 1 {
				return sub
			}
			return nil
		case syntax.OpConcat:
			var out []preLit
			for _, sub := range r.Sub {
				out = append(out, walk(sub)...)
			}
			return out
		case syntax.OpAlternate:
			if len(r.Sub) == 0 {
				return nil
			}
			branches := make([][]preLit, len(r.Sub))
			allNonEmpty := true
			for i, sub := range r.Sub {
				branches[i] = walk(sub)
				if len(branches[i]) == 0 {
					allNonEmpty = false
				}
			}
			if !allNonEmpty {
				return nil
			}
			return commonAltPreLits(branches)
		default:
			needsLeft = true
			canMatchNL = true
			hasTextAnchor = true
			return nil
		}
	}
	cands := walk(re)
	singleLine = !canMatchNL && !hasTextAnchor
	pre1, pre2 = pickTopPre(cands)
	return needsLeft, singleLine, pre1, pre2
}

// commonAltPreLits 找所有分支都必然包含的公共预筛字面（直接蕴含或首项公共前缀）。
func commonAltPreLits(branches [][]preLit) []preLit {
	if len(branches) == 0 || len(branches) > 32 {
		return nil
	}
	var out []preLit
	for bi, br := range branches {
		for _, cand := range br {
			ok := true
			for j, other := range branches {
				if j == bi {
					continue
				}
				found := false
				for _, m := range other {
					if m.implies(cand) {
						found = true
						break
					}
				}
				if !found {
					ok = false
					break
				}
			}
			if ok {
				out = append(out, cand)
			}
		}
	}
	if len(out) > 0 {
		return out
	}
	// 无直接蕴含时，尝试提取各分支首项的公共前缀（例如 fooBar|fooBaz → fooBa）
	anyFold := false
	for _, br := range branches {
		if br[0].fold {
			anyFold = true
			break
		}
	}
	first := branches[0][0].lit
	prefLen := len(first)
	for _, br := range branches[1:] {
		other := br[0].lit
		n := min(prefLen, len(other))
		k := 0
		for k < n {
			ca, cb := first[k], other[k]
			if anyFold {
				if 'A' <= ca && ca <= 'Z' {
					ca += 'a' - 'A'
				}
				if 'A' <= cb && cb <= 'Z' {
					cb += 'a' - 'A'
				}
			}
			if ca != cb {
				break
			}
			k++
		}
		prefLen = k
		if prefLen == 0 {
			return nil
		}
	}
	runes := make([]rune, prefLen)
	for i := range prefLen {
		runes[i] = rune(first[i])
	}
	appendPreLits(&out, runes, anyFold, false)
	return out
}

// extractAdvPrefilter 保守扫描 regexp2 表达式的顶层必含字面：
// 仅收集括号深度 0、字符类 [...] 之外、未跟 ? / * / {0 的字面片段；
// 遇到顶层 |、(?x)（忽略空白模式）、\Q 或未闭合结构时放弃预筛，确保零漏报。
func extractAdvPrefilter(expr string, fold bool) (pre1, pre2 preLit) {
	var cands []preLit
	var run []rune
	flush := func() {
		if len(run) > 0 {
			appendPreLits(&cands, run, fold, true)
			run = run[:0]
		}
	}
	for i := 0; i < len(expr); {
		switch expr[i] {
		case '|':
			return preLit{}, preLit{}
		case '^', '$', '.':
			flush()
			i++
		case '*', '+', '?', '{':
			flush()
			i = skipAdvQuantifier(expr, i)
		case ')':
			return preLit{}, preLit{}
		case '[':
			flush()
			next := skipAdvCharClass(expr, i)
			if next < 0 {
				return preLit{}, preLit{}
			}
			i = next
		case '(':
			flush()
			next, newFold, ok := skipAdvGroup(expr, i, fold)
			if !ok {
				return preLit{}, preLit{}
			}
			fold = newFold
			i = next
		case '\\':
			lit, hasLit, next := readAdvEscape(expr, i)
			if next <= i {
				return preLit{}, preLit{}
			}
			if !hasLit {
				flush()
				i = next
				continue
			}
			i = consumeAdvLitRune(expr, lit, next, &run, flush)
		default:
			r, w := utf8.DecodeRuneInString(expr[i:])
			i = consumeAdvLitRune(expr, r, i+w, &run, flush)
		}
	}
	flush()
	return pickTopPre(cands)
}

// consumeAdvLitRune 按字面字符后的量词决定是否保留该字符并推进下标。
func consumeAdvLitRune(expr string, r rune, next int, run *[]rune, flush func()) int {
	if next >= len(expr) {
		*run = append(*run, r)
		return next
	}
	switch expr[next] {
	case '?', '*':
		flush()
		return skipAdvQuantifier(expr, next)
	case '+':
		*run = append(*run, r)
		flush()
		return skipAdvQuantifier(expr, next)
	case '{':
		minRep, end, isQuant := parseAdvBraceQuant(expr, next)
		if !isQuant {
			*run = append(*run, r)
			return next
		}
		if minRep >= 1 {
			*run = append(*run, r)
		}
		flush()
		return end
	default:
		*run = append(*run, r)
		return next
	}
}

// parseAdvBraceQuant 解析 {m} / {m,} / {m,n} 量词及尾随的 ? / + 修饰符。
func parseAdvBraceQuant(expr string, i int) (minRep, end int, ok bool) {
	j := i + 1
	hasDigit := false
	for j < len(expr) && '0' <= expr[j] && expr[j] <= '9' {
		hasDigit = true
		if minRep < 100 {
			minRep = minRep*10 + int(expr[j]-'0')
		}
		j++
	}
	if j < len(expr) && expr[j] == ',' {
		j++
		for j < len(expr) && '0' <= expr[j] && expr[j] <= '9' {
			hasDigit = true
			j++
		}
	}
	if !hasDigit || j >= len(expr) || expr[j] != '}' {
		return 0, i, false
	}
	j++
	if j < len(expr) && (expr[j] == '?' || expr[j] == '+') {
		j++
	}
	return minRep, j, true
}

func skipAdvQuantifier(expr string, i int) int {
	if i >= len(expr) {
		return i
	}
	if expr[i] == '{' {
		if _, end, ok := parseAdvBraceQuant(expr, i); ok {
			return end
		}
		return i + 1
	}
	i++
	if i < len(expr) && (expr[i] == '?' || expr[i] == '+') {
		i++
	}
	return i
}

// skipAdvCharClass 跳过从 expr[i]=='[' 开始的字符类，兼容转义、首字符 ] 及 POSIX [:...:]。
func skipAdvCharClass(expr string, i int) int {
	i++
	if i < len(expr) && expr[i] == '^' {
		i++
	}
	if i < len(expr) && expr[i] == ']' {
		i++
	}
	for i < len(expr) {
		switch expr[i] {
		case '\\':
			i += 2
		case '[':
			if i+1 < len(expr) && (expr[i+1] == ':' || expr[i+1] == '.' || expr[i+1] == '=') {
				tag := expr[i+1]
				i += 2
				for i+1 < len(expr) && !(expr[i] == tag && expr[i+1] == ']') {
					i++
				}
				if i+1 >= len(expr) {
					return -1
				}
				i += 2
				continue
			}
			i++
		case ']':
			return i + 1
		default:
			i++
		}
	}
	return -1
}

// skipAdvGroup 跳过从 expr[i]=='(' 开始的平衡括号分组；若遇 (?x) 放弃，遇顶层 (?i) 同步置 fold=true。
func skipAdvGroup(expr string, i int, fold bool) (next int, newFold bool, ok bool) {
	if i+2 < len(expr) && expr[i+1] == '?' {
		if handled, end, updatedFold, valid := checkAdvInlineFlags(expr, i, fold, true); !valid {
			return 0, fold, false
		} else if handled {
			return end, updatedFold, true
		}
	}
	depth := 0
	for j := i; j < len(expr); {
		switch expr[j] {
		case '\\':
			j += 2
		case '[':
			nj := skipAdvCharClass(expr, j)
			if nj < 0 {
				return 0, fold, false
			}
			j = nj
		case '(':
			if j+2 < len(expr) && expr[j+1] == '?' {
				if expr[j+2] == '#' {
					// (?#comment) 内直到第一个未转义的 )
					j += 3
					for j < len(expr) && expr[j] != ')' {
						if expr[j] == '\\' {
							j += 2
							continue
						}
						j++
					}
					if j >= len(expr) {
						return 0, fold, false
					}
					j++
					if depth == 0 {
						return j, fold, true
					}
					continue
				}
				if _, _, _, valid := checkAdvInlineFlags(expr, j, fold, false); !valid {
					return 0, fold, false
				}
			}
			depth++
			j++
		case ')':
			depth--
			j++
			if depth == 0 {
				return j, fold, true
			}
		default:
			j++
		}
	}
	return 0, fold, false
}

// checkAdvInlineFlags 检查 (?flags) / (?flags:...) 里的模式开关：遇到 x 立刻拒绝，顶层 (?i) 打开 fold。
func checkAdvInlineFlags(expr string, i int, fold bool, topLevel bool) (handled bool, end int, newFold bool, ok bool) {
	j := i + 2
	if j >= len(expr) {
		return false, 0, fold, false
	}
	switch expr[j] {
	case '=', '!', '<', '>', ':', '#', 'P':
		return false, 0, fold, true
	}
	neg, sawI := false, false
	for j < len(expr) {
		c := expr[j]
		switch {
		case c == '-':
			neg = true
		case c == 'x' && !neg:
			return false, 0, fold, false
		case c == 'i' && !neg:
			sawI = true
		case ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z'):
		case c == ')':
			if topLevel && sawI {
				fold = true
			}
			return topLevel, j + 1, fold, true
		case c == ':':
			return false, 0, fold, true
		default:
			return false, 0, fold, true
		}
		j++
	}
	return false, 0, fold, false
}

// readAdvEscape 读取从 expr[i]=='\\' 开始的转义项：ASCII 标点视为字面字符，其余元转义完整跳过。
func readAdvEscape(expr string, i int) (lit rune, hasLit bool, next int) {
	if i+1 >= len(expr) {
		return 0, false, -1
	}
	c := expr[i+1]
	if c < utf8.RuneSelf && !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9') {
		return rune(c), true, i + 2
	}
	switch c {
	case 'Q':
		return 0, false, -1 // \Q...\E 保守放弃
	case 'k':
		if i+2 < len(expr) && (expr[i+2] == '<' || expr[i+2] == '\'') {
			want := byte('>')
			if expr[i+2] == '\'' {
				want = '\''
			}
			for j := i + 3; j < len(expr); j++ {
				if expr[j] == want {
					return 0, false, j + 1
				}
			}
			return 0, false, -1
		}
		return 0, false, i + 2
	case 'p', 'P':
		if i+2 < len(expr) && expr[i+2] == '{' {
			for j := i + 3; j < len(expr); j++ {
				if expr[j] == '}' {
					return 0, false, j + 1
				}
			}
			return 0, false, -1
		}
		return 0, false, i + 2
	case 'x':
		if i+2 < len(expr) && expr[i+2] == '{' {
			for j := i + 3; j < len(expr); j++ {
				if expr[j] == '}' {
					return 0, false, j + 1
				}
			}
			return 0, false, -1
		}
		return 0, false, skipHexDigits(expr, i+2, 2)
	case 'u':
		return 0, false, skipHexDigits(expr, i+2, 4)
	case 'c':
		if i+2 < len(expr) {
			return 0, false, i + 3
		}
		return 0, false, -1
	case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		// \012（八进制）、\12（组号多位的反向引用）：后面的数字都归这个转义，不能留下当必含的字面。
		// 跟着的数字其实是字面（\1 后面跟个 2）时只是少一段预筛字面，不会漏报
		j := i + 2
		for j < len(expr) && '0' <= expr[j] && expr[j] <= '9' {
			j++
		}
		return 0, false, j
	default:
		_, w := utf8.DecodeRuneInString(expr[i+1:])
		return 0, false, i + 1 + w
	}
}

func skipHexDigits(expr string, i, maxN int) int {
	for k := 0; k < maxN && i < len(expr); k++ {
		c := expr[i]
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F') {
			break
		}
		i++
	}
	return i
}
