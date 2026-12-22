package git

import (
	"bytes"
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/textenc"
)

// 块级的补丁在临时仓库里真的交给 git apply：暂存一块（--cached）后索引就是"索引套上这一块"，
// 丢弃一块（-R）后工作区就是"工作区去掉这一块"，取消暂存一块（--cached -R）同理；
// 包括文件头尾、没有末尾换行、CRLF、带空格和中文的文件名。
func TestHunkPatchApplies(t *testing.T) {
	t.Parallel()
	ten := func(edit func([]string) []string) string {
		var l []string
		for i := 1; i <= 10; i++ {
			l = append(l, "第 "+string(rune('0'+i%10))+" 行")
		}
		return strings.Join(edit(l), "\n") + "\n"
	}
	same := func(l []string) []string { return l }
	for _, tc := range []struct {
		name, path, old, new string
		// 块在 diff 视图里的位置：旧的 a0..a1 换成新的 b0..b1
		a0, a1, b0, b1 int
	}{
		{"中间改一行", "a.txt", ten(same), ten(func(l []string) []string { l[4] = "改了"; return l }), 4, 5, 4, 5},
		{"开头插两行", "a.txt", ten(same), ten(func(l []string) []string { return append([]string{"x", "y"}, l...) }), 0, 0, 0, 2},
		{"末尾删一行", "a.txt", ten(same), ten(func(l []string) []string { return l[:9] }), 9, 10, 9, 9},
		{"补上末尾换行", "a.txt", "a\nb", "a\nb\n", 1, 2, 1, 3},
		{"去掉末尾换行", "a.txt", "a\nb\n", "a\nb", 1, 3, 1, 2},
		{"CRLF", "w.txt", "a\r\nb\r\nc\r\n", "a\r\nB\r\nc\r\n", 1, 2, 1, 2},
		{"文件名有空格和中文", "目录 x/文 件.md", ten(same), ten(func(l []string) []string { l[0] = "头"; return l }), 0, 1, 0, 1},
		{"空文件加内容", "e.txt", "", "一\n二\n", 0, 1, 0, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := testutil.NewRepo(t, "hunk")
			r.Write(tc.path, tc.old)
			r.Commit("初始")
			r.Write(tc.path, tc.new)

			// 暂存这一块：索引（= old）套上新的那几行
			want, ok := ReplaceLines([]byte(tc.old), []byte(tc.new), LineEdit{tc.a0, tc.a1, tc.b0, tc.b1})
			if !ok {
				t.Fatal("行号超出范围")
			}
			if string(want) != tc.new {
				t.Fatalf("只有一块时暂存后应和工作区一样: %q", want)
			}
			if out, err := RunOp(context.Background(), r.Root, Patch(tc.path, []byte(tc.old), want), "apply", "--cached", "-"); err != nil {
				t.Fatalf("暂存这一块: %v\n%s\n补丁:\n%s", err, out, Patch(tc.path, []byte(tc.old), want))
			}
			if got := string(Blob(r.Root, "", tc.path)); got != tc.new {
				t.Errorf("暂存后索引 %q，要 %q", got, tc.new)
			}

			// 取消暂存这一块：索引（= new）去掉这一块
			back, _ := ReplaceLines([]byte(tc.new), []byte(tc.old), LineEdit{tc.b0, tc.b1, tc.a0, tc.a1})
			if out, err := RunOp(context.Background(), r.Root, Patch(tc.path, back, []byte(tc.new)), "apply", "--cached", "-R", "-"); err != nil {
				t.Fatalf("取消暂存这一块: %v\n%s", err, out)
			}
			if got := string(Blob(r.Root, "", tc.path)); got != tc.old {
				t.Errorf("取消暂存后索引 %q，要 %q", got, tc.old)
			}

			// 丢弃这一块：工作区（= new）去掉这一块
			if out, err := RunOp(context.Background(), r.Root, Patch(tc.path, back, []byte(tc.new)), "apply", "-R", "-"); err != nil {
				t.Fatalf("丢弃这一块: %v\n%s", err, out)
			}
			if got, _ := os.ReadFile(filepath.Join(r.Root, tc.path)); string(got) != tc.old {
				t.Errorf("丢弃后工作区 %q，要 %q", got, tc.old)
			}
		})
	}
}

