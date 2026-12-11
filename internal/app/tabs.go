package app

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"time"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
	"github.com/lemoeade/grove/internal/workspace"
)

// EditorState 是编辑器模块的状态：打开的标签和当前标签、编辑器组的拆分树和有键盘的组、关掉的标签、
// 走过的位置（‹ ›）、被顶掉的预览标签看到哪、⌃Tab 的顺序、就地看的改动、“停手后自动保存”的计时。
type EditorState struct {
	Docs      []*docs.Doc
	Sel       int     // 当前标签，-1 为没有
	Ed        *EdNode // 编辑器组的拆分树（Editors 取，没分屏时是一个叶子）
	Grp       *Group  // 有键盘的那组
	closed    []closedDoc
	nav       []navPoint // 看过的标签和位置，‹ › 在里面走
	navPos    int
	views     map[docs.Key]viewMark  // 被顶掉的预览标签看到哪了（noteView，最多 maxViewMarks 条）
	viewOrder []docs.Key             // views 的最近记录顺序（旧的在前，超上限时淘汰最旧的）
	mru       []docs.Key             // 切到过的标签，最近的在前（⌃Tab 按它走，tabswitch.go）
	Peek      Peek                   // 编辑器里就地看的那块改动（peek.go），一次只开一张
	autoVer   map[*docs.Doc]autoSave // "停手后自动保存"：每个改过的文件最后一次改动（autosave.go）
	autoAux   autoSaveState          // "停手后自动保存"的计时器与失败记录（autosave.go）
}

func (e *EditorState) init() { e.Sel = -1 }

// index 是 d 在有键盘的那组标签里的位置，不在是 -1。
func (e *EditorState) index(d *docs.Doc) int { return slices.Index(e.Docs, d) }

// docIndex 是 d 在标签列表里的位置（SelectDoc 用的），不在为 -1。
func (em EdMod) docIndex(d *docs.Doc) int { return em.a.Ws.Editor.index(d) }

// restored 在恢复会话之后调：清掉走过的位置，active 在就选它。
func (e *EditorState) restored(active *docs.Doc) {
	e.nav, e.navPos = nil, 0
	if i := e.index(active); i >= 0 {
		e.Sel = i
	}
}

// 这个文件是主区的标签：文件、只读的历史版本、Diff。读文件、版本和 diff 都在后台；
// 写磁盘只在用户按 ⌘S、点"保存"或在关标签 / 退出的确认框里选了保存之后。
//
// 预览语义：单击打开的是预览标签（斜体），下一个预览会顶掉它；双击、回车、编辑后固定。

// closedDoc 记着关掉的标签，⇧⌘T 重新打开。
type closedDoc struct {
	kind docs.Kind
	root string
	rel  string
	abs  string
	ch   git.Change
	enc  textenc.Encoding // 手动选的编码（Doc.ForcedEnc）
	lang string           // 手动选的语言和缩进（Doc.Lang / Doc.Indent）
	ind  string
}

// maxNav 是 ‹ › 记的最多步数。
const maxNav = 100

// CurrentDoc 是当前标签；没有为 nil。
func (em EdMod) CurrentDoc() *docs.Doc {
	if em.a.Ws.Editor.Sel < 0 || em.a.Ws.Editor.Sel >= len(em.a.Ws.Editor.Docs) {
		return nil
	}
	return em.a.Ws.Editor.Docs[em.a.Ws.Editor.Sel]
}

// RepoOf 是标签所属的仓库；仓库外的文件、仓库已移出列表为 nil。
func (em EdMod) RepoOf(d *docs.Doc) *Repo { return em.a.RepoFor(d.Root) }

// SelectDoc 切到第 i 个标签。
func (em EdMod) SelectDoc(i int) {
	if i < 0 || i >= len(em.a.Ws.Editor.Docs) {
		return
	}
	em.markNav()
	em.win().showEditor()
	em.a.Ws.Editor.Sel = i
	em.visit(em.a.Ws.Editor.Docs[i].Key())
	em.palette().noteRecent(em.a.Ws.Editor.Docs[i])
	em.git().syncChangeSel()
}

// navPoint 是 ‹ › 历史里的一步：哪个标签，at 时还有光标位置（离开时记下的，或跳过去的地方）。
type navPoint struct {
	key docs.Key
	pos text.Pos
	at  bool
}

// markNav 在离开当前这一步之前记下光标在哪，回来时放回去。
func (em EdMod) markNav() {
	d := em.CurrentDoc()
	if d == nil || em.a.Ws.Editor.navPos >= len(em.a.Ws.Editor.nav) || em.a.Ws.Editor.nav[em.a.Ws.Editor.navPos].key != d.Key() {
		return
	}
	if p, ok := d.Cursor(); ok {
		em.a.Ws.Editor.nav[em.a.Ws.Editor.navPos].pos, em.a.Ws.Editor.nav[em.a.Ws.Editor.navPos].at = p, true
	}
}

// visit 把切到的标签记进 ‹ › 的历史；在历史中间切到新标签就丢掉"前进"的那些。
func (em EdMod) visit(k docs.Key) {
	em.noteTabUse(k)
	if em.a.Ws.Editor.navPos < len(em.a.Ws.Editor.nav) && em.a.Ws.Editor.nav[em.a.Ws.Editor.navPos].key == k {
		return
	}
	em.push(navPoint{key: k})
}

func (em EdMod) push(p navPoint) {
	if len(em.a.Ws.Editor.nav) > 0 {
		em.a.Ws.Editor.nav = em.a.Ws.Editor.nav[:em.a.Ws.Editor.navPos+1]
	}
	em.a.Ws.Editor.nav = append(em.a.Ws.Editor.nav, p)
	if len(em.a.Ws.Editor.nav) > maxNav {
		em.a.Ws.Editor.nav = slices.Delete(em.a.Ws.Editor.nav, 0, len(em.a.Ws.Editor.nav)-maxNav)
	}
	em.a.Ws.Editor.navPos = len(em.a.Ws.Editor.nav) - 1
}

// CanBack / CanForward 是 ‹ › 能不能走（关掉的标签跳过）。
func (em EdMod) CanBack() bool    { return em.navTarget(-1) >= 0 }
func (em EdMod) CanForward() bool { return em.navTarget(1) >= 0 }

func (em EdMod) navTarget(step int) int {
	for p := em.a.Ws.Editor.navPos + step; p >= 0 && p < len(em.a.Ws.Editor.nav); p += step {
		if g, _ := em.locate(em.a.Ws.Editor.nav[p].key); g != nil {
			return p
		}
	}
	return -1
}

