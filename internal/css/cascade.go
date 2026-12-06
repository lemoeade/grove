package css

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Style 是算好的样式：属性名 → 值（都是展开后的长写法）。nil 的 Style 什么都没有。
//
// 算过的：font-size 总是 px（"14px"），font-weight 总是数（"700"），line-height 写了 em / % / rem 的换成 px，
// *-color 里的 currentcolor 换成 color 的值（元素没有 color 时留着 currentcolor，调用方用自己的字色）。
// 别的长度原样留着，调用方用 ParseLength + Resolve(FontPx(), 根字号, 百分比的基数) 换。
//
// 自定义属性（--x）不在 props 里，在 vars 里：一层一层的，继承下来的那些是指着父元素的那一层，不抄一份
// （:root 上两千个变量、两千个元素，抄就是四百万条）。
type Style struct {
	props      map[string]string
	vars       *varScope
	fontPx     float32 // 缓存解析好的 font-size（px）
	fontWeight int     // 缓存解析好的 font-weight（1..1000）
	canonFS    bool    // props["font-size"] 已是 fmtPx(fontPx)
	canonFW    bool    // props["font-weight"] 已是 fmtWeight(fontWeight)
}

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

// Get 拿一个属性的值，没有是 ""。
func (s *Style) Get(prop string) string {
	if s == nil {
		return ""
	}
	if isCustom(prop) {
		v, _ := s.vars.get(prop)
		return v
	}
	return s.props[prop]
}

// Has 看有没有这个属性。
func (s *Style) Has(prop string) bool {
	if s == nil {
		return false
	}
	if isCustom(prop) {
		_, ok := s.vars.get(prop)
		return ok
	}
	_, ok := s.props[prop]
	return ok
}

// Set 设一个属性（调用方造根样式时用：比如根元素的 color、font-family 跟着主题）。
func (s *Style) Set(prop, v string) {
	if isCustom(prop) {
		// vars 可能和别的 Style 共用着，不改它，在上面加一层。
		s.vars = s.vars.push(map[string]string{prop: v}, nil)
		return
	}
	if s.props == nil {
		s.props = map[string]string{}
	}
	s.props[prop] = v
	switch prop {
	case "font-size":
		s.canonFS = false
		if l, ok := ParseLength(v); ok && l.U == Px {
			s.fontPx = l.V
		} else {
			s.fontPx = 0
		}
	case "font-weight":
		s.canonFW = false
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			s.fontWeight = n
		} else {
			s.fontWeight = 0
		}
	}
}