// 两块改动只暂存第二块：索引里只有第二块，第一块还留在未暂存里；工作区在读 diff 之后又被改过、
// 上下文对不上时，丢弃会失败而不是乱改。
func TestHunkPatchOneOfTwo(t *testing.T) {
	t.Parallel()
	r := testutil.NewRepo(t, "hunk")
	var l []string
	for i := 0; i < 20; i++ {
		l = append(l, "行"+string(rune('a'+i)))
	}
	old := strings.Join(l, "\n") + "\n"
	l[2], l[15] = "改 c", "改 p"
	nw := strings.Join(l, "\n") + "\n"
	r.Write("f.txt", old)
	r.Commit("初始")
	r.Write("f.txt", nw)

	staged, _ := ReplaceLines([]byte(old), []byte(nw), LineEdit{15, 16, 15, 16})
	patch := Patch("f.txt", []byte(old), staged)
	if strings.Contains(patch, "改 c") || strings.Count(patch, "\n@@ ") != 1 {
		t.Errorf("补丁应只有第二块:\n%s", patch)
	}
	if out, err := RunOp(context.Background(), r.Root, patch, "apply", "--cached", "-"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := testutil.GitOut(t, r.Root, "diff", "--cached", "--stat"); !strings.Contains(got, "1 insertion(+), 1 deletion(-)") {
		t.Errorf("索引里应只有一块: %s", got)
	}
	if got := testutil.GitOut(t, r.Root, "diff", "-U0"); !strings.Contains(got, "+改 c") || strings.Contains(got, "改 p") {
		t.Errorf("未暂存里应只剩第一块: %s", got)
	}

	// 读 diff 之后别处把第 1 块附近改了：丢弃第一块的补丁对不上，git apply 失败，文件不动
	back, _ := ReplaceLines([]byte(nw), []byte(old), LineEdit{2, 3, 2, 3})
	stale := Patch("f.txt", back, []byte(nw))
	l[1] = "别处改的"
	moved := strings.Join(l, "\n") + "\n"
	r.Write("f.txt", moved)
	if _, err := RunOp(context.Background(), r.Root, stale, "apply", "-R", "-"); err == nil {
		t.Error("上下文对不上时应失败")
	}
	if got, _ := os.ReadFile(filepath.Join(r.Root, "f.txt")); string(got) != moved {
		t.Error("失败时文件不该被改")
	}
}

func TestHunkPatchFormat(t *testing.T) {
	t.Parallel()
	if p := Patch("a", []byte("x\n"), []byte("x\n")); p != "" {
		t.Errorf("一样时应为空: %q", p)
	}
	got := Patch(`we"ird`, []byte("a\nb\nc\n"), []byte("a\nB\nc\n"))
	want := "diff --git \"a/we\\\"ird\" \"b/we\\\"ird\"\n--- \"a/we\\\"ird\"\n+++ \"b/we\\\"ird\"\n@@ -1,3 +1,3 @@\n a\n-b\n+B\n c\n"
	if got != want {
		t.Errorf("补丁\n%s\n要\n%s", got, want)
	}
}

// 几处改动的补丁先 git apply --check --cached、再真的打到索引上，结果就是要的那份：隔得远的两处是两块、近的并成一块。
func TestPatchHunks(t *testing.T) {
	t.Parallel()
	twenty := ""
	for i := 1; i <= 20; i++ {
		twenty += "行" + string(rune('a'+i-1)) + "\n"
	}
	edit := func(pairs ...string) string { return strings.NewReplacer(pairs...).Replace(twenty) }
	for _, tc := range []struct {
		name, old, want string
		hunks           int
	}{
		{"隔得远的两处", twenty, edit("行b\n", "改 b\n", "行p\n", ""), 2},
		{"隔得近的并成一块", twenty, edit("行b\n", "改 b\n", "行f\n", "插 1\n插 2\n行f\n"), 1},
		{"中间正好隔六行的并成一块", twenty, edit("行b\n", "改 b\n", "行i\n", ""), 1},
		{"中间隔七行的是两块", twenty, edit("行b\n", "改 b\n", "行j\n", ""), 2},
		{"前面的块多了几行，后面的块行号跟着挪", twenty, edit("行b\n", "行b\n1\n2\n3\n", "行p\n", "改 p\n"), 2},
		{"开头插、结尾删", "a\nb\nc\n", "0\na\nb\n", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := testutil.NewRepo(t, "lines")
			r.Write("f.txt", tc.old)
			r.Commit("初始")
			patch := Patch("f.txt", []byte(tc.old), []byte(tc.want))
			if n := strings.Count("\n"+patch, "\n@@ "); n != tc.hunks {
				t.Errorf("应有 %d 块，有 %d:\n%s", tc.hunks, n, patch)
			}
			if out, err := RunOp(context.Background(), r.Root, patch, "apply", "--check", "--cached", "-"); err != nil {
				t.Fatalf("--check: %v\n%s\n补丁:\n%s", err, out, patch)
			}
			if out, err := RunOp(context.Background(), r.Root, patch, "apply", "--cached", "-"); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if got := string(Blob(r.Root, "", "f.txt")); got != tc.want {
				t.Errorf("索引里是 %q，要 %q\n补丁:\n%s", got, tc.want, patch)
			}
		})
	}
}

