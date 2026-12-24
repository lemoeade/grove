package langclient

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"

	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
)

// declText：参数折行的声明连着取、去掉末尾的 {、去掉共同缩进；上面紧挨着的行注释、块注释、跳过注解；
// 隔了空行的注释不算；Python 取声明后面的文档字符串。
func TestDeclText(t *testing.T) {
	for _, c := range []struct {
		name, src, ext string
		line           int
		code, doc      string
	}{
		{"行注释", "package x\n\n// Sum 加起来。\n// 第二行。\nfunc Sum(a int) int {\n", ".go", 4,
			"func Sum(a int) int", "Sum 加起来。\n第二行。"},
		{"参数折行", "\t// Join 拼。\n\tfunc Join(a string,\n\t\tb string) string {\n\t\treturn a\n", ".go", 1,
			"func Join(a string,\n\tb string) string", "Join 拼。"},
		{"块注释和注解", "/**\n * 这是文档。\n * 第二行\n */\n@Override\npublic void run() {\n", ".java", 5,
			"public void run()", "这是文档。\n第二行"},
		{"单行块注释", "/* 简短 */\nint f(void);\n", ".c", 1, "int f(void);", "简短"},
		{"一行写完的函数体", "func A() int { return 1 }\n", ".go", 0, "func A() int", ""},
		{"参数里的大括号", "func F(x struct{ a int }) {\n", ".go", 0, "func F(x struct{ a int })", ""},
		{"隔空行", "// 别的注释\n\nfunc g() {}\n", ".go", 2, "func g()", ""},
		{"Python 文档字符串", "def area(w,\n         h):\n    \"\"\"算面积。\n\n    w、h 是边长。\n    \"\"\"\n", ".py", 0,
			"def area(w,\n         h):", "算面积。\n\nw、h 是边长。"},
		{"Python 单行文档字符串", "# 不是这个\ndef f():\n    '''一行。'''\n", ".py", 1, "def f():", "一行。"},
		{"Python 没有文档字符串用注释", "# 上面的注释\ndef f():\n    pass\n", ".py", 1, "def f():", "上面的注释"},
		{"Rust 属性", "/// 文档\n#[inline]\npub fn f() {\n", ".rs", 2, "pub fn f()", "文档"},
	} {
		code, doc := declText(strings.Split(c.src, "\n"), c.line, c.ext)
		if code != c.code || doc != c.doc {
			t.Errorf("%s：\n%q %q\n应为\n%q %q", c.name, code, doc, c.code, c.doc)
		}
	}
}

// 索引很大、声明在一个快 1 MiB 的文件末尾：悬停按名字查、只读声明附近那段、同一版文件不再读盘，
// 一千次也很快；文件改了重读。
func TestHoverBigIndex(t *testing.T) {
	alpha, beta, gamma, _ := testutil.ThreeRepos(t)
	alpha.Write("main.go", "package main\n\nfunc main() {\n\tDeep()\n}\n")
	alpha.Commit("go")
	var big strings.Builder
	big.WriteString("package beta\n\n")
	for i := 0; big.Len() < 900<<10; i++ {
		fmt.Fprintf(&big, "// 填充 %d：只是注释，没有符号。\n", i)
	}
	big.WriteString("\n// Deep 在文件最后。\nfunc Deep() {}\n")
	beta.Write("big.go", big.String())
	beta.Commit("go")
	h, lm := newHost(t, alpha.Root, beta.Root, gamma.Root)
	d := h.open(h.repos[0], "main.go")
	off := d.Buf.Offset(text.Pos{Line: 3, Col: 2})
	h.wait("建索引", func() bool { return lm.HoverAt(d, off) != nil && !lm.defPending() })

	// 再塞进 4000 个文件 × 50 个符号
	ix := &h.st.syms
	r := h.repos[2]
	for i := range 4000 {
		syms := make([]symEntry, 50)
		for j := range syms {
			syms[j] = symEntry{Name: fmt.Sprintf("sym%d_%d", i, j), Kind: outline.Func, Line: int32(j)}
		}
		abs := filepath.Join(r.Root, fmt.Sprintf("fake/f%d.go", i))
		ix.files[abs] = &symFile{r: r, rel: fmt.Sprintf("fake/f%d.go", i), syms: syms}
		ix.count += len(syms)
	}
	ix.byName = nil

	// 第一次重建按名字的表（二十万个符号），不算在下面一千次里
	if got := lm.HoverAt(d, off); got == nil || got.Code != "func Deep()" {
		t.Fatalf("Deep：%+v", got)
	}
	// 量进程用掉的 CPU 时间（testutil.CPUTime）：CI 的机器忙时墙上时间慢三倍多，量不出新旧之分
	start, cpu := time.Now(), testutil.CPUTime(t)
	for range 1000 {
		got := lm.HoverAt(d, off)
		if got == nil || got.Code != "func Deep()" || got.Doc.Text != "Deep 在文件最后。" || !strings.HasPrefix(got.Loc, "beta/big.go:") {
			t.Fatalf("Deep：%+v", got)
		}
	}
	if el := testutil.CPUTime(t) - cpu; el > testutil.Budget(300*time.Millisecond) { // 按名字查、读盘有缓存是几十毫秒，比一遍整个索引、每次读整个文件要一秒多
		t.Errorf("悬停 1000 次用了 %v CPU（墙上 %v）", el, time.Since(start))
	}

	// 文件改了（大小变了）：重读，给新的注释
	beta.Write("big.go", strings.Replace(big.String(), "// Deep 在文件最后。", "// Deep 改过了，还在最后。", 1))
	if got := lm.HoverAt(d, off); got == nil || got.Doc.Text != "Deep 改过了，还在最后。" {
		t.Errorf("改了以后：%+v", got)
	}
}

