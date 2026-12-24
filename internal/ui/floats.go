package ui

import (
	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
)

// 浮在内容上面的东西只有一种样子，按大小分三档（floatKind）：底是 overlayBg（磨砂跟着设置走，frost.go）、一道 floatLine 的边、
// 圆角和阴影一档比一档大。留白和里面的东西由各处定。菜单是 mygo 画的，样子从这里拿（menuLook）；菜单栏归系统。
//
// 阴影也只写在这里：贴着内容的一层 shadowLow，分段控件里选中的那段 shadowRaised，浮层的在 floatSpecs。深色主题的底近黑，
// 同样的阴影看不出，所以深色的浓一些，真正分层的是边。

// floatKind 是浮层的一档。
type floatKind uint8

const (
	floatTip    floatKind = iota // 一两行字：悬停提示
	floatPanel                   // 弹出来的一块：菜单、补全、参数提示、就地看改动、查找条、终端的退出条、通知、标签选择
	floatDialog                  // 对话框、命令面板
)

// floatSpecs 是三档的圆角和阴影：往下多少、糊多开、浅色和深色各多浓。
var floatSpecs = [...]struct{ radius, y, blur, light, dark float32 }{
	floatTip:    {ctlRadius, 2, 8, 0.2, 0.5},
	floatPanel:  {cardRadius, 4, 12, 0.18, 0.5},
	floatDialog: {dlgRadius, 12, 32, 0.22, 0.6},
}

// floatFrame 是一档浮层的边、圆角和阴影，不带底。
func floatFrame(t *wui.Theme, k floatKind) style.Attr {
	f := floatSpecs[k]
	return style.Of(style.Radius(f.radius), style.BorderWidth(1), style.BorderColor(floatLine(t)), shadow(f.y, f.blur, pick(t, f.light, f.dark)))
}

// floatLook 把 el 做成一档浮层：底、边、圆角、阴影。
func floatLook(el wui.Element, k floatKind) wui.Element {
	t := theme()
	return frostFill(el.Style(floatFrame(t, k)), overlayBg(t))
}

// tipStyle 是提示框统一的样子。整个窗口的 Tooltip 都用它（root 里 SetTooltipStyle），自己摆的提示（tooltip）也是；
// 只能给样式，所以底是不透的，不磨砂。
func tipStyle(t *wui.Theme) style.Attr {
	return style.Of(floatFrame(t, floatTip), style.Padding(4, 8), style.Background(t.Inverse), style.TextColor(t.InverseText),
		style.FontSize(noteFont), style.MaxWidth(tipMaxW))
}

// menuLook 是画在窗口里的菜单的样子（MenuLook）：和别的弹出来的一块一样。和提示一样只能给样式，不磨砂。
func menuLook(t *wui.Theme) style.Attr {
	return style.Of(floatFrame(t, floatPanel), style.Background(overlayBg(t)))
}

// tipMaxW 是提示最宽多少，再长折行。
const tipMaxW = 320

// scrimColor 是对话框底下那层遮罩：浅色 .18，深色底本来就暗、压到 .26 才看得出。
func scrimColor(t *wui.Theme) style.Color { return style.RGBA(0, 0, 0, pick[float32](t, 0.18, 0.26)) }

func shadow(y, blur, a float32) style.Attr {
	return style.Shadow(style.BoxShadow{Y: y, Blur: blur, Color: style.RGBA(0, 0, 0, a)})
}

// shadowRaised 是分段控件里选中的那段。
func shadowRaised() style.Attr { return shadow(1, 2, 0.1) }

// lowShade 是贴着内容的一层（编辑器和文件树的吸顶、分屏格的 ×）的阴影的颜色，shadowLow 是它的样式。
func lowShade(t *wui.Theme) style.Color {
	return style.RGBA(0, 0, 0, pick[float32](t, 0.12, 0.5))
}

func shadowLow(t *wui.Theme) style.Attr {
	return style.Shadow(style.BoxShadow{Y: 2, Blur: 6, Color: lowShade(t)})
}
