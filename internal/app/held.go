package app

import (
	"os"
	"slices"

	"github.com/lemoeade/grove/internal/docs"
)

// Diff 里直接编辑时，改的是工作区里那个文件的缓冲区。文件开着标签就用它的（两处看到的是同一份）；没开着，Diff 标签
// 自己拿着一份不在任何组里的文件（docs.Doc.EditDoc），和 VS Code 一样不另开标签。它照样要自动保存、跟着磁盘重读、
// 退出前问存不存，所以按文件做事的地方走 LiveDocs，按标签做事的（切换、会话、关闭全部）还是 AllDocs。
//
//   - 打开这个文件（文件树、⌘P、跳转）：把拿着的那份放进标签（openHeld），没存的字、撤销都在。
//   - 关掉文件标签而 Diff 还开着：那份留在 Diff 手里，不问；反过来也一样。最后一个放手的才问存不存（losesEdits）。

// LiveDocs 是所有组的标签，加上 Diff 标签手里没开成标签的文件。
func (em EdMod) LiveDocs() []*docs.Doc {
	all := em.AllDocs()
	var held []*docs.Doc
	for _, d := range all {
		if f := d.EditDoc; f != nil && !slices.Contains(all, f) && !slices.Contains(held, f) {
			held = append(held, f)
		}
	}
	if held == nil {
		return all
	}
	return slices.Concat(all, held)
}

// docsOn 是这个窗口里开着的、磁盘上就是 real 的文件（Diff 手里的也算）。按文件认，不比路径：标签开的可能是指向它的符号链接，
// 路径的大小写也可能和磁盘上的不同（不分大小写的文件系统上还是它）。
func (em EdMod) docsOn(real string) (out []*docs.Doc) {
	at, err := os.Stat(real)
	if err != nil {
		return nil
	}
	for _, d := range em.LiveDocs() {
		if !d.IsFile() || d.Buf == nil {
			continue
		}
		if fi, err := os.Stat(d.Abs); err == nil && os.SameFile(fi, at) {
			out = append(out, d)
		}
	}
	return out
}

// unsavedFiles 是所有窗口里改了还没保存的文件，磁盘上的那份：要直接写盘的先看它（isUnsaved），写了那边保存时就冲突。
// 值可以带到后台去。
func (em EdMod) unsavedFiles() (out []os.FileInfo) {
	for _, o := range em.a.Space().peers() {
		for _, d := range o.Ed().LiveDocs() {
			if !d.IsFile() || d.Buf == nil || !d.Modified() {
				continue
			}
			if fi, err := os.Stat(d.Abs); err == nil {
				out = append(out, fi)
			}
		}
	}
	return out
}

// isUnsaved 是磁盘上的 at 在 unsaved（unsavedFiles）里。
func isUnsaved(unsaved []os.FileInfo, at os.FileInfo) bool {
	return slices.ContainsFunc(unsaved, func(fi os.FileInfo) bool { return os.SameFile(fi, at) })
}

// live 是 d 还开着：是标签，或者在哪个 Diff 手里。
func (em EdMod) live(d *docs.Doc) bool { return em.GroupOf(d) != nil || em.heldBy(d, nil) }

// heldBy 是除了 but 还有 Diff 标签拿着文件 f。
func (em EdMod) heldBy(f, but *docs.Doc) bool {
	return f != nil && slices.ContainsFunc(em.AllDocs(), func(d *docs.Doc) bool { return d != but && d.EditDoc == f })
}

// fileAt 是开着的（标签，或 Diff 手里的）那个文件，没有为 nil。
func (em EdMod) fileAt(k docs.Key) *docs.Doc {
	ds := em.LiveDocs()
	if i := slices.IndexFunc(ds, func(d *docs.Doc) bool { return d.IsFile() && d.Key() == k }); i >= 0 {
		return ds[i]
	}
	return nil
}

