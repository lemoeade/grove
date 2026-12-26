package app

import (
	"bytes"
	"context"
	"strconv"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/editorconfig"
)

// 项目的 .editorconfig 管着的几样：缩进（状态栏里给这个文件选过的优先，它优先于设置）、存盘时去行尾空白、补末尾换行、换行。
// 规则和文件一起在后台读好（docLoad.file），仓库重读时再对一遍（改了 .editorconfig、文件改了名），放在标签的附件里；
// 打开、改配置都不动文件的内容，换行也等到用户自己存这个文件时才换。

func rulesExtKey() docs.ExtKey[editorconfig.Rules] {
	return docs.ExtKey[editorconfig.Rules]{Name: "app.editorconfig", Path: true}
}

// rulesOf 是 d 的文件在 .editorconfig 里的规则；Diff 里改着的是右边那个文件的。
func rulesOf(d *docs.Doc) editorconfig.Rules {
	if d.EditDoc != nil {
		d = d.EditDoc
	}
	if r := docs.ExtIf(d, rulesExtKey()); r != nil && d.IsFile() {
		return *r
	}
	return editorconfig.Rules{}
}

func setRules(d *docs.Doc, r editorconfig.Rules) {
	if r != rulesOf(d) {
		*docs.Ext(d, rulesExtKey()) = r
	}
}

// syncRules 在后台重读开着的文件的规则。几十个标签也只是读几个小文件，不去分辨这次变的是不是 .editorconfig。
func (em EdMod) syncRules() {
	var ds []*docs.Doc
	var paths []string
	for _, d := range em.LiveDocs() {
		if d.IsFile() && !d.Loading {
			ds, paths = append(ds, d), append(paths, d.Abs)
		}
	}
	if len(ds) == 0 {
		return
	}
	core.GoLatest(&em.st().rules, wsScope(em.a), func(context.Context) ([]editorconfig.Rules, error) {
		var r editorconfig.Reader
		out := make([]editorconfig.Rules, len(paths))
		for i, p := range paths {
			out[i] = r.For(p)
		}
		return out, nil
	}, func(rs []editorconfig.Rules, _ error) {
		for i, d := range ds {
			if d.Abs == paths[i] {
				setRules(d, rs[i])
			}
		}
	})
}

// TidyDoc 整理要保存的 d：去掉行尾空白、补上末尾换行（.editorconfig 里写了的按它，没写的按设置），光标所在的行不动；
// 换行和 .editorconfig 写的不一样就换过来。返回动了几行（换换行不算）。
func (em EdMod) TidyDoc(d *docs.Doc) int {
	s, r := &em.a.W.Shared.Settings, rulesOf(d)
	if r.EOL != "" && d.Editable() && otherEOL(d, r.EOL) {
		em.SetDocEOL(d, r.EOL)
	}
	t := docs.Tidy{Trim: r.Trim.Or(s.TrimTrailing), Newline: r.Newline.Or(s.FinalNewline)}
	if !t.Trim && !t.Newline {
		return 0
	}
	t.Keep = d.CursorLines()
	return d.Tidy(t)
}

// otherEOL 是 d 里有没有哪一行的换行不是 eol。
func otherEOL(d *docs.Doc, eol string) bool {
	w := eolScan{want: eol}
	_, _ = d.Buf.Snapshot().WriteTo(&w)
	return w.other
}

// eolScan 数写进来的字里有没有不是 want 的换行；一处 \r\n 可能分在两次里写进来。
type eolScan struct {
	want      string
	cr, other bool // cr：上一次写的最后一个字节是 \r
}

func (w *eolScan) Write(p []byte) (int, error) {
	for q := p; !w.other; {
		i := bytes.IndexByte(q, '\n')
		if i < 0 {
			break
		}
		cr := i > 0 && q[i-1] == '\r' || i == 0 && w.cr
		w.other = cr != (w.want == "\r\n")
		w.cr, q = false, q[i+1:]
	}
	if len(p) > 0 {
		w.cr = p[len(p)-1] == '\r'
	}
	return len(p), nil
}

// ruleIndent 是 .editorconfig 给 d 定的缩进，写法同设置里的；没定的 ok 为 false。只写了一半（只有几格，或者只有用什么）的，
// 另一半看文件里用的。
func (md MDMod) ruleIndent(d *docs.Doc) (indent string, ok bool) {
	r := rulesOf(d)
	if r.Style == "" && r.Size == 0 {
		return "", false
	}
	size, tabs := r.Size, r.Style == "tab"
	if r.Style == "" || size == 0 && !tabs {
		n, t := md.usedIndent(d)
		if size == 0 {
			size = n
		}
		if r.Style == "" {
			tabs = t
		}
	}
	if tabs {
		return "tab", true
	}
	return strconv.Itoa(size), true
}