// Back 回到上一个看过的地方（⌃-）：别的标签，或同一个文件里跳之前的那一行。
func (em EdMod) Back() { em.navGo(-1) }

// Forward 走到下一个看过的地方（⌃⇧-）。
func (em EdMod) Forward() { em.navGo(1) }

func (em EdMod) navGo(step int) {
	p := em.navTarget(step)
	if p < 0 {
		return
	}
	em.markNav()
	em.a.Ws.Editor.navPos = p
	g, i := em.locate(em.a.Ws.Editor.nav[p].key)
	em.toGroup(g)
	em.a.Ws.Editor.Sel = i
	if np := em.a.Ws.Editor.nav[p]; np.at {
		em.a.Ws.Editor.Docs[em.a.Ws.Editor.Sel].JumpTo(docs.Jump{Line: np.pos.Line, Col: np.pos.Col})
	}
	em.git().syncChangeSel()
}

// OpenAt 打开仓库里的文件并跳到 j（搜索结果、快速打开的 名字:行号、终端里 ⌘点的路径），
// 跳之前的位置留在 ‹ › 里：同一个文件里跳到别的行也算一步。
func (em EdMod) OpenAt(r *Repo, rel string, j docs.Jump, pin bool) *docs.Doc {
	prev := em.CurrentDoc()
	same := prev != nil && prev.IsFile() && prev.Root == r.Root && prev.Rel == rel
	if same {
		em.markNav()
	}
	d := em.OpenFile(r, rel, pin)
	em.jumpIn(d, j, same)
	return d
}

// JumpHere 在当前标签里跳到 j（快速打开里的 :行号、跳到行）。
func (em EdMod) JumpHere(j docs.Jump) {
	d := em.CurrentDoc()
	if d != nil && d.IsChangeDiff() && d.UsingGed() {
		d.DiffModel.View.GoToLine(j.Line)
		return
	}
	if d == nil || d.IsDiffView() {
		return
	}
	em.markNav()
	em.jumpIn(d, j, true)
}

// jumpIn 让 d 跳到 j 并记进 ‹ ›：d 本来就是当前这一步（same）且已经记了别的行，就为 j 再加一步；
// 否则就把当前这一步的位置定在 j。
func (em EdMod) jumpIn(d *docs.Doc, j docs.Jump, same bool) {
	d.JumpTo(j)
	d.Top = 0 // 跳到哪看哪，不回 resumeView 记下的那一行
	to := navPoint{key: d.Key(), pos: text.Pos{Line: j.Line, Col: j.Col}, at: true}
	if em.a.Ws.Editor.navPos >= len(em.a.Ws.Editor.nav) || em.a.Ws.Editor.nav[em.a.Ws.Editor.navPos].key != to.key {
		em.push(to)
		return
	}
	if cur := em.a.Ws.Editor.nav[em.a.Ws.Editor.navPos]; same && cur.at && cur.pos.Line != j.Line {
		em.push(to)
		return
	}
	em.a.Ws.Editor.nav[em.a.Ws.Editor.navPos] = to
}

// addDoc 把标签加进去并切过去：不固定时顶掉一个没固定、没改过的预览标签。
func (em EdMod) addDoc(d *docs.Doc, pin bool) {
	d.Pinned = pin
	em.resumeView(d)
	if !pin {
		for i, old := range em.a.Ws.Editor.Docs {
			if !old.Pinned && !unsaved(old) {
				em.noteView(old)
				em.release(old, em.hasCopy(old)) // 和关掉一样收拾（还在读的作废、Peek、语言服务器……）
				em.a.Ws.Editor.Docs[i] = d
				em.SelectDoc(i) // 跟着它的并排预览不关：写着“源文件的标签关了”，等下一个 Markdown 文件再跟过去
				return
			}
		}
	}
	em.a.Ws.Editor.Docs = append(em.a.Ws.Editor.Docs, d)
	em.SelectDoc(len(em.a.Ws.Editor.Docs) - 1)
}

// viewMark 是预览标签被顶掉时文件看到的地方：光标和最上面那一行。
type viewMark struct {
	pos text.Pos
	top int
}

// maxViewMarks 是被顶掉的预览标签最多记几份位置，超了按最久未记的淘汰。
const maxViewMarks = 256

// noteView 记下要被顶掉的预览标签看到哪了，再点回这个文件时接着看（只在这次运行里）。画过的文件才记：
// 没画过的、Markdown 预览没有这份位置，十六进制的行不是文件的行，回到开头的不用记。
func (em EdMod) noteView(d *docs.Doc) {
	p, ok := d.Cursor()
	first, last := d.VisibleLines()
	if !d.IsFile() || d.Hex || !ok || last == 0 || p == (text.Pos{}) && first == 0 {
		return
	}
	if em.a.Ws.Editor.views == nil {
		em.a.Ws.Editor.views = map[docs.Key]viewMark{}
	}
	k := d.Key()
	if _, exists := em.a.Ws.Editor.views[k]; exists {
		if i := slices.Index(em.a.Ws.Editor.viewOrder, k); i >= 0 {
			em.a.Ws.Editor.viewOrder = slices.Delete(em.a.Ws.Editor.viewOrder, i, i+1)
		}
	} else {
		for len(em.a.Ws.Editor.views) >= maxViewMarks && len(em.a.Ws.Editor.viewOrder) > 0 {
			old := em.a.Ws.Editor.viewOrder[0]
			em.a.Ws.Editor.viewOrder = slices.Delete(em.a.Ws.Editor.viewOrder, 0, 1)
			delete(em.a.Ws.Editor.views, old)
		}
	}
	em.a.Ws.Editor.views[k] = viewMark{p, first}
	em.a.Ws.Editor.viewOrder = append(em.a.Ws.Editor.viewOrder, k)
}

// resumeView 让新开的标签回到 noteView 记下的地方；要跳去别处的（jumpIn）跳的时候不用它。
func (em EdMod) resumeView(d *docs.Doc) {
	k := d.Key()
	if m, ok := em.a.Ws.Editor.views[k]; ok {
		delete(em.a.Ws.Editor.views, k)
		if i := slices.Index(em.a.Ws.Editor.viewOrder, k); i >= 0 {
			em.a.Ws.Editor.viewOrder = slices.Delete(em.a.Ws.Editor.viewOrder, i, i+1)
		}
		if m.pos != (text.Pos{}) { // 光标本来就在开头：不跳，跳了第一帧会把开头露出来
			d.JumpTo(docs.Jump{Line: m.pos.Line, Col: m.pos.Col})
		}
		d.Top = m.top
	}
}

