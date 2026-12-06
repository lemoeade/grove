package outline

import "strings"

// lexState 是跨行的注释 / 字符串词法状态。
type lexState struct {
	block bool   // 在 /* */ 里
	str   byte   // 跨行的字符串：'t' 是 """，'v' 是 C# 的 @"，'r' 是 C++ 的原始字符串
	term  string // 'r' 时收尾的 )delim"
}

// skipLineComment 跳过从 i 开始的行注释（// 或 #）直到行末或下一个 '\n'。
func skipLineComment(s string, i int) int {
	if nl := strings.IndexByte(s[i:], '\n'); nl >= 0 {
		return i + nl
	}
	return len(s)
}

// skipBlockComment 从 i 起在 s 中找块注释收尾 "*/"；找到返回跳过 "*/" 后的下标与 true，否则返回 len(s) 与 false。
func skipBlockComment(s string, i int) (next int, closed bool) {
	if end := strings.Index(s[i:], "*/"); end >= 0 {
		return i + end + 2, true
	}
	return len(s), false
}

// skipQuoted 从引号后第一个字节 i 起扫描以 quote（'"' 或 '\”）收尾的普通字符串，跳过反斜杠转义；
// 返回闭合引号的下标（未闭合则返回 len(s)）。
func skipQuoted(s string, i int, quote byte) int {
	for i < len(s) && s[i] != quote {
		if s[i] == '\\' {
			i++
		}
		i++
	}
	return i
}

// skipBacktick 从反引号后第一个字节 i 起扫描反引号原始字符串，返回闭合反引号下标与是否闭合。
func skipBacktick(s string, i int) (end int, closed bool) {
	if off := strings.IndexByte(s[i:], '`'); off >= 0 {
		return i + off, true
	}
	return len(s), false
}

// skipTripleQuote 从三引号内容起始处 i 起扫描收尾三引号（""" 或 ”'），返回收尾三引号起点下标与是否闭合。
func skipTripleQuote(s string, i int, quote string) (end int, closed bool) {
	if off := strings.Index(s[i:], quote); off >= 0 {
		return i + off, true
	}
	return len(s), false
}

// skipRawTerm 从 i 起扫描原始字符串的自定义终止串 term，返回终止串起点下标与是否闭合。
func skipRawTerm(s string, i int, term string) (end int, closed bool) {
	if off := strings.Index(s[i:], term); off >= 0 {
		return i + off, true
	}
	return len(s), false
}

// skipVerbatim 从 C# 逐字字符串（@"…" / @$"…"）内容起始处 i 起扫描闭合引号（"" 视为转义引号），
// 返回闭合引号下标与是否闭合。
func skipVerbatim(s string, i int) (end int, closed bool) {
	for i < len(s) && (s[i] != '"' || i+1 < len(s) && s[i+1] == '"') {
		if s[i] == '"' {
			i++
		}
		i++
	}
	if i >= len(s) {
		return len(s), false
	}
	return i, true
}

// rustRawStrAt 判断 s[i] 是否是 Rust 原始字符串（r"…" / r#"…"# / br#"…"#）的 'r' 起点；
// 是则返回 '#' 的个数、内容起始下标与 true。
func rustRawStrAt(s string, i int) (hashes int, body int, ok bool) {
	if i >= len(s) || s[i] != 'r' {
		return 0, 0, false
	}
	p := i
	if p > 0 && s[p-1] == 'b' {
		p--
	}
	if p > 0 && isWord(s[p-1]) {
		return 0, 0, false
	}
	j := i + 1
	for j < len(s) && s[j] == '#' {
		j++
	}
	if j >= len(s) || s[j] != '"' {
		return 0, 0, false
	}
	return j - (i + 1), j + 1, true
}

// skipRustRawStr 从 Rust 原始字符串内容起点 body 起扫描匹配的闭合引号加 hashes 个 '#'；
// 返回跳过闭合标记后的下标与是否闭合。
func skipRustRawStr(s string, body, hashes int) (next int, closed bool) {
	for i := body; i < len(s); {
		off := strings.IndexByte(s[i:], '"')
		if off < 0 {
			return len(s), false
		}
		pos := i + off
		if pos+1+hashes <= len(s) {
			matched := true
			for k := 0; k < hashes; k++ {
				if s[pos+1+k] != '#' {
					matched = false
					break
				}
			}
			if matched {
				return pos + 1 + hashes, true
			}
		}
		i = pos + 1
	}
	return len(s), false
}

// skipBalanced 从 s[i] == open 起扫描配对的闭合分隔符 close，期间零分配跳过注释、字符串与嵌套分隔符；
// 成功返回跳过闭合符后的下标与 true，未配对返回 len(s) 与 false。
func skipBalanced(s string, i int, open, close byte) (next int, ok bool) {
	if i >= len(s) || s[i] != open {
		return i, false
	}
	depth := 1
	i++
	for i < len(s) && depth > 0 {
		c := s[i]
		switch c {
		case open:
			depth++
			i++
		case close:
			depth--
			i++
		case '/':
			if i+1 < len(s) && s[i+1] == '/' {
				i = skipLineComment(s, i+2)
			} else if i+1 < len(s) && s[i+1] == '*' {
				i, _ = skipBlockComment(s, i+2)
			} else {
				i++
			}
		case '#':
			i = skipLineComment(s, i+1)
		case '"', '\'':
			if c == '\'' && isDigitSepQuote(s, i) {
				i++
				continue
			}
			k := skipQuoted(s, i+1, c)
			if k < len(s) {
				i = k + 1
			} else {
				i = len(s)
			}
		case '`':
			end, closed := skipBacktick(s, i+1)
			if closed {
				i = end + 1
			} else {
				i = len(s)
			}
		default:
			i++
		}
	}
	return i, depth == 0
}

