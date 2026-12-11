package app

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/fonts"
	"github.com/lemoeade/grove/internal/gmd"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
)

// 这个文件是 Markdown 预览（⇧⌘V）和编辑器的显示选项（软换行 ⌥Z、空白字符、缩进、字体），
// 显示选项存在 state.json 的设置里，所有标签共用。

// TogglePreview 在当前 Markdown / SVG 标签的源码和预览之间切换；切回源码时焦点给编辑器，SVG 预览时给画布（= - 0 缩放）。
func (md MDMod) TogglePreview() {
	d := md.ed().CurrentDoc()
	if d == nil || !d.CanPreview() {
		return
	}
	d.Preview = !d.Preview
	d.Anchor = ""
	if !d.Preview || docs.IsSVG(d.Name()) {
		md.win().RequestFocus(FocusEditor)
	} else {
		md.win().DropFocus(FocusEditor)
	}
}

// MarkdownOptions 是 d 的预览选项：图片走进程级的图片缓存（ImageSource，相对文件所在的目录），链接交给 MarkdownLink。
// 第一次预览时建；换了设置里网上图片的开关重建。
func (md MDMod) MarkdownOptions(d *docs.Doc) *gmd.Options {
	m := docs.Ext(d, mdOptionsKey())
	if off := md.a.W.Shared.Settings.NoRemoteImages; m.o.Image == nil || m.remoteOff != off {
		m.remoteOff = off
		m.o = gmd.Options{
			Image:  md.ImageSource(d),
			OnLink: func(u string) { md.MarkdownLink(d, u) },
		}
	}
	return &m.o
}

// mdOptions 是标签上挂的预览选项，和建它时网上图片的开关。
type mdOptions struct {
	o         gmd.Options
	remoteOff bool
}

// mdOptionsKey 是预览选项的钥匙：和路径有关（图片、链接相对文件所在的目录），改名后重建。
func mdOptionsKey() docs.ExtKey[mdOptions] {
	return docs.ExtKey[mdOptions]{Name: "app.mdOptions", Path: true}
}

// MarkdownLink 处理预览里点的链接：#标题 滚到那个标题；http、https、mailto 用系统浏览器 / 邮件开；
// 其它的当文件路径（相对 d 所在的目录，可带 :行[:列]）在编辑器里打开，是 Markdown 就直接显示预览，
// 目录在文件树里显示。别的协议不开。
func (md MDMod) MarkdownLink(d *docs.Doc, u string) {
	switch scheme := linkScheme(u); {
	case strings.HasPrefix(u, "#"):
		d.Anchor = anchorName(u[1:])
	case scheme == "http" || scheme == "https" || scheme == "mailto":
		if !ui.SafeToOpen(u) {
			md.a.Ws.Toast = i18n.Tf("不打开这个链接：%s", u)
			return
		}
		if err := md.a.W.Host.OpenURL(u); err != nil {
			md.a.Fail(i18n.T("打开链接失败"), err)
		}
	case scheme != "" && scheme != "file":
		md.a.Ws.Toast = i18n.Tf("不打开 %s: 链接", scheme)
	default:
		p, frag, _ := strings.Cut(u, "#")
		p, _, _ = strings.Cut(p, "?")
		if scheme != "file" {
			if s, err := url.PathUnescape(p); err == nil {
				p = s
			}
		}
		if p == "" {
			return
		}
		if !md.OpenLink(d.Dir(), p) {
			md.a.Ws.Toast = i18n.Tf("找不到 %s", p)
			return
		}
		if nd := md.ed().CurrentDoc(); nd != nil && nd != d && !nd.IsChangeDiff() && docs.IsMarkdown(nd.Name()) {
			nd.Preview, nd.Anchor = true, anchorName(frag)
			md.win().DropFocus(FocusEditor)
		}
	}
}

// linkScheme 是链接的协议（小写），没有就是 ""。foo.go:12 这种带行号的路径不算协议。
func linkScheme(u string) string {
	i := strings.IndexAny(u, ":/?#")
	if i < 2 || u[i] != ':' {
		return ""
	}
	for j, c := range u[:i] {
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || j > 0 && (c >= '0' && c <= '9' || c == '+' || c == '-')
		if !ok {
			return ""
		}
	}
	if r := u[i+1:]; r != "" && r[0] >= '0' && r[0] <= '9' {
		return ""
	}
	return strings.ToLower(u[:i])
}