// reuse 是已经开着的同一个标签：切过去（在别的组就连键盘一起换过去），pin 时固定它。
func (em EdMod) reuse(k docs.Key, pin bool) *docs.Doc {
	g, i := em.locate(k)
	if g == nil {
		return nil
	}
	em.markNav()
	em.toGroup(g)
	d := em.a.Ws.Editor.Docs[i]
	d.Pinned = d.Pinned || pin
	em.SelectDoc(i)
	return d
}

// OpenFile 在主区打开仓库里的一个文件；pin 为 false 时是预览标签。
func (em EdMod) OpenFile(r *Repo, rel string, pin bool) *docs.Doc {
	d := docs.NewFile(r.Root, rel)
	if old := em.reuse(d.Key(), pin); old != nil {
		return old
	}
	if f := em.openHeld(d.Key(), pin); f != nil {
		return f
	}
	em.addDoc(d, pin)
	em.loadDoc(d)
	return d
}

// OpenPath 打开一个磁盘路径（"打开文件…"对话框）：在列表里某个仓库下的算那个仓库的文件。
func (em EdMod) OpenPath(abs string) *docs.Doc {
	abs = filepath.Clean(abs)
	if r, rel := em.a.Ws.repoOfPath(abs); r != nil {
		return em.OpenFile(r, rel, true)
	}
	d := docs.NewPath(abs)
	if old := em.reuse(d.Key(), true); old != nil {
		return old
	}
	if f := em.openHeld(d.Key(), true); f != nil {
		return f
	}
	em.addDoc(d, true)
	em.loadDoc(d)
	return d
}

// OpenVersion 只读地打开历史里某次提交的一个文件；槽里标出它相对父提交的改动。
func (em EdMod) OpenVersion(r *Repo, ch git.Change) *docs.Doc {
	d := docs.NewVersion(r.Root, ch)
	if old := em.reuse(d.Key(), true); old != nil {
		return old
	}
	em.addDoc(d, true)
	em.loadDoc(d)
	return d
}

// OpenDiff 在 Diff 标签里显示一项变更（Git 栏、历史里点的文件）；pin 为 false 时是预览标签。
func (em EdMod) OpenDiff(r *Repo, ch git.Change, pin bool) *docs.Doc {
	d := docs.NewDiff(r.Root, ch)
	if old := em.reuse(d.Key(), pin); old != nil {
		return old
	}
	em.addDoc(d, pin)
	em.loadDoc(d)
	return d
}

// ShowDiffFor 打开文件的未提交改动的 Diff（未暂存的优先，其次已暂存、未跟踪）。
func (em EdMod) ShowDiffFor(r *Repo, rel string) {
	ch, ok := r.ChangeOf(rel)
	if !ok {
		em.a.Ws.Toast = i18n.Tf("%s 没有未提交的改动", rel)
		return
	}
	em.OpenDiff(r, ch, true)
}

// loadDoc 在后台（重）读标签的内容：解码、建缓冲区（新标签、大文件）、读 HEAD 版本都在后台。
func (em EdMod) loadDoc(d *docs.Doc) {
	em.readDoc(d, d.Buf == nil || d.Big) // 大文件重读也在后台建一个新的，不在主线程上 Reset
}

// readDoc 是 loadDoc；fresh 时在后台建一个新的缓冲区换上（光标、滚动留着），不在主线程上 Reset（Reset 的旧文字进撤销）。
func (em EdMod) readDoc(d *docs.Doc, fresh bool) {
	gen := d.Start()
	abs, root, rel, ch, enc, hex := d.Abs, d.Root, d.Rel, d.Change, d.ForcedEnc, d.Hex // 后台只读拷贝：标签可能同时在主线程上改名（Moved）
	em.noteBaseHead(d)
	d.ReloadAt = time.Now()
	up := em.a.W.Update
	var slowTimer *time.Timer
	if d.Loading { // 读得快的不画"读取中…"：过了 loadingDelay 还没读完才画（SlowLoad），在那之前只露编辑区的底
		slowTimer = time.AfterFunc(em.a.W.Proc.LoadingDelay, func() {
			up(func() {
				if d.Gen.Is(gen) && d.Loading {
					d.SlowLoad = true
				}
			})
		})
	}
	// base 在文字放上之后接着在同一个 goroutine 里读对比基准（HEAD / 父提交里的那份），读好再放上：
	// 点文件不用等一个 git 进程；放的时候这次读过期了（重读、关掉又开）ApplyBase 什么都不做。
	held := d.IsFile() && em.GroupOf(d) == nil // 在 Diff 手里、没开成标签：没有编辑器槽，开成标签时再读（readBase）
	base := func(l *docs.Loaded) {
		if held || !l.BasePending() {
			return
		}
		b, sum := l.LoadBase()
		up(func() {
			d.ApplyBase(gen, b, sum)
		})
	}
	// 新开的标签（Loading）读得快的不空一帧：主线程在下面最多等 quickLoad，后台读完先试着把"放上去"交给等着的主线程
	// （无缓冲，没人等就走 a.Update，和原来一样）。对比基准照旧在后台接着读，不在主线程等 git。
	var got chan func()
	if d.Loading && em.a.W.Proc.QuickLoad > 0 {
		got = make(chan func())
	}
	hand := func(f func()) {
		if slowTimer != nil {
			slowTimer.Stop()
		}
		select {
		case got <- f: // got 是 nil（不等）时这一支永远不选
		default:
			up(f)
		}
	}
	// 下面几个不用 core.Go：结果要先试着交给在等的主线程（hand），文件、版本放上之后还要接着读对比基准再回一次
	switch d.Kind {
	case docs.File:
		// 开始读时缓冲区是哪一版：读的时候（大文件、慢盘能好几秒）有人打了字，读到的就不能盖上去——
		// 会清掉刚打的字和撤销栈。改成冲突条（磁盘上真变了的话），让人自己选
		buf0, ver0 := d.Buf, uint64(0)
		if buf0 != nil {
			ver0 = buf0.Version()
		}
		mtime, size := d.Mtime, d.Size
		core.Spawn(func() {
			var l docs.Loaded
			if hex { // 十六进制视图：只读前 HexMax 字节
				l = docs.ReadHexFile(abs)
			} else {
				l = docs.ReadFileText(abs, root, rel, fresh, enc)
			}
			hand(func() {
				if buf0 != nil && d.Buf == buf0 && buf0.Version() != ver0 && d.Gen.Is(gen) {
					d.Loading, d.SlowLoad = false, false
					// 读的时候还存过盘：读到的是那之前的，不能和现在的比（同 syncFile）
					saved := d.ChangedOnDisk(mtime, size)
					if !saved && l.Info != nil && d.ChangedOnDisk(l.Info.ModTime(), l.Info.Size()) {
						d.Conflict = true
					}
					return
				}
				if d.ApplyFile(gen, l) {
					em.relink(d) // 镜像：别的几份还没跳的跳转这时跳
				}
			})
			base(&l)
		})
	case docs.Version:
		core.Spawn(func() {
			var l docs.Loaded
			if hex {
				l = docs.ReadHexVersion(root, ch)
			} else {
				l = docs.ReadVersionText(root, ch, fresh, enc)
			}
			hand(func() { d.ApplyVersion(gen, l) })
			base(&l)
		})
	case docs.Compare:
		read := compareReader(d, abs)
		core.Spawn(func() {
			dc, err := read()
			hand(func() { d.ApplyDiff(gen, dc, err, em.a.W.Lay.FullDiff) })
		})
	case docs.Diff:
		ctx := context.Background()
		if r := em.a.RepoFor(root); r != nil {
			ctx = r.Ctx() // 切工作区、移除仓库时没读完的 diff 不读了
		}
		limit := git.MaxDiffBytes
		if docs.IsImage(ch.Path) {
			limit = docs.MaxEditBytes // 图片并排看两边，每边到 8 MB
		}
		core.Spawn(func() {
			dc, err := git.LoadDiffContentMax(ctx, root, ch, limit)
			var gone string
			if err != nil && ch.Kind == git.InCommit {
				if gone = docs.GoneCommit(root, ch.Commit, ch.Parent); gone != "" {
					dc, err = git.DiffContent{Note: docs.CommitGoneNote(gone)}, nil
				}
			}
			hand(func() {
				if d.Gen.Is(gen) && em.diffGone(d, dc, err) {
					em.setGone(d)
					return
				}
				if d.ApplyDiff(gen, dc, err, em.a.W.Lay.FullDiff) {
					d.Gone = gone != ""
				}
			})
		})
	}
	if got != nil && (d.WholeFile() || d.Kind == docs.Compare || d.IsChangeDiff()) {
		t := time.NewTimer(em.a.W.Proc.QuickLoad)
		select {
		case f := <-got:
			f()
		case <-t.C: // 读得慢：后台读完走 a.Update，过了 loadingDelay 画"读取中…"
		}
		t.Stop()
	}
}

