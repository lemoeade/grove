package docs

import (
	"bytes"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
)

// 有些改动不在两边的行里：改了名、换了权限、换了换行符或编码、末尾的换行、忽略掉的空白。读 diff 时把它们记下（unseen），
// Diff 上面那一条写出来（Unseen）；看得出来的改动什么都不写。

// unseen 是一次读 diff 记下的那些。都按磁盘上（git 里）的字节算：在 Diff 里打着字时那一条不来来去去。
type unseen struct {
	from string    // 改名、复制前的路径
	copy bool      // 是复制的
	mode [2]string // 两边的权限（644、755），没变是空的
	eol  [2]string // 两边的换行符（LF、CRLF），一样、有一边没有换行时是空的
	enc  [2]string // 两边的编码，一样是空的
	end  int8      // 末尾的换行：1 是只有新的一边有，-1 是只有旧的一边有
	same bool      // 两边的字节一样
	read bool      // 读过（ApplyDiff）；替换、重构的预览不读，它们的两边是算出来的

	lines struct { // sameLines 的结果，按哪两版算的
		key diffKey
		ok  bool
	}
}

// unseenOf 是 dc 里看不出来的那些；was、now 是两边解码后的。
func unseenOf(ch git.Change, dc git.DiffContent, was, now textenc.Decoded) unseen {
	u := unseen{read: true, same: bytes.Equal(dc.Old, dc.New)}
	if ch.Orig != "" && ch.Orig != ch.Path {
		u.from, u.copy = ch.Orig, ch.Code == 'C'
	}
	if dc.OldMode != dc.NewMode {
		u.mode = [2]string{dc.OldMode, dc.NewMode}
	}
	if len(dc.Old) == 0 || len(dc.New) == 0 || u.same { // 新文件、删掉的文件没有另一边可比
		return u
	}
	if a, b := eolName(was.Text), eolName(now.Text); a != b && a != "" && b != "" {
		u.eol = [2]string{a, b}
	}
	if a, b := was.Enc.Label(), now.Enc.Label(); a != b {
		u.enc = [2]string{a, b}
	}
	switch a, b := endsLine(was.Text), endsLine(now.Text); {
	case a && !b:
		u.end = -1
	case b && !a:
		u.end = 1
	}
	return u
}

// eolName 是 s 多数行用的换行符的名字，一个换行都没有是空的。
func eolName(s string) string {
	if !strings.ContainsAny(s, "\r\n") {
		return ""
	}
	return map[string]string{"\n": "LF", "\r\n": "CRLF", "\r": "CR"}[textenc.LineEnding(s)]
}

// endsLine 是 s 以换行结尾。
func endsLine(s string) bool { return strings.HasSuffix(s, "\n") || strings.HasSuffix(s, "\r") }

// Unseen 是这个 diff 的两边看不出来的改动，写成一句（几样之间用 · 隔开），没有是空的。spaces 是只有行首行尾的空白不同，
// 而它们现在不显示（DiffModel.Trim）：旁边放上“显示空白改动”。
func (d *Doc) Unseen() (say string, spaces bool) {
	u, two := &d.unseen, d.TwoSides()
	var parts []string
	add := func(s string) { parts = append(parts, s) }
	either := func(changed, differ string, v [2]string) {
		switch {
		case v[0] == v[1]:
		case two:
			add(i18n.Tf(differ, v[0], v[1]))
		default:
			add(i18n.Tf(changed, v[0], v[1]))
		}
	}
	switch {
	case u.from != "" && u.copy:
		add(i18n.Tf("从 %s 复制", u.from))
	case u.from != "":
		add(i18n.Tf("从 %s 改名", u.from))
	}
	either("权限从 %s 改成了 %s", "权限不同：左边 %s，右边 %s", u.mode)
	either("换行符从 %s 改成了 %s", "换行符不同：左边 %s，右边 %s", u.eol)
	either("编码从 %s 改成了 %s", "编码不同：左边 %s，右边 %s", u.enc)
	switch {
	case u.end < 0 && two:
		add(i18n.T("只有左边末尾有换行"))
	case u.end > 0 && two:
		add(i18n.T("只有右边末尾有换行"))
	case u.end < 0:
		add(i18n.T("末尾的换行去掉了"))
	case u.end > 0:
		add(i18n.T("末尾加上了换行"))
	}
	if m := d.DiffModel; m != nil && !d.DiffEmpty() && len(m.Hunks()) == 0 && !d.diffTyping() {
		switch {
		case !u.sameLines(m):
			add(i18n.T("只有行首行尾的空白不同，现在没有显示"))
			spaces = true
		case !u.read:
		case u.same && two:
			add(i18n.T("两边的内容一样"))
		case u.same:
			add(i18n.T("内容没有变"))
		default:
			switch { // 字节不一样，多数行的换行符、编码却一样：混着的几行
			case u.eol[0] != "" || u.enc[0] != "":
			case two:
				add(i18n.T("有几行的换行符不同"))
			default:
				add(i18n.T("有几行的换行符变了"))
			}
			if two {
				add(i18n.T("两边的文字一样"))
			} else {
				add(i18n.T("文字没有变"))
			}
		}
	}
	return strings.Join(parts, " · "), spaces
}

// TwoSides 是两边是两样东西，不是一个文件的旧和新：比较两个文件（本地历史除外）、冲突的两边。
func (d *Doc) TwoSides() bool {
	return d.Kind == Compare && d.Snapshot == 0 || d.Change.Kind == git.Conflict && d.Change.Code == 'S'
}

// DiffEmpty 是 Diff 的两边都是空的：新加、删掉的空文件，只改了名或权限的空文件。正在 Diff 里改着的不算（刚删光），
// 比较两个文件的也不算（右边能接着打字）。
func (d *Doc) DiffEmpty() bool {
	m := d.DiffModel
	return d.Kind == Diff && m != nil && m.Old.Len() == 0 && m.New.Len() == 0 && !d.diffTyping()
}

// diffTyping 是在 Diff 里（或那个文件的标签上）改了还没保存：新的一边和磁盘上的不一样。
func (d *Doc) diffTyping() bool { return d.EditDoc != nil && d.EditDoc.Modified() }

// sameLines 是两边一行行都一样（不看换行符），按两边的版本缓存。
func (u *unseen) sameLines(m *DiffModel) bool {
	k := diffKey{old: m.Old, new: m.New, oldVer: m.Old.Version(), newVer: m.New.Version()}
	if u.lines.key != k {
		u.lines.key, u.lines.ok = k, slices.Equal(text.Lines(m.Old), text.Lines(m.New))
	}
	return u.lines.ok
}
