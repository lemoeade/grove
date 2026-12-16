package css

import (
	"maps"
	"slices"
	"strings"
	"sync"
)

// varScope 是一层自定义属性：一个元素自己定的（var() 已经换好），up 是继承来的那一层。建好以后不再改，
// 所以子元素、伪元素可以直接共用。
type varScope struct {
	up    *varScope
	set   map[string]string
	gone  map[string]bool // 这一层作废的（initial、成环、引用不到又没后备）：挡住继承来的同名属性
	depth int             // 链上有几层

	// flat 是这条链压成一层的样子，链到了 maxVarDepth 层、下面还要加层时才算（flatOnce 管只算一次）：
	// 压好的这一层由所有子元素共用，不是每个子元素各压一份。
	flatOnce sync.Once
	flat     *varScope
}

// maxVarDepth 是 varScope 的链最长几层，再长就压成一层：查一个名字最多走这么多层。
const maxVarDepth = 16

// MaxCustomProps 是一个元素自己最多定多少个自定义属性，按层叠的顺序数，超过的不要：
// * { --a1: …; … --a100000: … } 每个元素都要存一份。
const MaxCustomProps = 4096

func (s *varScope) get(name string) (string, bool) {
	for ; s != nil; s = s.up {
		if v, ok := s.set[name]; ok {
			return v, true
		}
		if s.gone[name] {
			return "", false
		}
	}
	return "", false
}

// all 是看得见的全部自定义属性（新建的 map）。
func (s *varScope) all() map[string]string {
	if s == nil {
		return nil
	}
	var chain []*varScope
	for sc := s; sc != nil; sc = sc.up {
		chain = append(chain, sc)
	}
	out := map[string]string{}
	for _, sc := range slices.Backward(chain) {
		for k := range sc.gone {
			delete(out, k)
		}
		maps.Copy(out, sc.set)
	}
	return out
}

// push 在 s 上面加一层（set、gone 交给新的一层，调用方不再改）；都空着就还是 s。
// 链已经有 maxVarDepth 层的，先把 s 压成一层再加：压的是 s（只压一次，s 的子元素共用），不是把每个子元素各压一份——
// 不然十几层各定一个变量的祖先下面两千个各定一个变量的兄弟，每个都要抄一遍祖先的全部变量。
func (s *varScope) push(set map[string]string, gone map[string]bool) *varScope {
	if len(set) == 0 && len(gone) == 0 {
		return s
	}
	if s == nil {
		return &varScope{set: set, gone: gone, depth: 1}
	}
	if s.depth >= maxVarDepth {
		s.flatOnce.Do(func() { s.flat = &varScope{set: s.all(), depth: 1} })
		s = s.flat
	}
	return &varScope{up: s, set: set, gone: gone, depth: s.depth + 1}
}

func isCustom(prop string) bool { return strings.HasPrefix(prop, "--") }

// maxVarSteps 是算一个元素的样式最多换多少个 var()。
const maxVarSteps = 1000

// maxVarResolveDepth 是自定义属性一个引用一个最多多少层。
const maxVarResolveDepth = 32

// customProps 层叠 es 里的自定义属性，加在父元素的（up）上面：里面的 var() 换掉，成环的、引用不到又没后备的作废。
// 自己没定的（多数元素）直接共用父元素的那一层；定了的只存自己定的。
func customProps(es []entry, up *varScope, steps *int) *varScope {
	if !slices.ContainsFunc(es, func(en entry) bool { return isCustom(en.Prop) }) {
		return up
	}
	r := varResolver{up: up, raw: map[string]string{}, set: map[string]string{}, gone: map[string]bool{}, steps: steps}
	var names []string
	for _, en := range es {
		if !isCustom(en.Prop) {
			continue
		}
		if _, ok := r.raw[en.Prop]; !ok {
			if len(names) == MaxCustomProps {
				continue
			}
			names = append(names, en.Prop)
		}
		r.raw[en.Prop] = en.Value
	}
	for name, v := range r.raw {
		switch wideKeyword(v) {
		case "inherit", "unset": // 跟没写一样
			delete(r.raw, name)
		case "initial":
			delete(r.raw, name)
			r.gone[name] = true
		}
	}
	for _, name := range names {
		r.get(name)
	}
	// 跟继承来的一样的不用存：* { --x: 1 } 套多少层都共用最上面那一层。继承来的没有，也就不用挡。
	maps.DeleteFunc(r.set, func(name, v string) bool { old, ok := up.get(name); return ok && old == v })
	maps.DeleteFunc(r.gone, func(name string, _ bool) bool { _, ok := up.get(name); return !ok })
	return up.push(r.set, r.gone)
}

