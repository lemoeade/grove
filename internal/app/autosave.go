package app

import (
	"errors"
	"time"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
)

// AutoSaveDelay 是"停手后自动保存"等的时间。
const AutoSaveDelay = time.Second

// AutoSaveTick 每帧调：自动保存是"停手后"时，改过的文件在最后一次改动 AutoSaveDelay 之后保存。
func (em EdMod) AutoSaveTick() {
	if em.a.W.Shared.Settings.AutoSave != "delay" {
		em.a.Ws.Editor.autoVer = nil
		return
	}
	now := time.Now()
	for _, d := range em.AllDocs() {
		if !canAutoSave(d) {
			delete(em.a.Ws.Editor.autoVer, d)
			continue
		}
		v := d.Buf.Version()
		p, ok := em.a.Ws.Editor.autoVer[d]
		switch {
		case !ok || p.ver != v:
			if em.a.Ws.Editor.autoVer == nil {
				em.a.Ws.Editor.autoVer = map[*docs.Doc]autoSave{}
			}
			em.a.Ws.Editor.autoVer[d] = autoSave{v, now}
			up := em.a.W.Update
			time.AfterFunc(AutoSaveDelay, func() { up(func() {}) })
		case now.Sub(p.at) >= AutoSaveDelay:
			delete(em.a.Ws.Editor.autoVer, d)
			em.autoWrite(d, false) // 打字中间停一下，不动尾空白
		}
	}
	for d := range em.a.Ws.Editor.autoVer { // 改完一秒内关掉的标签：不留着它（和它的缓冲区）
		if em.GroupOf(d) == nil {
			delete(em.a.Ws.Editor.autoVer, d)
		}
	}
}

// autoSave 是一个文件最后一次改动的版本和时间。
type autoSave struct {
	ver uint64
	at  time.Time
}

// canAutoSave：改过的、能写的文件标签，磁盘上没被别处改过（那要用户自己决定覆不覆盖）。
func canAutoSave(d *docs.Doc) bool {
	return d.IsFile() && d.Editable() && d.Modified() && !d.NeedsOverwrite()
}

// autoWrite 自动保存一个文件：不弹"已保存"，出错照样提示。tidy 时先整理（切走时；停手后的不整理）。
func (em EdMod) autoWrite(d *docs.Doc, tidy bool) {
	if tidy {
		em.TidyDoc(d)
	}
	if err := em.hist().diskWrite(d, d.Write); err != nil {
		if ue := (*docs.UnencodableError)(nil); errors.As(err, &ue) { // 不弹问话：⌘S 时再问要不要转成 UTF-8
			em.a.Ws.Toast = i18n.Tf("%s 没自动保存：%v", d.Title, err)
			return
		}
		em.a.Fail(i18n.T("自动保存失败"), err)
		return
	}
	em.repos().refreshSaved(d)
}