// anchorName 是 #后面那段解码、转小写后的样子，和 markdown.Slug 比。
func anchorName(s string) string {
	if v, err := url.PathUnescape(s); err == nil {
		s = v
	}
	return strings.ToLower(s)
}

// ToggleSoftWrap 开关当前标签的软换行（⌥Z）：只这一个标签，设置里的默认不动；切回和设置一样就又跟着设置。
func (md MDMod) ToggleSoftWrap() { md.ToggleWrapOf(md.ed().CurrentDoc()) }

// ToggleWrapOf 开关 d 的软换行（标签、Diff 的右键菜单对着的不一定是当前标签）。
func (md MDMod) ToggleWrapOf(d *docs.Doc) {
	if !canWrap(d) {
		return
	}
	on := !md.WrapOf(d)
	switch {
	case on == md.wrapDefault(d):
		d.Wrap = 0
	case on:
		d.Wrap = 1
	default:
		d.Wrap = -1
	}
}

// WrapOf 是 d 软换不换行：⌥Z 给它定过的按定的，不然按设置（Settings.Wrap）。
func (md MDMod) WrapOf(d *docs.Doc) bool {
	if d.Wrap != 0 {
		return d.Wrap > 0
	}
	return md.wrapDefault(d)
}

// wrapDefault 是设置里给 d 的软换行：默认只给 Markdown 和纯文本（Doc.Prose），"all" 都换，"off" 都不换。
func (md MDMod) wrapDefault(d *docs.Doc) bool {
	switch md.a.W.Shared.Settings.Wrap {
	case "all":
		return true
	case "off":
		return false
	}
	return d.Prose()
}

// canWrap 是 ⌥Z 对 d 有没有用：有编辑器的标签（十六进制的不折行）和文字的 Diff（图片的没有行）。
func canWrap(d *docs.Doc) bool { return d != nil && !d.Hex && (d.Buf != nil || d.DiffModel != nil) }

// ToggleStickyScroll 开关粘性滚动（view.stickyScroll；设置里存的是反面 noStickyScroll）。
func (md MDMod) ToggleStickyScroll() {
	md.a.W.Shared.Settings.NoStickyScroll = !md.a.W.Shared.Settings.NoStickyScroll
	md.a.MarkDirty()
}

// ToggleWhitespace 在"只在选中的文字里"和"全部"之间切换空白字符的显示。
func (md MDMod) ToggleWhitespace() {
	if md.a.W.Shared.Settings.Whitespace == "all" {
		md.a.W.Shared.Settings.Whitespace = ""
	} else {
		md.a.W.Shared.Settings.Whitespace = "all"
	}
	md.a.MarkDirty()
}

// EditorFont 是设置里的编辑器字体。
func (md MDMod) EditorFont() ui.Font {
	s := &md.a.W.Shared.Settings
	f := ui.Font{Family: s.EditorFont, Size: s.EditorSize}
	if f.Family == "" {
		f.Family = fonts.Mono()
	}
	if f.Size == 0 {
		f.Size = 12.5
	}
	return f
}

// EditorOptions 把设置里的软换行（WrapOf）和缩进（状态栏里给这个文件选过的优先）套到 d 的编辑器上；
// 界面每帧画编辑器前调。
func (md MDMod) EditorOptions(d *docs.Doc) {
	s := &md.a.W.Shared.Settings
	o, indent := docs.EditorOpts{SoftWrap: md.WrapOf(d)}, d.Indent
	if indent == "" {
		indent = s.Indent
	}
	switch indent {
	case "", docs.IndentAuto:
		o.TabSize, o.Indent = 0, text.IndentAuto
	case "tab":
		o.TabSize, o.Indent = 0, text.IndentTabs
	default:
		o.TabSize, _ = strconv.Atoi(indent)
		o.Indent = text.IndentSpaces
	}
	d.SetEditorOptions(o)
}

