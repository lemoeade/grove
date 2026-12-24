// Package gmd 是 Grove 自己画的 Markdown 视图（预览标签、旁边的预览、<details> 里嵌套的那几段）：
// 解析照旧用 mygo 的 ui/markdown/parser，排版和画只用 mygo 公开的界面接口（Column / Row / Grid、RichText、Painter）；
// HTML 块有自己的 HTML + CSS 排版（html.go：<style>、class、style=、grid、flex、边框、底色），像 VS Code 的预览那样画出来。
// 不认 Grove 的主题和 internal/ui：样子由 markdown.Theme 给，文案由 Options.Strings 给。
//
// 段落、列表、表格、代码块的画法改自 mygo 的 ui/markdown（MIT，见 resources/licenses/mygo.txt），去掉了流式显示（Reveal）、
// 提及 / 引用（Resolve）和链接图标这些 Grove 不用的。
package gmd

import (
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// InlineObject 是段落里由调用方画的一块（行内公式）：和 mygo 的同一个类型，钩子两边共用。
type InlineObject = markdown.InlineObject

// Options 是 View 的选项。字段照 mygo 的 markdown.Options 起名，只是代码块的钩子拿 gmd 自己的 CodeBlockView；
// 另外多了 CSS、Image 和 Strings。
type Options struct {
	// Theme 是样子：nil 时用窗口主题的 markdown.DefaultTheme，没写的（零值）也从它取。
	Theme *markdown.Theme
	// Extensions 是 CommonMark 之外认的语法：0 是 parser.Default。
	Extensions parser.Extensions

	// LinkMenu 给链接的右键菜单加项（拷贝路径、在访达里显示）；#标题 和脚注的链接不用它。
	LinkMenu func(m *wui.Menu, url string)
	// OnLink 接点链接；nil 时 http / https / mailto 照 wui.Link 开，#标题 滚过去，别的不管。
	OnLink func(url string)
	// CodeLink 让行内代码成链接（`src/app.go` 这种找得到的路径）：给出地址和 true。
	CodeLink func(code string) (dest string, ok bool)
	// CodeLinkVer 可选：CodeLink 决议结果的版本号。视图跟着它读的信号走，号变了才把有行内代码的段落重查一遍；
	// 没给的话要等 Refresh。
	CodeLinkVer func() uint64
	// Preview 给链接一个悬停的预览卡：返回往卡里画东西的函数，nil 是没有（照常显示地址）。
	Preview func(dest string) func(tip wui.Element)
	// Image 取图片（在主线程上调，读好了 ok 为 true，读不出来 err 不为空；还在读返回 false）。排版时问一遍，画的时候再问一遍
	// 拿像素：视图只记图的大小，像素留多少、挤掉哪些归调用方的缓存。它读的信号变了会再问一遍，不用信号的调用方读好了调 Refresh。
	// w、h 是版面上照多大算（DIP，像素可以比它少）。
	Image func(url string) (src wui.ImageSource, w, h float32, err error, ok bool)
	// ImageVer 可选：有图读好了、可能换了就变的信号。给了它，视图只跟着它再问露在窗口里的图，看不见的不问
	// （问了就算刚用过，调用方的缓存分不出哪些在看）。
	ImageVer func()
	// ImageError 说图 url 为什么读不出来（写在占位的那一小块里）；nil 或返回空串时只画图标和说明。
	ImageError func(url string, err error) string
	// OnImage 在画出一张读好了的图时告诉调用方：el 是它的元素（没了的话 el 失效），url 是源码里写的地址。
	OnImage func(el wui.Element, url string)
	// Menu 往视图自己的右键菜单最上面加几项（ShareSelection 的视图没有自己的菜单，归选区的主人）。
	Menu func(menu *wui.Menu)

	// CodeBlock 接手代码块的画法，Code 按语言接手（"mermaid"）；DefaultCodeBlock 是不接手时的样子。
	// 钩子在块建的时候跑一次，代码改了要跟着变的在绑定里读 b.Code()。
	CodeBlock func(b *CodeBlockView)
	Code      map[string]func(b *CodeBlockView)
	// Math 画 $$…$$ 的块，InlineMath 把 $…$ 变成段落里的一块（没好返回 false，照 TeX 显示）。
	Math       func(tex string)
	InlineMath func(tex string, size float32) (InlineObject, bool)
	// Block 先看每一块，接手了返回 true（只有图片的段落、带记号的块……）。块变了、它读的信号变了、Refresh 以后再问一遍，
	// 上一遍做的元素换掉。
	Block func(d *parser.Document, i int) bool

	// Original 可选：src 是调用方整理过再给的时，把它（或其中的几块）换回原来写的，复制为 Markdown 时用。
	Original func(md string) string

	// ShareSelection：这个视图嵌在另一个 Selectable 的容器里（<details> 的正文、大文件的一段），和外面共用选区，
	// 自己不再 Selectable、不接复制。
	ShareSelection bool

	// TextWidth 是字最宽排到多少，靠左：段落、标题、分隔线、公式、没排版的 HTML；列表、引用里的字扣掉缩进，右边线是同一条。
	// 代码块也是这么宽，最长的一行放不下才跟着变宽；表格、图片和用了表格、grid、flex 的 HTML 用满一栏。0 不限。
	TextWidth float32

	// Backdrop 是视图底下的颜色，盖在代码上面的语言名要用；零值是窗口主题的 Background。
	Backdrop Color

	// CSS 是全文的样式表（DocCSS 收的 HTML 块里所有的 <style>）：HTML 块按它、再加上块里自己的 <style> 排。
	CSS string

	// Strings 是视图里的几句文案（Grove 给译好的），空的用英文。
	Strings Strings

	rev *wui.Signal[int]
}

// revision 是 Refresh 动的信号，用它的视图都跟着。只在主线程上用。
func (o *Options) revision() *wui.Signal[int] {
	if o.rev == nil {
		o.rev = wui.NewSignal(0)
	}
	return o.rev
}

// Refresh 让用这份选项的视图重新看一遍选项：Theme、CSS 换了，CodeLink、InlineMath、Image、Block 的答案变了。
// 视图是建一次、之后跟着信号走的，直接改字段它不知道。只在主线程上、事件里调。
func (o *Options) Refresh() { o.revision().Update(func(n int) int { return n + 1 }) }

// Strings 是视图里写的字。
type Strings struct {
	Copy, Copied, CopyCode, CopyAsMarkdown, Image, Code, Details string
}

func (s *Strings) or(v, def string) string {
	if v != "" {
		return v
	}
	return def
}
