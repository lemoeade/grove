package css

import (
	"slices"
	"strings"
)

// Decl 是一条声明：prop: value [!important]。Prop 是小写（自定义属性 --x 保留原样），Value 去掉了两头空白和 !important。
type Decl struct {
	Prop, Value string
	Important   bool
}

// rule 是样式表里的一条规则：一个选择器（选择器列表拆成几条）和它的声明。
type rule struct {
	sel   *selector
	spec  specificity
	order int    // 在表里第几条
	decls []Decl // 简写已经展开（expandAll）
}

// bucket 是一堆规则的键：选择器最右那一段的伪元素，和它的 #id、.类名或者标签名（都没有的是 "*"）。元素只看自己的那几堆：
// 几百条规则的表，每个元素都整张试一遍就慢了。
type bucket struct{ elem, name string }

// Sheet 是解析好的样式表。零值和 nil 都是空表。
type Sheet struct {
	rules   []*rule
	buckets map[bucket][]*rule
	pseudo  bool // 有 ::before / ::after 的规则
}

func (s *Sheet) add(r rule) {
	r.order = len(s.rules)
	s.rules = append(s.rules, &r)
	if r.sel.never {
		return
	}
	last := r.sel.parts[len(r.sel.parts)-1]
	b := bucket{last.elem, "*"}
	switch {
	case len(last.ids) > 0:
		b.name = "#" + last.ids[0]
	case len(last.classes) > 0:
		b.name = "." + last.classes[0]
	case last.tag != "":
		b.name = last.tag
	}
	if s.buckets == nil {
		s.buckets = map[bucket][]*rule{}
	}
	s.buckets[b] = append(s.buckets[b], &r)
	s.pseudo = s.pseudo || b.elem != ""
}

// matching 是 s 里中元素 e（elem 不为空时是它的那个伪元素）的规则，照先后排。一共最多试 matchBudget 步。
func (s *Sheet) matching(e Element, elem string) []*rule {
	if s == nil || e == nil {
		return nil
	}
	id, _ := e.Attr("id")
	class, _ := e.Attr("class")
	names := []string{"*", strings.ToLower(e.Tag()), "#" + id}
	for c := range words(class) {
		names = append(names, "."+c)
	}
	slices.Sort(names)
	var rs []*rule
	for _, n := range slices.Compact(names) {
		rs = append(rs, s.buckets[bucket{elem, n}]...)
	}
	slices.SortFunc(rs, func(a, b *rule) int { return a.order - b.order })
	budget := matchBudget
	return slices.DeleteFunc(rs, func(r *rule) bool { return !r.sel.match(e, &budget) })
}

// HasPseudo 是样式表里有没有可能命中的 ::before / ::after 规则。
func (s *Sheet) HasPseudo() bool { return s != nil && s.pseudo }

// Add 把 o 的规则接在 s 后面（后来的同优先级压过先来的）。
func (s *Sheet) Add(o *Sheet) {
	if s == nil || o == nil {
		return
	}
	for _, r := range o.rules {
		s.add(*r)
	}
}

// Empty 是表里一条规则都没有。
func (s *Sheet) Empty() bool { return s == nil || len(s.rules) == 0 }

// ParseSheet 读一张样式表（<style> 的内容）。@media、@font-face 这类 @ 规则整块跳过；选择器列表里认不出的那个跳过，
// 别的照常用。
func ParseSheet(src string) *Sheet {
	s := &Sheet{}
	src = stripComments(src)
	for {
		// 选择器（或 @ 规则的头）到引号外的 { ; } 为止。括号里也算：选择器的 ( ) [ ] 里不会有这三个，
		// 少了个 ) 时照样在这里断开，那条认不出、跳过，后面的规则不跟着丢。
		i := indexUnquoted(src, "{;}")
		if i < 0 {
			return s
		}
		head := strings.TrimSpace(src[:i])
		if src[i] != '{' { // @import …; 或多出来的 }
			src = src[i+1:]
			continue
		}
		var body string
		body, src = cutBlock(src[i:])
		if head == "" || head[0] == '@' {
			continue
		}
		decls := expandAll(ParseDecls(body))
		if len(decls) == 0 {
			continue
		}
		for _, one := range SplitComma(head) {
			if sel, ok := parseSelector(one); ok {
				s.add(rule{sel: sel, spec: sel.spec(), decls: decls})
			}
		}
	}
}

// cutBlock 切下 s 开头的一对花括号（s[0] 是 '{'），返回里面的和后面的；没配对到时后面是空的。
func cutBlock(s string) (body, rest string) {
	depth := 0
	for i := 0; i < len(s); {
		switch s[i] {
		case '"', '\'':
			i = scanQuote(s, i)
			continue
		case '{':
			depth++
		case '}':
			if depth--; depth == 0 {
				return s[1:i], s[i+1:]
			}
		}
		i++
	}
	return s[1:], ""
}

// ParseDecls 读一串声明（style= 的值，或规则花括号里的）。读不出的那条跳过。
func ParseDecls(s string) []Decl {
	var out []Decl
	for _, part := range splitTop(stripComments(s), ';') {
		if d, ok := parseDecl(part); ok {
			out = append(out, d)
		}
	}
	return out
}

// parseDecl 读一条 prop: value [!important]。
func parseDecl(s string) (Decl, bool) {
	prop, v, ok := strings.Cut(s, ":")
	d := Decl{Prop: strings.TrimSpace(prop), Value: strings.TrimSpace(v)}
	if !ok || !isIdent(d.Prop) {
		return d, false
	}
	if i := strings.LastIndexByte(d.Value, '!'); i >= 0 && strings.EqualFold(strings.TrimSpace(d.Value[i+1:]), "important") {
		d.Value, d.Important = strings.TrimSpace(d.Value[:i]), true
	}
	if !isCustom(d.Prop) {
		d.Prop = strings.ToLower(d.Prop)
		if d.Value == "" {
			return d, false
		}
	}
	return d, indexUnquoted(d.Value, "{}") < 0
}

// isIdent 看 s 是不是一个属性名：字母、数字、- 和 _，不以数字开头（-- 开头的自定义属性也算）。
func isIdent(s string) bool {
	if s == "" || s == "-" || s[0] >= '0' && s[0] <= '9' {
		return false
	}
	for i := range len(s) {
		if !isNameChar(s[i]) || s[i] == '\\' {
			return false
		}
	}
	return true
}

// stripComments 把 /* … */ 注释换成空格（引号里的不算）；没收尾的吞掉后面的。
func stripComments(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		switch {
		case s[i] == '"' || s[i] == '\'':
			end := scanQuote(s, i)
			b.WriteString(s[i:end])
			i = end
		case strings.HasPrefix(s[i:], "/*"):
			n := strings.Index(s[i+2:], "*/")
			if n < 0 {
				return b.String()
			}
			b.WriteByte(' ')
			i += n + 4
		default:
			b.WriteByte(s[i])
			i++
		}
	}
	return b.String()
}

// indexUnquoted 是 s 里引号外第一个 chars 里的字符在哪，没有是 -1。
func indexUnquoted(s, chars string) int {
	for i := 0; i < len(s); {
		switch {
		case s[i] == '"' || s[i] == '\'':
			i = scanQuote(s, i)
		case strings.IndexByte(chars, s[i]) >= 0:
			return i
		default:
			i++
		}
	}
	return -1
}
