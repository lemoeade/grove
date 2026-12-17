package app

import (
	"context"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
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
	got   chan func() // 主线程正等着时从这里直接交结果；nil 是不等
}

// hand 在后台把"放上去"交给主线程：正等着就直接给它（无缓冲，没人等就走 up）。
func (ld *docLoad) hand(f func()) {
	if ld.slow != nil {
		ld.slow.Stop()
	}
	select {
	case ld.got <- f: // got 是 nil（不等）时这一支永远不选
	default:
		ld.up(f)
	}
}

// waitQuick 在主线程等后台读完，最多 quickLoad；读得慢的后台读完走 up。
func (ld *docLoad) waitQuick() {
	if ld.got == nil {
		return
	}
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
	core.Spawn(func() {
		var l docs.Loaded
		if ld.hex { // 十六进制视图：只读前 HexMax 字节
			l = docs.ReadHexFile(ld.abs)
		} else {
			l = docs.ReadFileText(ld.abs, ld.root, ld.rel, ld.fresh, ld.enc)
		}
		ld.hand(func() {
			if buf0 != nil && d.Buf == buf0 && (buf0.Version() != ver0 || !mod0 && d.Modified()) && d.Gen.Is(ld.gen) {
				d.Loading, d.SlowLoad = false, false
				// 读的时候还存过盘：读到的是那之前的，不能和现在的比（同 syncFile）
				saved := d.ChangedOnDisk(mtime, size)
				if !saved && l.Info != nil && d.ChangedOnDisk(l.Info.ModTime(), l.Info.Size()) {
					d.Conflict = true
				}
				return
			}
			if d.ApplyFile(ld.gen, l) {
				ld.em.relink(d) // 镜像：别的几份还没跳的跳转这时跳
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
		ld.hand(func() { ld.d.ApplyDiff(ld.gen, dc, err, ld.em.a.W.Lay.FullDiff) })
	})
}

func (ld *docLoad) diff() {
	em, d, root, ch := ld.em, ld.d, ld.root, ld.ch
	ctx := context.Background()
	if r := em.a.RepoFor(root); r != nil {
		ctx = r.Ctx() // 切工作区、移除仓库时没读完的 diff 不读了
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
				em.setGone(d)
				return
			}
			if d.ApplyDiff(ld.gen, dc, err, em.a.W.Lay.FullDiff) {
				d.Gone = gone != ""
			}
		})
	})
}
