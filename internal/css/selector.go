package css

import (
	"slices"
	"strconv"
	"strings"
)

// Element 是调用方的一个 HTML 元素。Tag 是标签名（大小写都行），Attr 拿属性（名字给的是小写），
// Parent / Prev / Next 是父元素和前后的兄弟元素（只算元素，不算文字）。
//
// 没有的时候一定要返回无类型的 nil：把一个 nil 的 *node 当 Element 返回，接口就不是 nil 了，会被当成一个元素。
type Element interface {
	Tag() string
	Attr(name string) (string, bool)
	Parent() Element
	Prev() Element
	Next() Element
}

// Indexed 是知道自己在兄弟里排第几的元素，Element 可以顺带实现它：:nth-child、:last-child 这类伪类就直接问，
// 不把兄弟一个个数过去。没实现的照旧数：几万个兄弟的列表、斑马纹的大表格，每个元素数一遍是兄弟数的平方，
// 排在 matchBudget 个以后的还数不到头，算成不中。
type Indexed interface {
	// SiblingIndex 是它在兄弟元素里排第几，从 1 数；fromEnd 是从后往前数，ofType 是只数同标签的。
	SiblingIndex(ofType, fromEnd bool) int
}

// selector 是一个复杂选择器：几个复合选择器用组合符连起来，combs[i] 在 parts[i] 和 parts[i+1] 之间（' ' '>' '+' '~'）。
type selector struct {
	parts []compound
	combs []byte
	never bool // 哪一段永远不中
}

// compound 是一个复合选择器：p.note#x[href]:first-child::after。
type compound struct {
	tag     string // "" 或 "*" 是任意标签
	ids     []string
	classes []string
	attrs   []attrSel
	pseudos []pseudoSel
	elem    string // 伪元素：before / after
	never   bool   // 用了认不出的伪类，永远不中
}

type attrSel struct {
	name, op, val string
	fold          bool // [a="x" i]
}

type pseudoSel struct {
	kind string // first-child、nth-child、not、is、root……
	a, b int    // :nth-*(an+b)
	list []*selector
}

// maxParts 是一个选择器最多几段；再长的不认（防病态的回溯）。
const maxParts = 32

// maxNest 是选择器里的括号最多套几层；再深的不认。每层都要把括号里的再扫一遍，不限层数，一万层的 :not(:not(…))
// 要扫 O(n²) 遍、递归一万层。
const maxNest = 9

// parseSelector 读一个选择器（选择器列表先按逗号拆开）。读不出的给 false；用了认不出的伪类的读得出，但 never。
func parseSelector(s string) (*selector, bool) {
	depth := 0
	for i := 0; i < len(s) && depth <= maxNest; {
		switch s[i] {
		case '"', '\'':
			i = scanQuote(s, i)
			continue
		case '(':
			depth++
		case ')':
			depth--
		}
		i++
	}
	if depth > maxNest {
		return nil, false
	}
	p := selParser{s: strings.TrimSpace(s)}
	return p.selector()
}

type selParser struct {
	s string
	i int
}

// selector 读整个选择器。
func (p *selParser) selector() (*selector, bool) {
	sel := &selector{}
	for {
		c, ok := p.compound()
		if !ok || len(sel.parts) == maxParts {
			return nil, false
		}
		sel.parts = append(sel.parts, c)
		space := p.skipSpace()
		if p.eof() {
			break
		}
		comb := byte(' ')
		if ch := p.s[p.i]; ch == '>' || ch == '+' || ch == '~' {
			comb = ch
			p.i++
			p.skipSpace()
		} else if !space {
			return nil, false
		}
		sel.combs = append(sel.combs, comb)
	}
	for i, c := range sel.parts {
		if c.never || c.elem != "" && i < len(sel.parts)-1 {
			sel.never = true
		}
	}
	return sel, true
}

func (p *selParser) eof() bool { return p.i >= len(p.s) }

func (p *selParser) skipSpace() bool {
	start := p.i
	for p.i < len(p.s) && isSpace(p.s[p.i]) {
		p.i++
	}
	return p.i > start
}

