package css

import (
	"cmp"
	"math"
	"strconv"
	"strings"
)

// shorthand 是一个简写：展开成哪些长写法，parse 读出跟它们一一对应的值（空的那个不设，nil 是读不出）。
type shorthand struct {
	props []string
	parse func(v string) []string
}

var shorthands = map[string]shorthand{
	"margin":          {[]string{"margin-top", "margin-right", "margin-bottom", "margin-left"}, fourSides},
	"padding":         {[]string{"padding-top", "padding-right", "padding-bottom", "padding-left"}, fourSides},
	"inset":           {[]string{"top", "right", "bottom", "left"}, fourSides},
	"border-width":    {[]string{"border-top-width", "border-right-width", "border-bottom-width", "border-left-width"}, fourSides},
	"border-style":    {[]string{"border-top-style", "border-right-style", "border-bottom-style", "border-left-style"}, fourSides},
	"border-color":    {[]string{"border-top-color", "border-right-color", "border-bottom-color", "border-left-color"}, fourSides},
	"border-radius":   {[]string{"border-top-left-radius", "border-top-right-radius", "border-bottom-right-radius", "border-bottom-left-radius"}, parseRadius},
	"border":          {borderProps, parseBorders},
	"border-top":      {[]string{"border-top-width", "border-top-style", "border-top-color"}, parseBorder},
	"border-right":    {[]string{"border-right-width", "border-right-style", "border-right-color"}, parseBorder},
	"border-bottom":   {[]string{"border-bottom-width", "border-bottom-style", "border-bottom-color"}, parseBorder},
	"border-left":     {[]string{"border-left-width", "border-left-style", "border-left-color"}, parseBorder},
	"outline":         {[]string{"outline-width", "outline-style", "outline-color"}, parseBorder},
	"background":      {[]string{"background-color", "background-image"}, parseBackground},
	"font":            {[]string{"font-style", "font-variant", "font-weight", "font-size", "line-height", "font-family"}, parseFont},
	"gap":             {[]string{"row-gap", "column-gap"}, oneOrTwo},
	"grid-gap":        {[]string{"row-gap", "column-gap"}, oneOrTwo},
	"flex":            {[]string{"flex-grow", "flex-shrink", "flex-basis"}, parseFlex},
	"flex-flow":       {[]string{"flex-direction", "flex-wrap"}, parseFlexFlow},
	"place-items":     {[]string{"align-items", "justify-items"}, oneOrTwo},
	"place-content":   {[]string{"align-content", "justify-content"}, oneOrTwo},
	"place-self":      {[]string{"align-self", "justify-self"}, oneOrTwo},
	"text-decoration": {[]string{"text-decoration-line", "text-decoration-style", "text-decoration-color", "text-decoration-thickness"}, parseTextDecoration},
	"list-style":      {[]string{"list-style-type", "list-style-position", "list-style-image"}, parseListStyle},
	"overflow":        {[]string{"overflow-x", "overflow-y"}, oneOrTwo},
	"grid-column":     {[]string{"grid-column-start", "grid-column-end"}, parseGridLines},
	"grid-row":        {[]string{"grid-row-start", "grid-row-end"}, parseGridLines},
}

// borderProps 是四边的宽、四边的样式、四边的颜色。
var borderProps = []string{
	"border-top-width", "border-right-width", "border-bottom-width", "border-left-width",
	"border-top-style", "border-right-style", "border-bottom-style", "border-left-style",
	"border-top-color", "border-right-color", "border-bottom-color", "border-left-color",
}

// alias 是旧名字 → 现在的名字。
var alias = map[string]string{
	"word-wrap": "overflow-wrap", "grid-row-gap": "row-gap", "grid-column-gap": "column-gap",
	"-webkit-text-decoration": "text-decoration",
}

// expand 把一条声明展开成长写法，一个个交给 set。读不出的简写整条不要（照 CSS 的规矩）。
func expand(prop, v string, set func(prop, v string)) {
	if a, ok := alias[prop]; ok {
		prop = a
	}
	sh, ok := shorthands[prop]
	if !ok {
		set(prop, v)
		return
	}
	if wideKeyword(v) != "" {
		for _, p := range sh.props {
			set(p, v)
		}
		return
	}
	for i, val := range sh.parse(v) {
		if val != "" {
			set(sh.props[i], val)
		}
	}
}

// expandAll 展开 ds 里的简写；值里有 var() 的留着，换掉以后才展得开。
func expandAll(ds []Decl) []Decl {
	var out []Decl
	for _, d := range ds {
		if hasVar(d.Value) {
			out = append(out, d)
			continue
		}
		expand(d.Prop, d.Value, func(p, v string) { out = append(out, Decl{p, v, d.Important}) })
	}
	return out
}

