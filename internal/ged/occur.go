package ged

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// 涂别处一样的字（VS Code 的 selection highlight / occurrencesHighlight）：选中了一行之内的字时涂各行里和它一样的
// 别处（分大小写；选中的正好是一个词时只算整词，选 i 不涂 if 里的 i）；单栏编辑器里没选字、光标在一个词上停稳了时涂这个词的
// 别处（整词）。查找条开着找着字、正在填代码片段时不涂：底色只留给找到的那几处。

// occurs 是这一帧要涂的字和光标下的词停了多久。
type occurs struct {
	d     *Diff
	text  string  // 这一帧选中的字（或停稳了的光标下的词，见 pick）
	word  bool    // text 是光标下的词（见 tick），不是选中的字
	whole bool    // 只算整词：光标下的词，选中的正好是一个词
	rest  occRest // 光标停在哪个词上、停了多久（tick）
}

// occurMax 是选中的字多长以内才涂别处一样的（再长就不像是在看“这个词还在哪用了”）。
const occurMax = 200

// OccurRest 是光标在一个词上停稳多久后涂这个词的别处（像 VS Code 的 occurrencesHighlight）：打字时不涂。
const OccurRest = 250 * time.Millisecond

// occRest 是光标下的词停了多久（tick）。
type occRest struct {
	ver  uint64    // 量的时候缓冲区的版本：一改字就重新计时
	word string    // 光标下的词，空为不在词上
	line int       // 词在新的一边第几行
	from int       // 词在那行的第几个字节（这一处自己不涂）
	at   time.Time // 停到这个词上的时候
	on   bool      // 停够了 OccurRest，在涂
}

// tick 跟上光标下的词（now 是现在；返回还差多久停够，不用等返回 0）：单栏编辑器、一个光标、没选字时，光标在一个标识符上（或刚好在它末尾）停够 OccurRest
// 就涂它的别处（整词、分大小写）；改了字或换了个词先不涂、重新计时，同一个词的另一处接着涂。
// cur 是光标那一行（clean 过的；不是单栏编辑器、光标不在行上时为空）。
func (oc *occurs) tick(now time.Time, s *Style, cur string) time.Duration {
	d := oc.d
	o := &oc.rest
	word, line, from := "", -1, 0
	var ver uint64
	if cur != "" && d.buf != nil && !s.NoWordOccur && len(d.extra) == 0 && d.sel.side == 1 && d.sel.empty() {
		ver = d.buf.Version()
		src := cur
		if a, b := identAt(src, d.sel.b.off); b > a {
			word, line, from = src[a:b], d.sel.b.line, a
		}
	}
	if ver != o.ver || word != o.word {
		o.on, o.at = false, now
	}
	o.ver, o.word, o.line, o.from = ver, word, line, from
	if word == "" || o.on {
		return 0
	}
	if wait := OccurRest - now.Sub(o.at); wait > 0 {
		return wait
	}
	o.on = true
	return 0
}

// identAt 是 src 里 off 处（或刚好在它末尾）的标识符 [a, b)：字母、数字、下划线连成的，不以数字开头；不在标识符上 a == b。
func identAt(src string, off int) (a, b int) {
	off = min(max(off, 0), len(src))
	a, b = off, off
	for a > 0 {
		r, n := utf8.DecodeLastRuneInString(src[:a])
		if !identRune(r) {
			break
		}
		a -= n
	}
	for b < len(src) {
		r, n := utf8.DecodeRuneInString(src[b:])
		if !identRune(r) {
			break
		}
		b += n
	}
	if r, _ := utf8.DecodeRuneInString(src[a:]); a == b || unicode.IsDigit(r) {
		return off, off
	}
	return a, b
}

func identRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// pick 是要涂别处一样的字：选中了一行之内的、不全是空白的字（VS Code 的 selection highlight，分大小写）；
// 没选字时是停稳了的光标下的词（tick，word 为真）。whole 是只算整词。
func (oc *occurs) pick() string {
	d := oc.d
	oc.word, oc.whole = false, false
	if d.style.NoOccur || d.Find.Open && d.Find.Text != "" {
		return ""
	}
	if d.sel.empty() {
		if o := oc.rest; o.on && o.word != "" {
			oc.word, oc.whole = true, true
			return o.word
		}
		return ""
	}
	a, b := d.sel.span()
	if a.line != b.line || b.off-a.off > occurMax {
		return ""
	}
	t := d.Selected()
	if strings.TrimSpace(t) == "" {
		return ""
	}
	if side := d.lines[d.sel.side]; a.line < len(side) {
		src := clean(side[a.line])
		from, to := identAt(src, a.off)
		oc.whole = from == a.off && to == b.off && to > from
	}
	return t
}

// in 是 side 那边第 line 行里和选中的字（或光标下的词，整词）一样的几处。
func (oc *occurs) in(side, line int) (out []int) {
	d := oc.d
	if oc.text == "" || line < 0 || line >= len(d.lines[side]) {
		return nil
	}
	src := clean(d.lines[side][line])
	a, _ := d.sel.span()
	own := a.off
	if oc.word {
		own = oc.rest.from
	}
	for at := 0; ; {
		k := strings.Index(src[at:], oc.text)
		if k < 0 {
			return out
		}
		o := at + k
		at = o + len(oc.text)
		if oc.whole && !wholeWord(src, o, at) {
			continue
		}
		if side != d.sel.side || line != a.line || o != own {
			out = append(out, o)
		}
	}
}

// wholeWord 是 src[a:b] 前后都不挨着标识符的字。
func wholeWord(src string, a, b int) bool {
	if r, _ := utf8.DecodeLastRuneInString(src[:a]); a > 0 && identRune(r) {
		return false
	}
	if r, _ := utf8.DecodeRuneInString(src[b:]); b < len(src) && identRune(r) {
		return false
	}
	return true
}

// Occurrences 是 side 那边第 line 行里涂了的几处（上一帧算的选中的字）。给测试用。
func (d *Diff) Occurrences(side, line int) []int { return d.occ.in(side, line) }