func isNameStart(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c >= 0x80 || c == '\\'
}

func isNameChar(c byte) bool {
	return isNameStart(c) || c >= '0' && c <= '9' || c == '-'
}

// ident 读一个标识符（认 \ 转义：\: 是 :，\31 是 1）。
func (p *selParser) ident() (string, bool) {
	start := p.i
	if p.i < len(p.s) && p.s[p.i] == '-' {
		p.i++
		if p.i < len(p.s) && p.s[p.i] == '-' {
			p.i++
		}
	}
	if p.i >= len(p.s) || !isNameStart(p.s[p.i]) && !(p.i > start+1) {
		p.i = start
		return "", false
	}
	var b strings.Builder
	b.WriteString(p.s[start:p.i])
	for p.i < len(p.s) && isNameChar(p.s[p.i]) {
		c := p.s[p.i]
		if c != '\\' {
			b.WriteByte(c)
			p.i++
			continue
		}
		p.i++
		if p.i >= len(p.s) {
			break
		}
		// 十六进制转义：最多 6 位，后面跟一个空白就吞掉。
		j := p.i
		for j < len(p.s) && j-p.i < 6 && isHex(p.s[j]) {
			j++
		}
		if j > p.i {
			n, _ := strconv.ParseUint(p.s[p.i:j], 16, 32)
			if n == 0 || n > 0x10FFFF {
				n = 0xFFFD
			}
			b.WriteRune(rune(n))
			p.i = j
			if p.i < len(p.s) && isSpace(p.s[p.i]) {
				p.i++
			}
			continue
		}
		b.WriteByte(p.s[p.i])
		p.i++
	}
	return b.String(), b.Len() > 0
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// paren 读一对配平的括号，返回里面的内容（p.i 在 '(' 上）。
func (p *selParser) paren() (string, bool) {
	start, depth := p.i+1, 0
	for p.i < len(p.s) {
		switch p.s[p.i] {
		case '"', '\'':
			p.i = scanQuote(p.s, p.i)
			continue
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				p.i++
				return p.s[start : p.i-1], true
			}
		}
		p.i++
	}
	return "", false
}

func (p *selParser) compound() (compound, bool) {
	var c compound
	start := p.i
	if !p.eof() && p.s[p.i] == '*' {
		c.tag = "*"
		p.i++
	} else if !p.eof() && (isNameStart(p.s[p.i]) || p.s[p.i] == '-') {
		name, ok := p.ident()
		if !ok {
			return c, false
		}
		c.tag = strings.ToLower(name)
	}
	for !p.eof() {
		ch := p.s[p.i]
		if c.elem != "" && ch != ':' {
			// 伪元素后面只许跟伪类（:hover 这类），别的读不出。
			return c, false
		}
		switch ch {
		case '#':
			p.i++
			id, ok := p.ident()
			if !ok {
				return c, false
			}
			c.ids = append(c.ids, id)
		case '.':
			p.i++
			cls, ok := p.ident()
			if !ok {
				return c, false
			}
			c.classes = append(c.classes, cls)
		case '[':
			a, ok := p.attr()
			if !ok {
				return c, false
			}
			c.attrs = append(c.attrs, a)
		case ':':
			if !p.pseudo(&c) {
				return c, false
			}
		default:
			if p.i == start {
				return c, false
			}
			return c, true
		}
	}
	return c, p.i > start
}