// Reload 丢掉这里的改动重读磁盘上的（冲突条的"重新读取"）。
func (em EdMod) Reload(d *docs.Doc) { em.loadDoc(d) }

// PinTab 把预览标签固定下来（双击标签、打开的编辑器里双击、右键"固定标签"），下一个单击打开的不会再顶掉它。
func (em EdMod) PinTab(d *docs.Doc) {
	if d != nil {
		d.Pinned = true
	}
}

// KeepMine 是冲突条的"保留我的"：下次 ⌘S 直接覆盖，不再问。
func (em EdMod) KeepMine(d *docs.Doc) {
	d.KeepMine()
	delete(em.a.Ws.Editor.autoAux.failed, d)
}

// Save 把标签写回磁盘（⌘S）；磁盘上的文件被别处改过就先问一声。开着保存时格式化的先在后台格式化（saveFormatted），
// 格式化着的时候再按不另起。设置文档（settings.json）不写盘、不格式化：⌘S 是套用设置（applySettingsDoc）。
func (em EdMod) Save(d *docs.Doc) {
	if d != nil && d.EditDoc != nil { // Diff 里改的：存的是那个文件
		d = d.EditDoc
	}
	if d == nil || !d.Editable() || !d.Modified() || em.lsp().formatting(d) {
		return
	}
	if d.Kind == docs.SettingsDoc {
		em.prefs().applySettingsDoc(d)
		return
	}
	if em.askOverwrite(d, func() { em.lsp().saveFormatted(d, nil) }) {
		return
	}
	em.lsp().saveFormatted(d, nil)
}

// askOverwrite 是 d 在磁盘上被别的程序改过了（冲突条亮着也算）：先问一声，点"覆盖"才跑 write；返回 true 是问了，
// 这回先不写。⌘S、⌥⌘S、退出前的"全部保存"、关标签问话里的"保存"都走这里。设置文档不写盘，不问。
func (em EdMod) askOverwrite(d *docs.Doc, write func()) bool {
	if d.Kind == docs.SettingsDoc || !d.NeedsOverwrite() {
		return false
	}
	em.a.AskDanger(i18n.Tf("覆盖 %s？", d.Title), i18n.T("这个文件在磁盘上被别的程序改过了，保存会覆盖那些改动。"), i18n.T("覆盖"), write)
	return true
}

// saveAndRemove 是关标签问话里的"保存"：存上了才关；磁盘上被别处改过的先问要不要覆盖，不覆盖就不关。
// 关的是 Diff 时存的是它手里的文件。
func (em EdMod) saveAndRemove(d *docs.Doc) {
	f := d
	if d.EditDoc != nil {
		f = d.EditDoc
	}
	write := func() {
		if em.WriteDoc(f, true) == nil {
			em.RemoveDoc(d)
		}
	}
	if !em.askOverwrite(f, write) {
		write()
	}
}

// WriteDoc 真的写磁盘；tidy 时先按设置整理（去尾空白、补末尾换行，见 TidyDoc）。成功后缓冲区算已保存，
// 并重读所属仓库的 git 状态。设置文档（全部保存、关标签时的保存走到这里）是套用设置，不写盘。
func (em EdMod) WriteDoc(d *docs.Doc, tidy bool) error {
	if d.Kind == docs.SettingsDoc {
		return em.prefs().applySettingsDoc(d)
	}
	n := 0
	if tidy {
		n = em.TidyDoc(d)
	}
	if err := em.hist().diskWrite(d, d.Write); err != nil {
		if ue := (*docs.UnencodableError)(nil); errors.As(err, &ue) {
			em.askUTF8(d, ue)
			return err
		}
		em.a.Fail(i18n.T("保存失败"), err)
		return err
	}
	em.a.Ws.Toast = i18n.Tf("已保存 %s", d.Title)
	if n > 0 {
		em.a.Ws.Toast = i18n.Tn("已保存 %s · 整理了 %d 行", d.Title, n)
	}
	em.repos().refreshSaved(d)
	return nil
}

