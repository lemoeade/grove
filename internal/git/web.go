package git

import (
	"net"
	"net/url"
	"strconv"
	"strings"
)

// WebKind 是托管网页的风格：提交、文件、行的地址怎么拼。
type WebKind string

const (
	WebGitHub    WebKind = "github"
	WebGitLab    WebKind = "gitlab"
	WebBitbucket WebKind = "bitbucket"
	WebGitea     WebKind = "gitea"   // 含 Forgejo、codeberg.org
	WebGeneric   WebKind = "generic" // 不认识的主机：按 GitHub 的路径布局
)

// Web 是一个仓库的网页（从远程地址推出来）。零值表示没有远程，或远程不是网页能开的地址（本地路径、file://）。
type Web struct {
	Kind WebKind
	Host string // 小写主机名（https 远程带着端口），设置里"自建的 Git 网站"按它查
	Base string // https://github.com/owner/repo
}

// OK 是有网页可开。
func (w Web) OK() bool { return w.Kind != "" }

// Site 是菜单里"在 … 打开"的名字：GitHub / GitLab / Bitbucket / Gitea（Codeberg、Forgejo 照写），通用的是主机名。
func (w Web) Site() string {
	switch w.Kind {
	case WebGitHub:
		return "GitHub"
	case WebGitLab:
		return "GitLab"
	case WebBitbucket:
		return "Bitbucket"
	case WebGitea:
		switch {
		case w.Host == "codeberg.org":
			return "Codeberg"
		case strings.Contains(w.Host, "forgejo"):
			return "Forgejo"
		}
		return "Gitea"
	}
	return w.Host
}

// With 换成 k 的风格（设置里给这台主机指定的）；k 空或没有网页时不变。
func (w Web) With(k WebKind) Web {
	if w.OK() && k != "" {
		w.Kind = k
	}
	return w
}

// KindOf 按主机名认风格：github.com、主机名里带 gitlab、bitbucket.org、主机名里带 gitea / forgejo / codeberg，别的都算通用。
func KindOf(host string) WebKind {
	host = strings.ToLower(host)
	switch {
	case host == "github.com":
		return WebGitHub
	case strings.Contains(host, "gitlab"):
		return WebGitLab
	case host == "bitbucket.org":
		return WebBitbucket
	case strings.Contains(host, "gitea") || strings.Contains(host, "forgejo") || strings.Contains(host, "codeberg"):
		return WebGitea
	}
	return WebGeneric
}

// notOwners 是 github.com 上第一段不是用户、组织名的页（设置、市场……）。
var notOwners = map[string]bool{"about": true, "apps": true, "collections": true, "enterprise": true, "explore": true, "features": true,
	"login": true, "marketplace": true, "notifications": true, "orgs": true, "search": true, "settings": true, "sponsors": true,
	"stars": true, "topics": true, "trending": true, "users": true}

// RepoOfPage 是从浏览器里复制来的地址 page 所在仓库的地址，拿去克隆：GitHub 的 owner/repo/ 后面的（tree/main、pull/3……）、
// GitLab 的 /-/ 后面的、问号和 # 后面的去掉，写成 .git 结尾；没写 https:// 的 github.com/…、gitlab.com/… 补上。
// 已经是仓库地址的、别的网站的、不在仓库里的页照原样给回来。
func RepoOfPage(page string) string {
	s := page
	if low := strings.ToLower(s); strings.HasPrefix(low, "github.com/") || strings.HasPrefix(low, "gitlab.com/") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" {
		return page
	}
	kind := KindOf(strings.TrimPrefix(strings.ToLower(u.Hostname()), "www."))
	path := strings.Trim(u.EscapedPath(), "/")
	repo, _, inside := strings.Cut(path, "/-/") // 自建的 GitLab 主机名里不一定有 gitlab，这一段只有它写
	if kind == WebGitHub {
		seg := strings.Split(path, "/")
		if len(seg) < 2 || notOwners[strings.ToLower(seg[0])] {
			return page
		}
		repo, inside = seg[0]+"/"+seg[1], len(seg) > 2
	}
	known := kind == WebGitHub || kind == WebGitLab
	if !strings.Contains(repo, "/") || !inside && (!known || s == page && u.RawQuery == "" && u.Fragment == "") {
		return page
	}
	u.RawQuery, u.Fragment, u.RawFragment = "", "", ""
	base := *u
	base.Path, base.RawPath = "", ""
	return base.String() + "/" + strings.TrimSuffix(repo, ".git") + ".git"
}

// WebFromRemotes 是 origin（没有就第一个远程）的网页。
func WebFromRemotes(remotes []Remote) Web {
	if len(remotes) == 0 {
		return Web{}
	}
	pick := remotes[0]
	for _, r := range remotes {
		if r.Name == "origin" {
			pick = r
			break
		}
	}
	u := pick.URL
	if u == "" {
		u = pick.Push
	}
	return ParseWeb(u)
}