// IndentLabel 是状态栏里 d 的缩进："空格 2"、"Tab 4"。
func (md MDMod) IndentLabel(d *docs.Doc) string {
	size, tabs := md.IndentOf(d)
	if tabs {
		return fmt.Sprintf("Tab %d", size)
	}
	return i18n.Tf("空格 %d", size)
}

// indentMemo 是上次自动看出来的缩进：内容、语言没变就用它（状态栏、编辑器每帧都问）。
type indentMemo struct {
	buf  *text.Buffer
	ver  uint64
	lang *text.Language
	size int
	tabs bool
}

func indentExtKey() docs.ExtKey[indentMemo] { return docs.ExtKey[indentMemo]{Name: "app.indent"} }

// IndentOf 是 d 现在的缩进宽度、是不是用 Tab：这个文件在状态栏里选的，没选跟设置；设置是自动时看文件里用的，看不出来按语言的
// 习惯（text.Buffer.Indent，编辑器里按 Tab 打的也是它）。用 Tab 时的宽度是语言说的，不认识的语言是 4。
func (md MDMod) IndentOf(d *docs.Doc) (size int, tabs bool) {
	switch s := md.repos().DocIndent(d); s {
	case "":
		if d.Buf == nil {
			return 4, false
		}
		m := docs.Ext(d, indentExtKey())
		if v, l := d.Buf.Version(), d.Buf.Language(); m.buf != d.Buf || m.ver != v || m.lang != l {
			*m = indentMemo{buf: d.Buf, ver: v, lang: l}
			m.size, m.tabs = d.Buf.Indent()
		}
		return m.size, m.tabs
	case "tab":
		size = 4
		if d.Buf != nil {
			if n, _, _ := text.LanguageIndent(d.Buf.Language()); n > 0 {
				size = n
			}
		}
		return size, true
	default:
		size, _ = strconv.Atoi(s)
		return size, false
	}
}

// MDMod 是 Markdown 模块：预览选项、图片、链接、Mermaid 和公式（24 个方法，原来挂在 App 上）。零值不能用：从 App.MD() 拿。
type MDMod struct{ a *App }

// MD 是 Markdown 模块：预览选项、图片、链接、Mermaid 和公式。
func (a *App) MD() MDMod { return MDMod{a} }

// Markdown 模块经过下面的消费者接口用别的模块：每个接口只列它用到的方法（≤8 个），从同名的访问器拿（见 docs/architecture/app.md 的 Modules）。

// mdEdDeps 是Markdown 模块用的编辑器模块方法。
type mdEdDeps interface {
	CurrentDoc() *docs.Doc
	OpenAt(r *Repo, rel string, j docs.Jump, pin bool) *docs.Doc
	OpenFile(r *Repo, rel string, pin bool) *docs.Doc
	OpenPath(abs string) *docs.Doc
	hasCopy(d *docs.Doc) bool
	jumpIn(d *docs.Doc, j docs.Jump, same bool)
	readDoc(d *docs.Doc, fresh bool)
}

func (md MDMod) ed() mdEdDeps { return md.a.Ed() }

// mdHistDeps 是Markdown 模块用的历史模块方法。
type mdHistDeps interface {
	hideBlame(d *docs.Doc)
}

func (md MDMod) hist() mdHistDeps { return md.a.Hist() }

// mdPrefsDeps 是Markdown 模块用的设置模块方法。
type mdPrefsDeps interface {
	ZoomFactor() float32
}

func (md MDMod) prefs() mdPrefsDeps { return md.a.Prefs() }

// mdReposDeps 是Markdown 模块用的仓库模块方法。
type mdReposDeps interface {
	DocIndent(d *docs.Doc) string
}

func (md MDMod) repos() mdReposDeps { return md.a.Repos() }

// mdTreeDeps 是Markdown 模块用的文件树模块方法。
type mdTreeDeps interface {
	Reveal(r *Repo, rel string)
}

func (md MDMod) tree() mdTreeDeps { return md.a.Tree() }

// mdWinDeps 是Markdown 模块用的窗口模块方法。
type mdWinDeps interface {
	DropFocus(to FocusTarget)
	RequestFocus(to FocusTarget)
}

func (md MDMod) win() mdWinDeps { return md.a.Win() }