// askUTF8 是保存时有字按文件的编码写不进去（老编码里的 emoji 之类）：问要不要转成 UTF-8 保存，取消就不保存。
// 这次没存上（WriteDoc 照样返回错误，关标签、退出那些就停下），点了"转成 UTF-8"才按 UTF-8 写。
func (em EdMod) askUTF8(d *docs.Doc, ue *docs.UnencodableError) {
	em.a.Ask(i18n.Tn("有 %d 个字 %s 写不了：转成 UTF-8 保存？", ue.N, ue.Enc.Label()),
		i18n.T("文件会按 UTF-8 重写，git 里会显示整个文件改了；不能撤销。"), i18n.T("转成 UTF-8"), func() {
			if err := em.hist().diskWrite(d, d.ConvertUTF8); err != nil {
				em.a.Fail(i18n.T("保存失败"), err)
				return
			}
			em.a.Ws.Toast = i18n.Tf("已按 UTF-8 保存 %s", d.Title)
			em.repos().refreshSaved(d)
		})
}

// ConvertUTF8 是只读条和编码菜单里的"转成 UTF-8…"：问过之后把不是 UTF-8 的文件按 UTF-8 重写，之后可编辑。
func (em EdMod) ConvertUTF8(d *docs.Doc) {
	if !d.Convertible() {
		return
	}
	msg := i18n.T("文件会按 UTF-8 重写，git 里会显示整个文件改了；不能撤销。")
	if d.Lossy {
		msg += i18n.T("文件里有编回去和原来不一样的字节（比如单独的 0x80），这些会按读出来的字写。")
	}
	convert := func() {
		if err := em.hist().diskWrite(d, d.ConvertUTF8); err != nil {
			em.a.Fail(i18n.T("没能转成 UTF-8"), err)
			return
		}
		em.a.Ws.Toast = i18n.Tf("%s 已转成 UTF-8", d.Title)
		em.repos().refreshSaved(d)
	}
	em.a.Ask(i18n.Tf("把 %s 转成 UTF-8 保存？", d.Title), msg, i18n.T("转换"), func() {
		// 写的是缓冲区里那份：磁盘上被别的程序改过的（冲突条亮着）和保存一样再问一声，不悄悄盖掉
		if !em.askOverwrite(d, convert) {
			convert()
		}
	})
}

// ReopenWithEncoding 是编码菜单和只读条"换编码…"里选的：按 enc（"" 为自动认）重读文件或历史版本，会话里记着；
// 改了没存的先问。后台建新的缓冲区换上，光标、滚动留着。
func (em EdMod) ReopenWithEncoding(d *docs.Doc, enc textenc.Encoding) {
	if d == nil || !d.WholeFile() {
		return
	}
	reopen := func() {
		d.ForcedEnc = enc
		em.readDoc(d, true)
		em.a.MarkDirty()
	}
	if !d.Modified() {
		reopen()
		return
	}
	name := enc.Label()
	if enc == "" {
		name = i18n.T("自动识别的编码")
	}
	em.a.AskDanger(i18n.Tf("按 %s 重新打开 %s？", name, d.Title), i18n.T("没保存的改动会丢掉。"), i18n.T("重新打开"), reopen)
}

// reopenAs 让刚重开的标签（会话、⇧⌘T）按上次手动选的编码读：""、不认识的、已经是它的不管。
func (em EdMod) reopenAs(d *docs.Doc, enc textenc.Encoding) {
	if d == nil || enc == "" || enc.Family() != enc || d.ForcedEnc == enc || d.Modified() || !d.WholeFile() {
		return
	}
	d.ForcedEnc = enc
	em.readDoc(d, true)
}

// TidyDoc 按设置（保存时去掉行尾空白 / 补上末尾换行）整理要保存的 d，光标所在的行不动；返回动了几行。
func (em EdMod) TidyDoc(d *docs.Doc) int {
	s := &em.a.W.Shared.Settings
	if !s.TrimTrailing && !s.FinalNewline {
		return 0
	}
	return d.Tidy(docs.Tidy{Trim: s.TrimTrailing, Newline: s.FinalNewline, Keep: d.CursorLines()})
}

// SaveAll 马上保存所有组里改过的标签（退出确认里的"全部保存"），不等格式化；⌥⌘S 是 SaveEach。
// 有一个没存上就停；磁盘上被别处改过的先问要不要覆盖，这回停在那里（退出也就停下），点了"覆盖"写完接着存剩下的。
func (em EdMod) SaveAll() {
	for _, d := range slices.Clone(em.LiveDocs()) {
		if !d.Modified() || !d.Editable() {
			continue
		}
		if em.askOverwrite(d, func() {
			if em.WriteDoc(d, true) == nil {
				em.SaveAll()
			}
		}) {
			return
		}
		if em.WriteDoc(d, true) != nil {
			return
		}
	}
}

// DirtyDocs 是没保存的文件数（同一个文件的几份算一个，Diff 里改的也算）。
func (em EdMod) DirtyDocs() int {
	n := 0
	for _, d := range em.LiveDocs() {
		if d.Modified() && d.Copy == 0 {
			n++
		}
	}
	return n
}

// CloseDoc 关一个标签；有没保存的改动就先问（取消 / 不保存 / 保存），编辑器区的终端前台有命令在跑先问。
// 同一个文件还开着（镜像，或者 Diff 里改着它）不问：改动还在那里。
func (em EdMod) CloseDoc(d *docs.Doc) {
	if r, tab := em.term().TermTabOf(d); tab != nil {
		em.term().CloseTermTab(r, tab)
		return
	}
	if em.losesEdits(d) {
		em.win().ShowDialog(&CloseAsk{Doc: d})
		return
	}
	em.RemoveDoc(d)
}

// release 是标签要离开时（关掉、预览标签被顶掉）收拾它在各模块里的东西：还在读的作废、镜像提正本、Peek、
// 变基临时文件、搜索、编辑器区的终端、语言服务器那边的打开、没应用的重构。d 这时还在组里；copies 是它有别的份。
// 并排预览跟着它的由调用方在拿掉 d 之后 closeSidePreviews。
func (em EdMod) release(d *docs.Doc, copies bool) {
	d.Gen.Cancel()
	em.clearAutoSave(d)
	if copies {
		em.promoteCopy(d)
	}
	em.handOver(d)
	if em.a.Ws.Editor.Peek.Doc == d {
		em.ClosePeek()
	}
	em.dropHunks(d)
	em.ops().rebaseClosed(d)
	em.search().stopDocSearch(d)
	if r, tab := em.term().TermTabOf(d); tab != nil {
		em.term().killEdTab(r, tab)
	}
	em.lsp().lspRelease(d)
	em.lsp().refactorClosed(d)
}