// ParseWeb 从远程地址（https://、ssh://、git@host:owner/repo 的 scp 写法）推出网页，风格按主机名认（KindOf）。
// ssh / scp 写法的端口和用户名丢掉（网页在 https 的默认端口上）；https 的端口留着、用户名密码丢掉；
// http 远程的网页也是 http。GitLab 子组 owner/group/repo 整段保留。
func ParseWeb(remote string) Web {
	remote = strings.TrimSpace(remote)
	var host, path string
	scheme := "https"
	if strings.Contains(remote, "://") {
		// 带 scheme:// 的只走 URL 解析，失败时不落回 scp 分支（否则会把 "https" 当成主机）
		u, err := url.Parse(remote)
		if err != nil || u.Host == "" {
			return Web{}
		}
		switch strings.ToLower(u.Scheme) {
		case "https", "http":
			host, scheme = u.Host, strings.ToLower(u.Scheme)
		case "ssh", "git", "git+ssh":
			host = u.Hostname()
			if strings.Contains(host, ":") { // IPv6 字面量拼回 URL 要带方括号
				host = "[" + host + "]"
			}
		default:
			return Web{}
		}
		path = u.EscapedPath() // 不解码：Azure DevOps 的项目名里常有空格（%20）
	} else if at, rest, ok := strings.Cut(remote, ":"); ok && !strings.Contains(at, "/") && len(at) > 1 {
		// scp 写法：[user@]host:owner/repo.git（单个字母的是 Windows 盘符，不算）
		if i := strings.LastIndex(at, "@"); i >= 0 {
			host = at[i+1:]
		} else {
			host = at
		}
		if host == "" || strings.ContainsAny(host, " \t\r\n?#") {
			return Web{}
		}
		if i := strings.IndexAny(rest, "?#"); i >= 0 {
			rest = rest[:i]
		}
		path = escapePath(strings.TrimSpace(rest))
	} else {
		return Web{}
	}
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	if host == "" || !strings.Contains(path, "/") || strings.ContainsAny(host, " \t\r\n") {
		return Web{}
	}
	host = strings.ToLower(host)
	switch host {
	case "www.github.com", "ssh.github.com":
		host = "github.com"
	case "altssh.bitbucket.org":
		host = "bitbucket.org"
	}
	if strings.Contains(host, "gitlab") {
		host = strings.TrimPrefix(host, "ssh.")
	}
	return Web{Kind: KindOf(hostOnly(host)), Host: host, Base: scheme + "://" + host + "/" + path}
}

// hostOnly 是去掉端口（及 IPv6 方括号）的主机名。
func hostOnly(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
}

// Commit 是一个提交的网页。
func (w Web) Commit(hash string) string {
	switch w.Kind {
	case WebGitLab:
		return w.Base + "/-/commit/" + hash
	case WebBitbucket:
		return w.Base + "/commits/" + hash
	}
	return w.Base + "/commit/" + hash
}

// File 是 ref（提交哈希或分支名，HEAD 是默认分支）里一个文件（dir 时是目录）的网页。
func (w Web) File(ref, rel string, dir bool) string {
	ref, rel = escapePath(ref), escapePath(rel)
	switch w.Kind {
	case WebGitLab:
		if dir {
			return w.Base + "/-/tree/" + ref + "/" + rel
		}
		return w.Base + "/-/blob/" + ref + "/" + rel
	case WebBitbucket:
		return w.Base + "/src/" + ref + "/" + rel
	case WebGitea:
		if isHashPrefix(ref) && len(ref) >= 7 {
			return w.Base + "/src/commit/" + ref + "/" + rel
		}
		return w.Base + "/src/branch/" + ref + "/" + rel
	}
	if dir {
		return w.Base + "/tree/" + ref + "/" + rel
	}
	return w.Base + "/blob/" + ref + "/" + rel
}

// Lines 是 ref 里一个文件第 from–to 行（从 1 数，含两头）的网页。
func (w Web) Lines(ref, rel string, from, to int) string {
	f, t := strconv.Itoa(from), strconv.Itoa(to)
	anchor := "#L" + f
	switch {
	case w.Kind == WebBitbucket && to > from:
		anchor = "#lines-" + f + ":" + t
	case w.Kind == WebBitbucket:
		anchor = "#lines-" + f
	case w.Kind == WebGitLab && to > from:
		anchor += "-" + t
	case to > from:
		anchor += "-L" + t
	}
	return w.File(ref, rel, false) + anchor
}

// escapePath 按段转义路径（分支名里的 / 也当分段，GitHub / GitLab 都认）。
func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}