// ReplaceLines 按 Diff 视图的行号算（\r\n、单独的 \r、\n 都是换行，以换行结尾的文件最后还有一个空行）：只换掉、只插入、只删掉、
// 换到没有换行的末尾；原来的最后一行后面接上别的行时补的是那一行前面的换行，换到末尾的那一行不留换行。
func TestReplaceLines(t *testing.T) {
	t.Parallel()
	one := func(start, end, from, to int) []LineEdit { return []LineEdit{{start, end, from, to}} }
	for _, tc := range []struct {
		text, with string
		edits      []LineEdit
		want       string
		ok         bool
	}{
		{"a\nb\nc\n", "x\ny\n", one(1, 2, 0, 2), "a\nx\ny\nc\n", true},
		{"a\nb\nc\n", "x\n", one(1, 1, 0, 1), "a\nx\nb\nc\n", true},
		{"a\nb\nc\n", "", one(0, 2, 0, 0), "c\n", true},
		{"a\nb\n", "x", one(2, 3, 0, 0), "a\nb", true},
		{"a\nb", "x\n", one(2, 2, 0, 2), "a\nb\nx\n", true},
		{"a\r\nb\r\n", "x\r\n", one(0, 1, 0, 1), "x\r\nb\r\n", true},
		{"a", "x", one(0, 1, 0, 0), "", true},
		{"", "x\n", one(0, 1, 0, 2), "x\n", true},
		{"", "x\n", one(0, 0, 0, 1), "x\n", true}, // 空的一行还在
		{"", "x\n", one(0, 0, 0, 2), "x\n", true}, // 空的当一行也没有
		{"a\r\nb\r\n", "a\r\nb", one(2, 3, 2, 2), "a\r\nb", true},
		{"a\r\nb", "a\r\nb\r\n", one(2, 2, 2, 3), "a\r\nb\r\n", true},
		{"a\rb\nc", "a\rB\nc", one(1, 2, 1, 2), "a\rB\nc", true},
		{"a\rb\rc\r", "", one(1, 2, 0, 0), "a\rc\r", true},
		{"a\nb\nc", "a\nb\nc\r\nd", one(3, 3, 3, 4), "a\nb\nc\r\nd", true},                       // 多数行是 \n，d 前面的是 \r\n
		{"a\r\nb\r\nc", "B", one(0, 2, 0, 1), "B\r\nc", true},                                    // B 后面没有换行，补 c 前面的
		{"a\r\nb\r\nc", "X\nY", []LineEdit{{0, 1, 0, 1}, {3, 3, 1, 2}}, "X\nb\r\nc\nY", true},    // 两处
		{"a\r\nb\r\nc", "x", one(3, 3, 0, 1), "a\r\nb\r\nc\r\nx", true},                          // x 前面没有别的行，照多数行的
		{"1\n2\n3\n", "x\ny\n", []LineEdit{{1, 1, 0, 1}, {1, 1, 1, 2}}, "1\nx\ny\n2\n3\n", true}, // 接着插在一处
		{"a\rb", "a\n\nb", one(1, 1, 1, 2), "a\r\rb", true},                                      // 空行的 \n 不和前面的 \r 并成一个
		{"a\n", "x", one(1, 3, 0, 1), "", false},
		{"a\n", "x", one(-1, 1, 0, 1), "", false},
		{"a\n", "x", one(1, 0, 0, 1), "", false},
		{"a\n", "x", one(0, 1, 0, 2), "", false},
		{"a\n", "x", one(0, 1, 1, 0), "", false},
		{"a\nb\nc\n", "", []LineEdit{{0, 2, 0, 0}, {1, 2, 0, 0}}, "", false}, // 重叠
		{"a\nb\nc\n", "", []LineEdit{{2, 3, 0, 0}, {0, 1, 0, 0}}, "", false}, // 排错了
	} {
		got, ok := ReplaceLines([]byte(tc.text), []byte(tc.with), tc.edits...)
		if ok != tc.ok || string(got) != tc.want {
			t.Errorf("ReplaceLines(%q, %q, %v) = %q %v，要 %q %v", tc.text, tc.with, tc.edits, got, ok, tc.want, tc.ok)
		}
	}
}