// RemoveDoc 直接关掉标签（在哪一组都行），记下它好让 ⇧⌘T 重新打开（终端输出的快照、变基向导、替换预览、比较、终端、设置文档不记）。组里最后一个关了组就收起。
// 编辑器区的终端标签连 shell 一起关（不问）。同一个文件还有别的份（镜像）的不记，关的是正本就把下一份提成正本。
func (em EdMod) RemoveDoc(d *docs.Doc) {
	g := em.GroupOf(d)
	if g == nil {
		return
	}
	copies := em.hasCopy(d)
	em.release(d, copies)
	if !copies && d.Snapshot == 0 && d.Kind.Reopenable() { // 只在内存里的、编辑器区的终端关了就没了（docs.Kind 的分类）
		em.a.Ws.Editor.closed = append(em.a.Ws.Editor.closed, closedDoc{kind: d.Kind, root: d.Root, rel: d.Rel, abs: d.Abs, ch: d.Change, enc: d.ForcedEnc,
			lang: d.Lang, ind: d.Indent})
		if len(em.a.Ws.Editor.closed) > 20 {
			em.a.Ws.Editor.closed = em.a.Ws.Editor.closed[1:]
		}
	}
	em.takeOut(g, d)
	if ds, _ := em.GroupDocs(g); len(ds) == 0 {
		em.collapse(g)
	}
	em.closeSidePreviews(d)
	if d := em.CurrentDoc(); d != nil {
		em.visit(d.Key())
	}
	em.git().syncChangeSel()
}

// CloseCurrent 关当前标签（⌘W）；没有标签时关窗口。
func (em EdMod) CloseCurrent() {
	if d := em.CurrentDoc(); d != nil {
		em.CloseDoc(d)
	} else if em.a.W.Win != nil {
		em.a.W.Win.Close()
	}
}

// closeDocs 关掉 ds 里除 keep 之外没改过的标签；改过的、有命令在跑的终端留着并提示。
func (em EdMod) closeDocs(ds []*docs.Doc, keep *docs.Doc) {
	left, busy := 0, 0
	for _, d := range slices.Clone(ds) {
		switch {
		case d == keep:
		case unsaved(d):
			left++
		case em.term().termBusy(d):
			busy++
		default:
			em.RemoveDoc(d)
		}
	}
	msg := ""
	if left > 0 {
		msg = i18n.Tn("%d 个没保存的标签留着了", left)
	}
	if msg = busyToast(msg, busy); msg != "" {
		em.a.Ws.Toast = msg
	}
}

// CloseOthers 关掉有键盘的这组里除 keep 之外没改过的标签；改过的、有命令在跑的终端留着并提示。keep 为 nil 就是关全部（⇧⌘W）。
func (em EdMod) CloseOthers(keep *docs.Doc) { em.closeDocs(em.a.Ws.Editor.Docs, keep) }

// CloseSaved 关掉有键盘的这组里没改过的标签（包括预览标签），改过的留着（"关闭已保存的标签"，⌥⌘W）。
func (em EdMod) CloseSaved() {
	n, left, busy := 0, 0, 0
	for _, d := range slices.Clone(em.a.Ws.Editor.Docs) { // 关完这组可能收起、Editor.Docs 换成兄弟的：按拷贝数
		switch {
		case unsaved(d):
			left++
			continue
		case em.term().termBusy(d):
			busy++
			continue
		}
		em.RemoveDoc(d)
		n++
	}
	msg := ""
	if left > 0 {
		msg = i18n.Tn("关了 %d 个已保存的标签，%d 个没保存的留着", n, left)
	}
	if msg = busyToast(msg, busy); msg != "" {
		em.a.Ws.Toast = msg
	}
}

// MoveDoc 把标签从 from 挪到 to（拖标签）；当前标签不变。顺序按工作区记进会话。
func (em EdMod) MoveDoc(from, to int) {
	if from == to || from < 0 || to < 0 || from >= len(em.a.Ws.Editor.Docs) || to >= len(em.a.Ws.Editor.Docs) {
		return
	}
	cur := em.CurrentDoc()
	d := em.a.Ws.Editor.Docs[from]
	em.a.Ws.Editor.Docs = slices.Insert(slices.Delete(em.a.Ws.Editor.Docs, from, from+1), to, d)
	em.a.Ws.Editor.Sel = slices.Index(em.a.Ws.Editor.Docs, cur)
	em.a.MarkDirty()
}

// CanReopen 是有没有关掉的标签可以重新打开。
func (em EdMod) CanReopen() bool { return len(em.a.Ws.Editor.closed) > 0 }

// ReopenClosed 重新打开最近关掉的标签（⇧⌘T）；所属仓库不在列表里了就跳过它。
func (em EdMod) ReopenClosed() {
	for len(em.a.Ws.Editor.closed) > 0 {
		c := em.a.Ws.Editor.closed[len(em.a.Ws.Editor.closed)-1]
		em.a.Ws.Editor.closed = em.a.Ws.Editor.closed[:len(em.a.Ws.Editor.closed)-1]
		r := em.a.RepoFor(c.root)
		var d *docs.Doc
		switch {
		case c.kind == docs.File && c.root == "":
			d = em.OpenPath(c.abs)
		case r == nil:
			continue
		case c.kind == docs.File:
			d = em.OpenFile(r, c.rel, true)
		case c.kind == docs.Version:
			d = em.OpenVersion(r, c.ch)
		case c.kind == docs.Diff:
			em.OpenDiff(r, c.ch, true)
			return
		}
		em.reopenAs(d, c.enc)
		restoreLook(d, c.lang, c.ind)
		return
	}
}

// ChooseFiles 用系统对话框选文件打开。
func (em EdMod) ChooseFiles() {
	var dir string
	if r := em.a.Ws.Current(); r != nil {
		dir = r.Root
	}
	openDialog(em.a, em.a.W.Win, mygo.OpenDialogOptions{
		Title:       i18n.T("打开文件"),
		ButtonLabel: i18n.T("打开"),
		DefaultPath: dir,
		Multiple:    true,
	}, func(paths []string) {
		for _, p := range paths {
			em.OpenPath(p)
		}
	})
}

// ToggleLayout 在并排和统一 diff 之间切换（⌥⌘L），所有 Diff 标签都跟着。
func (em EdMod) ToggleLayout() {
	em.a.W.Lay.Unified = !em.a.W.Lay.Unified
	em.a.MarkDirty()
}

// ToggleDiffTrim 开、关 diff 的“忽略行首行尾空白”（只改了缩进、行尾空格的行不算改动），所有 Diff 标签都跟着。
// 只有 Grove 自己画的 Diff（ged）认；暂存、丢弃按看到的改动走，藏起来的空白改动留在工作区里。
func (em EdMod) ToggleDiffTrim() {
	em.a.W.Lay.DiffTrim = !em.a.W.Lay.DiffTrim
	em.a.MarkDirty()
}

