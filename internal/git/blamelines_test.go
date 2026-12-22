package git

import (
	"context"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// blame 的行和编辑器里的是同一套：单独的 \r 也换行，UTF-16 解码以后再数行（"上" 的字节里有 0x0A），配了 textconv 的按文件原来的内容。
func TestBlameLinesAsShown(t *testing.T) {
	t.Parallel()
	utf16 := func(s string) string {
		b := []byte{0xFF, 0xFE}
		for _, r := range s { // 只有基本平面的字
			b = append(b, byte(r), byte(r>>8))
		}
		return string(b)
	}
	plain := func(s string) string { return s }
	for _, tt := range []struct {
		name          string
		first, second string
		enc           func(string) string
		want          []bool // 每一行是不是第二次提交改的
	}{
		{"单独的 CR", "a\rb\nc\nd\n", "a\rb\nc\nD\n", plain, []bool{false, false, false, true}},
		{"CRLF 和 CR 混着", "a\r\nb\rc\r\nd\r\n", "a\r\nb\rC\r\nd\r\n", plain, []bool{false, true, true, false}},
		{"UTF-16", "上\n上下\nx\ny\n", "上\n上下\nx\nY\n", utf16, []bool{false, false, false, true}},
		{"UTF-16 CRLF", "a\r\nb\r\nc\r\n", "a\r\nB\r\nc\r\n", utf16, []bool{false, true, false}},
		{"UTF-16 结尾没有换行", "a\nb", "a\nB", utf16, []bool{false, true}},
		{"CR 结尾", "a\rb\r", "a\rB\r", plain, []bool{true, true}},
		{"textconv", "a\nb\n", "a\nB\n", plain, []bool{false, true}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := testutil.NewRepo(t, "lines")
			if tt.name == "textconv" {
				r.Write(".gitattributes", "*.txt diff=conv\n")
				r.Git("config", "diff.conv.textconv", "sed p")
			}
			r.Write("f.txt", tt.enc(tt.first))
			r.Commit("one")
			r.Write("f.txt", tt.enc(tt.second))
			r.Commit("two")
			b, err := ReadBlame(context.Background(), r.Root, "", "f.txt")
			if err != nil {
				t.Fatal(err)
			}
			var got []bool
			for _, l := range b.Lines {
				got = append(got, b.Commits[l.Hash].Summary == "two")
			}
			if len(got) != len(tt.want) {
				t.Fatalf("行 %v，要 %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("行 %v，要 %v", got, tt.want)
					break
				}
			}
		})
	}
}
