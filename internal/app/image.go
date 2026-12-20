package app

import (
	"context"

	"github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
)

// 图片（二）和十六进制视图：以十六进制查看的开关、用默认应用打开。缩放、拖动、棋盘格在 ui/image.go。

// CanHex 是 d 能不能切十六进制视图（view.hex）：读好了的文件或历史版本（文本、图片、二进制）；
// 改过没保存的文本不让切（切过去换缓冲区，改动就没了）；只有十六进制一种看法的二进制关不掉；同一个文件开着几份（镜像）不让切。
func (md MDMod) CanHex(d *docs.Doc) bool {
	if d == nil || !d.WholeFile() || d.Loading || d.Modified() || d.HexOnly() || md.a.Ed().hasCopy(d) {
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
	d.Hex, d.Preview = on, false
	md.a.Hist().hideBlame(d)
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

// DecodeBitmap 解码 data：side 不是 0 时缩到最长的那边 side 个像素（照片走更省内存的 docs.ShrinkPhoto），0 是原图。
func DecodeBitmap(data []byte, side int) (*ui.Bitmap, error) {
	if img := docs.ShrinkPhoto(data, side); img != nil {
		return ui.NewBitmap(img), nil
	}
	return ui.DecodeBitmapScaled(data, side)
}

// DecodeImage 在后台 DecodeBitmap，好了在主线程上调 apply；换了工作区 apply 拿到的是取消的错。
func (md MDMod) DecodeImage(data []byte, side int, apply func(*ui.Bitmap, error)) {
	core.Go(wsScope(md.a), func(context.Context) (*ui.Bitmap, error) { return DecodeBitmap(data, side) }, apply)
}
