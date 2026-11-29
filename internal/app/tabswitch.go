package app

import (
	"slices"

	"github.com/lemoeade/grove/internal/docs"
)

// 这个文件是在当前编辑器组的标签之间切：⇧⌘[ / ⇧⌘]、⌥⌘← / ⌥⌘→ 按标签条的顺序走（到头绕回），
// ⌃Tab / ⌃⇧Tab 按最近使用的顺序走。键盘在终端里时 ⇧⌘[ / ⇧⌘] / ⌥⌘← / ⌥⌘→ 归终端标签（注册表里终端的排在前面）。

// maxTabMRU 是最近使用的标签记几个。
const maxTabMRU = 100

// noteTabUse 把切到的标签记到最近使用的最前面（visit 里调）。
func (em EdMod) noteTabUse(k docs.Key) {
	if len(em.a.Ws.Editor.mru) > 0 && em.a.Ws.Editor.mru[0] == k {
		return
	}
	em.a.Ws.Editor.mru = slices.Insert(slices.DeleteFunc(em.a.Ws.Editor.mru, func(o docs.Key) bool { return o == k }), 0, k)
	if len(em.a.Ws.Editor.mru) > maxTabMRU {
		em.a.Ws.Editor.mru = em.a.Ws.Editor.mru[:maxTabMRU]
	}
}

// StepTab 切到当前组的下一个（d = 1）/ 上一个（d = -1）标签，到头了绕回来。
func (em EdMod) StepTab(d int) {
	n := len(em.a.Ws.Editor.Docs)
	if n < 2 {
		return
	}
	em.SelectDoc(((max(em.a.Ws.Editor.Sel, 0)+d)%n + n) % n)
}

// TabsByUse 是当前组的标签下标按最近使用排的顺序：当前标签在最前，记过的按记的先后，没记过的按标签条的顺序排在后面。
func (em EdMod) TabsByUse() []int {
	out := make([]int, 0, len(em.a.Ws.Editor.Docs))
	if em.a.Ws.Editor.Sel >= 0 && em.a.Ws.Editor.Sel < len(em.a.Ws.Editor.Docs) {
		out = append(out, em.a.Ws.Editor.Sel)
	}
	for _, k := range em.a.Ws.Editor.mru {
		if i := slices.IndexFunc(em.a.Ws.Editor.Docs, func(d *docs.Doc) bool { return d.Key() == k }); i >= 0 && !slices.Contains(out, i) {
			out = append(out, i)
		}
	}
	for i := range em.a.Ws.Editor.Docs {
		if !slices.Contains(out, i) {
			out = append(out, i)
		}
	}
	return out
}

// StepTabByUse 按最近使用切标签：d = 1 切到上一个用过的（连按两次在两个标签之间来回），
// d = -1 切到最久没用的（倒着走）。
func (em EdMod) StepTabByUse(d int) {
	order := em.TabsByUse()
	if len(order) < 2 {
		return
	}
	if d > 0 {
		em.SelectDoc(order[1])
	} else {
		em.SelectDoc(order[len(order)-1])
	}
}

// hasTabs 是当前组不止一个标签（切得动）。
func hasTabs(a *App) bool { return len(a.Ws.Editor.Docs) > 1 }
