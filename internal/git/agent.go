package git

import "strings"

// 这个文件认"agent 写的提交"：提交正文里有 Co-Authored-By: trailer，名字或邮箱像编码 agent。
// 右栏历史展开的提交卡片在信息行里写上 agent 的名字（Commit.Agent），头部的"只看 agent 写的"开关只留这些提交。

// agentPat 是一个 agent 的认法：words 是名字或邮箱用户名里的一个词（不分大小写，按非字母数字切开比），
// domains 是邮箱域名（等于或是它的子域名）。
type agentPat struct {
	name    string
	words   []string
	domains []string
}

// agentPats 是认得的 agent，按顺序比，先对上的算。新的 agent 加在这里。
var agentPats = []agentPat{
	{name: "Claude", words: []string{"claude"}, domains: []string{"anthropic.com"}},
	{name: "Codex", words: []string{"codex", "chatgpt"}, domains: []string{"openai.com"}},
	{name: "Copilot", words: []string{"copilot"}},
	{name: "Gemini", words: []string{"gemini", "jules"}},
	{name: "Cursor", words: []string{"cursor", "cursoragent"}, domains: []string{"cursor.com", "cursor.sh"}},
	{name: "Devin", words: []string{"devin"}, domains: []string{"cognition.ai"}},
	{name: "Aider", words: []string{"aider"}, domains: []string{"aider.chat"}},
	{name: "Amp", domains: []string{"ampcode.com"}},
	{name: "Windsurf", words: []string{"windsurf", "codeium"}, domains: []string{"codeium.com", "windsurf.com"}},
}

const coAuthoredKey = "co-authored-by"

// AgentOf 是提交正文 body 里 Co-Authored-By: trailer 认出的 agent 名字（几个 trailer 时第一个认出的），没有为空。
// trailer 的键不分大小写；普通人的 Co-Authored-By 不算。
func AgentOf(body string) string {
	if !containsFoldASCII(body, coAuthoredKey) {
		return ""
	}
	rem := body
	for len(rem) > 0 {
		line, rest, ok := strings.Cut(rem, "\n")
		if ok {
			rem = rest
		} else {
			rem = ""
		}
		k, v, hasColon := strings.Cut(strings.TrimSpace(line), ":")
		if !hasColon || !equalFoldASCII(strings.TrimSpace(k), coAuthoredKey) {
			continue
		}
		if name := agentName(v); name != "" {
			return name
		}
	}
	return ""
}

// agentName 零分配认一个 trailer 的值（"名字 <邮箱>"）。
// 单趟扫描 name 与 user 的词并按 agentPats 优先级取最靠前的命中，避免对不匹配的人名重复扫描 12 遍。
func agentName(v string) string {
	v = strings.TrimSpace(v)
	name, email := v, ""
	if i := strings.IndexByte(v, '<'); i >= 0 {
		name = v[:i]
		email = strings.TrimSuffix(strings.TrimSpace(v[i+1:]), ">")
	}
	user, domain, _ := strings.Cut(email, "@")
	best := len(agentPats)
	if domain != "" {
		for idx, p := range agentPats {
			for _, d := range p.domains {
				if domainMatches(domain, d) {
					best = idx
					break
				}
			}
			if best < len(agentPats) {
				break
			}
		}
		if best == 0 {
			return agentPats[0].name
		}
	}
	scanWords := func(s string) {
		i := 0
		for i < len(s) {
			for i < len(s) && !isASCIIAlnum(s[i]) {
				i++
			}
			start := i
			for i < len(s) && isASCIIAlnum(s[i]) {
				i++
			}
			if start == i {
				break
			}
			w := s[start:i]
			for idx := 0; idx < best; idx++ {
				for _, pw := range agentPats[idx].words {
					if len(w) == len(pw) && equalFoldASCII(w, pw) {
						best = idx
						break
					}
				}
			}
		}
	}
	scanWords(name)
	if best > 0 && user != "" {
		scanWords(user)
	}
	if best < len(agentPats) {
		return agentPats[best].name
	}
	return ""
}

// domainMatches 零分配判断 domain 是否等于 d 或是 d 的子域名（d 为小写 ASCII）。
func domainMatches(domain, d string) bool {
	if len(domain) == len(d) {
		return equalFoldASCII(domain, d)
	}
	if len(domain) > len(d) && domain[len(domain)-len(d)-1] == '.' {
		return equalFoldASCII(domain[len(domain)-len(d):], d)
	}
	return false
}

func isASCIIAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// equalFoldASCII 判断 s 是否与全小写 ASCII 串 lower 相等（零分配）。
func equalFoldASCII(s, lower string) bool {
	if len(s) != len(lower) {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lower[i] {
			return false
		}
	}
	return true
}

// containsFoldASCII 判断 s 是否包含全小写 ASCII 子串 lower（零分配快路径）。
func containsFoldASCII(s, lower string) bool {
	n := len(lower)
	if n == 0 {
		return true
	}
	if len(s) < n {
		return false
	}
	first := lower[0]
	firstUp := first
	if first >= 'a' && first <= 'z' {
		firstUp = first - ('a' - 'A')
	}
	last := lower[n-1]
	lastUp := last
	if last >= 'a' && last <= 'z' {
		lastUp = last - ('a' - 'A')
	}
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		c0 := s[i]
		if c0 != first && c0 != firstUp {
			continue
		}
		c1 := s[i+n-1]
		if c1 != last && c1 != lastUp {
			continue
		}
		if equalFoldASCII(s[i:i+n], lower) {
			return true
		}
	}
	return false
}
