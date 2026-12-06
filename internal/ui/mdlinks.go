package ui

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是预览里链接的右键菜单和悬停提示：网址、#标题、相对的文件。

// lineSuffixStart 返回 s 末尾 ":行" 或 ":行:列" 后缀的起始下标；没有返回 -1（零分配替代正则 :\d+(:\d+)?$）。
func lineSuffixStart(s string) int {
	j := len(s)
	for j > 0 && s[j-1] >= '0' && s[j-1] <= '9' {
		j--
	}
	if j == len(s) || j == 0 || s[j-1] != ':' {
		return -1
	}
	pos := j - 1
	k := pos
	for k > 0 && s[k-1] >= '0' && s[k-1] <= '9' {
		k--
	}
	if k < pos && k > 0 && s[k-1] == ':' {
		pos = k - 1
	}
	return pos
}

// hasPrefixFoldASCII 不分配地判断 s 是否以全小写 ASCII 前缀 prefix 开头。
func hasPrefixFoldASCII(s, prefix string) bool {
	if len(s) < len(prefix) {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != prefix[i] {
			return false
		}
	}
	return true
}

// mdLinkRawPath 把本地文件链接剥掉 file:、#片段、?查询、:行:列并解 %xx；网址、#标题、其它协议返回 false。
// 外网 URL（https://、mailto:、#anchor）在稳态帧走零分配快路径。
func mdLinkRawPath(u string) (string, bool) {
	if u == "" || u[0] == '#' {
		return "", false
	}
	isFile := false
	if i := strings.IndexByte(u, ':'); i > 1 {
		if hasPrefixFoldASCII(u, "file:") {
			isFile = true
		} else if !filepath.IsAbs(u) && lineSuffixStart(u[i:]) != 0 {
			return "", false
		}
	}
	p := u
	if isFile {
		if hasPrefixFoldASCII(p, "file://") {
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

// mdLinkMenu 是链接的右键菜单：打开、复制链接；本地文件还有复制路径、在访达中显示；后面是选中文字的拷贝、全选。
func mdLinkMenu(proc *app.Process, host *app.Host, fail func(title string, err error), markdownLink func(d *docs.Doc, u string), d *docs.Doc, m *wui.Menu, u string) {
	if m.Item(i18n.T("打开链接")).Chosen() {
		markdownLink(d, u)
	}
	if m.Item(i18n.T("复制链接")).Chosen() {
		proc.CopyText(u)
	}
	if p, ok := mdLinkPath(d, u); ok {
		_, err := os.Stat(p)
		if it := m.Item(i18n.T("复制路径")); it.Chosen() {
			proc.CopyText(p)
		}
		it := m.Item(i18n.T("在访达中显示"))
		if err != nil {
			it.Disabled(true)
		}
		if it.Chosen() {
			if err := host.ShowPath(p); err != nil {
				fail(i18n.T("在访达中显示失败"), err)
			}
		}
	}
	m.Separator()
	m.EditItems()
}

// mdLinkPreview 是停在链接上时的提示：本地文件显示它在仓库里的路径，找不到的说一声；网址、#标题只显示地址（mygo 默认的）。
// 每一帧每个链接都调它，提示只在显示的时候才画：路径拼接、stat 和算显示路径都留在画提示的函数里，不显示就不碰磁盘也不分配路径。
// stat 看文件在不在（os.Stat；测试给数次数的）。
func mdLinkPreview(d *docs.Doc, stat func(string) (os.FileInfo, error), c *wui.Context, dest string) func(wui.Element) {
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
		t := c.Theme()
		tipStyle(t, tip).MaxWidth(480)
		tip.Children(func() {
			wui.Column(c).Gap(2).Children(func() {
				wui.Text(c, show)
				if err != nil {
					wui.Text(c, i18n.T("找不到这个文件")).TextColor(t.Danger)
				}
			})
		})
	}
}
