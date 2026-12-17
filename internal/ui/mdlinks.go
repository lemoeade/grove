package ui

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是预览里链接的右键菜单和悬停提示：网址、#标题、相对的文件。

// lineSuffixStart 返回 s 末尾 ":行" 或 ":行:列" 后缀的起始下标；没有返回 -1。
func lineSuffixStart(s string) int {
	cut := func(s string) int { // s 末尾 ":数字" 的起始下标
		rest := strings.TrimRight(s, "0123456789")
		if rest == s || !strings.HasSuffix(rest, ":") {
			return -1
		}
		return len(rest) - 1
	}
	at := cut(s)
	if at > 0 {
		if line := cut(s[:at]); line >= 0 {
			return line
		}
	}
	return at
}

// hasPrefixFold 是 s 以 prefix 开头（不分大小写）。
func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

// mdLinkRawPath 把本地文件链接剥掉 file:、#片段、?查询、:行:列并解 %xx；网址、#标题、其它协议返回 false。
func mdLinkRawPath(u string) (string, bool) {
	if u == "" || u[0] == '#' {
		return "", false
	}
	isFile := false
	if i := strings.IndexAny(u, ":/?#"); i > 1 && u[i] == ':' { // 冒号在路径、#片段里的不是协议
		if hasPrefixFold(u, "file:") {
			isFile = true
		} else if lineSuffixStart(u[i:]) != 0 {
			return "", false
		}
	}
	p := u
	if isFile {
		if hasPrefixFold(p, "file://") {
			p = p[len("file://"):]
		} else {
			p = p[len("file:"):]
		}
	}
	p, _, _ = strings.Cut(p, "#")
	p, _, _ = strings.Cut(p, "?")
	if strings.IndexByte(p, '%') >= 0 {
		if s, err := url.PathUnescape(p); err == nil {
			p = s
		}
	}
	if k := lineSuffixStart(p); k >= 0 {
		p = p[:k]
	}
	if p == "" {
		return "", false
	}
	return p, true
}

// mdLinkPath 是链接指向的本地文件（相对 d 所在的目录，去掉 #片段、?查询、:行:列）；网址、#标题不是。
func mdLinkPath(d *docs.Doc, u string) (string, bool) {
	p, ok := mdLinkRawPath(u)
	if !ok {
		return "", false
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(d.Dir(), filepath.FromSlash(p))
	}
	return filepath.Clean(p), true
}

// linkMenu 是链接 u 的右键菜单：打开、复制链接；本地文件还有复制路径、在访达中显示；后面是选中文字的拷贝、全选。
func (m *mdPane) linkMenu(wm *wui.Menu, u string) {
	mn := &wuiMenu{m: wm, h: m.h}
	mn.Item(i18n.T("打开链接")).Do(func() { m.md.MarkdownLink(m.d, u) })
	mn.Item(i18n.T("复制链接")).Do(func() { m.win.Proc.CopyText(u) })
	if p, ok := mdLinkPath(m.d, u); ok {
		_, err := os.Stat(p)
		mn.Item(i18n.T("复制路径")).Do(func() { m.win.Proc.CopyText(p) })
		mn.Item(i18n.T("在访达中显示")).Disabled(err != nil).Do(func() {
			if err := m.win.Hooks().ShowPath(p); err != nil {
				m.acts.Fail(i18n.T("在访达中显示失败"), err)
			}
		})
	}
	wm.Separator()
	wm.EditItems()
}

// mdLinkPreview 是停在链接上时的提示：本地文件显示它在仓库里的路径，找不到的说一声；网址、#标题只显示地址（mygo 默认的）。
// 建链接的时候就要它，提示只在显示的时候才画：拼路径、stat 都留在画提示的函数里，不显示就不碰磁盘。
// stat 看文件在不在（os.Stat；测试给数次数的）。
func mdLinkPreview(d *docs.Doc, stat func(string) (os.FileInfo, error), dest string) func(wui.Element) {
	raw, ok := mdLinkRawPath(dest)
	if !ok {
		return nil
	}
	return func(tip wui.Element) {
		p := raw
		if !filepath.IsAbs(p) {
			p = filepath.Join(d.Dir(), filepath.FromSlash(p))
		}
		p = filepath.Clean(p)
		show := p
		if d.Root != "" {
			if rel, err := filepath.Rel(d.Root, p); err == nil && !strings.HasPrefix(rel, "..") {
				show = filepath.ToSlash(rel)
			}
		}
		if home, err := os.UserHomeDir(); err == nil && show == p && strings.HasPrefix(p, home+string(filepath.Separator)) {
			show = "~" + p[len(home):]
		}
		if k := lineSuffixStart(dest); k >= 0 {
			show += dest[k:]
		}
		_, err := stat(p)
		tip.Style(tipStyle(theme()), style.MaxWidth(480))
		wui.Column().Style(style.Gap(2)).Children(func() {
			wui.Text(show)
			if err != nil {
				wui.Text(i18n.T("找不到这个文件")).Style(style.TextColor(style.Palette.Danger))
			}
		})
	}
}
