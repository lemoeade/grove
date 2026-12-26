package app

import (
	"context"
	"log"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/backup"
	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件让没保存的改动活过退出和崩溃：改过还没存的文件，停手 HotDelay 之后在状态目录里留一份（internal/backup），
// 退出、换工作区时再同步补一次，所以不用问存不存；下次读这个文件时（docLoad.file）放回标签里，圆点还亮着，⌘Z 回到磁盘上的那版。
//
//   - 每拍对一遍（hotTick）：改了的该有一份，存了、撤回去了、关掉时选了不保存、改了名的，原来那份删掉。没有别的地方管它，
//     以后多一种存盘、丢弃的路，这里不用跟着改。
//   - 这期间磁盘上的文件被别处改过：照旧亮冲突条，⌘S 先问，不会悄悄盖掉。
//   - 用户的文件从来不写。备份只有自己能读（没保存的可能是密钥）。

const (
	// HotDelay 是停手多久备份一次，hotMost 是一直不停手时最多隔多久也要备份。
	HotDelay = time.Second
	hotMost  = 5 * time.Second
)

// hotStamp 认出一份备份是不是标签现在的样子：文字、换行（docs.Saves），和它对着磁盘上哪一版（冲突时选了"保留我的"会变）。
type hotStamp struct {
	buf   *text.Buffer
	ver   uint64
	saves uint64
	mtime int64
	size  int64
}

func stampOf(d *docs.Doc) hotStamp {
	return hotStamp{d.Buf, d.Buf.Version(), docs.Saves(), modNano(d.Mtime), d.Size}
}

// modNano 是记进备份里的修改时间，0 是磁盘上没有（time.Time 零值的 UnixNano 没有定义）。
func modNano(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixNano()
}

// hotCopy 是这个窗口的一份备份；done 为假是还在后台写。
type hotCopy struct {
	hotStamp
	done bool
}

// hotWait 是等着备份的一个文件：现在的样子、什么时候变成这样的、从什么时候起就没备份过。
type hotWait struct {
	hotStamp
	at, since time.Time
}

type hotState struct {
	kept   map[string]hotCopy  // 绝对路径 → 备份在盘上的样子。只有这个窗口写的、放回标签了的：没读过的不归它删
	soon   map[string]hotWait  // 绝对路径 → 等着备份的
	failed map[string]hotStamp // 没写成的：同一个样子不再试
	forget map[*docs.Doc]bool  // 离开时选了不保存的：不再备份
	timer  *time.Timer
}

// backups 是这个窗口的备份；没有状态目录（测试里的 New(ws, "")）是 nil。
func (em EdMod) backups() *backup.Store {
	if em.a.W.StateDir == "" {
		return nil
	}
	dir := filepath.Join(em.a.W.StateDir, "backup")
	h := &em.a.W.Proc.shared.hot
	h.Lock()
	defer h.Unlock()
	s := h.stores[dir]
	if s == nil {
		s = backup.New(dir)
		h.stores[dir] = s
	}
	return s
}

// hotMine 是路径 abs 的备份归不归这个窗口管；claim 时没有人管就归它。
func (em EdMod) hotMine(abs string, claim bool) bool {
	h, key := &em.a.W.Proc.shared.hot, em.hotKey(abs)
	h.Lock()
	defer h.Unlock()
	o := h.owner[key]
	if o == nil && claim {
		h.owner[key] = em.a.Ws
	}
	return o == nil || o == em.a.Ws
}

// hotFree 让出路径 abs 的备份。
func (em EdMod) hotFree(abs string) {
	h, key := &em.a.W.Proc.shared.hot, em.hotKey(abs)
	h.Lock()
	defer h.Unlock()
	if h.owner[key] == em.a.Ws {
		delete(h.owner, key)
	}
}

// hotKey 是 owner 里的键：状态目录不同的不是一份（测试里几个应用共用一个进程）。
func (em EdMod) hotKey(abs string) string {
	return em.a.W.StateDir + "\x00" + backup.Key(em.a.Space().sessionKey(), abs)
}

// hotDocs 是改了没存、能备份的文件，按绝对路径。
func (em EdMod) hotDocs() map[string]*docs.Doc {
	if em.a.W.Shared.Settings.NoKeepUnsaved || em.backups() == nil {
		return nil
	}
	var out map[string]*docs.Doc
	for _, d := range em.LiveDocs() {
		if !d.IsFile() || d.Copy != 0 || !d.Modified() || !d.Editable() || em.st().hot.forget[d] {
			continue
		}
		if out == nil {
			out = map[string]*docs.Doc{}
		}
		out[d.Abs] = d
	}
	return out
}

// hotTick 每拍调：该备份的到点就在后台写，不用再留的删掉。
func (em EdMod) hotTick() {
	st := &em.st().hot
	want := em.hotDocs()
	if len(want) == 0 && len(st.kept) == 0 && len(st.soon) == 0 {
		return
	}
	for _, abs := range slices.Collect(maps.Keys(st.kept)) {
		if want[abs] == nil {
			em.hotDrop(abs)
		}
	}
	maps.DeleteFunc(st.soon, func(abs string, _ hotWait) bool { return want[abs] == nil })
	maps.DeleteFunc(st.failed, func(abs string, _ hotStamp) bool { return want[abs] == nil })
	now, next := time.Now(), time.Duration(0)
	for abs, d := range want {
		s := stampOf(d)
		if c, ok := st.kept[abs]; ok && c.hotStamp == s || st.failed[abs] == s || !em.hotMine(abs, true) {
			delete(st.soon, abs)
			continue
		}
		w, ok := st.soon[abs]
		if !ok {
			w.since = now
		}
		if !ok || w.hotStamp != s {
			w.hotStamp, w.at = s, now
		}
		wait := min(w.at.Add(HotDelay).Sub(now), w.since.Add(hotMost).Sub(now))
		if wait <= 0 {
			delete(st.soon, abs)
			em.hotWrite(d, s)
			continue
		}
		if st.soon == nil {
			st.soon = map[string]hotWait{}
		}
		st.soon[abs] = w
		if next == 0 || wait < next {
			next = wait
		}
	}
	if st.timer != nil {
		st.timer.Stop()
		st.timer = nil
	}
	if next > 0 {
		up, ws := em.a.W.Update, wsScope(em.a)
		st.timer = time.AfterFunc(next, func() {
			if ws.Alive() {
				up(func() {})
			}
		})
	}
}

// hotWrite 在后台写 d 现在这份。
func (em EdMod) hotWrite(d *docs.Doc, s hotStamp) {
	st, store, abs := &em.st().hot, em.backups(), d.Abs
	head, snap, n := em.hotHead(d), d.Buf.Snapshot(), store.Next()
	em.hotNote(abs, hotCopy{hotStamp: s})
	core.Go(wsScope(em.a), func(context.Context) (struct{}, error) {
		return struct{}{}, store.Put(hotText(head, snap), n)
	}, func(_ struct{}, err error) {
		if c, ok := st.kept[abs]; !ok || c.hotStamp != s {
			return // 又写了新的，或者已经不用留了
		}
		if err != nil {
			em.hotFailed(abs, s, err)
			return
		}
		st.kept[abs] = hotCopy{s, true}
	})
}

func (em EdMod) hotNote(abs string, c hotCopy) {
	st := &em.st().hot
	if st.kept == nil {
		st.kept = map[string]hotCopy{}
	}
	st.kept[abs] = c
}

// hotFailed 记下没写成的：只写日志，不打扰（离开时会照旧问存不存）。盘上可能还有早一点的那份，kept 里留着，不用时照删。
func (em EdMod) hotFailed(abs string, s hotStamp, err error) {
	log.Printf("没保存的改动没备份上 %s：%v", abs, err)
	st := &em.st().hot
	if st.failed == nil {
		st.failed = map[string]hotStamp{}
	}
	st.failed[abs] = s
	em.hotNote(abs, hotCopy{})
}

func (em EdMod) hotHead(d *docs.Doc) backup.Head {
	return backup.Head{Ws: em.a.Space().sessionKey(), Path: d.Abs, Mtime: modNano(d.Mtime), Size: d.Size,
		Enc: string(d.Enc), Forced: string(d.ForcedEnc), At: time.Now().UnixMilli()}
}

func hotText(h backup.Head, s text.Snapshot) backup.Copy {
	var b strings.Builder
	b.Grow(s.Len())
	_, _ = s.WriteTo(&b) // 每行带着自己的换行；写进 Builder 不会错
	return backup.Copy{Head: h, Text: b.String()}
}

// hotDrop 删掉 abs 的备份（后台）。
func (em EdMod) hotDrop(abs string) {
	delete(em.st().hot.kept, abs)
	store, ws := em.backups(), em.a.Space().sessionKey()
	em.hotFree(abs)
	if store == nil {
		return
	}
	n := store.Next()
	core.Spawn(func() {
		if err := store.Drop(ws, abs, n); err != nil {
			log.Printf("没保存的改动的备份没删掉 %s：%v", abs, err)
		}
	})
}

// hotKeep 在离开前（退出、关窗口、换工作区）把没保存的改动都备份好，写完才返回；返回留不住的，要问用户存不存：设置关着、
// 没写成、不是文件的（设置文档）。stays 为假是离开以后回不来（SpaceMod.staysUnsaved）：全都要问。
func (em EdMod) hotKeep(stays bool) (left []*docs.Doc) {
	st := &em.st().hot
	want := em.hotDocs()
	for _, d := range em.LiveDocs() {
		if !d.Modified() || d.Copy != 0 || st.forget[d] {
			continue
		}
		if !stays || want[d.Abs] != d || !em.hotNow(d) {
			left = append(left, d)
		}
	}
	return left
}

// hotLeave 是真的走了：备份好留得住的，返回有几个。
func (em EdMod) hotLeave(stays bool) int {
	em.hotKeep(stays)
	n := 0
	for abs := range em.hotDocs() {
		if stays && em.st().hot.kept[abs].done {
			n++
		}
	}
	return n
}

// hotNow 马上写 d 的备份，已经是现在这份的不写；返回在盘上了没有。
func (em EdMod) hotNow(d *docs.Doc) bool {
	s, abs := stampOf(d), d.Abs
	if c := em.st().hot.kept[abs]; c.done && c.hotStamp == s {
		return true
	}
	if !em.hotMine(abs, true) {
		return false
	}
	store := em.backups()
	if err := store.Put(hotText(em.hotHead(d), d.Buf.Snapshot()), store.Next()); err != nil {
		em.hotFailed(abs, s, err)
		return false
	}
	delete(em.st().hot.soon, abs)
	em.hotNote(abs, hotCopy{s, true})
	return true
}

// hotForget 是离开时选了不保存：ds 的备份马上删掉，之后不再写。没走成（hotRemember）就照旧备份。
func (em EdMod) hotForget(ds []*docs.Doc) {
	st, store := &em.st().hot, em.backups()
	if st.forget == nil {
		st.forget = map[*docs.Doc]bool{}
	}
	for _, d := range ds {
		st.forget[d] = true
		if _, ok := st.kept[d.Abs]; ok && store != nil {
			delete(st.kept, d.Abs)
			if err := store.Drop(em.a.Space().sessionKey(), d.Abs, store.Next()); err != nil {
				log.Printf("没保存的改动的备份没删掉 %s：%v", d.Abs, err)
			}
			em.hotFree(d.Abs)
		}
	}
}

// hotRemember 是没走成：选过不保存的还开着，接着备份。
func (em EdMod) hotRemember() { em.st().hot.forget = nil }

// hotStop 停下计时、让出备份（换工作区、关窗口，hotKeep 之后）。
func (em EdMod) hotStop() {
	st := &em.st().hot
	if st.timer != nil {
		st.timer.Stop()
	}
	for abs := range st.kept {
		em.hotFree(abs)
	}
	for abs := range st.soon {
		em.hotFree(abs)
	}
	*st = hotState{}
}

// hotReader 是读标签 d 时顺便读它的备份（在后台调返回的函数）；只有还没有文字的才读，重读、重开编码的不管。
func (em EdMod) hotReader(d *docs.Doc) func() (backup.Copy, bool) {
	store := em.backups()
	if store == nil || !d.IsFile() || d.Buf != nil || d.Hex || d.Snapshot != 0 || d.Locked || !em.hotMine(d.Abs, false) {
		return func() (backup.Copy, bool) { return backup.Copy{}, false }
	}
	ws, abs := em.a.Space().sessionKey(), d.Abs
	return func() (backup.Copy, bool) { return store.Get(ws, abs) }
}

// hotRestore 把备份 b 放回刚读好的 d：是一步改动，撤销就回到磁盘上的。磁盘上的不是当时那版了就亮冲突条，保存前会问。
func (em EdMod) hotRestore(d *docs.Doc, b backup.Copy) {
	if d.Buf == nil || !d.Editable() || !em.hotMine(d.Abs, true) {
		log.Printf("没保存的改动放不回去，备份还留着：%s", d.Abs)
		return
	}
	if b.Forced != "" {
		d.ForcedEnc = d.Enc
	}
	d.Buf.SetRaw(b.Text)
	if at := b.ModTime(); d.Modified() && !d.Mtime.IsZero() && d.ChangedOnDisk(at, b.Size) {
		if at.IsZero() { // 当时磁盘上没有，现在有了：NeedsOverwrite 把零值当成新文件，换一个对不上的
			at = time.Unix(0, 1)
		}
		d.Conflict, d.Mtime, d.Size = true, at, b.Size
	}
	em.hotNote(d.Abs, hotCopy{stampOf(d), true}) // 和磁盘上一样的（别处存过了）下一拍就删
}

// hotHas 是 abs 有没保存的改动等着放回来。
func (em EdMod) hotHas(abs string) bool {
	store := em.backups()
	return store != nil && store.Has(em.a.Space().sessionKey(), abs) && em.hotMine(abs, false)
}

// hotOrphans 在标签放回去之后调：有备份、会话里却没有标签的（崩溃前会话还没来得及存，或者改动在 Diff 里）也开出来。
// 几个空工作区的窗口共用 ""：别的窗口的会话里记着的留给它。
func (em EdMod) hotOrphans() {
	store := em.backups()
	if store == nil {
		return
	}
	ws := em.a.Space().sessionKey()
	hs := store.List(ws)
	if len(hs) == 0 {
		return
	}
	open := map[string]bool{}
	for _, d := range em.LiveDocs() {
		open[d.Abs] = d.IsFile()
	}
	if ws == "" {
		for _, s := range em.a.store().State().Loose {
			if s == nil {
				continue
			}
			for _, t := range s.Tabs {
				open[t.Path] = open[t.Path] || t.Kind == ""
			}
		}
	}
	s := &workspace.Session{Active: -1}
	for _, h := range hs {
		if !open[h.Path] && len(s.Tabs) < workspace.MaxTabs {
			s.Tabs = append(s.Tabs, workspace.Tab{Path: h.Path, Pinned: true})
		}
	}
	cur := em.CurrentDoc()
	em.addTabs(s)
	if cur != nil {
		em.SelectDoc(em.docIndex(cur))
	}
}
