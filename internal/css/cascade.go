package css

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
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
	props  map[string]string
	vars   *varScope
	fontPx float32 // font-size；换别的长度时总要用
}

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
	if prop == "font-size" {
		s.fontPx = 0
		if l, ok := ParseLength(v); ok && l.U == Px {
			s.fontPx = l.V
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

// entry 是参与层叠的一条声明。
type entry struct {
	level int
	spec  specificity
	Decl
}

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
	if parent == nil {
		parent = &Style{}
	}
	var es []entry
	add := func(ds []Decl, spec specificity, normal, important int) {
		for _, d := range ds {
			level := normal
			if d.Important {
				level = important
			}
			es = append(es, entry{level, spec, d})
		}
	}
	for _, r := range UA.matching(e, pseudo) {
		add(r.decls, r.spec, levelUA, levelUA)
	}
	for _, r := range author.matching(e, pseudo) {
		add(r.decls, r.spec, levelAuthor, levelAuthorImportant)
	}
	if pseudo == "" {
		if e != nil {
			add(expandAll(presentational(e)), specificity{}, levelHint, levelHint)
		}
		add(expandAll(inline), specificity{}, levelInline, levelInlineImportant)
	}
	slices.SortStableFunc(es, func(a, b entry) int { return cmp.Or(a.level-b.level, a.spec.compare(b.spec)) })

	steps := maxVarSteps
	vars := customProps(es, parent.vars, &steps)
	own := map[string]string{}
	for _, en := range es {
		switch {
		case isCustom(en.Prop):
		case hasVar(en.Value):
			v, _ := substitute(en.Value, vars.get, 0, &steps)
			v = cmp.Or(strings.TrimSpace(v), "unset") // 换不出来的等于没写
			expand(en.Prop, v, func(p, v string) { own[p] = v })
		default:
			own[en.Prop] = en.Value // 简写已经展开
		}
	}
	px := finish(own, parent, rootPx)
	return &Style{props: own, vars: vars, fontPx: px}
}

// finish 把元素自己的属性 props 变成算好的样式，返回字号：处理 inherit / initial / unset，算 font-size、font-weight、
// line-height，补上继承来的，再填 currentcolor。
func finish(props map[string]string, parent *Style, rootPx float32) float32 {
	for p, v := range props {
		kw := wideKeyword(v)
		if kw == "" {
			continue
		}
		v = initial[p]
		if kw == "inherit" || kw == "unset" && inherited[p] {
			v = cmp.Or(parent.props[p], v)
		}
		props[p] = v // 表里也没有的是空的：先占着，挡住继承来的，最后去掉
	}

	px := cmp.Or(parent.fontPx, rootPx)
	if v, ok := props["font-size"]; ok {
		px = fontPx(v, px, rootPx)
	}
	props["font-size"] = strconv.FormatFloat(float64(px), 'f', -1, 32) + "px"
	weight, err := strconv.Atoi(parent.props["font-weight"])
	if err != nil {
		weight = 400
	}
	props["font-weight"] = strconv.Itoa(fontWeight(props["font-weight"], weight))
	// 不带单位的倍数原样继承，em / % / rem 是换成 px 再继承。
	if l, ok := ParseLength(props["line-height"]); ok && (l.U == Em || l.U == Rem || l.U == Percent) {
		props["line-height"] = strconv.FormatFloat(float64(l.Resolve(px, rootPx, px)), 'f', -1, 32) + "px"
	}
	if isCurrentColor(props["color"]) { // 就是父元素的
		delete(props, "color")
	}
	for p, v := range parent.props {
		if _, ok := props[p]; !ok && inherited[p] {
			props[p] = v
		}
	}

	// 边框哪一边写了宽或样式、没写颜色：用 color。
	for side := range 4 {
		width, style, color := borderProps[side], borderProps[side+4], borderProps[side+8]
		if props[color] == "" && (props[width] != "" || props[style] != "") {
			props[color] = "currentcolor"
		}
	}
	if color := props["color"]; color != "" {
		for p, v := range props {
			if isCurrentColor(v) && (strings.HasSuffix(p, "-color") || p == "fill" || p == "stroke") {
				props[p] = color
			}
		}
	}
	maps.DeleteFunc(props, func(_, v string) bool { return v == "" })
	return px
}

func isCurrentColor(v string) bool { return strings.EqualFold(v, "currentcolor") }

// wideKeyword 认哪个属性都能写的关键字：inherit、initial、unset（revert、revert-layer 也当它），别的是空的。
func wideKeyword(v string) string {
	switch v = strings.ToLower(v); v {
	case "inherit", "initial", "unset":
		return v
	case "revert", "revert-layer":
		return "unset"
	}
	return ""
}

// fontScale 是字号关键字对着 medium 的倍数。
var fontScale = map[string]float32{
	"xx-small": 3.0 / 5, "x-small": 3.0 / 4, "small": 8.0 / 9, "medium": 1, "large": 6.0 / 5,
	"x-large": 3.0 / 2, "xx-large": 2, "xxx-large": 3,
}

// fontPx 算写成 v 的字号。读不出的跟父元素一样。
func fontPx(v string, parentPx, rootPx float32) float32 {
	v = strings.ToLower(v)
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
	if !ok || l.V < 0 || l.U != Px && l.U != Em && l.U != Percent && l.U != Rem {
		return parentPx
	}
	return min(l.Resolve(parentPx, rootPx, parentPx), 10000)
}

// fontWeight 把 font-weight 换成数；bolder / lighter 按父元素的算。
func fontWeight(v string, parent int) int {
	switch strings.ToLower(v) {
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
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || !(f >= 1 && f <= 1000) { // NaN 也不要
		return parent
	}
	return int(f)
}
