package git

import (
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/textenc"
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

// FuzzReplaceLines 模糊测试按行换：不 panic；没有改动时原样，换出来的行数对得上；补丁有 diff 头，没差别时是空的。
func FuzzReplaceLines(f *testing.F) {
	f.Add("a.txt", "a\nb\nc\n", "B\n", 1, 2, 0, 1)
	f.Add("foo b/bar.txt", "a\r\nb", "a\r\nb\r\nc", 2, 2, 2, 3)
	f.Add(`we"ird\path`, "", "x\n", 0, 1, 0, 2)
	f.Add("trail ", "line1\rline2\r\n", "NEW", 0, 1, 0, 1)
	f.Fuzz(func(t *testing.T, path, old, with string, start, end, from, to int) {
		if same, ok := ReplaceLines([]byte(old), []byte(with)); !ok || string(same) != old {
			t.Fatalf("没有改动时 %q 成了 %q", old, same)
		}
		out, ok := ReplaceLines([]byte(old), []byte(with), LineEdit{Start: start, End: end, From: from, To: to})
		if !ok {
			return
		}
		// 都删光了也还有一行空的
		if got, want := len(textenc.SplitLines(string(out))), max(1, len(textenc.SplitLines(old))-(end-start)+to-from); got != want {
			t.Errorf("%q 的 [%d, %d) 换成 %q 的 [%d, %d) 成了 %q：%d 行，要 %d 行", old, start, end, with, from, to, out, got, want)
		}
		if p := Patch(path, []byte(old), out); strings.HasPrefix(p, "diff --git ") == (old == string(out)) {
			t.Errorf("%q → %q 的补丁 %q", old, out, p)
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