// Props 是全部属性名，排好序。
func (s *Style) Props() []string {
	if s == nil {
		return nil
	}
	vars := s.vars.all()
	out := make([]string, 0, len(s.props)+len(vars))
	for k := range s.props {
		out = append(out, k)
	}
	for k := range vars {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// FontPx 是字号（px）；没有 font-size 时是 0。
func (s *Style) FontPx() float32 {
	if s == nil {
		return 0
	}
	return s.fontPx
}

// inherited 是会继承的属性（自定义属性 --x 也继承，另外看）。
var inherited = map[string]bool{
	"color": true, "font-family": true, "font-size": true, "font-style": true, "font-weight": true,
	"font-variant": true, "line-height": true, "letter-spacing": true, "word-spacing": true, "text-align": true,
	"text-indent": true, "text-transform": true, "white-space": true, "visibility": true, "list-style-type": true,
	"list-style-position": true, "list-style-image": true, "word-break": true, "overflow-wrap": true, "cursor": true,
	"border-collapse": true, "border-spacing": true, "direction": true, "tab-size": true, "quotes": true,
}

// initial 是 initial / unset（不继承的）时的值；表里没有的属性就当没写，调用方用默认的。
var initial = map[string]string{
	"display": "inline", "font-style": "normal", "font-weight": "400", "font-variant": "normal",
	"font-size": "medium", "line-height": "normal", "text-align": "start", "white-space": "normal",
	"visibility": "visible", "text-decoration-line": "none", "vertical-align": "baseline",
	"background-color": "transparent", "background-image": "none", "opacity": "1",
	"width": "auto", "height": "auto", "min-width": "auto", "min-height": "auto", "max-width": "none", "max-height": "none",
	"margin-top": "0", "margin-right": "0", "margin-bottom": "0", "margin-left": "0",
	"padding-top": "0", "padding-right": "0", "padding-bottom": "0", "padding-left": "0",
	"border-top-width": "medium", "border-right-width": "medium", "border-bottom-width": "medium", "border-left-width": "medium",
	"border-top-style": "none", "border-right-style": "none", "border-bottom-style": "none", "border-left-style": "none",
	"border-top-left-radius": "0", "border-top-right-radius": "0", "border-bottom-right-radius": "0", "border-bottom-left-radius": "0",
	"flex-grow": "0", "flex-shrink": "1", "flex-basis": "auto", "flex-direction": "row", "flex-wrap": "nowrap",
	"row-gap": "normal", "column-gap": "normal", "list-style-type": "disc", "list-style-position": "outside",
	"overflow-x": "visible", "overflow-y": "visible", "position": "static", "float": "none", "box-sizing": "content-box",
	"letter-spacing": "normal", "word-spacing": "normal", "text-indent": "0", "text-transform": "none",
	"word-break": "normal", "overflow-wrap": "normal", "content": "normal",
}

// level 是层叠的先后：后面的压过前面的。
const (
	levelUA = iota
	levelHint
	levelAuthor
	levelInline
	levelAuthorImportant
	levelInlineImportant
)

// entry 是参与层叠的一组同源同优先级声明（样式表里的一条规则、或一组表现属性 / 内联声明）。
// 按组排序让 16 槽栈缓冲足以装下大多数元素的全部命中规则而不溢到堆上。
type entry struct {
	level, spec, order int
	decls              []ruleDecl
}

func cmpEntry(a, b entry) int {
	if a.level != b.level {
		return cmp.Compare(a.level, b.level)
	}
	if a.spec != b.spec {
		return cmp.Compare(a.spec, b.spec)
	}
	return cmp.Compare(a.order, b.order)
}

// compileDecl 把一条声明编译成 ruleDecl 追加进 dst：静态（不含 var()）简写在此处展开。
func compileDecl(dst []ruleDecl, prop, val string, imp bool, hasCustom *bool) []ruleDecl {
	if isCustom(prop) {
		*hasCustom = true
		hv := hasVar(val)
		return append(dst, ruleDecl{
			prop:      prop,
			value:     val,
			important: imp,
			hasVar:    hv,
			isCustom:  true,
			isWide:    !hv && isWide(val),
		})
	}
	if hasVar(val) {
		return append(dst, ruleDecl{
			prop:      prop,
			value:     val,
			important: imp,
			hasVar:    true,
		})
	}
	return appendExpanded(dst, prop, val, imp)
}

// collectBucket 测试分桶里命中的规则并按规则组追加进 es（独立函数避免闭包捕获导致 esBuf 逃逸）。
func collectBucket(es []entry, sh *Sheet, idxs []int, e Element, normal, important int, totalBudget *int, hasCustom *bool) []entry {
	for _, idx := range idxs {
		if totalBudget != nil && *totalBudget <= 0 {
			return es
		}
		r := &sh.rules[idx]
		b := matchBudget
		if totalBudget != nil && *totalBudget < b {
			b = *totalBudget
		}
		before := b
		matched := r.sel.matchIn(e, &b)
		if totalBudget != nil {
			*totalBudget -= before - max(b, 0)
		}
		if !matched {
			continue
		}
		if len(r.decls) > 0 {
			if r.hasCustom {
				*hasCustom = true
			}
			es = append(es, entry{normal, r.spec, r.order, r.decls})
		}
		if len(r.impDecls) > 0 {
			if r.impCustom {
				*hasCustom = true
			}
			es = append(es, entry{important, r.spec, r.order, r.impDecls})
		}
	}
	return es
}

// collectSheet 按元素 ID / class / tag / 通用桶查 sh，把命中的规则组追加进 es。
func collectSheet(es []entry, sh *Sheet, pseudo string, e Element, tagLower, elID string, elClasses []string, normal, important int, totalBudget *int, hasCustom *bool) []entry {
	if sh == nil || e == nil {
		return es
	}
	ix := sh.indexFor(pseudo)
	if ix == nil {
		return es
	}
	if elID != "" && len(ix.byID) > 0 {
		es = collectBucket(es, sh, ix.byID[elID], e, normal, important, totalBudget, hasCustom)
	}
	if len(elClasses) > 0 && len(ix.byClass) > 0 {
		// 同一个类名写了几遍的只查一次那个桶。类名少时往前扫一遍；多了（作者写的 class="a a a …" 没有上限）用 map，
		// 不然是 O(k²) 次比较
		var seen map[string]struct{}
		for i, cls := range elClasses {
			b := ix.byClass[cls]
			if len(b) == 0 {
				continue
			}
			if len(elClasses) <= 16 {
				if slices.Contains(elClasses[:i], cls) {
					continue
				}
			} else {
				if _, dup := seen[cls]; dup {
					continue
				}
				if seen == nil {
					seen = make(map[string]struct{}, 8)
				}
				seen[cls] = struct{}{}
			}
			es = collectBucket(es, sh, b, e, normal, important, totalBudget, hasCustom)
		}
	}
	if tagLower != "" && len(ix.byTag) > 0 {
		es = collectBucket(es, sh, ix.byTag[tagLower], e, normal, important, totalBudget, hasCustom)
	}
	if len(ix.univ) > 0 {
		es = collectBucket(es, sh, ix.univ, e, normal, important, totalBudget, hasCustom)
	}
	return es
}

// computeMatchBudget 是单个元素 Compute 阶段匹配作者样式表的总步数上限，
// 防止 E × R × matchBudget 的回溯把界面线程卡死。
const computeMatchBudget = 50000

// maxVarSteps 是单个元素 Compute 阶段 var() 替换的总步数上限。
const maxVarSteps = 1000

// maxVarResolveDepth 是自定义属性互相引用时的最大递归层数。
const maxVarResolveDepth = 32

// Compute 算元素 e 的样式（pseudo 是 "before" / "after" 时算那个伪元素的）。author 是文档里的 <style>，
// inline 是 style= 的声明（伪元素不用），parent 是父元素算好的样式（根元素给 nil 或调用方造的根样式），
// rootPx 是根字号（rem 和字号关键字按它，≤ 0 当 16）。
//
// 层叠：UA → 表现属性（align=、bgcolor= 这些）→ author → inline；!important 反过来：author 的 !important 压过 inline，
// inline 的 !important 压过一切。同一层按优先级，再按先后。
func Compute(author *Sheet, e Element, pseudo string, inline []Decl, parent *Style, rootPx float32) *Style {
	if rootPx <= 0 {
		rootPx = 16
	}
	var esBuf [16]entry
	es := esBuf[:0]
	var classBuf [8]string
	var elClasses []string
	var tagLower, elID string
	if e != nil {
		tagLower = strings.ToLower(e.Tag())
		elID, _ = e.Attr("id")
		if cls, ok := e.Attr("class"); ok && cls != "" {
			elClasses = appendWords(classBuf[:0], cls)
		}
	}
	hasCustom := false
	es = collectSheet(es, UA, pseudo, e, tagLower, elID, elClasses, levelUA, levelUA, nil, &hasCustom)

	var hintBuf [8]Decl
	if pseudo == "" && e != nil {
		hints := appendPresentational(hintBuf[:0], e, tagLower)
		if len(hints) > 0 {
			capHint := len(hints)
			for _, d := range hints {
				if d.Prop == "border" {
					capHint += 11
				} else if d.Prop == "padding" {
					capHint += 3
				}
			}
			hd := make([]ruleDecl, 0, capHint)
			for _, d := range hints {
				hd = compileDecl(hd, d.Prop, d.Value, false, &hasCustom)
			}
			if len(hd) > 0 {
				es = append(es, entry{levelHint, 0, 0, hd})
			}
		}
	}
	authorBudget := computeMatchBudget
	es = collectSheet(es, author, pseudo, e, tagLower, elID, elClasses, levelAuthor, levelAuthorImportant, &authorBudget, &hasCustom)
	if pseudo == "" && len(inline) > 0 {
		var norm, imp []ruleDecl
		for _, d := range inline {
			if d.Important {
				imp = compileDecl(imp, d.Prop, d.Value, true, &hasCustom)
			} else {
				norm = compileDecl(norm, d.Prop, d.Value, false, &hasCustom)
			}
		}
		if len(norm) > 0 {
			es = append(es, entry{levelInline, 0, 0, norm})
		}
		if len(imp) > 0 {
			es = append(es, entry{levelInlineImportant, 0, 0, imp})
		}
	}
	if len(es) > 1 {
		ordered := true
		for i := 1; i < len(es); i++ {
			if cmpEntry(es[i-1], es[i]) > 0 {
				ordered = false
				break
			}
		}
		if !ordered {
			slices.SortStableFunc(es, cmpEntry)
		}
	}

	varSteps := maxVarSteps
	var vars *varScope
	if hasCustom {
		vars = customProps(es, parent, &varSteps)
	} else if parent != nil {
		vars = parent.vars
	}

	totalDecls := 0
	for _, en := range es {
		totalDecls += len(en.decls)
	}
	spec := make(map[string]string, totalDecls+6)
	anyWide := false
	var varBuf [12]ruleDecl
	for _, en := range es {
		for _, d := range en.decls {
			if d.isCustom {
				continue
			}
			if d.hasVar {
				sv, ok := substitute(d.value, vars.get, 0, &varSteps)
				if !ok {
					sv = "unset"
				} else {
					sv = strings.TrimSpace(sv)
				}
				for _, xd := range appendExpanded(varBuf[:0], d.prop, sv, d.important) {
					spec[xd.prop] = xd.value
					if xd.isWide {
						anyWide = true
					}
				}
				continue
			}
			spec[d.prop] = d.value
			if d.isWide {
				anyWide = true
			}
		}
	}
	return finish(spec, anyWide, vars, parent, rootPx)
}

// customProps 层叠自定义属性：父元素的继承下来，元素自己的盖上去，再把里面的 var() 换掉（成环的、引用不到又没后备的作废）。
// 元素自己没定的（多数元素）直接共用父元素的那一层；定了的只存自己定的，继承来的照旧指着父元素的。
func customProps(es []entry, parent *Style, steps *int) *varScope {
	var up *varScope
	if parent != nil {
		up = parent.vars
	}
	var own map[string]string
	var orderBuf [8]string
	order := orderBuf[:0]
	anyRef := false
	for _, en := range es {
		for _, d := range en.decls {
			if !d.isCustom {
				continue
			}
			if own == nil {
				own = map[string]string{}
			}
			if _, ok := own[d.prop]; !ok {
				if len(own) >= MaxCustomProps {
					continue
				}
				order = append(order, d.prop)
			}
			own[d.prop] = d.value
			if d.hasVar {
				anyRef = true
			}
		}
	}
	if len(own) == 0 {
		return up
	}
	var gone map[string]bool
	markGone := func(name string) {
		if _, ok := up.get(name); ok {
			if gone == nil {
				gone = map[string]bool{}
			}
			gone[name] = true
		}
	}
	// 无 var() 引用时直接单趟原地处理，跳过 state / cyclic / stack 分配。
	if !anyRef {
		for k, v := range own {
			switch wideKind(strings.TrimSpace(v)) {
			case wideInherit, wideUnset:
				delete(own, k)
			case wideInitial:
				delete(own, k)
				markGone(k)
			default:
				if pv, ok := up.get(k); ok && pv == v {
					delete(own, k)
				}
			}
		}
		return up.push(own, gone)
	}
	set := map[string]string{}
	drop := func(name string) { // 这个名字在这个元素上没有值：继承来的有就挡住
		delete(set, name)
		markGone(name)
	}
	for k, v := range own {
		switch wideKind(strings.TrimSpace(v)) {
		case wideInherit, wideUnset:
			delete(own, k) // 跟没写一样：继承来的有就是它，没有就没有
		case wideInitial:
			delete(own, k)
			drop(k)
		}
	}
	const (
		todo = iota
		busy
		done
	)
	state := map[string]int{}
	// stack 是正在解的那一串名字；查到一个还在解的名字就是成了环，栈上从它到顶的都在环上。
	// 环上的全部作废，后备也救不回来（CSS Variables §2.3），这样结果也不随 map 的遍历顺序变。
	var stack []string
	cyclic := map[string]bool{}
	var resolve func(name string) (string, bool)
	resolve = func(name string) (string, bool) {
		raw, mine := own[name]
		if !mine {
			if gone[name] {
				return "", false
			}
			return up.get(name)
		}
		switch state[name] {
		case busy:
			for _, n := range stack[slices.Index(stack, name):] {
				cyclic[n] = true
			}
			return "", false
		case done:
			v, ok := set[name]
			return v, ok
		}
		if len(stack) >= maxVarResolveDepth {
			return "", false
		}
		state[name] = busy
		stack = append(stack, name)
		v, ok := raw, true
		if hasVar(raw) {
			v, ok = substitute(raw, resolve, 0, steps)
		}
		stack = stack[:len(stack)-1]
		state[name] = done
		if !ok || cyclic[name] {
			drop(name)
			return "", false
		}
		set[name] = v
		return v, true
	}
	for _, k := range order {
		if _, ok := own[k]; ok {
			resolve(k)
		}
	}
	// 跟继承来的一样的不用存：* { --x: 1 } 套多少层都共用最上面那一层。
	for k, v := range set {
		if pv, ok := up.get(k); ok && pv == v {
			delete(set, k)
		}
	}
	return up.push(set, gone)
}

func hasVar(v string) bool { return indexVar(v) >= 0 }

// indexVar 找 v 里引号外第一个 var(（只按 ASCII 不分大小写），没有为 -1。下标直接是 v 的：strings.ToLower 不保长度
// （Ⱥ 两字节变三字节），拿小写副本的下标切原串会切错甚至越界。
func indexVar(v string) int {
	for j := 0; j < len(v); {
		c := v[j]
		if c == '"' || c == '\'' {
			j = scanQuote(v, j)
			continue
		}
		if j+4 <= len(v) && asciiLower(c) == 'v' && asciiLower(v[j+1]) == 'a' && asciiLower(v[j+2]) == 'r' && v[j+3] == '(' {
			return j
		}
		j++
	}
	return -1
}

func asciiLower(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// MaxVarLen 是 var() 换完以后一个值最长多少字节，超过的作废（CSS Variables §2.4 "Safely Handling Overly-Long
// Variables"）：--a1: var(--a0) var(--a0); --a2: var(--a1) var(--a1)… 每层翻一倍，几十层就是几 GB。
const MaxVarLen = 32 << 10

// substitute 把 v 里的 var(--x, 后备) 换掉。引用不到又没有后备的、套得太深的、步数耗尽的、换完超过 MaxVarLen 的给 false。
// lookup 给出的值已经解过（CSS 自定义属性不二次替换），这里不再对它调 substitute。
func substitute(v string, lookup func(string) (string, bool), depth int, steps *int) (string, bool) {
	if depth > 16 {
		return "", false
	}
	var b strings.Builder
	i := 0
	for {
		j := indexVar(v[i:])
		if j < 0 {
			if b.Len()+len(v)-i > MaxVarLen {
				return "", false
			}
			b.WriteString(v[i:])
			return b.String(), true
		}
		j += i
		if j > 0 && isNameChar(asciiLower(v[j-1])) {
			// 不是 var(：比如 xvar(
			if b.Len()+j+4-i > MaxVarLen {
				return "", false
			}
			b.WriteString(v[i : j+4])
			i = j + 4
			continue
		}
		if steps != nil {
			if *steps <= 0 {
				return "", false
			}
			*steps--
		}
		if b.Len()+j-i > MaxVarLen {
			return "", false
		}
		b.WriteString(v[i:j])
		p := &selParser{s: v, i: j + 3}
		arg, ok := p.paren()
		if !ok {
			return "", false
		}
		name, fallback, hasFallback := strings.Cut(arg, ",")
		name = strings.TrimSpace(name)
		val, found := "", false
		if strings.HasPrefix(name, "--") {
			val, found = lookup(name)
		}
		if !found {
			if !hasFallback {
				return "", false
			}
			val, found = substitute(strings.TrimSpace(fallback), lookup, depth+1, steps)
			if !found {
				return "", false
			}
		}
		if b.Len()+len(val) > MaxVarLen {
			return "", false
		}
		b.WriteString(val)
		i = p.i
	}
}

const (
	wideNone uint8 = iota
	wideInherit
	wideUnset
	wideInitial
)

// wideKind 零分配判断 CSS 全局关键字（inherit / initial / unset / revert / revert-layer）。
func wideKind(v string) uint8 {
	switch len(v) {
	case 5:
		if strings.EqualFold(v, "unset") {
			return wideUnset
		}
	case 6:
		if strings.EqualFold(v, "revert") {
			return wideUnset
		}
	case 7:
		if strings.EqualFold(v, "inherit") {
			return wideInherit
		}
		if strings.EqualFold(v, "initial") {
			return wideInitial
		}
	case 12:
		if strings.EqualFold(v, "revert-layer") {
			return wideUnset
		}
	}
	return wideNone
}

func isWide(v string) bool { return wideKind(v) != wideNone }

// finish 原地把 spec 变成 st.props：补上继承属性、处理 inherit / initial / unset，
// 再算 font-size、font-weight、line-height 和 currentcolor。
func finish(spec map[string]string, anyWide bool, vars *varScope, parent *Style, rootPx float32) *Style {
	parentPx := parent.FontPx()
	if parentPx <= 0 {
		parentPx = rootPx
	}

	// 合并父元素继承属性前，记下元素自己是否显式写了 font-size / font-weight / line-height。
	specFS, hasSpecFS := spec["font-size"]
	_, hasSpecFW := spec["font-weight"]
	_, hasSpecLH := spec["line-height"]

	if parent != nil {
		for p, v := range parent.props {
			if inherited[p] {
				if _, ok := spec[p]; !ok {
					spec[p] = v
				}
			}
		}
	}

	if anyWide {
		for p, v := range spec {
			switch wideKind(v) {
			case wideInherit:
				if parent.Has(p) {
					spec[p] = parent.Get(p)
				} else if iv, ok := initial[p]; ok {
					spec[p] = iv
				} else {
					delete(spec, p)
				}
			case wideUnset:
				if inherited[p] {
					if parent.Has(p) {
						spec[p] = parent.Get(p)
					} else {
						delete(spec, p)
					}
					continue
				}
				if iv, ok := initial[p]; ok {
					spec[p] = iv
				} else {
					delete(spec, p)
				}
			case wideInitial:
				if iv, ok := initial[p]; ok {
					spec[p] = iv
				} else {
					delete(spec, p)
				}
			}
		}
	}

	// font-size：换成 px；没自己写时直接复用父元素的规范字符串，不走 fmtPx。
	px := parentPx
	if hasSpecFS {
		px = fontPx(spec["font-size"], specFS, parentPx, rootPx)
		if parent != nil && parent.canonFS && px == parent.fontPx {
			spec["font-size"] = parent.props["font-size"]
		} else {
			spec["font-size"] = fmtPx(px)
		}
	} else if parent == nil || !parent.canonFS || parent.fontPx <= 0 {
		spec["font-size"] = fmtPx(px)
	}

	// font-weight：换成数；直接用缓存的父字重与静态字重串表，避免 strconv.Atoi / Itoa 分配。
	pw := 400
	if parent != nil && parent.fontWeight > 0 {
		pw = parent.fontWeight
	}
	w := pw
	if hasSpecFW || parent == nil || !parent.canonFW {
		if v, ok := spec["font-weight"]; ok {
			w = fontWeight(v, pw)
		}
		spec["font-weight"] = fmtWeight(w)
	}

	// line-height：元素自己写的 em / % / rem 换成 px（不带单位的倍数原样继承）。
	if hasSpecLH {
		if l, ok := ParseLength(spec["line-height"]); ok {
			switch l.U {
			case Em, Rem, Percent:
				spec["line-height"] = fmtPx(l.Resolve(px, rootPx, px))
			}
		}
	}

	// color: currentcolor 是父元素的 color。
	if c := spec["color"]; len(c) == len("currentcolor") && strings.EqualFold(c, "currentcolor") {
		if pc := parent.Get("color"); pc != "" && !(len(pc) == len("currentcolor") && strings.EqualFold(pc, "currentcolor")) {
			spec["color"] = pc
		} else {
			delete(spec, "color")
		}
	}
	color, hasColor := spec["color"]

	// 边框某一边写了宽或样式、没写颜色：用 color。
	for _, bp := range borderSideProps {
		_, ws := spec[bp[0]]
		_, ss := spec[bp[1]]
		if ws || ss {
			if _, cs := spec[bp[2]]; !cs {
				if hasColor {
					spec[bp[2]] = color
				} else {
					spec[bp[2]] = "currentcolor"
				}
			}
		}
	}
	// *-color 里的 currentcolor。
	if hasColor {
		for p, v := range spec {
			if len(v) == len("currentcolor") && p != "color" &&
				(strings.HasSuffix(p, "-color") || p == "fill" || p == "stroke") &&
				strings.EqualFold(v, "currentcolor") {
				spec[p] = color
			}
		}
	}
	return &Style{
		props:      spec,
		vars:       vars,
		fontPx:     px,
		fontWeight: w,
		canonFS:    true,
		canonFW:    true,
	}
}

// borderSideProps 静态保存四条边的宽 / 样式 / 颜色属性名，避免运行时字符串拼接。
var borderSideProps = [4][3]string{
	{"border-top-width", "border-top-style", "border-top-color"},
	{"border-right-width", "border-right-style", "border-right-color"},
	{"border-bottom-width", "border-bottom-style", "border-bottom-color"},
	{"border-left-width", "border-left-style", "border-left-color"},
}

// weightStrings 缓存常见整百字重字符串，避免每个元素 strconv.Itoa 分配。
var weightStrings = [10]string{"", "100", "200", "300", "400", "500", "600", "700", "800", "900"}

func fmtWeight(w int) string {
	if w >= 100 && w <= 900 && w%100 == 0 {
		return weightStrings[w/100]
	}
	return strconv.Itoa(w)
}

// pxStrings 缓存常见正整数字号字符串（1px..32px），减少 fmtPx 分配。
var pxStrings = [33]string{
	"", "1px", "2px", "3px", "4px", "5px", "6px", "7px", "8px",
	"9px", "10px", "11px", "12px", "13px", "14px", "15px", "16px",
	"17px", "18px", "19px", "20px", "21px", "22px", "23px", "24px",
	"25px", "26px", "27px", "28px", "29px", "30px", "31px", "32px",
}

func fmtPx(v float32) string {
	if iv := int(v); iv > 0 && iv < len(pxStrings) && float32(iv) == v {
		return pxStrings[iv]
	}
	return strconv.FormatFloat(float64(v), 'f', -1, 32) + "px"
}

// fontScale 是字号关键字对着 medium 的倍数。
var fontScale = map[string]float32{
	"xx-small": 3.0 / 5, "x-small": 3.0 / 4, "small": 8.0 / 9, "medium": 1, "large": 6.0 / 5,
	"x-large": 3.0 / 2, "xx-large": 2, "xxx-large": 3,
}

// fontPx 算字号：v 是算好的值（inherit 已经换掉），raw 是写的值。读不出的跟父元素一样。
func fontPx(v, raw string, parentPx, rootPx float32) float32 {
	v = strings.ToLower(strings.TrimSpace(v))
	if f, ok := fontScale[v]; ok {
		return rootPx * f
	}
	switch v {
	case "smaller":
		return parentPx / 1.2
	case "larger":
		return parentPx * 1.2
	}
	l, ok := ParseLength(v)
	if !ok {
		return parentPx
	}
	var px float32
	switch l.U {
	case Px:
		px = l.V
	case Em, Percent:
		px = l.Resolve(parentPx, rootPx, parentPx)
	case Rem:
		px = l.V * rootPx
	default:
		return parentPx
	}
	if px < 0 || px != px {
		return parentPx
	}
	return min(px, 10000)
}

// fontWeight 把 font-weight 换成数；bolder / lighter 按父元素的算。
func fontWeight(v string, parent int) int {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "normal":
		return 400
	case "bold":
		return 700
	case "bolder":
		switch {
		case parent < 350:
			return 400
		case parent < 550:
			return 700
		}
		return 900
	case "lighter":
		switch {
		case parent < 550:
			return 100
		case parent < 750:
			return 400
		}
		return 700
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 1 || f > 1000 {
		return parent
	}
	return int(f)
}

// longhands 是简写展开成的长写法（简写写 inherit / initial / unset 时每个都设成它）。
var longhands = map[string][]string{
	"margin":          {"margin-top", "margin-right", "margin-bottom", "margin-left"},
	"padding":         {"padding-top", "padding-right", "padding-bottom", "padding-left"},
	"inset":           {"top", "right", "bottom", "left"},
	"border-width":    {"border-top-width", "border-right-width", "border-bottom-width", "border-left-width"},
	"border-style":    {"border-top-style", "border-right-style", "border-bottom-style", "border-left-style"},
	"border-color":    {"border-top-color", "border-right-color", "border-bottom-color", "border-left-color"},
	"border-radius":   {"border-top-left-radius", "border-top-right-radius", "border-bottom-right-radius", "border-bottom-left-radius"},
	"border":          {"border-top-width", "border-right-width", "border-bottom-width", "border-left-width", "border-top-style", "border-right-style", "border-bottom-style", "border-left-style", "border-top-color", "border-right-color", "border-bottom-color", "border-left-color"},
	"border-top":      {"border-top-width", "border-top-style", "border-top-color"},
	"border-right":    {"border-right-width", "border-right-style", "border-right-color"},
	"border-bottom":   {"border-bottom-width", "border-bottom-style", "border-bottom-color"},
	"border-left":     {"border-left-width", "border-left-style", "border-left-color"},
	"outline":         {"outline-width", "outline-style", "outline-color"},
	"background":      {"background-color", "background-image"},
	"font":            {"font-style", "font-variant", "font-weight", "font-size", "line-height", "font-family"},
	"gap":             {"row-gap", "column-gap"},
	"grid-gap":        {"row-gap", "column-gap"},
	"flex":            {"flex-grow", "flex-shrink", "flex-basis"},
	"flex-flow":       {"flex-direction", "flex-wrap"},
	"place-items":     {"align-items", "justify-items"},
	"place-content":   {"align-content", "justify-content"},
	"place-self":      {"align-self", "justify-self"},
	"text-decoration": {"text-decoration-line", "text-decoration-style", "text-decoration-color", "text-decoration-thickness"},
	"list-style":      {"list-style-type", "list-style-position", "list-style-image"},
	"overflow":        {"overflow-x", "overflow-y"},
	"grid-column":     {"grid-column-start", "grid-column-end"},
	"grid-row":        {"grid-row-start", "grid-row-end"},
}

// alias 是旧名字 → 现在的名字。
var alias = map[string]string{
	"word-wrap": "overflow-wrap", "grid-row-gap": "row-gap", "grid-column-gap": "column-gap",
	"-webkit-text-decoration": "text-decoration",
}

// appendExpanded 把一条声明展开成长写法追加进 dst。读不出的简写整条不要（照 CSS 的规矩）。
func appendExpanded(dst []ruleDecl, prop, v string, imp bool) []ruleDecl {
	if a, ok := alias[prop]; ok {
		prop = a
	}
	if lh := longhands[prop]; lh != nil && isWide(v) {
		for _, p := range lh {
			dst = append(dst, ruleDecl{prop: p, value: v, important: imp, isWide: true})
		}
		return dst
	}
	var fb [8]string
	switch prop {
	case "margin", "padding", "inset", "border-width", "border-style", "border-color":
		f := appendFields(fb[:0], v)
		if len(f) < 1 || len(f) > 4 {
			return dst
		}
		q := expandQuad(f)
		for i, p := range longhands[prop] {
			dst = append(dst, ruleDecl{prop: p, value: q[i], important: imp, isWide: isWide(q[i])})
		}
	case "border-radius":
		h, vv, hasSlash := strings.Cut(v, "/")
		hf := appendFields(fb[:0], h)
		var vfBuf [4]string
		var vf []string
		if hasSlash {
			vf = appendFields(vfBuf[:0], vv)
		}
		if len(hf) < 1 || len(hf) > 4 || len(vf) > 4 {
			return dst
		}
		hc := expandQuad(hf)
		vc := hc
		if len(vf) > 0 {
			vc = expandQuad(vf)
		}
		for i, p := range longhands["border-radius"] {
			val := hc[i]
			if hc[i] != vc[i] {
				val = hc[i] + " " + vc[i]
			}
			dst = append(dst, ruleDecl{prop: p, value: val, important: imp, isWide: isWide(val)})
		}
	case "border", "border-top", "border-right", "border-bottom", "border-left", "outline":
		w, s, c, ok := parseBorder(v)
		if !ok {
			return dst
		}
		switch prop {
		case "border":
			for _, bp := range borderSideProps {
				dst = append(dst,
					ruleDecl{prop: bp[0], value: w, important: imp},
					ruleDecl{prop: bp[1], value: s, important: imp},
					ruleDecl{prop: bp[2], value: c, important: imp},
				)
			}
		case "border-top":
			bp := borderSideProps[0]
			dst = append(dst,
				ruleDecl{prop: bp[0], value: w, important: imp},
				ruleDecl{prop: bp[1], value: s, important: imp},
				ruleDecl{prop: bp[2], value: c, important: imp},
			)
		case "border-right":
			bp := borderSideProps[1]
			dst = append(dst,
				ruleDecl{prop: bp[0], value: w, important: imp},
				ruleDecl{prop: bp[1], value: s, important: imp},
				ruleDecl{prop: bp[2], value: c, important: imp},
			)
		case "border-bottom":
			bp := borderSideProps[2]
			dst = append(dst,
				ruleDecl{prop: bp[0], value: w, important: imp},
				ruleDecl{prop: bp[1], value: s, important: imp},
				ruleDecl{prop: bp[2], value: c, important: imp},
			)
		case "border-left":
			bp := borderSideProps[3]
			dst = append(dst,
				ruleDecl{prop: bp[0], value: w, important: imp},
				ruleDecl{prop: bp[1], value: s, important: imp},
				ruleDecl{prop: bp[2], value: c, important: imp},
			)
		case "outline":
			dst = append(dst,
				ruleDecl{prop: "outline-width", value: w, important: imp},
				ruleDecl{prop: "outline-style", value: s, important: imp},
				ruleDecl{prop: "outline-color", value: c, important: imp},
			)
		}
	case "background":
		color, image := parseBackground(v)
		dst = append(dst,
			ruleDecl{prop: "background-color", value: color, important: imp},
			ruleDecl{prop: "background-image", value: image, important: imp},
		)
	case "font":
		return appendExpandedFont(dst, v, imp)
	case "gap", "grid-gap":
		f := appendFields(fb[:0], v)
		switch len(f) {
		case 1:
			w0 := isWide(f[0])
			dst = append(dst,
				ruleDecl{prop: "row-gap", value: f[0], important: imp, isWide: w0},
				ruleDecl{prop: "column-gap", value: f[0], important: imp, isWide: w0},
			)
		case 2:
			dst = append(dst,
				ruleDecl{prop: "row-gap", value: f[0], important: imp, isWide: isWide(f[0])},
				ruleDecl{prop: "column-gap", value: f[1], important: imp, isWide: isWide(f[1])},
			)
		}
	case "flex":
		return appendExpandedFlex(dst, v, imp)
	case "flex-flow":
		for _, t := range appendFields(fb[:0], v) {
			switch strings.ToLower(t) {
			case "row", "row-reverse", "column", "column-reverse":
				dst = append(dst, ruleDecl{prop: "flex-direction", value: t, important: imp})
			case "nowrap", "wrap", "wrap-reverse":
				dst = append(dst, ruleDecl{prop: "flex-wrap", value: t, important: imp})
			}
		}
	case "place-items", "place-content", "place-self":
		f := appendFields(fb[:0], v)
		if len(f) < 1 || len(f) > 2 {
			return dst
		}
		lh := longhands[prop]
		v1 := f[len(f)-1]
		dst = append(dst,
			ruleDecl{prop: lh[0], value: f[0], important: imp, isWide: isWide(f[0])},
			ruleDecl{prop: lh[1], value: v1, important: imp, isWide: isWide(v1)},
		)
	case "text-decoration":
		var lineBuf [4]string
		lines := lineBuf[:0]
		style, color, thick := "solid", "currentcolor", "auto"
		for _, t := range appendFields(fb[:0], v) {
			lt := strings.ToLower(t)
			switch lt {
			case "none", "underline", "overline", "line-through", "blink":
				if lt != "none" {
					lines = append(lines, lt)
				}
			case "solid", "double", "dotted", "dashed", "wavy":
				style = lt
			default:
				if _, ok := ParseColor(t); ok || lt == "currentcolor" {
					color = t
				} else if _, ok := ParseLength(t); ok || lt == "from-font" {
					thick = t
				} else {
					return dst
				}
			}
		}
		line := "none"
		if len(lines) == 1 {
			line = lines[0]
		} else if len(lines) > 1 {
			line = strings.Join(lines, " ")
		}
		dst = append(dst,
			ruleDecl{prop: "text-decoration-line", value: line, important: imp},
			ruleDecl{prop: "text-decoration-style", value: style, important: imp},
			ruleDecl{prop: "text-decoration-color", value: color, important: imp},
			ruleDecl{prop: "text-decoration-thickness", value: thick, important: imp},
		)
	case "list-style":
		typ, pos, img := "", "outside", "none"
		nones := 0
		for _, t := range appendFields(fb[:0], v) {
			lt := strings.ToLower(t)
			switch {
			case lt == "inside" || lt == "outside":
				pos = lt
			case lt == "none":
				nones++
			case strings.HasPrefix(lt, "url("):
				img = t
			default:
				typ = t
			}
		}
		if typ == "" {
			typ = "disc"
			if nones > 0 {
				typ = "none"
			}
		}
		dst = append(dst,
			ruleDecl{prop: "list-style-type", value: typ, important: imp, isWide: isWide(typ)},
			ruleDecl{prop: "list-style-position", value: pos, important: imp},
			ruleDecl{prop: "list-style-image", value: img, important: imp},
		)
	case "overflow":
		f := appendFields(fb[:0], v)
		if len(f) < 1 || len(f) > 2 {
			return dst
		}
		v1 := f[len(f)-1]
		dst = append(dst,
			ruleDecl{prop: "overflow-x", value: f[0], important: imp, isWide: isWide(f[0])},
			ruleDecl{prop: "overflow-y", value: v1, important: imp, isWide: isWide(v1)},
		)
	case "grid-column", "grid-row":
		a, b, two := strings.Cut(v, "/")
		a = strings.TrimSpace(a)
		endVal := "auto"
		if two {
			endVal = strings.TrimSpace(b)
		}
		startProp, endProp := "grid-column-start", "grid-column-end"
		if prop == "grid-row" {
			startProp, endProp = "grid-row-start", "grid-row-end"
		}
		dst = append(dst,
			ruleDecl{prop: startProp, value: a, important: imp, isWide: isWide(a)},
			ruleDecl{prop: endProp, value: endVal, important: imp, isWide: isWide(endVal)},
		)
	default:
		dst = append(dst, ruleDecl{prop: prop, value: v, important: imp, isWide: isWide(v)})
	}
	return dst
}

// expandQuad 按 CSS 的 1–4 个值补成四项（上右下左，或 border-radius 的左上、右上、右下、左下）。
func expandQuad(f []string) [4]string {
	switch len(f) {
	case 1:
		return [4]string{f[0], f[0], f[0], f[0]}
	case 2:
		return [4]string{f[0], f[1], f[0], f[1]}
	case 3:
		return [4]string{f[0], f[1], f[2], f[1]}
	}
	return [4]string{f[0], f[1], f[2], f[3]}
}

func isBorderStyle(s string) bool {
	switch strings.ToLower(s) {
	case "none", "hidden", "dotted", "dashed", "solid", "double", "groove", "ridge", "inset", "outset":
		return true
	}
	return false
}

// parseBorder 读 border 简写：宽、样式、颜色，顺序随便，缺的是 medium、none、currentcolor。
func parseBorder(v string) (w, s, c string, ok bool) {
	w, s, c = "medium", "none", "currentcolor"
	var gotW, gotS, gotC bool
	var fb [8]string
	for _, t := range appendFields(fb[:0], v) {
		lt := strings.ToLower(t)
		switch {
		case !gotS && isBorderStyle(lt):
			s, gotS = lt, true
		case !gotW && (lt == "thin" || lt == "medium" || lt == "thick"):
			w, gotW = lt, true
		case !gotC && lt == "currentcolor":
			c, gotC = t, true
		default:
			if l, ok := ParseLength(t); !gotW && ok && (l.U != None || l.V == 0) && l.U != Percent && l.U != Auto && l.U != Fr {
				w, gotW = t, true
				continue
			}
			if _, ok := ParseColor(t); !gotC && ok {
				c, gotC = t, true
				continue
			}
			return "", "", "", false
		}
	}
	return w, s, c, true
}

// parseBackground 从 background 简写里拿颜色和图（渐变、url()）。没写颜色时：有渐变用渐变的第一个颜色，没有是 transparent。
func parseBackground(v string) (color, image string) {
	color, image = "transparent", "none"
	// 顶层逗号分开的是几层，颜色只能在最后一层。
	var fb [8]string
	for pos := 0; pos <= len(v); {
		var layer string
		layer, pos = nextTopPart(v, pos, ',')
		lastLayer := pos > len(v)
		for _, t := range appendFields(fb[:0], layer) {
			lt := strings.ToLower(t)
			switch {
			case strings.Contains(lt, "gradient(") || strings.HasPrefix(lt, "url(") || strings.HasPrefix(lt, "image-set("):
				if image == "none" {
					image = t
				}
			case lastLayer:
				if _, ok := ParseColor(t); ok || lt == "currentcolor" {
					color = t
				}
			}
		}
	}
	if color == "transparent" && strings.Contains(strings.ToLower(image), "gradient(") {
		if c, ok := firstColor(image); ok {
			color = c
		}
	}
	return color, image
}

// firstColor 找渐变里第一个读得出的颜色。
func firstColor(g string) (string, bool) {
	i := strings.IndexByte(g, '(')
	if i < 0 || !strings.HasSuffix(g, ")") {
		return "", false
	}
	var fb [8]string
	inner := g[i+1 : len(g)-1]
	for pos := 0; pos <= len(inner); {
		var stop string
		stop, pos = nextTopPart(inner, pos, ',')
		for _, t := range appendFields(fb[:0], stop) {
			if _, ok := ParseColor(t); ok {
				return t, true
			}
		}
	}
	return "", false
}

// appendExpandedFont 展开 font 简写：[style] [variant] [weight] [stretch] size[/line-height] family。没有字号或字体名的不认。
func appendExpandedFont(dst []ruleDecl, v string, imp bool) []ruleDecl {
	var fb [8]string
	f := appendFields(fb[:0], v)
	style, variant, weight := "normal", "normal", "400"
	i := 0
	for ; i < len(f); i++ {
		lt := strings.ToLower(f[i])
		switch lt {
		case "normal":
			continue
		case "italic", "oblique":
			style = lt
			continue
		case "small-caps":
			variant = lt
			continue
		case "bold", "bolder", "lighter":
			weight = lt
			continue
		case "ultra-condensed", "extra-condensed", "condensed", "semi-condensed", "semi-expanded", "expanded",
			"extra-expanded", "ultra-expanded":
			continue
		}
		if n, err := strconv.Atoi(lt); err == nil && n >= 1 && n <= 1000 {
			weight = lt
			continue
		}
		break
	}
	if i >= len(f) {
		return dst
	}
	size, lh := f[i], "normal"
	i++
	if s, l, ok := strings.Cut(size, "/"); ok {
		size, lh = s, l
		if lh == "" {
			if i >= len(f) {
				return dst
			}
			lh = f[i]
			i++
		}
	} else if i < len(f) && strings.HasPrefix(f[i], "/") {
		lh = strings.TrimPrefix(f[i], "/")
		i++
		if lh == "" {
			if i >= len(f) {
				return dst
			}
			lh = f[i]
			i++
		}
	}
	if _, ok := fontScale[strings.ToLower(size)]; !ok {
		if l, ok := ParseLength(size); !ok || l.U == None || l.U == Auto || l.U == Fr {
			if !strings.EqualFold(size, "smaller") && !strings.EqualFold(size, "larger") {
				return dst
			}
		}
	}
	if i >= len(f) {
		return dst
	}
	fam := f[i]
	if i+1 < len(f) {
		fam = strings.Join(f[i:], " ")
	}
	return append(dst,
		ruleDecl{prop: "font-style", value: style, important: imp},
		ruleDecl{prop: "font-variant", value: variant, important: imp},
		ruleDecl{prop: "font-weight", value: weight, important: imp},
		ruleDecl{prop: "font-size", value: size, important: imp},
		ruleDecl{prop: "line-height", value: lh, important: imp, isWide: isWide(lh)},
		ruleDecl{prop: "font-family", value: fam, important: imp, isWide: isWide(fam)},
	)
}

func isFlexNum(s string) bool {
	f, err := strconv.ParseFloat(s, 64)
	return err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0
}

func isFlexBasis(s string) bool {
	if strings.EqualFold(s, "content") {
		return true
	}
	l, ok := ParseLength(s)
	if !ok || l.U == Fr || (l.U == None && l.V != 0) {
		return false
	}
	return l.U == Auto || l.V >= 0
}

// appendExpandedFlex 展开 flex 简写。
func appendExpandedFlex(dst []ruleDecl, v string, imp bool) []ruleDecl {
	var fb [4]string
	f := appendFields(fb[:0], v)
	grow, shrink, basis := "", "1", "0%"
	switch len(f) {
	case 1:
		switch strings.ToLower(f[0]) {
		case "none":
			grow, shrink, basis = "0", "0", "auto"
		case "auto":
			grow, shrink, basis = "1", "1", "auto"
		default:
			if isFlexNum(f[0]) {
				grow = f[0]
			} else if isFlexBasis(f[0]) {
				grow, basis = "1", f[0]
			} else {
				return dst
			}
		}
	case 2:
		if !isFlexNum(f[0]) {
			return dst
		}
		grow = f[0]
		if isFlexNum(f[1]) {
			shrink = f[1]
		} else if isFlexBasis(f[1]) {
			basis = f[1]
		} else {
			return dst
		}
	case 3:
		if !isFlexNum(f[0]) || !isFlexNum(f[1]) {
			return dst
		}
		if !isFlexBasis(f[2]) {
			return dst
		}
		grow, shrink, basis = f[0], f[1], f[2]
	default:
		return dst
	}
	return append(dst,
		ruleDecl{prop: "flex-grow", value: grow, important: imp},
		ruleDecl{prop: "flex-shrink", value: shrink, important: imp},
		ruleDecl{prop: "flex-basis", value: basis, important: imp},
	)
}

// dump 是测试和调试用的：全部属性按名字排好的 "p: v" 列表。
func (s *Style) dump() []string {
	var out []string
	for _, p := range s.Props() {
		out = append(out, p+": "+s.Get(p))
	}
	return slices.Clip(out)
}
