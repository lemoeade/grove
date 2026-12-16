package git

import (
	"strings"
	"testing"
)

// FuzzParseWeb 模糊测试远程地址解析：不 panic，且返回 OK 时 Base 必须带合法前缀且无空白。
func FuzzParseWeb(f *testing.F) {
	for _, s := range []string{
		"https://github.com/egoist/mygo.git",
		"https://user:pass@github.com/o/r",
		"git@github.com:o/r.git",
		"ssh://git@[::1]:2222/o/r.git",
		"https://[::1]:8443/o/r.git",
		"https://bad host/o/r",
		"git@:o/r.git",
		"user@org@gitlab.com:a/b/c.git?x=1#y",
		"file:///tmp/a/b.git",
		`C:\repo\x.git`,
		"",
		":::",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, remote string) {
		w := ParseWeb(remote)
		if !w.OK() {
			return
		}
		if w.Host == "" || (!strings.HasPrefix(w.Base, "https://") && !strings.HasPrefix(w.Base, "http://")) {
			t.Errorf("非法 Web：remote=%q → %+v", remote, w)
		}
		if strings.ContainsAny(w.Host, " \t\r\n") {
			t.Errorf("Host 含空白：remote=%q → %+v", remote, w)
		}
	})
}

// FuzzLinesPatch 模糊测试补丁生成：不 panic，对有效编辑总能产出含 diff --git 头的补丁。
func FuzzLinesPatch(f *testing.F) {
	f.Add("a.txt", "a\nb\nc\n", 1, 2, "B\n")
	f.Add("foo b/bar.txt", "a\r\nb", 2, 2, "c")
	f.Add(`we"ird\path`, "", 0, 0, "x\n")
	f.Add("trail ", "line1\r\nline2\r\n", 0, 1, "NEW")
	f.Fuzz(func(t *testing.T, path, old string, start, end int, with string) {
		var w []string
		if with != "" {
			w = Lines([]byte(with))
		}
		p := LinesPatch(path, Lines([]byte(old)), []LineEdit{{Start: start, End: end, With: w}})
		if p != "" && !strings.HasPrefix(p, "diff --git ") {
			t.Errorf("补丁缺少 diff 头：%q", p)
		}
	})
}

// FuzzReadStatusParse 模糊测试 porcelain v2 状态解析：任何字节流都不 panic，且各分组计数之和等于 len(Changes)。
func FuzzReadStatusParse(f *testing.F) {
	f.Add([]byte("# branch.oid 0123456789abcdef0123456789abcdef01234567\x00# branch.head main\x00# branch.ab +1 -2\x00"))
	f.Add([]byte("# branch.oid 0123456789abcdef0123456789abcdef01234567\x00# branch.head (detached)\x00"))
	f.Add([]byte("1 .M N... 100644 100644 100644 aaa bbb a.txt\x002 RM N... 100644 100644 100644 aaa bbb R100 new.txt\x00old.txt\x00"))
	f.Add([]byte("u UU SC.. 160000 160000 160000 160000 a b c sub\x00? dir/\x00! ign\x00"))
	f.Add([]byte("2 \x001 \x00u \x00? "))
	f.Fuzz(func(t *testing.T, out []byte) {
		st := parseStatus(out)
		if st.Conflicts+st.Staged+st.Unstaged+st.Untracked != len(st.Changes) {
			t.Errorf("分组计数之和 (%d+%d+%d+%d) != len(Changes) (%d)",
				st.Conflicts, st.Staged, st.Unstaged, st.Untracked, len(st.Changes))
		}
	})
}
