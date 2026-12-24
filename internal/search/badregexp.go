package search

import (
	"errors"
	"regexp/syntax"
	"strings"

	"github.com/lemoeade/grove/internal/i18n"
)

// RegexpError 是正则写错了，Why 是错在哪。
type RegexpError struct{ Why string }

func (e *RegexpError) Error() string { return i18n.Tf("正则写错了：%s", e.Why) }

// badRegexp 把编译正则 expr 的错换成一句话。引擎报错时后面跟着它编的那一整条，前面有我们加的 (?m)(?i)，不是用户写的字：
// 只在它指的是其中一小段时带上那一段。
func badRegexp(err error, expr string) error {
	var e *syntax.Error
	if !errors.As(err, &e) { // regexp2 的：error parsing regexp: 原因 in `整条`
		why, _, _ := strings.Cut(strings.TrimPrefix(err.Error(), "error parsing regexp: "), " in `")
		return &RegexpError{why}
	}
	why := regexpWhy(e.Code)
	if at := e.Expr; at != "" && !strings.HasSuffix(at, expr) {
		why += i18n.Colon() + at
	}
	return &RegexpError{why}
}

// regexpWhy 是错误 c 的一句话。
func regexpWhy(c syntax.ErrorCode) string {
	switch c {
	case syntax.ErrMissingParen:
		return i18n.T("少了右括号 )")
	case syntax.ErrUnexpectedParen:
		return i18n.T("多了右括号 )")
	case syntax.ErrMissingBracket:
		return i18n.T("少了右方括号 ]")
	case syntax.ErrInvalidCharClass:
		return i18n.T("方括号里写错了")
	case syntax.ErrInvalidCharRange:
		return i18n.T("方括号里的范围写错了")
	case syntax.ErrInvalidEscape:
		return i18n.T("没有这种转义")
	case syntax.ErrInvalidNamedCapture:
		return i18n.T("括号的名字写错了")
	case syntax.ErrInvalidPerlOp:
		return i18n.T("没有这种写法")
	case syntax.ErrInvalidRepeatOp:
		return i18n.T("重复的符号叠在一起了")
	case syntax.ErrInvalidRepeatSize:
		return i18n.T("重复的次数写错了")
	case syntax.ErrMissingRepeatArgument:
		return i18n.T("前面没有要重复的字")
	case syntax.ErrTrailingBackslash:
		return i18n.T("末尾多了一个反斜杠")
	case syntax.ErrInvalidUTF8:
		return i18n.T("里面有坏字节")
	case syntax.ErrLarge, syntax.ErrNestingDepth:
		return i18n.T("太大了，或者括号套得太深")
	}
	return c.String()
}
