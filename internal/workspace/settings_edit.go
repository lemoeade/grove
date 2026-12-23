package workspace

import (
	"slices"
	"strings"
)

// 改设置时用的有名字的改法：值要换算、要整理（去空白、拆行）、表格一样的几项（自建的 Git 网站、其他配置、格式化 / 检查命令）
// 一行一行地改，都在这里。设置窗口不碰 Settings 的字段：一项一个值的走设置表（settings_schema.go，那里的 Set 也调这些），
// 表格走这些带下标（或语言名）的方法；改完照样调 SettingsChanged。

// SetLang 改界面语言（Langs 之一；"" 是没选过，按应用的默认，不认的值换回 ""）。
func (s *Settings) SetLang(v string) {
	if !slices.Contains(Langs, v) {
		v = ""
	}
	s.Lang = v
}

// SetFrost 改浮层底色盖的百分数（越界、等于默认的存成 0）。
// 只整理这一项：整体 Clamp 会顺手把终端配置表里还没填完的行丢掉。
func (s *Settings) SetFrost(pct int) {
	if pct < 50 || pct > 100 || pct == DefaultFrost {
		pct = 0
	}
	s.Frost = pct
}

// SetZoom 改界面缩放的百分数：夹到 ZoomSteps 的两头之间，100 存成 0。
func (s *Settings) SetZoom(pct int) {
	pct = min(max(pct, ZoomSteps[0]), ZoomSteps[len(ZoomSteps)-1])
	if pct == 100 {
		pct = 0
	}
	s.Zoom = pct
}

// SetHistoryDays 改本地历史留几天（HistoryDayOpts 之一；等于默认或不认的值存成 0）。
func (s *Settings) SetHistoryDays(n int) {
	if n == DefaultHistoryDays || !slices.Contains(HistoryDayOpts, n) {
		n = 0
	}
	s.HistoryDays = n
}

// SetScrollback 改终端回滚的 MB 数（越界存成 0，即默认）。
func (s *Settings) SetScrollback(mb int) {
	if mb < 0 || mb > 1000 {
		mb = 0
	}
	s.Scrollback = mb
}

// SetLSPIdle 改语言服务器闲置多少分钟后停掉（越界的存成 0，即默认）。
// 和 SetFrost 一样只整理这一项。
func (s *Settings) SetLSPIdle(min int) {
	if min < 0 || min > MaxLSPIdle {
		min = 0
	}
	s.LSPIdle = min
}

// AddWebHost 在“自建的 Git 网站”表末尾加一行。
func (s *Settings) AddWebHost(host, kind string) {
	s.WebHosts = append(s.WebHosts, WebHost{Host: host, Kind: kind})
}

// RemoveWebHost 拿掉“自建的 Git 网站”表第 i 行；越界不动。
func (s *Settings) RemoveWebHost(i int) {
	if i >= 0 && i < len(s.WebHosts) {
		s.WebHosts = slices.Delete(s.WebHosts, i, i+1)
	}
}

// SetWebHost 改第 i 行的主机名，整理成存的样子：去掉两头空白、小写；越界不动。
func (s *Settings) SetWebHost(i int, host string) {
	if i >= 0 && i < len(s.WebHosts) {
		s.WebHosts[i].Host = strings.ToLower(strings.TrimSpace(host))
	}
}

// SetWebHostKind 改第 i 行的风格（WebKinds 之一；越界或不认的风格不动）。
func (s *Settings) SetWebHostKind(i int, kind string) {
	if i >= 0 && i < len(s.WebHosts) && slices.Contains(WebKinds, kind) {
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

// SetProfileName 改第 i 个终端配置的名字（存的就是敲的：设置窗口里边敲边存，Profiles 用时才去空白）。
func (s *Settings) SetProfileName(i int, name string) {
	if i >= 0 && i < len(s.TermProfiles) {
		s.TermProfiles[i].Name = name
	}
}

// SetProfileShell 改第 i 个终端配置的命令（同上，不整理）。
func (s *Settings) SetProfileShell(i int, shell string) {
	if i >= 0 && i < len(s.TermProfiles) {
		s.TermProfiles[i].Shell = shell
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

// SetFormatter 改格式化表里 lang 这种语言的命令。cmd 空着而这种语言有内置默认（hasDefault）时拿掉这一项，回到默认；
// 没有内置默认的空着也留一行（设置窗口里刚加的语言）。
func (s *Settings) SetFormatter(lang, cmd string, hasDefault bool) {
	setToolCmd(&s.Formatters, lang, cmd, hasDefault)
}

// RemoveFormatter 从格式化表里拿掉 lang 这种语言。
func (s *Settings) RemoveFormatter(lang string) { delete(s.Formatters, lang) }

// SetLinter 改检查表里 lang 这种语言的命令，规矩同 SetFormatter。
func (s *Settings) SetLinter(lang, cmd string, hasDefault bool) {
	setToolCmd(&s.Linters, lang, cmd, hasDefault)
}

// RemoveLinter 从检查表里拿掉 lang 这种语言。
func (s *Settings) RemoveLinter(lang string) { delete(s.Linters, lang) }

// setToolCmd 是 SetFormatter / SetLinter 共用的：m 是那张表（还没有就建）。
func setToolCmd(m *map[string]string, lang, cmd string, hasDefault bool) {
	if *m == nil {
		*m = map[string]string{}
	}
	if cmd == "" && hasDefault {
		delete(*m, lang)
	} else {
		(*m)[lang] = cmd
	}
}
