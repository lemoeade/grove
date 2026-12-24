package langclient

import (
	"context"
	"strings"
	"time"
	"unicode"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/fuzzy"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
)

// 这个文件是改名（lsprename.go）和代码操作（lspaction.go）开在光标旁边的那一样：先等服务器（久了转圈），再是改名框，
// 或者代码操作的菜单。一个工作区只开一样，开新的就收了旧的，还没回的请求一起作废。界面（ui/edbox.go）画它、接键；
// 键盘走了、换了标签、按 Esc 就收掉（CloseEditBox、EditBoxTick）。

// EditBox 是光标旁边开着的那一样：Rename、Actions 都空着是还在等服务器。
type EditBox struct {
	Rename  *RenameAsk
	Actions *ActionAsk
	At      int // 对着缓冲区第几个字节：名字的开头，或者光标

	wait string // 在等什么
	slow bool   // 等了一会儿了：该转圈了
	d    *docs.Doc
	at   docs.Stamp // 开的时候的文字
	sel  text.Selection
	here bool // d 当过当前标签了
}

// Waiting 是还在等服务器时转圈旁边写什么；刚开始等、不用等的时候为空。
func (b *EditBox) Waiting() string {
	if b == nil || !b.slow || b.Rename != nil || b.Actions != nil {
		return ""
	}
	return b.wait
}

// editBoxSlow 是等多久才转圈：服务器多半马上就回，一闪而过的不画。
var editBoxSlow = 200 * time.Millisecond

// EditBoxOf 是 d 上开着的那一样，没有为 nil。
func (lm Mod) EditBoxOf(d *docs.Doc) *EditBox {
	if b := lm.st().edit.box; b != nil && b.d == d {
		return b
	}
	return nil
}

// waitBox 开始等服务器，对着 d 里的 at；what 是在等什么。
func (lm Mod) waitBox(d *docs.Doc, at int, what string) *EditBox {
	e, pop := &lm.st().edit, PopupsOf(d)
	pop.CloseCompl() // 开在同一个地方
	pop.CloseTip()
	lm.CancelCompletion(d)
	lm.CloseSignature(d)
	b := &EditBox{At: at, wait: what, d: d, at: d.Stamp(), sel: d.Selection()}
	e.box = b
	core.GoLatest(&e.slow, lm.h.Scope(), func(ctx context.Context) (struct{}, error) {
		select {
		case <-time.After(editBoxSlow):
		case <-ctx.Done():
		}
		return struct{}{}, nil
	}, func(struct{}, error) { b.slow = true })
	return b
}

// CloseEditBox 收掉光标旁边开着的那一样，不等还没回的服务器了。
func (lm Mod) CloseEditBox() {
	e := &lm.st().edit
	if e.box == nil {
		return
	}
	e.box = nil
	e.seq.Cancel()
	e.slow.Cancel()
}

// EditBoxTick 每一帧调，d 是当前标签：换了标签、动了光标就收掉。等着的时候改了字也不等了；菜单、改名框开着时
// 别处改了文字的，等回车那一下说。
func (lm Mod) EditBoxTick(d *docs.Doc) {
	b := lm.st().edit.box
	if b == nil {
		return
	}
	same, left := b.at.Same(), b.here && b.d != d // 从没有键盘的那一栏里开的，先等那一栏拿到键盘
	b.here = b.here || b.d == d
	if left || !lm.h.HasTab(b.d) || same && b.d.Selection() != b.sel || !same && b.Rename == nil && b.Actions == nil {
		lm.CloseEditBox()
	}
}

// RenameAsk 是一次改名：哪个标签、哪一版、光标、旧名字，和框里的字。
type RenameAsk struct {
	at   docs.Stamp // 哪个标签、问的时候的文字
	off  int
	old  string
	srv  string // 语言服务器的名字
	text string // 框里的字
	busy bool   // 发出去了，在等服务器给要改的地方
	sent string // 上次发出去的名字
	err  string // 服务器为什么没给
}

// Input 是框里的字，界面绑着它。
func (r *RenameAsk) Input() *string { return &r.text }

// Old 是原来的名字。
func (r *RenameAsk) Old() string { return r.old }

// Busy 是发出去了，在等服务器：框里的字先不能改。
func (r *RenameAsk) Busy() bool { return r.busy }

// Note 是框下面的那行小字；bad 是这个名字不行（现在就看得出来的，或者服务器不肯的）。
func (r *RenameAsk) Note() (note string, bad bool) {
	if r.busy {
		return i18n.Tf("正在等 %s 给出要改的地方…", r.srv), false
	}
	if r.err != "" && r.text == r.sent {
		return r.err, true
	}
	if why := r.why(); why != "" {
		return why, true
	}
	return i18n.T("回车改名。改到别的文件时先看预览"), false
}

// why 是框里的字为什么当不了名字，不用问服务器就知道的那几种；能用时为空。别的（保留字、和谁重名）各种语言不一样，问服务器。
func (r *RenameAsk) why() string {
	name := strings.TrimSpace(r.text)
	switch {
	case name == "":
		return i18n.T("名字是空的")
	case strings.ContainsFunc(name, unicode.IsSpace):
		return i18n.T("名字里不能有空格")
	case startsWithDigit(name) && !startsWithDigit(r.old):
		return i18n.T("名字不能用数字开头")
	}
	return ""
}

