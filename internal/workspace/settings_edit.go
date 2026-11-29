package workspace

import (
	"slices"
	"strings"
)

// 设置窗口改设置时用的有名字的改法：值要换算、要整理（去空白、拆行）、表里加减行的都在这里。
// 界面只把控件绑到 SettingsInput 给的字段上（一项一个绑定），别的改动走这些方法；改完照样调 SettingsChanged。

// SetLang 改界面语言（Langs 之一；"" 是跟随系统）。
func (s *Settings) SetLang(v string) { s.Lang = v }

// SetFrost 改浮层底色盖的百分数（越界、等于默认的存成 0）。
func (s *Settings) SetFrost(pct int) {
	s.Frost = pct
	s.Clamp()
}

// SetHistoryDays 改本地历史留几天（HistoryDayOpts 之一）。
func (s *Settings) SetHistoryDays(n int) { s.HistoryDays = n }

// SetScrollback 改终端回滚的 MB 数。
func (s *Settings) SetScrollback(mb int) { s.Scrollback = mb }

// SetLSPIdle 改语言服务器闲置多少分钟后停掉（越界的存成 0，即默认）。
func (s *Settings) SetLSPIdle(min int) {
	s.LSPIdle = min
	s.Clamp()
}

// AddWebHost 在“网页风格”表末尾加一行。
func (s *Settings) AddWebHost(host, kind string) {
	s.WebHosts = append(s.WebHosts, WebHost{Host: host, Kind: kind})
}

// RemoveWebHost 拿掉“网页风格”表第 i 行；越界不动。
func (s *Settings) RemoveWebHost(i int) {
	if i >= 0 && i < len(s.WebHosts) {
		s.WebHosts = slices.Delete(s.WebHosts, i, i+1)
	}
}

// TidyWebHost 把第 i 行的主机名整理成存的样子：去掉两头空白、小写。
func (s *Settings) TidyWebHost(i int) {
	if i >= 0 && i < len(s.WebHosts) {
		s.WebHosts[i].Host = strings.ToLower(strings.TrimSpace(s.WebHosts[i].Host))
	}
}

// SetWebHostKind 改第 i 行的风格（WebKinds 之一）。
func (s *Settings) SetWebHostKind(i int, kind string) {
	if i >= 0 && i < len(s.WebHosts) {
		s.WebHosts[i].Kind = kind
	}
}

// AddTermProfile 在“其他配置”表末尾加一个空配置；已经 MaxTermProfiles 个了不加，返回加没加。
func (s *Settings) AddTermProfile() bool {
	if len(s.TermProfiles) >= MaxTermProfiles {
		return false
	}
	s.TermProfiles = append(s.TermProfiles, TermProfile{})
	return true
}

// RemoveTermProfile 拿掉第 i 个终端配置；越界不动。
func (s *Settings) RemoveTermProfile(i int) {
	if i >= 0 && i < len(s.TermProfiles) {
		s.TermProfiles = slices.Delete(s.TermProfiles, i, i+1)
	}
}

// SetProfileArgs 改第 i 个终端配置的参数（已经按 shell 的规矩拆好的）。
func (s *Settings) SetProfileArgs(i int, args []string) {
	if i >= 0 && i < len(s.TermProfiles) {
		s.TermProfiles[i].Args = args
	}
}

// SetProfileEnv 改第 i 个终端配置的环境变量：text 一行一个 KEY=value，空行不要、两头空白去掉。
func (s *Settings) SetProfileEnv(i int, text string) {
	if i < 0 || i >= len(s.TermProfiles) {
		return
	}
	var env []string
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			env = append(env, l)
		}
	}
	s.TermProfiles[i].Env = env
}
