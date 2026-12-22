package highlight

import (
	"strings"
	"sync"

	"github.com/lemoeade/grove/internal/text"
)

// Python 的高亮在 mygo 分出来的词上改几处，免得满屏红蓝紫：
//   - 单独的 : = -> 是标点不是运算符（mygo 把它们和 + == 一样算运算符，GitHub 配色里运算符和关键字一样红，
//     注解 db: Session、默认值、关键字参数、行尾的 ): else: 全是红的）；
//   - 点后面的名字（属性链、导入路径 sqlalchemy.orm）是普通变量，不是蓝色的属性；
//   - self、cls 是斜体（mygo 算成函数，和函数调用一样紫）。
//
// docstring 是字符串，和 VS Code 的 Python 语法一样。
type pyLexer struct{ base text.Tokenizer }

func (p *pyLexer) Tokenize(line string, state uint64, tokens []text.Token) ([]text.Token, uint64) {
	start := len(tokens)
	tokens, state = p.base.Tokenize(line, state, tokens)
	prev := 0
	for i := range tokens[start:] {
		tk := &tokens[start+i]
		w := strings.TrimSpace(line[prev:tk.End])
		prev = tk.End
		switch {
		case tk.Kind == text.TokenOperator && (w == ":" || w == "=" || w == "->"):
			tk.Kind = text.TokenPunctuation
		case tk.Kind == text.TokenProperty:
			tk.Kind = text.TokenVariable
		case tk.Kind == text.TokenFunction && (w == "self" || w == "cls"):
			tk.Kind = text.TokenEmphasis
		}
	}
	return mergeKinds(tokens, start), state
}

// mergeKinds 把 tokens[start:] 里挨着的同类词接成一个（改了类以后 ) 和 : 都是标点了）。
func mergeKinds(tokens []text.Token, start int) []text.Token {
	out := tokens[:start]
	for _, tk := range tokens[start:] {
		if n := len(out); n > start && out[n-1].Kind == tk.Kind {
			out[n-1].End = tk.End
			continue
		}
		out = append(out, tk)
	}
	return out
}

// python 是 Grove 的 Python：除了分词器都照 mygo 的。
var python = sync.OnceValue(func() *text.Language {
	base := text.LanguageNamed("Python")
	if base == nil || base.Tokenizer == nil {
		return base
	}
	l := *base
	l.Tokenizer = &pyLexer{base: base.Tokenizer}
	return &l
})

// Python 是 Grove 的 Python 这种语言（同一个指针）；mygo 没有 Python 时为 nil。
func Python() *text.Language { return python() }