func (p *selParser) attr() (attrSel, bool) {
	var a attrSel
	p.i++ // [
	p.skipSpace()
	name, ok := p.ident()
	if !ok {
		return a, false
	}
	a.name = strings.ToLower(name)
	p.skipSpace()
	if p.eof() {
		return a, false
	}
	if p.s[p.i] == ']' {
		p.i++
		return a, true
	}
	switch {
	case p.s[p.i] == '=':
		a.op = "="
		p.i++
	case p.i+1 < len(p.s) && p.s[p.i+1] == '=' && strings.IndexByte("~|^$*", p.s[p.i]) >= 0:
		a.op = p.s[p.i : p.i+2]
		p.i += 2
	default:
		return a, false
	}
	p.skipSpace()
	if p.eof() {
		return a, false
	}
	if q := p.s[p.i]; q == '"' || q == '\'' {
		var b strings.Builder
		for p.i++; !p.eof() && p.s[p.i] != q; p.i++ {
			if p.s[p.i] == '\\' && p.i+1 < len(p.s) {
				p.i++
			}
			b.WriteByte(p.s[p.i])
		}
		if p.eof() {
			return a, false
		}
		p.i++
		a.val = b.String()
	} else if a.val, ok = p.ident(); !ok {
		// 不带引号的数（[colspan=2]）浏览器不认，这里宽松些也认。
		start := p.i
		for !p.eof() && isNameChar(p.s[p.i]) {
			p.i++
		}
		if a.val = p.s[start:p.i]; a.val == "" {
			return a, false
		}
	}
	p.skipSpace()
	if !p.eof() && (p.s[p.i] == 'i' || p.s[p.i] == 'I' || p.s[p.i] == 's' || p.s[p.i] == 'S') {
		a.fold = p.s[p.i] == 'i' || p.s[p.i] == 'I'
		p.i++
		p.skipSpace()
	}
	if p.eof() || p.s[p.i] != ']' {
		return a, false
	}
	p.i++
	return a, true
}

// pseudo 读 :xxx / ::xxx（p.i 在第一个 ':' 上）。认不出的伪类读得出，但把 c 记成 never。
func (p *selParser) pseudo(c *compound) bool {
	p.i++
	double := false
	if !p.eof() && p.s[p.i] == ':' {
		double = true
		p.i++
	}
	name, ok := p.ident()
	if !ok {
		return false
	}
	name = strings.ToLower(name)
	arg, hasArg := "", !p.eof() && p.s[p.i] == '('
	if hasArg {
		if arg, ok = p.paren(); !ok {
			return false
		}
	}
	switch name {
	case "before", "after":
		if hasArg || c.elem != "" {
			return false
		}
		c.elem = name
		return true
	case "first-line", "first-letter", "marker", "placeholder", "selection", "backdrop":
		if c.elem != "" {
			return false
		}
		c.elem, c.never = name, true
		return true
	}
	if double {
		// 别的伪元素：读得出，永远不中。
		c.elem, c.never = name, true
		return true
	}
	ps := pseudoSel{kind: name}
	switch name {
	case "first-child", "last-child", "only-child", "first-of-type", "last-of-type", "only-of-type",
		"root", "link", "any-link", "checked", "disabled":
		if hasArg {
			return false
		}
	case "nth-child", "nth-last-child", "nth-of-type", "nth-last-of-type":
		a, b, ok := parseNth(arg)
		if !hasArg {
			return false
		}
		if !ok {
			c.never = true
		}
		ps.a, ps.b = a, b
	case "not", "is", "where", "matches", "-webkit-any":
		if !hasArg {
			return false
		}
		for _, one := range SplitComma(arg) {
			sub, ok := (&selParser{s: one}).selector()
			if !ok || sub.elem() != "" {
				if name == "not" {
					c.never = true
				}
				continue
			}
			ps.list = append(ps.list, sub)
		}
		if name == "matches" || name == "-webkit-any" {
			ps.kind = "is"
		}
	default:
		// :hover、:focus、:visited、:lang() 这类：预览里不会成立。
		c.never = true
	}
	c.pseudos = append(c.pseudos, ps)
	return true
}

