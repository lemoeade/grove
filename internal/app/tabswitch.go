package app

import (
	"slices"

	"github.com/lemoeade/grove/internal/docs"
)

// 这个文件是在当前编辑器组的标签之间切：⇧⌘[ / ⇧⌘]、⌥⌘← / ⌥⌘→ 按标签条的顺序走（到头绕回），
// ⌃Tab / ⌃⇧Tab 按最近使用的顺序挑：按住 ⌃ 时列出来，松开切过去。键盘在终端里时 ⇧⌘[ / ⇧⌘] 归终端标签、⌥⌘← / ⌥⌘→ 在拆开的格子之间走（注册表里终端的排在前面）。

// maxTabMRU 是最近使用的标签记几个。
const maxTabMRU = 100

// noteTabUse 把切到的标签记到最近使用的最前面（visit 里调）。
func (em EdMod) noteTabUse(k docs.Key) {
	if len(em.st().mru) > 0 && em.st().mru[0] == k {
		return
	}
	em.st().mru = slices.Insert(slices.DeleteFunc(em.st().mru, func(o docs.Key) bool { return o == k }), 0, k)
	if len(em.st().mru) > maxTabMRU {
		em.st().mru = em.st().mru[:maxTabMRU]
	}
}

// StepTab 切到当前组的下一个（d = 1）/ 上一个（d = -1）标签，到头了绕回来。
func (em EdMod) StepTab(d int) {
	n := len(em.st().Docs)
	if n < 2 {
		return
	}
	em.SelectDoc(((max(em.st().Sel, 0)+d)%n + n) % n)
}

// TabsByUse 是当前组的标签下标按最近使用排的顺序：当前标签在最前，记过的按记的先后，没记过的按标签条的顺序排在后面。
func (em EdMod) TabsByUse() []int {
	out := make([]int, 0, len(em.st().Docs))
	if em.st().Sel >= 0 && em.st().Sel < len(em.st().Docs) {
		out = append(out, em.st().Sel)
	}
	for _, k := range em.st().mru {
		if i := slices.IndexFunc(em.st().Docs, func(d *docs.Doc) bool { return d.Key() == k }); i >= 0 && !slices.Contains(out, i) {
			out = append(out, i)
		}
	}
	for i := range em.st().Docs {
		if !slices.Contains(out, i) {
			out = append(out, i)
		}
	}
	return out
}

// tabPick 是按住 ⌃ 挑标签的列表：tabs 是打开时按最近使用排的（TabsByUse），at 是挑到第几个。挑的时候不切标签，
// 松开 ⌃ 才切过去（TakeTabPick），所以经过的标签不算用过、不读盘，也不留在 ‹ › 里。
// 记的是标签本身，不是键：键会跟着文件改名变。
type tabPick struct {
	grp  *Group    // 列的是这个组的标签
	from *docs.Doc // 打开列表时的当前标签
	tabs []*docs.Doc
	at   int
}

// syncTabPick 让列表跟上标签（每拍一次，按键和松开时也先跟上）：关掉了的（文件删了）不列；按着 ⌃ 时换了组、
// 别的办法切走了（⌃-、点了别处）或只剩一个，就不挑了，松开也不切。
func (em EdMod) syncTabPick() {
	st := em.st()
	p := st.pick
	if p == nil {
		return
	}
	shut := func(d *docs.Doc) bool { return em.docIndex(d) < 0 }
	if slices.ContainsFunc(p.tabs, shut) {
		var left []*docs.Doc // 新的一份：界面还拿着旧的那份比
		at := 0
		for i, d := range p.tabs {
			if shut(d) {
				continue
			}
			if i < p.at {
				at++
			}
			left = append(left, d)
		}
		p.tabs, p.at = left, min(at, max(len(left)-1, 0))
	}
	if p.grp != em.FocusedGroup() || len(p.tabs) < 2 || em.CurrentDoc() != p.from && !shut(p.from) {
		st.pick = nil
	}
}

// StepTabByUse 按最近使用挑标签：d = 1 往回一个（按一下松开就是上一个用过的），d = -1 倒着走（先到最久没用的）。
// 按键的修饰键松开时界面调 TakeTabPick（ui/tabpick.go）；从菜单、⌘P 跑的没按着修饰键，界面当场就调。
func (em EdMod) StepTabByUse(d int) {
	em.syncTabPick()
	st := em.st()
	if st.pick == nil {
		order := em.TabsByUse()
		if len(order) < 2 {
			return
		}
		st.pick = &tabPick{grp: em.FocusedGroup(), from: em.CurrentDoc()}
		for _, i := range order {
			st.pick.tabs = append(st.pick.tabs, st.Docs[i])
		}
	}
	n := len(st.pick.tabs)
	st.pick.at = ((st.pick.at+d)%n + n) % n
}

// PickingTab 是正按着 ⌃ 挑标签。
func (em EdMod) PickingTab() bool { return em.st().pick != nil }

// TabPick 是挑标签的列表和挑到第几个。没在挑时是空的。
func (em EdMod) TabPick() (tabs []*docs.Doc, at int) {
	if p := em.st().pick; p != nil {
		return p.tabs, p.at
	}
	return nil, 0
}

// TakeTabPick 切到挑中的那个标签，收起列表。
func (em EdMod) TakeTabPick() {
	em.syncTabPick()
	if p := em.st().pick; p != nil {
		em.TakeTabRow(p.tabs[p.at])
	}
}

// TakeTabRow 切到列表里的标签 d（点了它），收起列表。
func (em EdMod) TakeTabRow(d *docs.Doc) {
	em.st().pick = nil
	em.SelectDoc(em.docIndex(d))
}

// DropTabPick 收起列表，不切（Esc、点了别处）。
func (em EdMod) DropTabPick() { em.st().pick = nil }

// hasTabs 是当前组不止一个标签（切得动）。
func hasTabs(a *App) bool { return len(a.Ws.Editor.Docs) > 1 }