// 查找引用时搜索的"包含"：同一种语言的扩展名。
func TestReferenceGlobs(t *testing.T) {
	if referenceGlobs("Makefile") != "" || referenceGlobs("a.rs") != "*.rs" {
		t.Errorf("包含：%q %q", referenceGlobs("Makefile"), referenceGlobs("a.rs"))
	}
	// 点文件（.zshrc、.env）也算没有扩展名：不限，不是只搜 *.zshrc；.eslintrc.js 是 JS
	for name, want := range map[string]string{".zshrc": "", "dir/.env": "", ".eslintrc.js": "*.js,*.jsx"} {
		if got := referenceGlobs(name); !strings.HasPrefix(got, want) || want == "" && got != "" {
			t.Errorf("%s 的包含：%q", name, got)
		}
	}
}

// readAround：FIFO 立刻返回 nil，不阻塞；超长的单行只读到上限。
func TestReadAroundBounded(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo.go")
	testutil.Fifo(t, fifo)
	done := make(chan []string)
	go func() { lines, _ := readAround(fifo, 0); done <- lines }()
	select {
	case lines := <-done:
		if lines != nil {
			t.Errorf("readAround FIFO 应返回 nil，实际 %v", lines)
		}
	case <-time.After(testutil.Budget(2 * time.Second)):
		t.Fatal("readAround 在 FIFO 上阻塞超时")
	}
	long := filepath.Join(dir, "longline.go")
	if err := os.WriteFile(long, []byte(strings.Repeat("x", 400<<10)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lines, at := readAround(long, 0)
	if len(lines) < 1 || at != 0 || len(lines[0]) > 256<<10 {
		t.Fatalf("readAround 超长单行未封顶：len(lines)=%d at=%d lineLen=%d", len(lines), at, len(lines[0]))
	}
}

// 没开着的文件照编辑器的规矩读：不是 UTF-8 的（GBK、UTF-16）解码，单独的 \r 也是换行。以前悬停里的注释是乱码，
// UTF-16 的当成二进制，只用 \r 换行的整个文件算一行、声明都在第一行。
func TestHoverDecodesDisk(t *testing.T) {
	const src = "#include <stdio.h>\n\n// 计算两个整数的总和，出错时返回负数。\nint total(int a, int b) {\n\treturn a + b;\n}\n"
	gbk, err := simplifiedchinese.GBK.NewEncoder().String(src)
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"utf8":  src,
		"gbk":   gbk,
		"utf16": string(textenc.Encode(src, textenc.UTF16LE)),
		"cr":    strings.ReplaceAll(src, "\n", "\r"),
		"crlf":  strings.ReplaceAll(src, "\n", "\r\n"),
	} {
		t.Run(name, func(t *testing.T) {
			alpha, beta, gamma, _ := testutil.ThreeRepos(t)
			alpha.Write("main.c", "int main() {\n\ttotal(1, 2);\n}\n")
			alpha.Write("total.c", body)
			alpha.Commit("c")
			h, lm := newHost(t, alpha.Root, beta.Root, gamma.Root)
			d := h.open(h.repos[0], "main.c")
			off := d.Buf.Offset(text.Pos{Line: 1, Col: 2})
			var got *Hover
			h.wait("建索引", func() bool { got = lm.HoverAt(d, off); return got != nil && !lm.defPending() })
			if got.Code != "int total(int a, int b)" || got.Doc.Text != "计算两个整数的总和，出错时返回负数。" || got.Loc != "alpha/total.c:4" {
				t.Errorf("悬停 %+v", got)
			}
		})
	}
}