// ToggleScope 在"只看改动附近"和"全文"之间切换（⌥⌘F），所有 Diff 标签都跟着，光标所在那块改动留在视图里。
func (em EdMod) ToggleScope() {
	em.a.W.Lay.FullDiff = !em.a.W.Lay.FullDiff
	for _, d := range em.AllDocs() {
		if d.DiffModel == nil {
			continue
		}
		d.ToHunk = true // 展开 / 收起后滚动位置不跟着改动走：让界面把光标所在那块滚回来
	}
	em.a.MarkDirty()
}

// GoneNote 是 Diff 标签那项改动已经不在了（暂存、提交或丢弃之后）时的说明。
const GoneNote = "这项改动已经不在了（可能已暂存、提交或丢弃）"

// syncDocs 在仓库状态重读后让它的标签跟上：默认同时核对 HEAD 基准（供测试或未知变化调用）。
func (em EdMod) syncDocs(r *Repo) { em.syncRepoDocs(r, true) }

// syncRepoDocs 在仓库状态重读后让它的标签跟上：没改过的文件在别处变了就重读，改过的标出冲突；
// checkBase 为真（HEAD 变了或文件操作）时核对并更新槽里的 HEAD 对比基准；未提交改动的 Diff 重读，
// 改动没了就显示一句说明、标签留着（在 Diff 里改过的先重读，见 diffGone）。
func (em EdMod) syncRepoDocs(r *Repo, checkBase bool) {
	for _, d := range em.LiveDocs() {
		if d.Kind == docs.Compare && !d.Loading && compareTouches(d, r) {
			em.loadDoc(d) // 两边可能在不同的仓库里；没变的 ApplyDiff 留着滚动位置
			continue
		}
		if d.Root != r.Root || d.Loading {
			continue
		}
		switch {
		case d.IsChangeDiff() && d.Change.Kind != git.InCommit:
			if !r.HasChange(d.Change.Kind, d.Change.Path) && !(d.DiffModel != nil && (diffTouched(d) || em.losesEdits(d))) {
				em.setGone(d)
				continue
			}
			em.loadDoc(d)
		case d.IsChangeDiff() && d.Change.Work != "":
			em.loadDoc(d)
		case d.IsFile() && d.Info == "" && d.Copy == 0: // 镜像跟着正本（relink）
			em.syncFile(r, d, (checkBase || baseHeadStale(d, r)) && em.GroupOf(d) != nil) // 在 Diff 手里的没有编辑器槽
		}
	}
}

// reloadWork 重读开着的、右边是工作树 dir 磁盘上文件的 Diff（审查时 agent 又改了）。
func (em EdMod) reloadWork(dir string) {
	for _, d := range em.LiveDocs() {
		if d.IsChangeDiff() && d.Change.Work == dir {
			em.loadDoc(d)
		}
	}
}

// setGone 让 Diff 标签 d 换成那句“已经不在了”。
func (em EdMod) setGone(d *docs.Doc) {
	d.Gen.Cancel()
	d.Loading = false
	em.letGo(d)
	d.Info, d.DiffModel = GoneNote, nil
}

// diffGone 是在 Diff 里改过、状态里已经没有这项改动的 d 该换成那句说明了：旧的一边变了（暂存、提交了）或读不出来。
// 旧的一边没变，就是用户自己把它改回去了（丢弃了最后一块、删掉了加的行再保存）：Diff 留着，⌘Z 还能撤回来。
// 还有没保存的字也留着。
func (em EdMod) diffGone(d *docs.Doc, dc git.DiffContent, err error) bool {
	r := em.RepoOf(d)
	if !diffTouched(d) || r == nil || DiffDirty(d) || r.HasChange(d.Change.Kind, d.Change.Path) {
		return false
	}
	return err != nil || !bytes.Equal(d.Raw[0], dc.Old)
}

// syncFile 在后台看文件在磁盘上变没变、必要时看 HEAD 里的版本变没变（和标签记的摘要比），都没变就不回主线程；
// HEAD 版本变了的在后台建好新的基准再换上。大文件不读 HEAD 版本，重读最多每 bigReloadGap 一次。
//
// 后台看磁盘的时候这里又存了盘（连着丢弃两块、刚提交完就 ⌘S），看到的就是那之前的：和标签现在记的时间当然不一样，
// 但不是别处改的。当成别处改了去重读会清掉撤销记录，正打着字还会亮冲突条。所以标签记的时间和开始看时不一样了就不算；
// 每次存完都会重读仓库状态（refreshSaved），那时再看一次，别处真改了的漏不掉。
func (em EdMod) syncFile(r *Repo, d *docs.Doc, checkBase bool) {
	gen, abs, rel, root := d.Gen.Count(), d.Abs, d.Rel, r.Root // 后台只读这几个拷贝：标签可能同时在主线程上改名（Moved）
	mtime, size0, sum, big, enc := d.Mtime, d.Size, d.BaseSum, d.Big, d.Enc
	noBase := big || d.Hex || !checkBase // 十六进制和 HEAD 未变时不拉取 HEAD 基准，避免保存时派生大量 git 进程
	if !noBase {
		em.noteBaseHead(d)
	}
	up := em.a.W.Update
	// 不用 core.Go：都没变时不回主线程（每次刷新每个标签都跑，core.Go 总要回一次、多画一帧）
	core.Spawn(func() {
		mt, size, err := docs.Stat(abs)
		if err != nil {
			return
		}
		changed := !mt.Equal(mtime) || size != size0
		var base *text.Buffer
		nsum := sum
		if !noBase {
			blob := git.Blob(root, "HEAD", rel)
			if nsum = docs.SumOf(blob); nsum != sum && docs.DiffBaseFits(size, len(blob)) {
				base = docs.BaseBufferAs(blob, enc)
			}
		}
		if !changed && nsum == sum {
			return
		}
		up(func() {
			if !d.Gen.Is(gen) || d.Rel != rel {
				return
			}
			changed := changed && !d.ChangedOnDisk(mtime, size0)
			switch {
			case changed && d.Modified():
				d.Conflict = true
			case changed && d.Big:
				em.reloadBig(d)
				return
			case changed:
				em.loadDoc(d)
				return
			}
			if !noBase && d.Buf != nil && !d.Big && !d.Hex && d.BaseSum != nsum {
				d.SetBase(base, nsum)
			}
		})
	})
}