// isDigitSepQuote 判断 s[i]（单引号）是否紧跟在数字后面，即 C++14 数字分隔符（1'000'000）。
func isDigitSepQuote(s string, i int) bool {
	return i > 0 && '0' <= s[i-1] && s[i-1] <= '9'
}

// hasLexSpecial 快速判断单行代码是否含注释或字符串起始字节（零分配快速路径）。
func hasLexSpecial(line string) bool {
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '/', '"', '\'':
			return true
		}
	}
	return false
}

// rawStrAt 看 line[i]（一个 "）是不是 C++ 原始字符串的开头：前面是 R、u8R、uR、UR 或 LR，再前面不是标识符的字，
// 后面 16 个字以内有 (。是就给收尾的 )delim" 和内容从哪起（( 后面）。
func rawStrAt(line string, i int) (term string, body int, ok bool) {
	if i == 0 || line[i-1] != 'R' {
		return "", 0, false
	}
	p := i - 1
	switch {
	case p >= 2 && line[p-2:p] == "u8":
		p -= 2
	case p >= 1 && (line[p-1] == 'u' || line[p-1] == 'U' || line[p-1] == 'L'):
		p--
	}
	if p > 0 && isWord(line[p-1]) {
		return "", 0, false
	}
	for j := i + 1; j < len(line) && j <= i+17; j++ {
		switch line[j] {
		case '(':
			return ")" + line[i+1:j] + `"`, j + 1, true
		case ' ', '\t', ')', '\\', '"':
			return "", 0, false
		}
	}
	return "", 0, false
}

// continueMultiline 在跨行注释或跨行字符串状态中从 line[i] 继续扫描。
// 若未在跨行状态中返回 active=false；若在本行收尾则更新 st 并返回 closed=true、clearTo（需抹空的右边界）与 next。
func continueMultiline(line string, i int, st *lexState) (active, closed bool, clearTo, next int) {
	switch {
	case st.block:
		n, ok := skipBlockComment(line, i)
		if !ok {
			return true, false, len(line), len(line)
		}
		st.block = false
		return true, true, n, n
	case st.str == 't':
		end, ok := skipTripleQuote(line, i, `"""`)
		if !ok {
			return true, false, len(line), len(line)
		}
		st.str = 0
		return true, true, end, end + 3
	case st.str == 'r':
		end, ok := skipRawTerm(line, i, st.term)
		if !ok {
			return true, false, len(line), len(line)
		}
		termLen := len(st.term)
		st.str, st.term = 0, ""
		return true, true, end + termLen - 1, end + termLen
	case st.str == 'v':
		end, ok := skipVerbatim(line, i)
		if !ok {
			return true, false, len(line), len(line)
		}
		st.str = 0
		return true, true, end, end + 1
	}
	return false, false, i, i
}

// blank 把 line 里注释和字符串、字符的内容换成空格（长度不变，引号留着），st 带着跨行的状态。
// 单行的字符串没收尾就到行末为止。
func (bl *braceLang) blank(line string, st *lexState) string {
	var buf []byte
	if bl.blankInto(line, st, &buf) {
		return line
	}
	return string(buf)
}

// blankInto 是 blank 的可复用缓冲版：无需抹空时返回 clean=true（不写 *buf），否则把结果写入 *buf 并返回 false。
func (bl *braceLang) blankInto(line string, st *lexState, buf *[]byte) (clean bool) {
	// 快速路径：不在跨行注释或字符串里且行内没有注释/引号起始字符，零分配原样返回。
	if !st.block && st.str == 0 && !hasLexSpecial(line) {
		return true
	}
	dirty := false
	clear := func(from, to int) {
		if to > len(line) {
			to = len(line)
		}
		if from >= to {
			return
		}
		if !dirty {
			*buf = append((*buf)[:0], line...)
			dirty = true
		}
		b := *buf
		for k := from; k < to; k++ {
			b[k] = ' '
		}
	}
	for i := 0; i < len(line); {
		if active, closed, clearTo, next := continueMultiline(line, i, st); active {
			clear(i, clearTo)
			if !closed {
				return !dirty
			}
			i = next
			continue
		}
		c := line[i]
		next := byte(0)
		if i+1 < len(line) {
			next = line[i+1]
		}
		switch {
		case c == '/' && next == '/':
			clear(i, skipLineComment(line, i+2))
			return !dirty
		case c == '/' && next == '*':
			clear(i, i+2)
			i, st.block = i+2, true
		case c == '"' && bl.triple && strings.HasPrefix(line[i:], `"""`):
			i, st.str = i+3, 't'
		case c == '"' && bl.rawStr && i > 0 && line[i-1] == 'R':
			term, body, ok := rawStrAt(line, i)
			if !ok {
				j := skipQuoted(line, i+1, c)
				clear(i+1, j)
				i = j + 1
				break
			}
			end, closed := skipRawTerm(line, body, term)
			if !closed {
				clear(i+1, len(line))
				st.str, st.term = 'r', term
				return !dirty
			}
			clear(i+1, end+len(term)-1)
			i = end + len(term)
		case c == '@' && bl.verbatim && next == '"':
			i, st.str = i+2, 'v'
		case c == '@' && bl.verbatim && next == '$' && i+2 < len(line) && line[i+2] == '"':
			i, st.str = i+3, 'v'
		case c == '\'' && isDigitSepQuote(line, i):
			i++ // C++14 的数字分隔（1'000'000）
		case c == '"' || c == '\'':
			j := skipQuoted(line, i+1, c)
			clear(i+1, j)
			i = j + 1
		default:
			i++
		}
	}
	return !dirty
}
