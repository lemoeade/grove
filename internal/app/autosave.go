package app

import (
	"errors"
	"io/fs"
	"time"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
)

// AutoSaveDelay 是"停手后自动保存"等的时间。
const AutoSaveDelay = time.Second

// autoSaveState 保存每个文档的停手自动保存计时器，以及自动保存失败的版本（防止同一版本每 1 秒重复弹错）。
type autoSaveState struct {
	timers map[*docs.Doc]*time.Timer
	failed map[*docs.Doc]uint64
}

// stopAutoSave 停掉所有未到点的自动保存计时器并清空记账（关闭设置、切换工作区、关窗口）。
func (em EdMod) stopAutoSave() {
	for _, t := range em.st().autoAux.timers {
		if t != nil {
			t.Stop()
		}
	}
	em.st().autoVer = nil
	em.st().autoAux.timers = nil
	em.st().autoAux.failed = nil
}

// clearAutoSave 清除单个标签的自动保存计时器和失败记录。
func (em EdMod) clearAutoSave(d *docs.Doc) {
	if t := em.st().autoAux.timers[d]; t != nil {
		t.Stop()
	}
	delete(em.st().autoVer, d)
	delete(em.st().autoAux.timers, d)
	delete(em.st().autoAux.failed, d)
}

func (em EdMod) noteAutoFailed(d *docs.Doc, v uint64) {
	if em.st().autoAux.failed == nil {
		em.st().autoAux.failed = map[*docs.Doc]uint64{}
	}
	em.st().autoAux.failed[d] = v
}

// AutoSaveTick 每帧调：自动保存是"停手后"时，改过的文件在最后一次改动 AutoSaveDelay 之后保存。
func (em EdMod) AutoSaveTick() {
	if em.a.W.Shared.Settings.AutoSave != "delay" {
		em.stopAutoSave()
		return
	}
	now := time.Now()
	for _, d := range em.LiveDocs() {
		// 等待计时期间不每帧 stat 磁盘（d.NeedsOverwrite）；只看内存状态，真正到点写盘前再查 canAutoSave
		if !d.IsFile() || !d.Editable() || !d.Modified() || d.Conflict {
			em.clearAutoSave(d)
			continue
		}
		v := d.Buf.Version()
		if fv, ok := em.st().autoAux.failed[d]; ok && fv == v {
			continue
		}
		p, ok := em.st().autoVer[d]
		switch {
		case !ok || p.ver != v:
			delete(em.st().autoAux.failed, d)
			if em.st().autoVer == nil {
				em.st().autoVer = map[*docs.Doc]autoSave{}
			}
			em.st().autoVer[d] = autoSave{v, now}
			if t := em.st().autoAux.timers[d]; t != nil {
				t.Stop()
			}
			if em.st().autoAux.timers == nil {
				em.st().autoAux.timers = map[*docs.Doc]*time.Timer{}
			}
			up, ws := em.a.W.Update, wsScope(em.a)
			em.st().autoAux.timers[d] = time.AfterFunc(AutoSaveDelay, func() {
				if ws.Alive() {
					up(func() {})
				}
			})
		case now.Sub(p.at) >= AutoSaveDelay:
			if t := em.st().autoAux.timers[d]; t != nil {
				t.Stop()
			}
			delete(em.st().autoVer, d)
			delete(em.st().autoAux.timers, d)
			if !canAutoSave(d) {
				em.noteAutoFailed(d, v)
				continue
			}
			if !em.autoWrite(d, false) { // 打字中间停一下，不动尾空白；失败则记住该版本，改之前不再每 1 秒重试
				em.noteAutoFailed(d, v)
			}
		}
	}
	for d := range em.st().autoVer { // 改完一秒内关掉的标签：不留着它（和它的缓冲区）
		if !em.live(d) {
			em.clearAutoSave(d)
		}
	}
	for d := range em.st().autoAux.timers {
		if !em.live(d) {
			em.clearAutoSave(d)
		}
	}
	for d := range em.st().autoAux.failed {
		if !em.live(d) {
			delete(em.st().autoAux.failed, d)
		}
	}
}

// autoSave 是一个文件最后一次改动的版本和时间。
type autoSave struct {
	ver uint64
	at  time.Time
}

// canAutoSave：改过的、能写的文件标签，磁盘上没被别处改过（那要用户自己决定覆不覆盖），
// 也没被删掉（移到废纸篓、切了分支的不悄悄写回来，⌘S 才重新建）。
func canAutoSave(d *docs.Doc) bool {
	if !d.IsFile() || !d.Editable() || !d.Modified() {
		return false
	}
	_, _, err := docs.Stat(d.Abs)
	return !errors.Is(err, fs.ErrNotExist) && !d.NeedsOverwrite()
}

// autoWrite 自动保存一个文件：不弹"已保存"，出错照样提示，返回存上没有。tidy 时先整理（切走时；停手后的不整理）。
func (em EdMod) autoWrite(d *docs.Doc, tidy bool) bool {
	if tidy {
		em.TidyDoc(d)
	}
	if err := em.a.Hist().diskWrite(d, d.Write); err != nil {
		if ue := (*docs.UnencodableError)(nil); errors.As(err, &ue) { // 不弹问话：⌘S 时再问要不要转成 UTF-8
			em.a.Ws.Toast = i18n.Tf("%s 没自动保存：%v", d.Title, err)
			return false
		}
		em.a.Fail(i18n.T("自动保存失败"), err)
		return false
	}
	em.a.Repos().refreshSaved(d)
	return true
}