// parseNth 读 an+b：odd、even、3、2n+1、-n+3、n。
func parseNth(s string) (a, b int, ok bool) {
	s = strings.ToLower(strings.Join(strings.Fields(s), ""))
	switch s {
	case "odd":
		return 2, 1, true
	case "even":
		return 2, 0, true
	case "":
		return 0, 0, false
	}
	i := strings.IndexByte(s, 'n')
	if i < 0 {
		n, err := strconv.Atoi(s)
		return 0, n, err == nil
	}
	switch as := s[:i]; as {
	case "", "+":
		a = 1
	case "-":
		a = -1
	default:
		n, err := strconv.Atoi(as)
		if err != nil {
			return 0, 0, false
		}
		a = n
	}
	if bs := s[i+1:]; bs != "" {
		if bs[0] != '+' && bs[0] != '-' {
			return 0, 0, false
		}
		n, err := strconv.Atoi(bs)
		if err != nil {
			return 0, 0, false
		}
		b = n
	}
	return a, b, true
}

// specificity 是选择器的优先级：id、类（属性、伪类）、标签（伪元素）各几个，从前往后比。
type specificity [3]int

func (s specificity) compare(o specificity) int { return slices.Compare(s[:], o[:]) }

func (s *selector) spec() specificity {
	var n specificity
	for _, c := range s.parts {
		n[0] += len(c.ids)
		n[1] += len(c.classes) + len(c.attrs)
		if c.tag != "" && c.tag != "*" {
			n[2]++
		}
		if c.elem != "" {
			n[2]++
		}
		for _, p := range c.pseudos {
			for i, k := range p.spec() {
				n[i] += k
			}
		}
	}
	return n
}

// spec：:not / :is 按括号里最高的那个算，:where 不算。
func (p pseudoSel) spec() specificity {
	var most specificity
	switch p.kind {
	case "where":
	case "not", "is":
		for _, s := range p.list {
			if n := s.spec(); n.compare(most) > 0 {
				most = n
			}
		}
	default:
		most[1] = 1
	}
	return most
}

// matchBudget 是一个元素（或它的伪元素）对着一张表一共最多试几步；后代组合符多、树又深时到了就算不中，不卡住界面。
// :not / :is 括号里的也从这一份里扣。
const matchBudget = 50000

// elem 是选择器指的伪元素（before / after），没有是 ""。
func (s *selector) elem() string { return s.parts[len(s.parts)-1].elem }

// match 看元素中不中这个选择器（伪元素不在这里看，调用方按 elem 筛），步数从 budget 里扣。
func (s *selector) match(e Element, budget *int) bool {
	if s.never {
		*budget--
		return false
	}
	return s.matchAt(len(s.parts)-1, e, budget) == matched
}

// matchResult 是一个元素对着选择器前几段试出来的。不中分三种：只是这个元素不中；它的兄弟哪个都不会中；
// 兄弟、祖先哪个都不会中。后两种是组合符那一圈试到头的结论，外面那一圈拿到了就不用换一个元素再试一遍：
// 一串后代组合符、最左边一段找不到时，不这样分就是把中间各段的祖先一种一种配着试，层数的段数次方。
type matchResult uint8

const (
	matched matchResult = iota
	failsHere
	failsSiblings
	failsAll
)

func (s *selector) matchAt(i int, e Element, budget *int) matchResult {
	*budget--
	if *budget < 0 {
		return failsAll
	}
	if !s.parts[i].match(e, budget) {
		return failsHere
	}
	if i == 0 {
		return matched
	}
	switch s.combs[i-1] {
	case '>':
		p := e.Parent()
		if p == nil {
			return failsAll
		}
		return s.matchAt(i-1, p, budget)
	case '+':
		q := e.Prev()
		if q == nil {
			return failsSiblings
		}
		return s.matchAt(i-1, q, budget)
	case '~':
		// 前面的兄弟都试过了：再往前的兄弟，它前面的只会更少
		for q := e.Prev(); q != nil && *budget > 0; q = q.Prev() {
			if r := s.matchAt(i-1, q, budget); r != failsHere {
				return r
			}
		}
		return failsSiblings
	}
	// 祖先都试过了：再往上的祖先，它上面的只会更少。中间哪个祖先的兄弟都不中的，换一个祖先兄弟就不一样了，接着试
	for p := e.Parent(); p != nil && *budget > 0; p = p.Parent() {
		if r := s.matchAt(i-1, p, budget); r == matched || r == failsAll {
			return r
		}
	}
	return failsAll
}

