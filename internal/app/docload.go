package app

import (
	"context"
	"errors"
	"io/fs"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/editorconfig"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/textenc"
)

// 这个文件在后台读标签的内容（文件、旧版本、比较、Diff），读完放回标签上。

// docLoad 是读一次标签的内容。标签可能同时在主线程上改名（Moved），所以后台只读这里的拷贝，不读 d。
type docLoad struct {
	em    EdMod
	d     *docs.Doc
	gen   int
	up    func(func()) // a.W.Update，在主线程上取好
	fresh bool         // 在后台建一个新的缓冲区
	abs   string
	root  string
	rel   string
	ch    git.Change
	enc   textenc.Encoding
	hex   bool
	held  bool        // 在 Diff 手里、没开成标签：没有编辑器槽，对比基准开成标签时再读（readBase）
	slow  *time.Timer // 到点画"读取中…"

	// 主线程会来等的（willWait）才有这两个：
	got  chan func()   // 从这里直接把结果交给主线程
	left chan struct{} // 主线程不等了（waitQuick 走时关）
}

// willWait 说主线程起完后台就来 waitQuick：说了就一定要来，hand 会等着它。
func (ld *docLoad) willWait() { ld.got, ld.left = make(chan func()), make(chan struct{}) }

// hand 在后台把"放上去"交给主线程：主线程会来等的就直接给它，等过走了的、本来就不等的走 up。读得比主线程走到
// waitQuick 还快时在这里等它来：这时就走 up 的话，结果排在队列里，主线程却白等满 QuickLoad。
func (ld *docLoad) hand(f func()) {
	if ld.slow != nil {
		ld.slow.Stop()
	}
	if ld.got == nil {
		ld.up(f)
		return
	}
	select {
	case ld.got <- f:
	case <-ld.left:
		ld.up(f)
	}
}

// waitQuick 在主线程等后台读完，最多 QuickLoad；读得慢的后台读完走 up。
func (ld *docLoad) waitQuick() {
	if ld.got == nil {
		return
	}
	defer close(ld.left)
	t := time.NewTimer(ld.em.a.W.Proc.QuickLoad)
	defer t.Stop()
	select {
	case f := <-ld.got:
		f()
	case <-t.C:
	}
}

// base 在文字放上之后接着在同一个 goroutine 里读对比基准（HEAD / 父提交里的那份），读好再放上：点文件不用等一个 git 进程；
// 放的时候这次读过期了（重读、关掉又开）ApplyBase 什么都不做。
func (ld *docLoad) base(l *docs.Loaded) {
	if ld.held || !l.BasePending() {
		return
	}
	b, sum := l.LoadBase()
	ld.up(func() { ld.d.ApplyBase(ld.gen, b, sum) })
}

func (ld *docLoad) file() {
	d := ld.d
	// 开始读时缓冲区是哪一版：读的时候（大文件、慢盘能好几秒）有人打了字，读到的就不能盖上去——
	// 会清掉刚打的字和撤销栈。改成冲突条（磁盘上真变了的话），让人自己选。换换行不动版本，看是不是从没改过变成改过
	buf0, ver0, mod0 := d.Buf, uint64(0), d.Modified()
	if buf0 != nil {
		ver0 = buf0.Version()
	}
	mtime, size := d.Mtime, d.Size
	kept := ld.em.hotReader(d) // 第一次读：上次没保存的改动在备份里就放回来
	core.Spawn(func() {
		var l docs.Loaded
		b, back := kept()
		rules := (&editorconfig.Reader{}).For(ld.abs)
		if back && b.Forced != "" {
			ld.enc = textenc.Encoding(b.Forced)
		}
		if ld.hex { // 十六进制视图：只读前 HexMax 字节
			l = docs.ReadHexFile(ld.abs)
		} else {
			l = docs.ReadFileText(ld.abs, ld.root, ld.rel, ld.fresh, ld.enc)
			if back && errors.Is(l.Err, fs.ErrNotExist) { // 文件已经不在了，没保存的字还在
				l = docs.MissingFile(ld.abs, textenc.Encoding(b.Enc))
			}
		}
		ld.hand(func() {
			if d.Gen.Is(ld.gen) {
				setRules(d, rules)
			}
			if buf0 != nil && d.Buf == buf0 && (buf0.Version() != ver0 || !mod0 && d.Modified()) && d.Gen.Is(ld.gen) {
				d.Loading, d.SlowLoad = false, false
				// 读的时候还存过盘：读到的是那之前的，不能和现在的比（同 syncFile）
				saved := d.ChangedOnDisk(mtime, size)
				if !saved && l.Info != nil && d.ChangedOnDisk(l.Info.ModTime(), l.Info.Size()) {
					d.Conflict = true
				}
				return
			}
			if d.ApplyFile(ld.gen, l, ld.em.mirrors(d)...) && back {
				ld.em.hotRestore(d, b)
			}
		})
		ld.base(&l)
	})
}

func (ld *docLoad) version() {
	core.Spawn(func() {
		var l docs.Loaded
		if ld.hex {
			l = docs.ReadHexVersion(ld.root, ld.ch)
		} else {
			l = docs.ReadVersionText(ld.root, ld.ch, ld.fresh, ld.enc)
		}
		ld.hand(func() { ld.d.ApplyVersion(ld.gen, l) })
		ld.base(&l)
	})
}

func (ld *docLoad) compare() {
	read := compareReader(ld.d, ld.abs)
	core.Spawn(func() {
		dc, err := read()
		ld.hand(func() { ld.d.ApplyDiff(ld.gen, dc, err) })
	})
}

func (ld *docLoad) diff() {
	em, d, root, ch := ld.em, ld.d, ld.root, ld.ch
	ctx := context.Background()
	if r := em.a.RepoFor(root); r != nil {
		ctx = r.Ctx() // 切工作区、移除仓库时没读完的 diff 不读了
		if ch.Kind == git.InCommit && ch.Range {
			em.a.Hist().wantTitles(r, ch.Parent, ch.Commit)
		} else if ch.Kind == git.InCommit {
			em.a.Hist().wantTitles(r, ch.Commit)
		}
	}
	limit := git.MaxDiffBytes
	if docs.IsImage(ch.Path) {
		limit = docs.MaxEditBytes // 图片并排看两边，每边到 8 MB
	}
	core.Spawn(func() {
		dc, err := git.LoadDiffContent(ctx, root, ch, limit)
		var gone string
		if err != nil && ch.Kind == git.InCommit {
			if gone = docs.GoneCommit(root, ch.Commit, ch.Parent); gone != "" {
				dc, err = git.DiffContent{Note: docs.CommitGoneNote(gone)}, nil
			}
		}
		ld.hand(func() {
			if d.Gen.Is(ld.gen) && em.diffGone(d, dc, err) {
				em.setGone(d, em.a.RepoFor(root))
				return
			}
			if d.ApplyDiff(ld.gen, dc, err) {
				d.Gone = gone != ""
			}
		})
	})
}
