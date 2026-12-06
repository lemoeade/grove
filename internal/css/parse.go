package css

import "strings"

// Decl 是一条声明：prop: value [!important]。Prop 是小写（自定义属性 --x 保留原样），Value 去掉了两头空白和 !important。
type Decl struct {
	Prop, Value string
	Important   bool
}

// ruleDecl 是样式表规则内部使用的预展开声明：静态（不含 var()）简写已在解析期展开成长写法，
// 并预计算 hasVar / isCustom / isWide 标志，避免 Compute 对每个元素重复展开与扫描。
type ruleDecl struct {
	prop, value              string
	important                bool
	hasVar, isCustom, isWide bool
}

// rule 是样式表里的一条规则：一个选择器（选择器列表拆成几条）和它的声明。
// 普通声明和 !important 声明在解析期分开存，Compute 按整条规则入栈而不必逐条拆开排序。
type rule struct {
	sel       *selector
	spec      int
	order     int
	decls     []ruleDecl // 非 !important 的预展开声明
	impDecls  []ruleDecl // !important 的预展开声明
	hasCustom bool
	impCustom bool
}

// sheetIndex 按最右复合选择器的 ID、类名、标签名分桶存规则在 Sheet.rules 里的下标，
// 没有这三样的放在 univ 里。Compute 只查候选桶，不线性扫整张表。
type sheetIndex struct {
	byID    map[string][]int
	byClass map[string][]int
	byTag   map[string][]int
	univ    []int
}

func (ix *sheetIndex) add(idx int, sel *selector) {
	if sel == nil || sel.never || len(sel.parts) == 0 {
		return
	}
	last := &sel.parts[len(sel.parts)-1]
	switch {
	case len(last.ids) > 0:
		if ix.byID == nil {
			ix.byID = map[string][]int{}
		}
		id := last.ids[0]
		ix.byID[id] = append(ix.byID[id], idx)
	case len(last.classes) > 0:
		if ix.byClass == nil {
			ix.byClass = map[string][]int{}
		}
		cls := last.classes[0]
		ix.byClass[cls] = append(ix.byClass[cls], idx)
	case last.tag != "" && last.tag != "*":
		if ix.byTag == nil {
			ix.byTag = map[string][]int{}
		}
		ix.byTag[last.tag] = append(ix.byTag[last.tag], idx)
	default:
		ix.univ = append(ix.univ, idx)
	}
}

// Sheet 是解析好的样式表。零值和 nil 都是空表。
type Sheet struct {
	rules     []rule
	normal    sheetIndex // 匹配元素本身（elem == ""）
	before    sheetIndex // 匹配 ::before
	after     sheetIndex // 匹配 ::after
	hasPseudo bool
}

func (s *Sheet) addRule(r rule) {
	idx := len(s.rules)
	r.order = idx
	s.rules = append(s.rules, r)
	if r.sel == nil || r.sel.never {
		return
	}
	switch r.sel.elem() {
	case "":
		s.normal.add(idx, r.sel)
	case "before":
		s.before.add(idx, r.sel)
		s.hasPseudo = true
	case "after":
		s.after.add(idx, r.sel)
		s.hasPseudo = true
	}
}

func (s *Sheet) indexFor(pseudo string) *sheetIndex {
	if s == nil {
		return nil
	}
	switch pseudo {
	case "":
		return &s.normal
	case "before":
		return &s.before
	case "after":
		return &s.after
	}
	return nil
}

// HasPseudo 是样式表里有没有可能命中的 ::before / ::after 规则。
func (s *Sheet) HasPseudo() bool { return s != nil && s.hasPseudo }

// stripComments 去掉 /* … */ 注释（引号里的不算）。
func stripComments(s string) string {
	if strings.Index(s, "/*") < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	last := 0
	for i := 0; i < len(s); {
		c := s[i]
		if c == '"' || c == '\'' {
			i = scanQuote(s, i)
			continue
		}
		if c == '/' && i+1 < len(s) && s[i+1] == '*' {
			b.WriteString(s[last:i])
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return b.String()
			}
			b.WriteByte(' ')
			i += 2 + end + 2
			last = i
			continue
		}
		i++
	}
	b.WriteString(s[last:])
	return b.String()
}

// parseDeclPart 解析单条 "prop: val [!important]" 声明，合法返回 ok=true。
func parseDeclPart(part string) (name, val string, imp, ok bool) {
	name, val, ok = strings.Cut(part, ":")
	if !ok {
		return "", "", false, false
	}
	name = strings.TrimSpace(name)
	if !isIdent(name) {
		return "", "", false, false
	}
	if !strings.HasPrefix(name, "--") {
		name = strings.ToLower(name)
	}
	val = strings.TrimSpace(val)
	if i := strings.LastIndexByte(val, '!'); i >= 0 && strings.EqualFold(strings.TrimSpace(val[i+1:]), "important") {
		imp = true
		val = strings.TrimSpace(val[:i])
	}
	if val == "" && !strings.HasPrefix(name, "--") || hasUnquotedBraces(val) {
		return "", "", false, false
	}
	return name, val, imp, true
}

// ParseDecls 读一串声明（style= 的值，或规则花括号里的）。读不出的那条跳过。
func ParseDecls(s string) []Decl {
	return parseDecls(s, false)
}

