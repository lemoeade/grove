package search

// 一行一行地找，编辑器的查找条用（ged.Finder）：区分大小写、全字匹配、正则、$1 都和搜索页同一套规则。
// 跨行的配不上：查找条里的一处总在一行之内。

// FindLine 把 line（没有换行）里的每一处按顺序交给 emit，不重叠。高级正则在一行上超过 previewTimeout 时报错。
func (m *Matcher) FindLine(line string, emit func(start, end int)) error {
	data := []byte(line)
	for _, n := range m.must {
		if !n.in(data) {
			return nil
		}
	}
	add := func(s, e int) bool {
		if e > s && (!m.whole || wordBounded(data, s, e)) {
			emit(s, e)
		}
		return true
	}
	switch {
	case m.adv != nil:
		return eachAdv(m.quick, data, add)
	case m.re != nil:
		if m.whole {
			add = m.words(data, add)
		}
		for _, loc := range m.re.FindAllIndex(data, -1) {
			add(loc[0], loc[1])
		}
	default:
		m.lit.each(data, func(i int) bool { return add(i, i+len(m.lit.text)) })
	}
	return nil
}

// ExpandLine 是 line 里从 start 起的那一处换成 repl 之后的文字（正则的 $1 展开，见 Expand）。
func (m *Matcher) ExpandLine(line string, start int, repl string) string {
	text, _ := m.Expand(Match{Preview: line, PreviewCol: start}, repl)
	return text
}
