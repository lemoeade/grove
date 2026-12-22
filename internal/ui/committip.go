package ui

import (
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
)

// 这个文件是一次提交的悬停卡片：历史里的一行、blame 装订线、行内 blame 和状态栏的 blame 都弹这一张。

// commitTipDelay 是指针在历史的一行上停多久才弹卡片。
const commitTipDelay = 500 * time.Millisecond

// commitTipTheme 是历史列表外面的一层：停 commitTipDelay 就弹，换一行重新等。卡片有几行高，顺着列表往下挪时跟着换会一直盖住下面的行。
func commitTipTheme() wui.Element {
	c := wui.Current()
	return wui.Themed(func() *wui.Theme {
		th := *c.Theme()
		th.TooltipDelay, th.TooltipWarm = commitTipDelay, -1
		return &th
	}).Style(style.Background(style.Transparent), style.Grow(1), style.MinHeight(0))
}

// commitAbout 是卡片上写的：完整的标题；谁、什么时候、哪个 agent（所有仓库时前面是仓库名）；分支和标签；短哈希。
type commitAbout struct {
	title         string
	repo          string
	author, email string
	at            time.Time
	agent         string
	refs          []tipRef
	short         string
	hint          string // 点了会怎样
}

// tipRef 是卡片上的一个分支 / 标签，名字写全。
type tipRef struct {
	icon *wui.SVG
	name string
	twin bool // 同名的远程分支也在这里
}

// tipRefs 是仓库 r 的提交上的 refs 在卡片里怎么写。
func tipRefs(r *app.Repo, refs []string) []tipRef {
	var out []tipRef
	for _, x := range foldRefs(r, refs) {
		v := tipRef{icon: iconBranch, name: x.name, twin: x.twin != ""}
		if _, ok := remoteBranch(r, x.name); ok {
			v.icon = iconCloud
		} else if tag, ok := strings.CutPrefix(x.name, "tag: "); ok {
			v.icon, v.name = iconTag, tag
		}
		out = append(out, v)
	}
	return out
}

// aboutBlame 是 blame 的那次提交。
func aboutBlame(cm *git.BlameCommit) commitAbout {
	return commitAbout{title: cm.Summary, author: cm.Author, email: cm.Email, at: cm.Time, short: cm.Short}
}

// meta 是作者后面那一截："昨天 10:00 · Claude"。
func (v commitAbout) meta(day time.Time) string {
	s := dayLabel(v.at, day) + " " + v.at.Local().Format("15:04")
	if v.agent != "" {
		s += " · " + v.agent
	}
	return s
}

// text 是卡片上的字连成的几行，给读屏念。
func (v commitAbout) text(day time.Time) string {
	if v.title == "" {
		return ""
	}
	ls := []string{v.title}
	if v.repo != "" {
		ls = append(ls, v.repo)
	}
	ls = append(ls, v.author+" · "+v.meta(day))
	for _, x := range v.refs {
		ls = append(ls, x.name)
	}
	ls = append(ls, v.short)
	if v.hint != "" {
		ls = append(ls, v.hint)
	}
	return strings.Join(ls, "\n")
}

// commitTipPad 是卡片里面的留白和最宽多少。
func commitTipPad() style.Attr {
	return style.Of(style.Padding(8, 12), style.Gap(4), style.MaxWidth(tipMaxW))
}

// commitTipBody 画卡片里的字。foot 画最后一行（行内 blame 的三个链接），nil 是只写短哈希。
func commitTipBody(v commitAbout, day *wui.Memo[time.Time], foot func()) {
	muted := style.Of(style.FontSize(noteFont), style.TextColor(style.Palette.TextMuted))
	wui.Text(v.title).Style(style.FontSize(bodyFont), style.FontWeight(600), style.TextColor(style.Palette.Text), style.Shrink(1))
	if v.repo != "" {
		wui.Text(v.repo).Style(muted, oneLine())
	}
	wui.Row().Style(style.MinWidth(0)).Children(func() {
		who := wui.Text(v.author).Style(muted, oneLine(), style.Shrink(1))
		if v.email != "" {
			who.Tooltip(v.email)
		}
		wui.Text(func() string { return " · " + v.meta(day.Get()) }).Style(muted, style.SingleLine(true), style.NoShrink(true))
	})
	if len(v.refs) > 0 {
		wui.Row().Style(style.Wrap(true), style.GapX(12), style.GapY(4), style.MinWidth(0)).Children(func() {
			for _, x := range v.refs {
				wui.Row().Style(style.Gap(4), style.Align(style.Center), style.MinWidth(0), style.MaxWidth(style.Percent(100))).Children(func() {
					wui.Icon(x.icon).Style(style.FontSize(iconInline), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
					wui.Text(x.name).Style(muted, oneLine())
					if x.twin {
						wui.Icon(iconCloud).Style(style.FontSize(iconInline), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
					}
				})
			}
		})
	}
	if foot != nil {
		foot()
		return
	}
	wui.Text(v.short).Style(style.FontSize(capFont), style.Font(mono()), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
	if v.hint != "" {
		wui.Text(v.hint).Style(muted)
	}
}

// commitTip 给 el 装上提交的悬停卡片。about 只在指针在它上面（over）时才问，没有要说的返回零值。
// left 不是 nil 时（历史的一行）卡片在行的下方，从 left（标题那一列）起；窗口底下放不下时翻到上方。
func commitTip(el wui.Element, day *wui.Memo[time.Time], over func() bool, left func() float32, about func() commitAbout) {
	v := func() commitAbout {
		if !over() {
			return commitAbout{}
		}
		return about()
	}
	if left != nil {
		el.TooltipPlacement(wui.Placement{Side: wui.SideBottom, Align: style.Start, Offset: treeTipGap})
	}
	wui.TooltipBase(el, read(func() string { return v().text(day.Get()) }), func(panel wui.Element) {
		is := wui.Untrack(v)
		if is.title == "" {
			return
		}
		panel.Role(wui.RoleNone)
		if left != nil {
			panel.Style(style.PaddingLeft(wui.Untrack(left)))
		}
		floatLook(wui.Column().Role(wui.RoleTooltip).Style(commitTipPad()), floatPanel).Children(func() { commitTipBody(is, day, nil) })
	})
}