// UTF-16 的按解码后的行换，编回原来的样子；一边是 UTF-16 一边不是、解不完整的换不了。
func TestReplaceLinesUTF16(t *testing.T) {
	t.Parallel()
	for _, enc := range []textenc.Encoding{textenc.UTF16LE, textenc.UTF16BE, textenc.UTF16LENoBOM, textenc.UTF16BENoBOM} {
		raw := func(s string) []byte { return textenc.EncodeUTF16(s, enc) }
		old, nw := raw("a 上\r\nb 不\r\nc\r\n"), raw("a 上\r\nB 不上\r\nC\r\n")
		if got, ok := ReplaceLines(old, nw, LineEdit{1, 2, 1, 2}); !ok || !bytes.Equal(got, raw("a 上\r\nB 不上\r\nc\r\n")) {
			t.Errorf("%s：%q %v", enc, got, ok)
		}
		if got, ok := ReplaceLines(nil, nw, LineEdit{0, 0, 0, 4}); !ok || !bytes.Equal(got, nw) {
			t.Errorf("%s 空的整个换成新的：%q %v", enc, got, ok)
		}
		if got, ok := ReplaceLines(old, nil, LineEdit{0, 4, 0, 0}); !ok || len(got) != 0 {
			t.Errorf("%s 整个删掉：%q %v", enc, got, ok)
		}
		if got, ok := ReplaceLines([]byte("a\nb\n"), nw, LineEdit{1, 2, 1, 2}); ok {
			t.Errorf("%s 换进 UTF-8 的：%q", enc, got)
		}
	}
	if got, ok := ReplaceLines([]byte("\xff\xfea\x00\n\x00b"), []byte("\xff\xfea\x00\n\x00"), LineEdit{0, 1, 0, 1}); ok {
		t.Errorf("少半个字的：%q", got)
	}
}