func startsWithDigit(s string) bool { return s != "" && s[0] >= '0' && s[0] <= '9' }

// ActionAsk 是一次代码操作：服务器给的那几项，和菜单里筛的字、选中的。
type ActionAsk struct {
	from docs.Stamp // 哪个标签、问的时候的文字
	many bool       // 列表里有不止一个服务器的操作：每项后面写服务器名
	list []lspAction
	busy bool // 正在 resolve 第 at 项：菜单开着、那一行转圈，回车先不接
	at   int

	text, compose string // 筛的字，和输入法还拼着的
	sel           int    // 选中 list 里第几项；没有能选的是 -1
	rows          []ActionRow
}

// ActionRow 是菜单里的一行：组名，或者一项操作。
type ActionRow struct {
	Pick  int    // 是第几项操作；组名是负的（-1 减组号）
	Text  string // 组名，或者操作的标题
	Hits  []int  // 筛中的字在 Text 里的字节下标
	Note  string // 右边的灰字：推荐、不能用的原因、是哪个服务器的
	Off   bool   // 不能用
	First bool   // 第一行：上面不隔线
}

// Head 是这一行是组名，选不了。
func (r ActionRow) Head() bool { return r.Pick < 0 }

// Rows 是菜单现在的行；筛的字没变就还是那一片。一项都没筛中是空的。
func (k *ActionAsk) Rows() []ActionRow { return k.rows }

// Sel 是选中的那项（ActionRow.Pick），没有能选的是 -1。
func (k *ActionAsk) Sel() int { return k.sel }

// Filter 是筛的字，输入法还拼着的接在后面。
func (k *ActionAsk) Filter() string { return k.text + k.compose }

// Resolving 是第几项正在向服务器要改动（那一行转圈），没有是 -1。
func (k *ActionAsk) Resolving() int {
	if !k.busy {
		return -1
	}
	return k.at
}

// Type 接着筛的字打 s。
func (k *ActionAsk) Type(s string) { k.setFilter(k.text + s) }

// Compose 是输入法在拼 s（空的是不拼了）。
func (k *ActionAsk) Compose(s string) { k.compose = s }

// Erase 删掉筛的字的最后一个；没有字时什么都不做。
func (k *ActionAsk) Erase() {
	if r := []rune(k.text); len(r) > 0 {
		k.setFilter(string(r[:len(r)-1]))
	}
}

func (k *ActionAsk) setFilter(text string) {
	if k.busy {
		return
	}
	k.text, k.compose = text, ""
	k.fill()
}

// fill 按筛的字重算行，选中第一项推荐的，没有就第一项能用的。
func (k *ActionAsk) fill() {
	pat := fuzzy.New(strings.TrimSpace(k.text))
	k.rows, k.sel = nil, -1
	group, liked := -1, false
	for i, it := range k.list {
		var hits []int
		if !pat.Empty() {
			_, h, ok := pat.Match(it.a.Title, 0)
			if !ok {
				continue
			}
			hits = h
		}
		if it.group != group {
			group = it.group
			k.rows = append(k.rows, ActionRow{Pick: -1 - group, Text: actionGroupName(group), First: len(k.rows) == 0})
		}
		good := it.a.Preferred && it.off == ""
		k.rows = append(k.rows, ActionRow{Pick: i, Text: it.a.Title, Hits: hits, Note: k.note(it, good), Off: it.off != ""})
		if it.off == "" && (k.sel < 0 || good && !liked) {
			k.sel, liked = i, good
		}
	}
}

// note 是 it 那一行右边的灰字。
func (k *ActionAsk) note(it lspAction, good bool) string {
	var s []string
	switch {
	case it.off != "":
		s = append(s, it.off)
	case good:
		s = append(s, i18n.T("推荐"))
	}
	if k.many && it.srv != nil {
		s = append(s, it.srv.Name())
	}
	return strings.Join(s, " · ")
}

// Step 让选中往下（by 是 1）、往上（-1）走一项能用的，到头绕回去。
func (k *ActionAsk) Step(by int) {
	if ps := k.picks(); len(ps) > 0 && !k.busy {
		k.sel = ps[((k.index(ps)+by)%len(ps)+len(ps))%len(ps)]
	}
}

// Page 让选中走 by 项，到头停住。
func (k *ActionAsk) Page(by int) {
	if ps := k.picks(); len(ps) > 0 && !k.busy {
		k.sel = ps[max(0, min(k.index(ps)+by, len(ps)-1))]
	}
}

// Pick 选中第 i 项；组名、不能用的不选。
func (k *ActionAsk) Pick(i int) {
	if i >= 0 && i < len(k.list) && k.list[i].off == "" && !k.busy {
		k.sel = i
	}
}

// picks 是筛出来的里面能用的那几项。
func (k *ActionAsk) picks() []int {
	var ps []int
	for _, r := range k.rows {
		if !r.Head() && !r.Off {
			ps = append(ps, r.Pick)
		}
	}
	return ps
}

func (k *ActionAsk) index(ps []int) int {
	for i, p := range ps {
		if p == k.sel {
			return i
		}
	}
	return 0
}