// varResolver 解一个元素自己定的自定义属性。
type varResolver struct {
	up    *varScope
	raw   map[string]string // 写的
	set   map[string]string // 解好的
	gone  map[string]bool   // 作废的
	stack []string          // 正在解的：一个引用着一个
	steps *int
}

// get 是 name 在这个元素上的值。
func (r *varResolver) get(name string) (string, bool) {
	if i := slices.Index(r.stack, name); i >= 0 {
		// 成了环，从它到栈顶的都在环上：全部作废，后备也救不回来（CSS Variables §2.3）
		for _, n := range r.stack[i:] {
			r.gone[n] = true
		}
		return "", false
	}
	if v, ok := r.set[name]; ok {
		return v, true
	}
	if r.gone[name] {
		return "", false
	}
	raw, own := r.raw[name]
	if !own {
		return r.up.get(name)
	}
	if len(r.stack) == maxVarResolveDepth {
		return "", false
	}
	r.stack = append(r.stack, name)
	v, ok := substitute(raw, r.get, 0, r.steps)
	r.stack = r.stack[:len(r.stack)-1]
	if !ok || r.gone[name] {
		r.gone[name] = true
		return "", false
	}
	r.set[name] = v
	return v, true
}

func hasVar(v string) bool { return indexVar(v) >= 0 }

// indexVar 找 v 里引号外第一个 var(，没有是 -1。不拿 strings.ToLower(v) 找：它不保长度（Ⱥ 两字节变三字节），
// 用小写副本的下标切原串会切错甚至越界。
func indexVar(v string) int {
	if !strings.Contains(v, "(") { // 多数值是这样，每个元素的每条声明都要看一次
		return -1
	}
	for i := 0; i+4 <= len(v); {
		switch {
		case v[i] == '"' || v[i] == '\'':
			i = scanQuote(v, i)
		case strings.EqualFold(v[i:i+4], "var(") && (i == 0 || !isNameChar(v[i-1])):
			return i
		default:
			i++
		}
	}
	return -1
}

// MaxVarLen 是 var() 换完以后一个值最长多少字节，超过的作废（CSS Variables §2.4 "Safely Handling Overly-Long
// Variables"）：--a1: var(--a0) var(--a0); --a2: var(--a1) var(--a1)… 每层翻一倍，几十层就是几 GB。
const MaxVarLen = 32 << 10

// substitute 把 v 里的 var(--x, 后备) 换掉。引用不到又没有后备的、后备套得太深的、步数用完的、换完超过 MaxVarLen 的给 false。
// lookup 给出的值已经解过，里面再有 var( 也不换（CSS 不二次替换）。
func substitute(v string, lookup func(string) (string, bool), depth int, steps *int) (string, bool) {
	if !hasVar(v) {
		return v, true
	}
	if depth > 16 {
		return "", false
	}
	var b strings.Builder
	for i := indexVar(v); i >= 0; i = indexVar(v) {
		p := selParser{s: v, i: i + len("var")}
		arg, ok := p.paren()
		if *steps--; !ok || *steps < 0 {
			return "", false
		}
		name, fallback, hasFallback := strings.Cut(arg, ",")
		val, ok := "", false
		if name = strings.TrimSpace(name); isCustom(name) {
			val, ok = lookup(name)
		}
		if !ok && hasFallback {
			val, ok = substitute(strings.TrimSpace(fallback), lookup, depth+1, steps)
		}
		if !ok || b.Len()+i+len(val) > MaxVarLen {
			return "", false
		}
		b.WriteString(v[:i])
		b.WriteString(val)
		v = v[p.i:]
	}
	b.WriteString(v)
	return b.String(), b.Len() <= MaxVarLen
}
