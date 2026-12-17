package langclient

import (
	"slices"
	"strings"
	"testing"
)

func TestWordMatch(t *testing.T) {
	for _, tc := range []struct {
		w, low   string
		head, ok bool
	}{
		{"Handler", "", true, true},
		{"Handler", "han", true, true},
		{"han", "han", true, true},
		{"ha", "han", false, false},
		{"exchangeChannel", "han", false, true},
		{"exchangeChannel", "exn", false, true},
		{"$jqueryVar", "$jq", true, true},
		{"变量Handler", "变量h", true, true},
		{"我的变量", "变量", false, true},
		{"ÜberCode", "über", true, true},
		{"foo123", "o3", false, true},
		{"foo", "z", false, false},
	} {
		if head, ok := wordMatch(tc.w, tc.low); head != tc.head || ok != tc.ok {
			t.Errorf("wordMatch(%q, %q) = %v, %v，应为 %v, %v", tc.w, tc.low, head, ok, tc.head, tc.ok)
		}
	}
}

func TestScanWords(t *testing.T) {
	long := strings.Repeat("x", wordMaxBytes+1)
	s := "cut0 $varName 123num foo变量_1 ab _ok " + long + " tailCut"
	for _, tc := range []struct {
		cut  bool
		want []string
	}{
		{true, []string{"$varName", "foo变量_1", "_ok"}},
		{false, []string{"cut0", "$varName", "foo变量_1", "_ok", "tailCut"}},
	} {
		var got []string
		scanWords(s, tc.cut, tc.cut, func(w string, at int) {
			if s[at:at+len(w)] != w {
				t.Errorf("%q 的起点不对：%d", w, at)
			}
			got = append(got, w)
		})
		if !slices.Equal(got, tc.want) {
			t.Errorf("头尾切开 = %v：%q，应为 %q", tc.cut, got, tc.want)
		}
	}
}