func parseDecls(s string, stripped bool) []Decl {
	if !stripped {
		s = stripComments(s)
	}
	var out []Decl
	for pos := 0; pos <= len(s); {
		var part string
		part, pos = nextTopPart(s, pos, ';')
		if name, val, imp, ok := parseDeclPart(part); ok {
			out = append(out, Decl{name, val, imp})
		}
	}
	return out
}

// parseRuleDecls 解析样式表规则体（外层已去注释），在解析期一次性展开所有静态简写并按 !important 分组。
func parseRuleDecls(body string, normDst, impDst []ruleDecl) (norm, imp []ruleDecl, normCustom, impCustom bool) {
	norm, imp = normDst, impDst
	for pos := 0; pos <= len(body); {
		var part string
		part, pos = nextTopPart(body, pos, ';')
		name, val, isImp, ok := parseDeclPart(part)
		if !ok {
			continue
		}
		if isImp {
			imp = compileDecl(imp, name, val, true, &impCustom)
		} else {
			norm = compileDecl(norm, name, val, false, &normCustom)
		}
	}
	return norm, imp, normCustom, impCustom
}

// hasUnquotedBraces 看 s 里引号外面有没有 { 或 }（引号里的，如 content: "}"，照常留着）。
func hasUnquotedBraces(s string) bool {
	for i := 0; i < len(s); {
		switch s[i] {
		case '"', '\'':
			i = scanQuote(s, i)
			continue
		case '{', '}':
			return true
		}
		i++
	}
	return false
}

// isIdent 看 s 是不是一个属性名：字母、数字、- 和 _，不以数字开头（-- 开头的自定义属性也算）。
func isIdent(s string) bool {
	if s == "" || s == "-" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c == '-', c == '_', c >= 0x80:
		case c >= '0' && c <= '9':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// ParseSheet 读一张样式表（<style> 的内容）。@media、@font-face 这类 @ 规则整块跳过；选择器列表里认不出的那个跳过，
// 别的照常用。
func ParseSheet(src string) *Sheet {
	s := &Sheet{}
	src = stripComments(src)
	var normBuf [32]ruleDecl
	var impBuf [16]ruleDecl
	// 按表大小分配声明块池，避免每条规则展开简写时反复 append 扩容。
	chunkCap := min(max(len(src)/20, 8), 256)
	var slab []ruleDecl
	intern := func(ds []ruleDecl) []ruleDecl {
		if len(ds) == 0 {
			return nil
		}
		if len(slab) < len(ds) {
			slab = make([]ruleDecl, max(chunkCap, len(ds)))
		}
		dst := slab[:len(ds):len(ds)]
		copy(dst, ds)
		slab = slab[len(ds):]
		return dst
	}
	i := 0
	for i < len(src) {
		// 选择器（或 @ 规则的头）到引号外的 { ; } 为止。括号里也算：选择器的 ( ) [ ] 里不会有这三个，
		// 少了个 ) 时照样在这里断开，那条认不出、跳过，后面的规则不跟着丢。
		start := i
		for i < len(src) {
			c := src[i]
			if c == '"' || c == '\'' {
				i = scanQuote(src, i)
				continue
			}
			if c == '{' || c == ';' || c == '}' {
				break
			}
			i++
		}
		if i >= len(src) {
			break
		}
		prelude := strings.TrimSpace(src[start:i])
		if src[i] != '{' {
			// @import …; 或多出来的 }：跳过。
			i++
			continue
		}
		bodyStart := i + 1
		i = skipBlock(src, i)
		bodyEnd := i
		if bodyEnd > bodyStart && src[bodyEnd-1] == '}' {
			bodyEnd--
		}
		body := src[bodyStart:max(bodyStart, bodyEnd)]
		if prelude == "" || prelude[0] == '@' {
			continue
		}
		norm, imp, normCustom, impCustom := parseRuleDecls(body, normBuf[:0], impBuf[:0])
		if len(norm) == 0 && len(imp) == 0 {
			continue
		}
		normSlice := intern(norm)
		impSlice := intern(imp)
		for pos := 0; pos <= len(prelude); {
			var one string
			one, pos = nextTopPart(prelude, pos, ',')
			sel, ok := parseSelector(one)
			if !ok {
				continue
			}
			s.addRule(rule{
				sel:       sel,
				spec:      sel.spec(),
				decls:     normSlice,
				impDecls:  impSlice,
				hasCustom: normCustom,
				impCustom: impCustom,
			})
		}
	}
	return s
}

// skipBlock 从 src[i] == '{' 起跳过配对的整块，返回块后面那个位置（没配对到时是 len(src)）。
func skipBlock(src string, i int) int {
	depth := 0
	for i < len(src) {
		switch src[i] {
		case '"', '\'':
			i = scanQuote(src, i)
			continue
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
		i++
	}
	return len(src)
}

// Add 把 o 的规则接在 s 后面（后来的同优先级压过先来的）。
func (s *Sheet) Add(o *Sheet) {
	if s == nil || o == nil {
		return
	}
	for _, r := range o.rules {
		s.addRule(r)
	}
}

// Empty 是表里一条规则都没有。
func (s *Sheet) Empty() bool { return s == nil || len(s.rules) == 0 }