func (c *compound) match(e Element, budget *int) bool {
	if c.tag != "" && c.tag != "*" && !strings.EqualFold(e.Tag(), c.tag) {
		return false
	}
	for _, want := range c.ids {
		if id, _ := e.Attr("id"); id != want {
			return false
		}
	}
	for _, want := range c.classes {
		if class, _ := e.Attr("class"); !hasWord(class, want) {
			return false
		}
	}
	for _, a := range c.attrs {
		if !a.match(e) {
			return false
		}
	}
	for _, p := range c.pseudos {
		if !p.match(e, budget) {
			return false
		}
	}
	return true
}

// hasWord 看空白隔开的词表 s 里有没有 want。
func hasWord(s, want string) bool {
	for w := range words(s) {
		if w == want {
			return true
		}
	}
	return false
}

func (a attrSel) match(e Element) bool {
	v, ok := e.Attr(a.name)
	if !ok {
		return false
	}
	want := a.val
	if a.fold {
		v, want = strings.ToLower(v), strings.ToLower(want)
	}
	switch a.op {
	case "":
		return true
	case "=":
		return v == want
	case "~=":
		return hasWord(v, want)
	case "|=":
		return v == want || strings.HasPrefix(v, want+"-")
	case "^=":
		return want != "" && strings.HasPrefix(v, want)
	case "$=":
		return want != "" && strings.HasSuffix(v, want)
	case "*=":
		return want != "" && strings.Contains(v, want)
	}
	return false
}

func (p pseudoSel) match(e Element, budget *int) bool {
	nth := func(a, b int, fromEnd bool) bool {
		return matchNth(e, a, b, strings.HasSuffix(p.kind, "-of-type"), fromEnd, budget)
	}
	switch p.kind {
	case "first-child", "first-of-type":
		return nth(0, 1, false)
	case "last-child", "last-of-type":
		return nth(0, 1, true)
	case "only-child", "only-of-type":
		return nth(0, 1, false) && nth(0, 1, true)
	case "nth-child", "nth-of-type":
		return nth(p.a, p.b, false)
	case "nth-last-child", "nth-last-of-type":
		return nth(p.a, p.b, true)
	case "root":
		return e.Parent() == nil
	case "link", "any-link":
		_, ok := e.Attr("href")
		return ok && (strings.EqualFold(e.Tag(), "a") || strings.EqualFold(e.Tag(), "area"))
	case "checked", "disabled":
		_, ok := e.Attr(p.kind)
		return ok
	case "not":
		for _, s := range p.list {
			if s.match(e, budget) {
				return false
			}
		}
		return *budget > 0 // 步数用完了：括号里的没试完，不能当 :not 成立
	case "is", "where":
		return slices.ContainsFunc(p.list, func(s *selector) bool { return s.match(e, budget) })
	}
	return false
}

// matchNth 看 e 在兄弟里的序号（从 1 数，fromEnd 是从后往前数；ofType 只数同标签的）是不是 an+b。
// 元素自己知道排第几的（Indexed）直接问；不知道的一个个数，步数用完了算不是。
func matchNth(e Element, a, b int, ofType, fromEnd bool, budget *int) bool {
	if x, ok := e.(Indexed); ok {
		*budget--
		return isNth(a, b, x.SiblingIndex(ofType, fromEnd))
	}
	step := Element.Prev
	if fromEnd {
		step = Element.Next
	}
	n := 1
	for q := step(e); q != nil; q = step(q) {
		if *budget--; *budget <= 0 || a == 0 && n > b {
			return false
		}
		if !ofType || strings.EqualFold(q.Tag(), e.Tag()) {
			n++
		}
	}
	return isNth(a, b, n)
}

// isNth 看 n 是不是 ak+b（k ≥ 0）。
func isNth(a, b, n int) bool {
	if a == 0 {
		return n == b
	}
	return (n-b)%a == 0 && (n-b)/a >= 0
}