// fourSides 照 CSS 把 1–4 个值补成四个（上右下左；圆角是左上、右上、右下、左下）。
func fourSides(v string) []string {
	f := Fields(v)
	switch len(f) {
	case 1:
		return []string{f[0], f[0], f[0], f[0]}
	case 2:
		return []string{f[0], f[1], f[0], f[1]}
	case 3:
		return []string{f[0], f[1], f[2], f[1]}
	case 4:
		return f
	}
	return nil
}

// oneOrTwo 是写一个就两边都是它的。
func oneOrTwo(v string) []string {
	f := Fields(v)
	if len(f) < 1 || len(f) > 2 {
		return nil
	}
	return []string{f[0], f[len(f)-1]}
}

// parseRadius 读 border-radius：水平 [/ 垂直]，各 1–4 个。
func parseRadius(v string) []string {
	h, vert, _ := strings.Cut(v, "/")
	r := fourSides(h)
	if strings.TrimSpace(vert) == "" || r == nil {
		return r
	}
	y := fourSides(vert)
	if y == nil {
		return nil
	}
	for i := range r {
		if r[i] != y[i] {
			r[i] += " " + y[i]
		}
	}
	return r
}

// parseBorder 读一条边：宽、样式、颜色，顺序随便，缺的是 medium、none、currentcolor。
func parseBorder(v string) []string {
	var width, style, color string
	for _, t := range Fields(v) {
		switch {
		case style == "" && isBorderStyle(t):
			style = strings.ToLower(t)
		case width == "" && isBorderWidth(t):
			width = strings.ToLower(t)
		case color == "" && isColor(t):
			color = t
		default:
			return nil
		}
	}
	return []string{cmp.Or(width, "medium"), cmp.Or(style, "none"), cmp.Or(color, "currentcolor")}
}

// parseBorders 读 border：四边一样。
func parseBorders(v string) []string {
	var out []string
	for _, s := range parseBorder(v) {
		out = append(out, s, s, s, s)
	}
	return out
}

func isBorderStyle(s string) bool {
	switch strings.ToLower(s) {
	case "none", "hidden", "dotted", "dashed", "solid", "double", "groove", "ridge", "inset", "outset":
		return true
	}
	return false
}

func isBorderWidth(s string) bool {
	switch strings.ToLower(s) {
	case "thin", "medium", "thick":
		return true
	}
	l, ok := ParseLength(s)
	return ok && l.U != None && l.U != Percent && l.U != Auto && l.U != Fr
}

// isColor 看 s 是不是颜色（currentcolor 也是）。
func isColor(s string) bool {
	_, ok := ParseColor(s)
	return ok || strings.EqualFold(s, "currentcolor")
}

// parseBackground 从 background 里拿颜色和图（渐变、url()）。逗号分开的是几层，颜色只能在最后一层；没写颜色时，
// 有渐变用渐变的第一个颜色，没有是 transparent。
func parseBackground(v string) []string {
	color, image := "transparent", "none"
	layers := SplitComma(v)
	for i, layer := range layers {
		for _, t := range Fields(layer) {
			lt := strings.ToLower(t)
			switch {
			case strings.Contains(lt, "gradient(") || strings.HasPrefix(lt, "url(") || strings.HasPrefix(lt, "image-set("):
				if image == "none" {
					image = t
				}
			case i == len(layers)-1 && isColor(t):
				color = t
			}
		}
	}
	if color == "transparent" && strings.Contains(strings.ToLower(image), "gradient(") {
		color = cmp.Or(firstColor(image), color)
	}
	return []string{color, image}
}

// firstColor 找渐变里第一个读得出的颜色。
func firstColor(gradient string) string {
	_, args, _ := strings.Cut(gradient, "(")
	for _, stop := range SplitComma(strings.TrimSuffix(args, ")")) {
		for _, t := range Fields(stop) {
			if _, ok := ParseColor(t); ok {
				return t
			}
		}
	}
	return ""
}