// holdFile 让 Diff 标签 d 拿着磁盘上的 abs（已经拿着就不动），返回那份文件：开着标签的就是它，没有就在后台读一份。
func (em EdMod) holdFile(d *docs.Doc, abs string) *docs.Doc {
	if f := d.EditDoc; f != nil {
		if f.Abs == abs {
			return f
		}
		em.letGo(d) // 文件改了名：d 比的还是原来的路径
	}
	f := docs.NewPath(abs)
	if r, rel := em.a.Ws.repoOfPath(abs); r != nil {
		f = docs.NewFile(r.Root, rel)
	}
	if old := em.fileAt(f.Key()); old != nil {
		d.EditDoc = old
		return old
	}
	d.EditDoc = f
	em.loadDoc(f)
	return f
}

// letGo 让 Diff 标签 d 放开手里的文件，不是用户要关：没人再拿着而又有没存的字，就开成标签，不能丢。
func (em EdMod) letGo(d *docs.Doc) {
	f := d.EditDoc
	if f == nil {
		return
	}
	d.StopEdit()
	if em.live(f) {
		return
	}
	if !f.Modified() {
		em.dropFile(f)
		return
	}
	f.Pinned = true
	em.st().Docs = append(em.st().Docs, f)
	em.readBase(f)
}

// dropFile 收拾没人拿着了的文件：还在读的作废，不再自动保存。
func (em EdMod) dropFile(f *docs.Doc) {
	f.Gen.Cancel()
	em.clearAutoSave(f)
	em.dropHunks(f)
}

// handOver 是标签 d 要关时（还在组里）：d 是 Diff 就放开它手里的文件；d 是 Diff 拿着的文件就留在 Diff 手里
// （还有镜像的换成那份），正读着的那次已经作废了，重读。
func (em EdMod) handOver(d *docs.Doc) {
	if f := d.EditDoc; f != nil {
		d.EditDoc = nil
		if !em.live(f) {
			em.dropFile(f)
		}
		return
	}
	if !em.heldBy(d, nil) {
		return
	}
	to := d
	for _, o := range em.siblings(d) {
		if o != d && (to == d || o.Copy < to.Copy) {
			to = o
		}
	}
	for _, x := range em.AllDocs() {
		if x.EditDoc == d {
			x.EditDoc = to
		}
	}
	if to == d && d.Loading {
		em.loadDoc(d)
	}
}

// openHeld 把 Diff 手里的文件 k 开成标签；没有 Diff 拿着它为 nil（它已经是标签的由 reuse 管）。
func (em EdMod) openHeld(k docs.Key, pin bool) *docs.Doc {
	f := em.fileAt(k)
	if f == nil {
		return nil
	}
	em.addDoc(f, pin) // 可能顶掉拿着它的那个预览 Diff：正读着的那次就作废了，下面重读
	em.readBase(f)
	return f
}

// readBase 给刚开成标签的文件补上编辑器槽里对比的 HEAD 版本：在 Diff 手里时不读它（每看一个 Diff 少一个 git 命令）。
func (em EdMod) readBase(f *docs.Doc) {
	r := em.RepoOf(f)
	switch {
	case f.Buf == nil || f.Loading || f.Info != "":
		em.loadDoc(f)
	case r != nil:
		em.syncFile(f, true)
	}
}

// unsaved 是标签有没保存的字：文件自己的，或 Diff 手里那个文件的。
func unsaved(d *docs.Doc) bool { return d.Modified() || DiffDirty(d) }

// losesEdits 是关掉 d 会丢没保存的字：有没存的，而且没有别的标签还开着同一个文件。
func (em EdMod) losesEdits(d *docs.Doc) bool {
	switch f := d.EditDoc; {
	case !unsaved(d):
		return false
	case f != nil:
		return em.GroupOf(f) == nil && !em.heldBy(f, d)
	}
	return !em.hasCopy(d) && !em.heldBy(d, nil)
}
