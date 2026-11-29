// Package highlight 是 Grove 认的语言：mygo 的那些加上 Vue，Python 换成 Grove 改过分词的那份。
package highlight

import (
	"path"
	"strings"

	"github.com/lemoeade/grove/internal/text"
)

// Grove 认的语言是 mygo 的那些再加上自己的（Vue），Python 换成 Grove 改过分词的那份。要按文件名、名字找语言或者
// 列出所有语言的地方都走这里，不直接调 text.LanguageFor / LanguageNamed / Languages，不然 .vue 又成了 HTML、
// Python 又满屏红色的冒号。

// LanguageFor 是 filename 的语言：.vue 是 Vue，别的照 mygo 的 text.LanguageFor；不认识的为 nil。
func LanguageFor(filename string) *text.Language {
	if strings.EqualFold(path.Ext(filename), ".vue") {
		return Vue()
	}
	return own(text.LanguageFor(filename))
}

// own 是 mygo 的语言 l 在 Grove 里用的那份：Python 换成 Python()，别的原样。
func own(l *text.Language) *text.Language {
	if l != nil && l.Name == "Python" {
		if p := Python(); p != nil {
			return p
		}
	}
	return l
}

// LanguageNamed 是叫 name 的语言（不分大小写，扩展名和别名也行，和 text.LanguageNamed 一样）；不认识的为 nil。
func LanguageNamed(name string) *text.Language {
	if strings.EqualFold(strings.TrimSpace(name), "vue") {
		return Vue()
	}
	return own(text.LanguageNamed(name))
}

// Languages 是所有认识的语言：mygo 的（Python 换成 Grove 的），后面是 Vue。
func Languages() []*text.Language {
	var out []*text.Language
	for _, l := range text.Languages() {
		out = append(out, own(l))
	}
	return append(out, Vue())
}
