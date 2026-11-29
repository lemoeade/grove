package app

import (
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
)

// 图片（二）和十六进制视图：以十六进制查看的开关、用默认应用打开。缩放、拖动、棋盘格在 ui/image.go。

// CanHex 是 d 能不能切十六进制视图（view.hex）：读好了的文件或历史版本（文本、图片、二进制）；
// 改过没保存的文本不让切（切过去换缓冲区，改动就没了）；只有十六进制一种看法的二进制关不掉；同一个文件开着几份（镜像）不让切。
func (md MDMod) CanHex(d *docs.Doc) bool {
	if d == nil || d.Kind != docs.File && d.Kind != docs.Version || d.Loading || d.Modified() || d.HexOnly() || md.a.Ed().hasCopy(d) {
		return false
	}
	return d.Buf != nil || d.Image != nil
}

// ToggleHex 在十六进制和文本 / 图片之间切换当前标签（view.hex、图片视图顶栏的“十六进制”、十六进制顶栏的“按文本打开”）：
// 换一个新的缓冲区重新读，十六进制只读前 docs.HexMax 字节。
func (md MDMod) ToggleHex() { md.SetHex(md.a.Ed().CurrentDoc(), !md.hexOn()) }

func (md MDMod) hexOn() bool { d := md.a.Ed().CurrentDoc(); return d != nil && d.Hex }

// SetHex 把 d 切成（on）或切出十六进制视图。
func (md MDMod) SetHex(d *docs.Doc, on bool) {
	if d == nil || d.Hex == on || !md.CanHex(d) {
		return
	}
	d.Hex, d.Preview, BlameOf(d).Show = on, false, false
	d.Buf, d.Image = nil, nil // 换新的：光标、撤销不跨两种看法
	md.a.Ed().readDoc(d, true)
}

// OpenDefault 用默认应用打开 d 的文件（十六进制顶栏的链接）。
func (md MDMod) OpenDefault(d *docs.Doc) {
	if d == nil || d.Abs == "" {
		return
	}
	if err := md.a.W.Host.ShowPath(d.Abs); err != nil {
		md.a.Ws.Toast = i18n.Tf("打不开 %s：%s", d.Title, err.Error())
	}
}
