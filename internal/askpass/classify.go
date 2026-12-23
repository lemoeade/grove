package askpass

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Kind 是提示的种类，一种一个框。
type Kind int

const (
	Other      Kind = iota // 认不出的：标题是提示原文，一栏普通文本
	Username               // HTTPS 用户名（git 接着会问密码）
	Password               // HTTPS 密码 / 令牌
	Passphrase             // SSH 密钥口令
	HostKey                // SSH 第一次连这台主机：确认指纹（回 yes）
)

// Prompt 是认出来的提示。
type Prompt struct {
	Kind Kind
	Text string // 原文（去掉首尾空白）
	Host string // Username / Password / HostKey：如 github.com（带端口的照留）
	User string // Password：提示里带的用户名
	Key  string // Passphrase：钥匙的路径

	// HostKey：认出来的地址（host 本身就是地址、走代理不知道时是空的）、密钥类型、指纹，和认识的几句之外 ssh 还说了的
	// （这把钥匙在 known_hosts 里还有别的名字、DNS 里的记录对不对得上……，要给人看）。Finger 是空的就是没认出来，照贴原文。
	Addr, KeyType, Finger, Extra string
}

var (
	reUsername = regexp.MustCompile(`^Username for '([^']*)'`)
	rePassword = regexp.MustCompile(`^Password for '([^']*)'`)
	reKey      = regexp.MustCompile(`^Enter passphrase for (?:key )?'([^']+)'`)
	reHost     = regexp.MustCompile(`authenticity of host '([^' ]+)(?: \(([^)]*)\))?`)
	reFinger   = regexp.MustCompile(`^(\S+) key fingerprint is:? ((?:SHA256|MD5):[A-Za-z0-9+/=:]+)\.?$`)
)

// hostKeySaid 是确认指纹的提示里每次都有、不用给人看的几句的开头。
var hostKeySaid = []string{"The authenticity of host ", "This key is not known by any other names", "Are you sure you want to continue connecting"}

// Classify 认 git（credential 的 Username for / Password for）和 OpenSSH（Enter passphrase for key、
// 第一次连主机的 yes/no）的提示；LC_ALL=C，提示是英文的。
func Classify(text string) Prompt {
	p := Prompt{Text: strings.TrimSpace(text)}
	// 先匹配具体的凭据提示（Username / Password / Passphrase），再认主机指纹，
	// 防止恶意 URL 或密钥路径里夹带 "(yes/no" 被误判为 HostKey。
	switch {
	case reUsername.MatchString(p.Text):
		p.Kind = Username
		p.Host, _ = urlHost(reUsername.FindStringSubmatch(p.Text)[1])
	case rePassword.MatchString(p.Text):
		p.Kind = Password
		p.Host, p.User = urlHost(rePassword.FindStringSubmatch(p.Text)[1])
	case reKey.MatchString(p.Text):
		p.Kind = Passphrase
		p.Key = reKey.FindStringSubmatch(p.Text)[1]
	case strings.Contains(p.Text, "(yes/no"):
		p.Kind = HostKey
		if m := reHost.FindStringSubmatch(p.Text); m != nil {
			p.Host = m[1]
			if m[2] != m[1] && !strings.HasPrefix(m[2], "<") { // <no hostip for proxy command>
				p.Addr = m[2]
			}
		}
		p.KeyType, p.Finger, p.Extra = hostKey(p.Text)
	}
	return p
}

// hostKey 从确认指纹的提示里抠出密钥类型和指纹，extra 是剩下的话；没有指纹那一行（或者不止一行）时都是空的。
func hostKey(text string) (kind, finger, extra string) {
	var rest []string
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimRight(l, " \r")
		if m := reFinger.FindStringSubmatch(l); m != nil {
			if finger != "" {
				return "", "", ""
			}
			kind, finger = m[1], m[2]
			continue
		}
		if strings.TrimSpace(l) != "" && !slices.ContainsFunc(hostKeySaid, func(s string) bool { return strings.HasPrefix(l, s) }) {
			rest = append(rest, l)
		}
	}
	if finger == "" {
		return "", "", ""
	}
	return kind, finger, strings.Join(rest, "\n")
}

// urlHost 是 git 提示里那个地址的主机和用户名（https://user@github.com → github.com、user）；解析不了就原样当主机。
func urlHost(s string) (host, user string) {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return s, ""
	}
	if u.User != nil {
		user = u.User.Username()
	}
	return u.Host, user
}

// Title 是认不出的提示当标题用的样子：去掉末尾的冒号和空白。
func (p Prompt) Title() string {
	return strings.TrimRight(p.Text, ": \t")
}