// parseFont 读 font：[style] [variant] [weight] [stretch] size[/line-height] family。没有字号或字体名的不认。
func parseFont(v string) []string {
	style, variant, weight := "normal", "normal", "400"
	f := Fields(v)
options:
	for ; len(f) > 0; f = f[1:] {
		switch lt := strings.ToLower(f[0]); lt {
		case "italic", "oblique":
			style = lt
		case "small-caps":
			variant = lt
		case "bold", "bolder", "lighter":
			weight = lt
		case "normal", "ultra-condensed", "extra-condensed", "condensed", "semi-condensed", "semi-expanded", "expanded",
			"extra-expanded", "ultra-expanded":
		default:
			if n, err := strconv.Atoi(lt); err != nil || n < 1 || n > 1000 {
				break options
			}
			weight = lt
		}
	}
	if len(f) == 0 {
		return nil
	}
	// 斜杠两边可以有空白：12px/1.5、12px /1.5、12px/ 1.5、12px / 1.5
	size, lineHeight, slash := strings.Cut(f[0], "/")
	f = f[1:]
	if !slash && len(f) > 0 {
		if lineHeight, slash = strings.CutPrefix(f[0], "/"); slash {
			f = f[1:]
		}
	}
	if !slash {
		lineHeight = "normal"
	} else if lineHeight == "" && len(f) > 0 {
		lineHeight, f = f[0], f[1:]
	}
	if !isFontSize(size) || len(f) == 0 {
		return nil
	}
	return []string{style, variant, weight, size, lineHeight, strings.Join(f, " ")}
}

func isFontSize(s string) bool {
	if _, ok := fontScale[strings.ToLower(s)]; ok || strings.EqualFold(s, "smaller") || strings.EqualFold(s, "larger") {
		return true
	}
	l, ok := ParseLength(s)
	return ok && l.U != None && l.U != Auto && l.U != Fr
}

// parseFlex 读 flex：grow [shrink] [basis]、none、auto 或者只写 basis。
func parseFlex(v string) []string {
	f := Fields(v)
	switch len(f) {
	case 1:
		switch {
		case strings.EqualFold(f[0], "none"):
			return []string{"0", "0", "auto"}
		case strings.EqualFold(f[0], "auto"):
			return []string{"1", "1", "auto"}
		case isFlexNum(f[0]):
			return []string{f[0], "1", "0%"}
		case isFlexBasis(f[0]):
			return []string{"1", "1", f[0]}
		}
	case 2:
		switch {
		case !isFlexNum(f[0]):
		case isFlexNum(f[1]):
			return []string{f[0], f[1], "0%"}
		case isFlexBasis(f[1]):
			return []string{f[0], "1", f[1]}
		}
	case 3:
		if isFlexNum(f[0]) && isFlexNum(f[1]) && isFlexBasis(f[2]) {
			return f
		}
	}
	return nil
}

func isFlexNum(s string) bool {
	f, err := strconv.ParseFloat(s, 64)
	return err == nil && f >= 0 && !math.IsInf(f, 0)
}

func isFlexBasis(s string) bool {
	if strings.EqualFold(s, "content") {
		return true
	}
	l, ok := ParseLength(s)
	return ok && l.U != None && l.U != Fr && l.V >= 0
}

func parseFlexFlow(v string) []string {
	out := []string{"", ""}
	for _, t := range Fields(v) {
		switch strings.ToLower(t) {
		case "row", "row-reverse", "column", "column-reverse":
			out[0] = t
		case "nowrap", "wrap", "wrap-reverse":
			out[1] = t
		}
	}
	return out
}

// parseTextDecoration 读 text-decoration：线（可以几条）、样式、颜色、粗细，顺序随便。
func parseTextDecoration(v string) []string {
	var lines []string
	style, color, thickness := "solid", "currentcolor", "auto"
	for _, t := range Fields(v) {
		switch lt := strings.ToLower(t); lt {
		case "none":
		case "underline", "overline", "line-through", "blink":
			lines = append(lines, lt)
		case "solid", "double", "dotted", "dashed", "wavy":
			style = lt
		default:
			if _, ok := ParseLength(t); isColor(t) {
				color = t
			} else if ok || lt == "from-font" {
				thickness = t
			} else {
				return nil
			}
		}
	}
	return []string{cmp.Or(strings.Join(lines, " "), "none"), style, color, thickness}
}

// parseListStyle 读 list-style：记号、位置、图片，顺序随便；只写了 none 是没有记号。
func parseListStyle(v string) []string {
	kind, position, image := "", "outside", "none"
	fallback := "disc"
	for _, t := range Fields(v) {
		switch lt := strings.ToLower(t); {
		case lt == "inside" || lt == "outside":
			position = lt
		case lt == "none":
			fallback = "none"
		case strings.HasPrefix(lt, "url("):
			image = t
		default:
			kind = t
		}
	}
	return []string{cmp.Or(kind, fallback), position, image}
}

// parseGridLines 读 grid-column / grid-row：从哪条线 [/ 到哪条线]。
func parseGridLines(v string) []string {
	start, end, two := strings.Cut(v, "/")
	start, end = strings.TrimSpace(start), strings.TrimSpace(end)
	if !two {
		end = "auto"
	}
	if start == "" || end == "" {
		return nil
	}
	return []string{start, end}
}
