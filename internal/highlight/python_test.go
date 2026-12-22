package highlight

import (
	"testing"

	"github.com/lemoeade/grove/internal/text"
)

const pySample = `"""模块说明。"""
from sqlalchemy.orm import Session


@router.get("/notes", response_model=List[Note])
def list_notes(db: Session = Depends(get_db), skip: int = 0) -> List[Note]:
    """第一行

    还在说明里
    """
    q = db.query(models.Note).filter(models.Note.owner_id == user.id)
    if not user.is_admin:
        q = q.filter(x := 1)
    return q.all()


class S:
    def __init__(self, n: int = 2) -> None:
        self.n = n + 1
        s = """不是 docstring"""
        t = f(
            """括号里的不是 docstring"""
        )
`

func TestPythonTokens(t *testing.T) {
	py := LanguageFor("a.py")
	if py == nil || py != Python() || py.Name != "Python" {
		t.Fatalf("LanguageFor(a.py) = %v", py)
	}
	lines, toks := vueLines(t, py.Tokenizer, pySample)
	for _, c := range []struct {
		line int
		word string
		nth  int
		want text.TokenKind
	}{
		{0, `"""`, 0, text.TokenString}, // 模块的 docstring
		{1, "from", 0, text.TokenKeyword},
		{1, "orm", 0, text.TokenVariable}, // 导入路径不是属性
		{1, "Session", 0, text.TokenType},
		{4, "@router", 0, text.TokenMeta},
		{4, "=", 0, text.TokenPunctuation}, // 关键字参数
		{5, ":", 0, text.TokenPunctuation}, // 注解
		{5, "=", 0, text.TokenPunctuation}, // 默认值
		{5, "->", 0, text.TokenPunctuation},
		{5, ":", 2, text.TokenPunctuation}, // 行尾的 ]:
		{5, "Depends", 0, text.TokenFunction},
		{5, "0", 0, text.TokenNumber},
		{6, "第一行", 0, text.TokenString},
		{7, "", 0, text.TokenText},
		{8, "还在", 0, text.TokenString}, // 跨行的 docstring
		{9, `"""`, 0, text.TokenString},
		{10, "query", 0, text.TokenFunction},
		{10, "owner_id", 0, text.TokenVariable},
		{10, "==", 0, text.TokenOperator}, // 真的运算符还是运算符
		{11, "not", 0, text.TokenKeyword},
		{11, "is_admin", 0, text.TokenVariable},
		{11, ":", 0, text.TokenPunctuation},
		{12, ":=", 0, text.TokenOperator},
		{17, "self", 0, text.TokenEmphasis},
		{17, "None", 0, text.TokenConstant},
		{18, "self", 0, text.TokenEmphasis},
		{18, "+", 0, text.TokenOperator},
		{19, `"""不是`, 0, text.TokenString}, // 赋值的三引号字符串
		{21, `"""括号`, 0, text.TokenString},
		{22, ")", 0, text.TokenPunctuation},
	} {
		if c.word == "" {
			continue
		}
		if got := kindOf(t, lines, toks, c.line, c.word, c.nth); got != c.want {
			t.Errorf("第 %d 行 %q：%v，应为 %v（%q）", c.line+1, c.word, got, c.want, lines[c.line])
		}
	}
	// 改过类以后挨着的同类词接成了一个
	for i, row := range toks {
		for j := 1; j < len(row); j++ {
			if row[j].Kind == row[j-1].Kind {
				t.Errorf("第 %d 行有挨着的同类词：%v", i+1, row)
				break
			}
		}
	}
}

// 只改词的类：状态和 mygo 的一样。
func TestPythonStateLikeMygo(t *testing.T) {
	base := text.LanguageNamed("Python").Tokenizer
	var a, b uint64
	for _, l := range splitLines(pySample) {
		_, a = Python().Tokenizer.Tokenize(l, a, nil)
		_, b = base.Tokenize(l, b, nil)
		if a != b {
			t.Fatalf("%q 之后状态 %x，mygo 是 %x", l, a, b)
		}
	}
}

func TestPythonLanguage(t *testing.T) {
	py := Python()
	base := text.LanguageNamed("Python")
	if py == base || py.Tokenizer == base.Tokenizer || py.TabSize != base.TabSize || py.LineComment != base.LineComment || py.IncreaseIndent != base.IncreaseIndent {
		t.Error("Grove 的 Python 应只换了分词器")
	}
	for _, name := range []string{"x.pyi", "SConstruct"} {
		if LanguageFor(name) != py {
			t.Errorf("LanguageFor(%q) 不是 Grove 的 Python", name)
		}
	}
	if LanguageNamed("python") != py || LanguageNamed("py") != py {
		t.Error("LanguageNamed 认不出 Grove 的 Python")
	}
	n := 0
	for _, l := range Languages() {
		if l.Name == "Python" {
			n++
			if l != py {
				t.Error("Languages 里是 mygo 的 Python")
			}
		}
	}
	if n != 1 {
		t.Errorf("Languages 里 Python 有 %d 个", n)
	}
}

func splitLines(s string) []string {
	var out []string
	for len(s) > 0 {
		i := 0
		for i < len(s) && s[i] != '\n' {
			i++
		}
		out = append(out, s[:i])
		if i < len(s) {
			i++
		}
		s = s[i:]
	}
	return out
}