// Patch 的补丁 git 打得上、打完就是 to：头尾有没有换行、重复的行、空行、CRLF。
func TestHunkPatchLineEnds(t *testing.T) {
	t.Parallel()
	r := testutil.NewRepo(t, "hunkapply")
	for _, tc := range [][2]string{
		{"one\n", ""},
		{"a\nb", "a\nb\n"},
		{"a\nb\n", "a\nb"},
		{"a\nb", "a\nb\nc"},
		{"a\nb\nc", "a\nb"},
		{"a\nxb\nc\n", "a\nyb\nc\n"},
		{"a\n\nc\n", "a\nc\n"},
		{"a\nc\n", "a\n\nc\n"},
		{"a\nb\nc", "a\nb\nd\nc"},
		{"b\n", "ab\n"},
		{"a\r\nb\r\nc\r\n", "a\r\nB\r\nc\r\n"},
		{"1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n", "1\n2\n3\n4\nX\nY\n6\n7\n8\n9\n10\n"},
		{"1\n2\n3\n4\n5\n6\n7\n8\n9\n10", "1\n2\n3\n4\n5\n6\n7\n8\n9\nX"},
		{"x\nx\nx\nx\nx\n", "x\nx\ny\nx\nx\n"},
	} {
		r.Write("f.txt", tc[0])
		patch := Patch("f.txt", []byte(tc[0]), []byte(tc[1]))
		if out, err := RunOp(context.Background(), r.Root, patch, "apply", "-"); err != nil {
			t.Errorf("%q → %q：%v %s\n%s", tc[0], tc[1], err, out, patch)
			continue
		}
		if got, _ := os.ReadFile(filepath.Join(r.Root, "f.txt")); string(got) != tc[1] {
			t.Errorf("%q → %q 打成了 %q", tc[0], tc[1], got)
		}
	}
}

// 路径里有 " b/"、以空格结尾、有引号和制表符的，补丁头加引号转义，git apply 打得上。
func TestPatchSpecialPath(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"foo b/bar.txt", "trail ", "we\"ird\\\t.txt"} {
		t.Run(path, func(t *testing.T) {
			r := testutil.NewRepo(t, "path")
			r.Write(path, "a\nb\n")
			r.Commit("init")
			patch := Patch(path, []byte("a\nb\n"), []byte("a\nB\n"))
			if out, err := RunOp(context.Background(), r.Root, patch, "apply", "--cached", "-"); err != nil {
				t.Fatalf("git apply 失败：%v\n%s\n补丁:\n%s", err, out, patch)
			}
			if got := string(Blob(r.Root, "", path)); got != "a\nB\n" {
				t.Errorf("结果 %q", got)
			}
		})
	}
	if p := patchName("a/", "foo b/bar.txt"); p != `"a/foo b/bar.txt"` {
		t.Errorf("含 ' b/' 应加引号：%s", p)
	}
	if p := patchName("a/", "trail "); p != `"a/trail "` {
		t.Errorf("尾随空格应加引号：%s", p)
	}
}

// 随机的两份文字（行会重复，有 \r、\r\n，末尾有没有换行）：补丁 git 打得上，打完就是要的那份。
func TestPatchRandom(t *testing.T) {
	t.Parallel()
	r := testutil.NewRepo(t, "random")
	rng := rand.New(rand.NewSource(5))
	doc := func() string {
		var b strings.Builder
		for n := rng.Intn(25); n > 0; n-- {
			b.WriteString([]string{"a", "b", "c", "", "d\re"}[rng.Intn(5)] + []string{"\n", "\n", "\r\n"}[rng.Intn(3)])
		}
		return b.String() + []string{"", "e"}[rng.Intn(2)]
	}
	var patches strings.Builder
	want := map[string]string{}
	for i := range 300 { // 一次打完：一个个打太慢
		name, old, nw := fmt.Sprintf("%d.txt", i), doc(), doc()
		if old == "" || nw == "" { // 空补丁里 git 当是新加、删掉的文件，另有测试
			continue
		}
		r.Write(name, old)
		patches.WriteString(Patch(name, []byte(old), []byte(nw)))
		want[name] = nw
	}
	if out, err := RunOp(context.Background(), r.Root, patches.String(), "apply", "--whitespace=nowarn", "-"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for name, nw := range want {
		if got, _ := os.ReadFile(filepath.Join(r.Root, name)); string(got) != nw {
			t.Errorf("%s 打成了 %q，要 %q", name, got, nw)
		}
	}
}