// baseHeadState 记标签的 HEAD 对比基准是对着仓库哪个 HEAD 读的（开始读的时候记，读的时候 HEAD 又变了的
// 下次刷新再核对一次，多读一回无妨）。HEAD 变了的那次刷新正好跳过了这个标签（还在读取中）、或者读基准
// 时 HEAD 正在变，之后的刷新 checkBase 都是假的：没有这个记录，槽里的对比基准就一直停在旧的 HEAD 上。
type baseHeadState struct{ head string }

// 改名换了路径，HEAD 里对应的是另一个文件：记录作废，下次刷新重新核对。
func baseHeadExtKey() docs.ExtKey[baseHeadState] {
	return docs.ExtKey[baseHeadState]{Name: "app.baseHead", Path: true}
}

// noteBaseHead 记下这个标签的对比基准对着仓库现在的 HEAD 读（主线程）。
func (em EdMod) noteBaseHead(d *docs.Doc) {
	head := ""
	if r := em.RepoOf(d); r != nil {
		head = r.Extra.Head
	}
	docs.Ext(d, baseHeadExtKey()).head = head
}

// baseHeadStale：标签的对比基准没对着仓库现在的 HEAD 核对过。
func baseHeadStale(d *docs.Doc, r *Repo) bool {
	st := docs.ExtIf(d, baseHeadExtKey())
	return st == nil || st.head != r.Extra.Head
}

// reloadBig 重读磁盘上变了的大文件：离上次开始重读不到 bigReloadGap 就排一次到点的（已经排了就不再排）。
func (em EdMod) reloadBig(d *docs.Doc) {
	if d.ReloadQueued { // 排着的那次到点（或已经到点、在等主线程）会读最新的；先看它：机器慢时到了这里已过了间隔，再读一次就重读两回
		return
	}
	wait := em.a.W.Proc.BigReloadGap - time.Since(d.ReloadAt)
	if wait <= 0 {
		em.loadDoc(d)
		return
	}
	d.ReloadQueued = true
	up := em.a.W.Update
	time.AfterFunc(wait, func() {
		up(func() {
			d.ReloadQueued = false
			if slices.Contains(em.AllDocs(), d) && d.Big && !d.Loading {
				em.loadDoc(d)
			}
		})
	})
}

// ShowSidebar 打开侧栏并切到 mode（文件 / 搜索 / Git / 大纲）。
func (em EdMod) ShowSidebar(mode string) {
	if em.a.W.Lay.Sidebar && em.a.W.Lay.SidebarMode == mode {
		return
	}
	em.a.W.Lay.Sidebar, em.a.W.Lay.SidebarMode = true, mode
	em.a.MarkDirty()
}

// listsLocation 是打开的编辑器那一行右边写不写仓库名 / 目录（OpenEditorDetail）：
// 终端、终端输出、搜索编辑器、设置、变基向导、比较不写（比较的两边在标题里）。
func listsLocation(d *docs.Doc) bool {
	switch d.Kind {
	case docs.Term, docs.TermText, docs.SearchDoc, docs.SettingsDoc, docs.Rebase, docs.Compare:
		return false
	}
	return true
}

// EdMod 是编辑器模块：标签、编辑器组、镜像、就地卡、自动保存（129 个方法，原来挂在 App 上）。零值不能用：从 App.Ed() 拿。
type EdMod struct{ a *App }

// Ed 是编辑器模块：标签、编辑器组、镜像、就地卡、自动保存。
func (a *App) Ed() EdMod { return EdMod{a} }

// 编辑器模块经过下面的消费者接口用别的模块：每个接口只列它用到的方法（≤8 个），从同名的访问器拿（见 docs/architecture/app.md 的 Modules）。

// edGitDeps 是编辑器模块用的Git 栏模块方法。
type edGitDeps interface {
	syncChangeSel()
}

func (em EdMod) git() edGitDeps { return em.a.Git() }

// edHistDeps 是编辑器模块用的历史模块方法。
type edHistDeps interface {
	diskWrite(d *docs.Doc, write func() error) error
}

func (em EdMod) hist() edHistDeps { return em.a.Hist() }

// edLSPDeps 是编辑器模块用的语言服务模块方法。
type edLSPDeps interface {
	formatting(d *docs.Doc) bool
	lspRelease(d *docs.Doc)
	refactorClosed(d *docs.Doc)
	saveFormatted(d *docs.Doc, done func(error))
}

func (em EdMod) lsp() edLSPDeps { return em.a.LSP() }

// edOpsDeps 是编辑器模块用的Git 操作模块方法。
type edOpsDeps interface {
	rebaseClosed(d *docs.Doc)
	runOp(r *Repo, label string, input string, note string, then func(out string), args ...string)
}

func (em EdMod) ops() edOpsDeps { return em.a.Ops() }

// edPaletteDeps 是编辑器模块用的命令面板模块方法。
type edPaletteDeps interface {
	noteRecent(d *docs.Doc)
}

func (em EdMod) palette() edPaletteDeps { return em.a.Palette() }

// edPrefsDeps 是编辑器模块用的设置模块方法。
type edPrefsDeps interface {
	SettingsChanged()
	applySettingsDoc(d *docs.Doc) error
	editorBindings() []text.Binding
}

func (em EdMod) prefs() edPrefsDeps { return em.a.Prefs() }

// EditorBindings 是文件标签编辑器改过键的编辑器命令（菜单上显示的键先看它）。
func (em EdMod) EditorBindings() []text.Binding { return em.prefs().editorBindings() }

// edReposDeps 是编辑器模块用的仓库模块方法。
type edReposDeps interface {
	refreshSaved(d *docs.Doc)
}

func (em EdMod) repos() edReposDeps { return em.a.Repos() }

// edSearchDeps 是编辑器模块用的搜索模块方法。
type edSearchDeps interface {
	stopDocSearch(d *docs.Doc)
}

func (em EdMod) search() edSearchDeps { return em.a.Search() }

// edTermDeps 是编辑器模块用的终端模块方法。
type edTermDeps interface {
	CloseTermTab(r *Repo, tab *TermTab)
	TermTabOf(d *docs.Doc) (*Repo, *TermTab)
	killEdTab(r *Repo, tab *TermTab)
	restoreTermDoc(t workspace.Tab) *docs.Doc
	settleEdTerms()
	termBusy(d *docs.Doc) bool
}

func (em EdMod) term() edTermDeps { return em.a.Term() }

// edWinDeps 是编辑器模块用的窗口模块方法。
type edWinDeps interface {
	RequestFocus(to FocusTarget)
	ShowDialog(d Dialog)
	showEditor()
}

func (em EdMod) win() edWinDeps { return em.a.Win() }
