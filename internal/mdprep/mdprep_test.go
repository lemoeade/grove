package mdprep

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/lemoeade/grove/internal/testutil"
)

// prepare 第一次整理 src。
func prepare(src string) *Doc { return (*Doc)(nil).Next(src) }

func lineCount(s string) int { return strings.Count(s, "\n") }

// front matter 换成围栏代码块，行数不变；读出顶层键值、列表连起来。
func TestFrontMatter(t *testing.T) {
	src := "---\ntitle: \"Grove 指南\"\ntags: [a, b]\nauthors:\n  - 甲\n  - 乙\n---\n\n# 正文\n"
	d := prepare(src)
	if len(d.Regions) != 1 || d.Regions[0].Kind != FrontMatter || d.Regions[0].Format != "yaml" {
		t.Fatalf("regions = %+v", d.Regions)
	}
	if lineCount(d.Src) != lineCount(src) {
		t.Fatalf("行数变了：\n%s", d.Src)
	}
	want := []KV{{"title", "Grove 指南"}, {"tags", "a, b"}, {"authors", "甲, 乙"}}
	if !slices.Equal(d.Regions[0].Meta, want) {
		t.Fatalf("meta = %+v", d.Regions[0].Meta)
	}
	if d.token == "" || !strings.HasPrefix(d.Src, "```"+Lang+" 0 "+d.token+"\n") || !strings.Contains(d.Src, "\n```\n\n# 正文") {
		t.Fatalf("src = %q", d.Src)
	}
	info0 := Lang + " 0 " + d.token
	r := d.Region(info0, d.Regions[0].Code)
	if r == nil || d.Region(info0, "别的") != nil || d.Region(Lang+" 0", d.Regions[0].Code) != nil || d.Region("go", "") != nil {
		t.Fatal("Region 认错")
	}

	toml := prepare("+++\ntitle = 'x'\n[params]\ndraft = true\n+++\n正文\n")
	if len(toml.Regions) != 1 || !slices.Equal(toml.Regions[0].Meta, []KV{{"title", "x"}, {"params.draft", "true"}}) {
		t.Fatalf("toml = %+v", toml.Regions)
	}
	// 分隔线加 setext 标题不是 front matter（没有 Region 时不生成口令）
	for _, s := range []string{"---\n\n标题\n---\n", "---\n---\n", "正文\n---\na: b\n---\n"} {
		if d := prepare(s); len(d.Regions) != 0 || d.Src != s || d.token != "" {
			t.Fatalf("%q 被当成 front matter：%+v token=%q", s, d.Regions, d.token)
		}
	}
}

// 跨块的 <details>、<div align>：开头、结尾那一行换成围栏，中间原样；嵌套的同名标签配平；代码块里的不算。
func TestContainers(t *testing.T) {
	src := "# 标题\n\n<details>\n<summary>更多</summary>\n\n正文 **粗**\n\n<details><summary>里面</summary>\n\n内层\n\n</details>\n\n```\n</details>\n```\n\n</details>\n\n<div align=\"center\">\n\n![logo](logo.png)\n\n</div>\n尾\n"
	d := prepare(src)
	if lineCount(d.Src) != lineCount(src) {
		t.Fatalf("行数变了：\n%s", d.Src)
	}
	if len(d.Regions) != 2 {
		t.Fatalf("regions = %+v", d.Regions)
	}
	det, div := d.Regions[0], d.Regions[1]
	if det.Tag != "details" || det.Line != 2 || det.Open != "<details>\n<summary>更多</summary>\n" ||
		!strings.Contains(det.Body, "<details><summary>里面</summary>") || !strings.HasSuffix(det.Body, "```\n</details>\n```\n\n") {
		t.Fatalf("details = %+v", det)
	}
	if div.Tag != "div" || div.Body != "\n![logo](logo.png)\n\n" {
		t.Fatalf("div = %+v", div)
	}
	// 围栏比里面的 ``` 长
	if !strings.Contains(d.Src, "````"+Lang+" 0 "+d.token+"\n<summary>") {
		t.Fatalf("src = %q", d.Src)
	}
	// 内层单独整理
	inner := prepare(det.Body)
	if len(inner.Regions) != 1 || inner.Regions[0].Body != "\n内层\n\n" {
		t.Fatalf("inner = %+v", inner.Regions)
	}

	// 开标签紧跟在别的 HTML 后面还是同一个块，围栏写在块中间不算数（cobra 的 README：从这里往后代码和正文全反了）：
	// 从块的第一行起换，前面几行在 Before 里；紧跟在围栏、注释、段落后面的是自己的块
	for above, before := range map[string]string{
		"<hr>\n":                               "<hr>\n",
		"字\n\n<a href=x>\n<img src=y>\n</a>\n": "<a href=x>\n<img src=y>\n</a>\n",
		"<p align=center><img src=y></p>\n":    "<p align=center><img src=y></p>\n",
		"<div>\n\n里\n\n</div>\n<hr>\n":         "<hr>\n",
		"```\n<a>\n\n<b>\n```\n":               "",
		"<!--\n\n<b>\n-->\n":                   "",
		"字\n":                                  "",
	} {
		d := prepare(above + "<div align=\"center\">\n<br>\n\n正文\n\n</div>\n")
		r := d.Regions[len(d.Regions)-1]
		if r.Before != before || r.Open != "<div align=\"center\">\n<br>\n" || r.Body != "\n正文\n\n" || r.Line != lineCount(above)-lineCount(before) {
			t.Errorf("%q 后面：%+v", above, r)
		}
		md := parser.New(parser.Default)
		md.Set(d.Src)
		if last := md.Block(md.Len() - 1); last.Kind != parser.CodeBlock || d.Region(last.Info(), r.Code) == nil {
			t.Errorf("%q 后面的没认成围栏代码块：%v %q", above, last.Kind, d.Src)
		}
	}

	// 不整理的：一个块里就配平了、闭标签后面还有别的字、没有闭标签、代码块里的、缩进的
	for _, s := range []string{
		"<details><summary>a</summary>b</details>\n\n正文\n",
		"<div>\n\n正文\n\n</div> 尾巴\n",
		"<details>\n\n正文\n",
		"```html\n<details>\n\n正文\n\n</details>\n```\n",
		"  <div>\n\n正文\n\n</div>\n",
		"<!--\n<div>\n\n-->\n正文\n\n</div>\n",
	} {
		if d := prepare(s); len(d.Regions) != 0 || d.Src != s {
			t.Fatalf("%q 被整理了：%+v", s, d.Regions)
		}
	}
}

// 链接引用定义、脚注。
func TestDefsFootnotes(t *testing.T) {
	d := prepare("见 [文档][doc]。\n\n[doc]: https://example.com \"标题\"\n  [x]: /y\n```\n[no]: z\n```\n")
	if !maps.Equal(d.Defs, map[string]string{"DOC": "[doc]: https://example.com \"标题\"", "X": "[x]: /y"}) || d.Footnotes {
		t.Fatalf("defs = %q footnotes = %v", d.Defs, d.Footnotes)
	}
	if d := prepare("正文[^1]\n\n[^1]: 脚注\n"); !d.Footnotes || len(d.Defs) != 0 {
		t.Fatalf("footnotes = %v defs = %q", d.Footnotes, d.Defs)
	}
	plain := "# 普通\n\n正文\n"
	if d := prepare(plain); d.Src != plain || len(d.Regions) != 0 {
		t.Fatal("没有要整理的也改了")
	}
}

// Restore 把围栏换回原来的开头、结尾那两行：整份的、其中一截的，CRLF 的也是。
func TestRestore(t *testing.T) {
	src := "---\r\ntitle: 题\r\n---\r\n\r\n甲 :tada:\r\n\r\n<details open>\r\n<summary>x</summary>\r\n\r\n````\r\n```\r\n````\r\n\r\n</details>  \r\n\r\n乙"
	d := prepare(src)
	if got := d.Restore(d.Src); len(d.Regions) != 2 || got != src {
		t.Errorf("整份 %d 段：%q，应为 %q", len(d.Regions), got, src)
	}
	at := func(s string) int { return strings.Index(s, "甲") }
	want := strings.Replace(src[at(src):], ":tada:", "🎉", 1)
	if got := d.Restore(d.Src[at(d.Src):]); got != want {
		t.Errorf("一截：%q，应为 %q", got, want)
	}
	if got := (*Doc)(nil).Restore("x"); got != "x" {
		t.Errorf("还没整理过：%q", got)
	}
}

// 单独解析的一截只接上它用到的定义：名字不分大小写、可以断在两行，地址写在下一行的写成一行，重名的算头一条；
// [注意]: 后面跟着一句话的不是定义。
func TestWithDefs(t *testing.T) {
	d := prepare("[Doc One]: /one\n[doc one]: /dup\n[two]:\n  /two\n[three]: <>\n\n[注意]: 这是 一句话\n\n[`a\\]`]: /esc\n")
	for s, want := range map[string]string{
		"没有链接":                  "",
		"[没定义][no]、[注意]":        "",
		"[![图][two]][DOC\tone]": "[two]: /two\n[Doc One]: /one\n",
		"> 见 [doc\n> one]":      "[Doc One]: /one\n",
		"[three][] [three]":     "[three]: <>\n",
		"[`a\\]`]":              "[`a\\]`]: /esc\n",
		"\\[two]":               "",
	} {
		if want != "" {
			want = "\n\n" + want
		}
		if got := d.WithDefs(s); got != s+want {
			t.Errorf("WithDefs(%q) = %q，应接上 %q", s, got, want)
		}
	}
}

// 一截停在没闭的围栏代码块里（文末正在写的那块）：先把围栏闭上再接定义。以前定义接在代码后面，成了代码块里多出来的几行。
// 列表项、引用里没闭的围栏到它们完了就完了，不用补（补了反倒另起一个代码块）。
func TestWithDefsAfterOpenFence(t *testing.T) {
	d := prepare("[a]: /x\n")
	const def = "\n\n[a]: /x\n"
	for s, want := range map[string]string{
		"见 [a]\n\n```go\ncode\n":                          "```" + def,
		"见 [a]\n\n```go\ncode\n\n\n":                      "```" + def,
		"见 [a]\n\n~~~~\n```\ncode":                        "\n~~~~" + def, // 没有末尾换行；里面那行 ``` 是代码
		"见 [a]\n\n`````\ncode\n```\n":                     "`````" + def,  // 短的那行闭不上
		"   ```\ncode [a]\n":                              "```" + def,
		"见 [a]\r\n\r\n```\r\ncode\r\n":                    "```" + def,
		"见 [a]\n\n```\ncode\n```\n":                       def, // 闭了的
		"见 [a]\n\n```\ncode\n```\n\n```\n":                "```" + def,
		"见 [a]\n\n- 项\n\n  ```\n  code\n":                 def, // 列表项里的
		"> 见 [a]\n> ```\n> code\n":                        def, // 引用里的
		"见 [a] 和\n```x``` 字\n":                            def, // 不是围栏：反引号围栏的信息串里不能有反引号
		"见 [a]\n\n    ```\n    code\n":                    def, // 缩进的代码
		"<div>\n```\n</div>\n\n见 [a]\n\n```\ncode\n```\n": def, // HTML 块里那行不是围栏：按行粗看以为最后停在围栏里，解析器说闭了
	} {
		got := d.WithDefs(s)
		if got != s+want {
			t.Errorf("WithDefs(%q) = %q，应接上 %q", s, got, want)
		}
		if a, b := codeBlocks(s), codeBlocks(got); !slices.Equal(a, b) {
			t.Errorf("WithDefs(%q) 改了代码块：%q → %q", s, a, b)
		}
	}
}

// codeBlocks 是 src 里顶层各代码块的内容。
func codeBlocks(src string) []string {
	doc := parser.New(parser.Default)
	doc.Set(src)
	var out []string
	for i := range doc.Children(0) {
		if doc.Block(i).Kind == parser.CodeBlock {
			out = append(out, doc.Lines(i))
		}
	}
	return out
}

// 一个 HTML 块里外层没配上时里层自己配；注释里的标签不算；很多没闭的开标签一趟走完（以前每个都扫到文件尾）。
func TestContainersOnePass(t *testing.T) {
	d := prepare("<div>\n<div>\n\n正文\n\n</div>\n")
	if len(d.Regions) != 1 || d.Regions[0].Line != 0 || d.Regions[0].Before != "<div>\n" || d.Regions[0].Body != "\n正文\n\n" {
		t.Fatalf("inner opener: %+v", d.Regions)
	}
	d = prepare("<details>\n\n<!-- </details> -->\n\n</details>\n")
	if len(d.Regions) != 1 || d.Regions[0].Lines != 5 {
		t.Fatalf("comment: %+v", d.Regions)
	}
	// 一段前后的链接定义照收，段里的不收（段里的另外整理）
	d = prepare("[a]: /a\n\n<div>\n\n[b]: /b\n\n</div>\n\n[c]: /c\n")
	if len(d.Regions) != 1 || !maps.Equal(d.Defs, map[string]string{"A": "[a]: /a", "C": "[c]: /c"}) {
		t.Fatalf("defs = %q regions %+v", d.Defs, d.Regions)
	}

	var b strings.Builder
	for range 20000 {
		b.WriteString("<div>\n\n正文 <p class=x>\n\n")
	}
	b.WriteString("<details>\n\n尾\n\n</details>\n")
	start := testutil.CPUTime(t)
	d = prepare(b.String())
	if el := testutil.CPUTime(t) - start; el > testutil.Budget(500*time.Millisecond) {
		t.Fatalf("20000 unclosed tags took %v CPU", el)
	}
	if len(d.Regions) != 1 || d.Regions[0].Tag != "details" {
		t.Fatalf("regions = %d", len(d.Regions))
	}
}

// parsed 把整理后的源码交给 mygo 解析，写成一行一个顶层块："种类 行号"，认得回来的 region 写成 "region"。
func parsed(d *Doc) []string {
	doc := parser.New(parser.Default)
	doc.Set(d.Src)
	var out []string
	for i := range doc.Children(0) {
		b := doc.Block(i)
		kind := b.Kind.String()
		if b.Kind == parser.CodeBlock && d.Region(b.Info(), doc.Lines(i)) != nil {
			kind = "region"
		}
		out = append(out, kind+" "+strconv.Itoa(lineCount(d.Src[:b.Start])))
	}
	return out
}

// <pre>、<script>、<style>、<textarea> 起头的 HTML 块到写着闭标签的那行为止，空行不断开它：里面顶格的 <div>…</div>
// 是它的字，不是容器。以前照样换成围栏，```grove-region 那一行就写进了 <pre> 里面。
func TestContainerInsideRawBlock(t *testing.T) {
	const box = "<div>\n\n# 题\n\n</div>\n"
	for _, c := range []struct {
		name, src string
		want      []string
	}{
		{"pre", "<pre>\n\n" + box + "\n</pre>\n\n后\n", []string{"HTML block 0", "paragraph 10"}},
		{"script 没闭", "<script>\n\n" + box, []string{"HTML block 0"}},
		{"style", "<style>\n\n" + box + "</style>\n", []string{"HTML block 0"}},
		{"textarea", "<textarea>\n\n" + box + "</textarea>\n", []string{"HTML block 0"}},
		{"大写、带属性", "<PRE class=x>\n\n" + box + "\n</Pre> 尾\n", []string{"HTML block 0"}},
		{"段落下面的", "字\n<pre>\n\n" + box + "\n</pre>\n", []string{"paragraph 0", "HTML block 1"}},
		{"里面的围栏、注释也是字", "<pre>\n\n```\n\n<!--\n\n</pre>\n\n" + box, []string{"HTML block 0", "region 8"}},
		{"闭标签不必是同一种", "<pre>\n\n</script>\n\n" + box, []string{"HTML block 0", "region 4"}},
		{"当行就闭了", "<pre>x</pre>\n\n" + box, []string{"HTML block 0", "region 2"}},
		{"闭了以后的", "<pre>\n\n</div>\n\n</pre>\n\n" + box, []string{"HTML block 0", "region 6"}},
		{"容器里的 pre", "<div>\n\n<pre>\n\n</div>\n\n</pre>\n\n</div>\n", []string{"region 0"}},
		{"闭标签下面紧跟着的容器", "<pre>\n\nx\n\n</pre>\n" + box, []string{"HTML block 0", "region 5"}},
		// 不是这种块的照旧
		{"prefix 不是 pre", "<prefix>\n\n" + box, []string{"HTML block 0", "region 2"}},
		{"img 下面紧跟着的 pre 到空行就完了", "<img src=x>\n<pre>\n\n" + box, []string{"HTML block 0", "region 3"}},
		{"缩进代码里的", "字\n\n    <pre>\n\n" + box, []string{"paragraph 0", "code block 2", "region 4"}},
		{"缩进着起的 HTML 块里的 pre", "  </p>\n<pre>\n</pre>\n" + box, []string{"region 0"}},
	} {
		d := prepare(c.src)
		got := parsed(d)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s：解析成 %q，应为 %q\n%s", c.name, got, c.want, d.Src)
		}
		drawn := 0 // 换出来的每一段解析器都得认成那个代码块：少了就是围栏写进了别的块里
		for _, k := range got {
			if strings.HasPrefix(k, "region ") {
				drawn++
			}
		}
		if drawn != len(d.Regions) {
			t.Errorf("%s：换了 %d 段，解析器只认出 %d 段\n%s", c.name, len(d.Regions), drawn, d.Src)
		}
		if got := d.Restore(d.Src); got != c.src {
			t.Errorf("%s：换不回原文：%q", c.name, got)
		}
	}
}

// 紧跟在 <h1>、<img> 这样的行下面的跨行注释和 ``` 还在那个 HTML 块里（CommonMark 的这种块到空行为止），不是自己的块：
// 再下面紧跟着的容器要从那个块的第一行起换。以前把它们当成注释块、围栏，容器的围栏就写进了 HTML 块中间：预览里露出
// ```grove-region 那一行，结尾的 ``` 又成了一个代码块的开头，把后面的标题、正文全吞成代码。
func TestFenceCommentInsideHTMLBlock(t *testing.T) {
	tail := "\n## 安装\n\n```sh\nnpm i\n```\n\n完\n"
	for _, c := range []struct {
		name, src, before string
		want              []string
	}{
		{"跨行注释", "<h1 align=\"center\">名字</h1>\n<!--\n  徽章\n-->\n<div align=\"center\">\n\n**文档**\n\n</div>\n" + tail,
			"<h1 align=\"center\">名字</h1>\n<!--\n  徽章\n-->\n", []string{"region 0", "heading 10", "code block 12", "paragraph 16"}},
		{"一对围栏", "<img src=x>\n```\n代码\n```\n<details>\n\n正文\n\n</details>\n" + tail,
			"<img src=x>\n```\n代码\n```\n", []string{"region 0", "heading 10", "code block 12", "paragraph 16"}},
		{"没配上的闭标签下面", "</div>\n<!--\n-->\n<p align=center>\n\n正文\n\n</p>\n",
			"</div>\n<!--\n-->\n", []string{"region 0"}},
	} {
		d := prepare(c.src)
		if len(d.Regions) != 1 || d.Regions[0].Line != 0 || d.Regions[0].Before != c.before || !strings.HasSuffix(d.Regions[0].Body, "正文\n\n") && !strings.HasSuffix(d.Regions[0].Body, "**文档**\n\n") {
			t.Errorf("%s：%+v", c.name, d.Regions)
		}
		if got := parsed(d); !slices.Equal(got, c.want) {
			t.Errorf("%s：整理后解析成 %q，应为 %q\n%s", c.name, got, c.want, d.Src)
		}
	}

	// 不整理的：HTML 块里单着的一个 ```（不是围栏）后面，隔了空行才是真的围栏，里面的 <details> 是代码；
	// 围栏里空行后面的 <b> 不是 HTML 块，紧跟在这个围栏后面的 ``` 是真的围栏；段落、行内 HTML 开头的段落下面的也是；
	// 列表项里缩进着的 HTML 接不到顶格的 ``` 上；front matter 后面紧跟着的 ``` 不往 front matter 里面找 HTML 块
	for _, c := range []struct {
		src     string
		regions int
	}{
		{"<table>\n```\n</table>\n\n```\n<details>\n\n正文\n\n</details>\n```\n", 0},
		{"```\n\n<b>\n```\n```\n<div>\n\n正文\n\n</div>\n```\n", 0},
		{"字\n```\n<div>\n\n正文\n\n</div>\n```\n", 0},
		{"<span>字</span> 字\n```\n<div>\n\n正文\n\n</div>\n```\n", 0},
		{"- 项\n\n  <img src=x>\n```\n<div>\n\n正文\n\n</div>\n```\n", 0},
		{"---\n<p>: x\n---\n```\n<div>\n\n正文\n\n</div>\n```\n", 1},
	} {
		d := prepare(c.src)
		if len(d.Regions) != c.regions {
			t.Errorf("%q 整理出 %d 段，应为 %d：%+v", c.src, len(d.Regions), c.regions, d.Regions)
		}
		md := parser.New(parser.Default)
		md.Set(d.Src)
		if last := md.Block(md.Len() - 1); last.Kind != parser.CodeBlock || !strings.Contains(md.Lines(md.Len()-1), "正文") {
			t.Errorf("%q 里的代码块没了：最后一块是 %v\n%s", c.src, last.Kind, d.Src)
		}
	}

	// 每个围栏前面都紧挨着一行字：只往上看到上一个围栏为止（10 ms）。每次都看到开头是 29 秒
	src := strings.Repeat("字\n```\n```\n", 20000)
	start := testutil.CPUTime(t)
	prepare(src)
	if el := testutil.CPUTime(t) - start; el > testutil.Budget(time.Second) {
		t.Errorf("两万个紧跟在段落下面的围栏花了 %v CPU", el)
	}
}

// 缩进代码块里的标签是代码，不数：单写着闭标签的一行不是容器的结尾。以前容器到这一行为止，这一行换成了围栏（代码没了），
// 后面的正文落在容器外面，真的闭标签单着。接在段落下面的缩进行是续行，缩进 3 格以内的是闭标签，列表项里缩进着的也是，照旧。
func TestCloserInIndentedCode(t *testing.T) {
	for _, c := range []struct {
		src   string
		line  int // 容器从哪一行起
		lines int // 到真的闭标签为止有几行
	}{
		{"<details>\n<summary>题</summary>\n\n例子：\n\n    </details>\n\n后面\n\n</details>\n\n尾\n", 0, 10},
		{"<div align=center>\n\n\t</div>\n\n后面\n\n</div>\n", 0, 7},
		{"<div align=center>\n\n  \t</div>\n\n后面\n\n</div>\n", 0, 7},
		{"<details>\n\n    甲\n    </details>\n\n后面\n\n</details>\n", 0, 8},
		{"<details>\n\n    甲\n\n    </details>\n\n后面\n\n</details>\n", 0, 9},
		{"<details>\n\n    <details>\n\n后面\n\n</details>\n", 0, 7},              // 代码里的开标签也不数
		{"- 项\n\n甲\n\n<details>\n\n    </details>\n\n后面\n\n</details>\n", 4, 7}, // 列表在“甲”那里完了
		{"1. 项\n\n 甲\n\n<details>\n\n    </details>\n\n后面\n\n</details>\n", 4, 7},
	} {
		d := prepare(c.src)
		if len(d.Regions) != 1 || d.Regions[0].Line != c.line || d.Regions[0].Lines != c.lines || !strings.HasSuffix(d.Regions[0].Body, "后面\n\n") {
			t.Errorf("%q：容器应从第 %d 行起共 %d 行，代码里的标签不算：%+v", c.src, c.line, c.lines, d.Regions)
		}
		if got := parsed(d); !slices.Contains(got, "region "+strconv.Itoa(c.line)) || slices.ContainsFunc(got, func(b string) bool { return strings.HasPrefix(b, "HTML block") }) {
			t.Errorf("%q：整理后解析成 %q\n%s", c.src, got, d.Src)
		}
	}
	for src, lines := range map[string]int{
		"<details>\n\n正文\n    </details>\n\n后面\n":       4,
		"<details>\n\n正文\n\n   </details>\n\n后面\n":      5,
		"<details>\n\n    甲\n乙\n    </details>\n\n后面\n": 5,
		"<details>\n\n    甲\n\n</details>\n\n后面\n":      5,
		// 列表项里缩进着的闭标签是 HTML，不是代码
		"<details>\n\n- 项\n\n    </details>\n\n后面\n":          5,
		"<details>\n\n1) 项\n\n   甲\n\n    </details>\n\n后面\n": 7,
		"<details>\n\n10. 项\n\n\t</details>\n\n后面\n":          5,
	} {
		if d := prepare(src); len(d.Regions) != 1 || d.Regions[0].Lines != lines {
			t.Errorf("%q：应整理出 %d 行的一段：%+v", src, lines, d.Regions)
		}
	}
}

// CRLF 换行：front matter（YAML/TOML）与跨块 HTML 容器（<details> / <div align>）经过 CommonMark 解析器后都能正常匹配 Region。
func TestCRLFRegions(t *testing.T) {
	src := "---\r\ntitle: \"CRLF 文档\"\r\ntags: [a, b]\r\n---\r\n\r\n" +
		"<details>\r\n<summary>展开</summary>\r\n\r\n正文\r\n\r\n</details>\r\n\r\n" +
		"<div align=\"center\">\r\n\r\n居中内容\r\n\r\n</div>\r\n"
	d := prepare(src)
	if lineCount(d.Src) != lineCount(src) {
		t.Fatalf("CRLF 行数变了：%d != %d", lineCount(d.Src), lineCount(src))
	}
	if len(d.Regions) != 3 {
		t.Fatalf("regions = %d，应为 3", len(d.Regions))
	}
	doc := parser.New(parser.Default)
	doc.Set(d.Src)
	matched := 0
	for i := 1; i < doc.Len(); i++ {
		b := doc.Block(i)
		if b.Kind != parser.CodeBlock || b.Language() != Lang {
			continue
		}
		r := d.Region(b.Info(), doc.Lines(i))
		if r == nil {
			t.Errorf("CRLF 代码块 %q 未匹配到 Region（code=%q）", b.Info(), doc.Lines(i))
			continue
		}
		matched++
	}
	if matched != 3 {
		t.Errorf("CRLF 匹配了 %d 段，应为 3", matched)
	}
	// TOML front matter + CRLF
	toml := prepare("+++\r\ntitle = 'win'\r\n+++\r\n正文\r\n")
	if len(toml.Regions) != 1 || toml.token == "" || toml.Region(Lang+" 0 "+toml.token, "title = 'win'\n") == nil {
		t.Fatalf("CRLF TOML 失败：%+v", toml.Regions)
	}
}

// 伪造的 ```grove-region 0（含反斜杠或 HTML 实体转义的信息串）不能劫持真正的容器或 front matter。
func TestRegionSpoofingPrevented(t *testing.T) {
	cases := []struct {
		name, fakeFence string
	}{
		{"明文 grove-region", "```grove-region 0"},
		{"反斜杠转义", "```grove\\-region 0"},
		{"HTML 实体转义", "```&#103;rove-region 0"},
	}
	for _, tc := range cases {
		src := "<details>\n<summary>真容器</summary>\n\n内容\n\n</details>\n\n" +
			tc.fakeFence + "\n<summary>真容器</summary>\n\n内容\n\n```\n"
		d := prepare(src)
		if len(d.Regions) != 1 {
			t.Fatalf("%s: regions = %d", tc.name, len(d.Regions))
		}
		doc := parser.New(parser.Default)
		doc.Set(d.Src)
		hits := 0
		var blocks []string
		for i := 1; i < doc.Len(); i++ {
			b := doc.Block(i)
			if b.Kind != parser.CodeBlock {
				continue
			}
			blocks = append(blocks, b.Info())
			if r := d.Region(b.Info(), doc.Lines(i)); r != nil {
				hits++
			}
		}
		if len(blocks) != 2 || hits != 1 {
			t.Errorf("%s: 共 %d 个代码块（%q），命中 %d 次（应只命中真容器 1 次）", tc.name, len(blocks), blocks, hits)
		}
		// 伪造的明文 info 绝不能命中
		if d.Region(Lang+" 0", d.Regions[0].Code) != nil {
			t.Errorf("%s: 未带口令的 Region(%q) 居然命中", tc.name, Lang+" 0")
		}
	}

	// 嵌套在引用块或列表里的转义伪造围栏（> ```grove\-region 0 / - ```grove\-region 0）搭配真实 front matter：
	// 因为有 Region 时无条件启用随机口令，伪造块永远无法冒充真实 Region。
	nestedCases := []struct {
		name, forged string
	}{
		{"引用块内反斜杠伪造", "> ```grove\\-region 0\n> title: real\n> ```\n"},
		{"引用块内 HTML 实体伪造", "> ```&#103;rove-region 0\n> title: real\n> ```\n"},
		{"列表内反斜杠伪造", "- ```grove\\-region 0\n  title: real\n  ```\n"},
	}
	for _, tc := range nestedCases {
		src := "---\ntitle: real\n---\n\n" + tc.forged
		nd := prepare(src)
		if len(nd.Regions) != 1 || nd.token == "" {
			t.Fatalf("%s: regions=%d token=%q", tc.name, len(nd.Regions), nd.token)
		}
		doc := parser.New(parser.Default)
		doc.Set(nd.Src)
		var infos []string
		hits := 0
		for i := 1; i < doc.Len(); i++ {
			b := doc.Block(i)
			if b.Kind != parser.CodeBlock {
				continue
			}
			infos = append(infos, b.Info())
			if nd.Region(b.Info(), doc.Lines(i)) != nil {
				hits++
			}
		}
		if len(infos) != 2 || hits != 1 {
			t.Errorf("%s: 共 %d 个代码块（%q），命中 %d 次（应只命中真 front matter 1 次）", tc.name, len(infos), infos, hits)
		}
		if nd.Region(Lang+" 0", nd.Regions[0].Code) != nil {
			t.Errorf("%s: 不带口令的 Region(%q) 不得命中", tc.name, Lang+" 0")
		}
	}
}

// 缩进 1–3 格的 <!-- 注释按 CommonMark 识别为注释；一个块里大量交错的开闭标签也是一趟走完。
func TestIndentedCommentsAndInterleavedPerf(t *testing.T) {
	for _, pad := range []string{" ", "  ", "   "} {
		src := pad + "<!--\n<div>\n\n-->\n正文\n\n</div>\n"
		if d := prepare(src); len(d.Regions) != 0 {
			t.Errorf("缩进 %d 格注释里的 <div> 不该成容器：%+v", len(pad), d.Regions)
		}
		det := "<details>\n\n" + pad + "<!-- </details> -->\n\n</details>\n"
		if d := prepare(det); len(d.Regions) != 1 || d.Regions[0].Lines != 5 {
			t.Errorf("缩进 %d 格注释里的 </details> 不该提前闭合：%+v", len(pad), d.Regions)
		}
	}

	// 差先升后降再升
	var b strings.Builder
	for range 5000 {
		b.WriteString("<div>\n")
	}
	for range 2500 {
		b.WriteString("<div></div></div>\n")
	}
	for range 5000 {
		b.WriteString("<div>\n")
	}
	b.WriteString("\n正文\n")
	start := testutil.CPUTime(t)
	prepare(b.String())
	if took := testutil.CPUTime(t) - start; took > testutil.Budget(250*time.Millisecond) {
		t.Fatalf("交错开闭标签块花了 %v CPU", took)
	}
}

// 开标签那个块里写的：align、<center>、<details open>、<summary> 的字（去标签、解实体、压空白）、剩下的 HTML。
func TestOpener(t *testing.T) {
	cases := []struct {
		name, src string
		want      Opener
	}{
		{
			name: "普通 details + summary",
			src:  "<details>\n<summary>点开看细节</summary>\n\n正文\n\n</details>\n",
			want: Opener{Summary: "点开看细节"},
		},
		{
			name: "details open + 富文本 summary + 剩余 img",
			src:  "<details open>\n<summary><b>变更</b> &amp; <i>说明</i></summary>\n<img src=\"x.png\">\n\n正文\n\n</details>\n",
			want: Opener{Summary: "变更 & 说明", Open: true, HTML: `<img src="x.png">`},
		},
		{
			name: "details opened 不误判为 open",
			src:  "<details opened>\n<summary>  多\n\t 空白  </summary>\n\n正文\n\n</details>\n",
			want: Opener{Summary: "多 空白"},
		},
		{
			name: "details 换行大写 OPEN 属性与空 summary",
			src:  "<details \n  OPEN=\"\">\n<summary>   </summary>\n\n正文\n\n</details>\n",
			want: Opener{Open: true},
		},
		{ // 属性值里的 open 是字，不是属性：以前 title="click to open" 的 details 一打开预览就是展开的
			name: "details 属性值里的 open",
			src:  "<details title=\"click to open\" class='note open'>\n<summary>题</summary>\n\n正文\n\n</details>\n",
			want: Opener{Summary: "题"},
		},
		{
			name: "details 属性值中间的 open",
			src:  "<details title=\"how to open it\" data-x=' open = 1 '>\n<summary>题</summary>\n\n正文\n\n</details>\n",
			want: Opener{Summary: "题"},
		},
		{
			name: "details open-state 不是 open",
			src:  "<details open-state>\n<summary>题</summary>\n\n正文\n\n</details>\n",
			want: Opener{Summary: "题"},
		},
		{
			name: "details 带引号的属性后面的 open",
			src:  "<details title=\"to open\" open>\n<summary>题</summary>\n\n正文\n\n</details>\n",
			want: Opener{Summary: "题", Open: true},
		},
		{
			name: "details open/>",
			src:  "<details class=x open>\n<summary>题</summary>\n\n正文\n\n</details>\n",
			want: Opener{Summary: "题", Open: true},
		},
		{
			name: "div align=center + 头部图片",
			src:  "<div align=\"center\">\n<img src=\"logo.png\" width=\"120\">\n\n# 标题\n\n</div>\n",
			want: Opener{Align: "center", HTML: `<img src="logo.png" width="120">`},
		},
		{
			name: "p ALIGN=middle 归一成 center",
			src:  "<p ALIGN = 'middle'>\n\n正文\n\n</p>\n",
			want: Opener{Align: "center"},
		},
		{
			name: "div align=right",
			src:  "<div align=\"right\">\n\n右对齐\n\n</div>\n",
			want: Opener{Align: "right"},
		},
		{
			name: "data-align 不误判为 align",
			src:  "<div data-align=\"center\">\n\n正文\n\n</div>\n",
			want: Opener{},
		},
		{
			name: "标签名后面换行",
			src:  "<div\n  align=\"center\">\n\n正文\n\n</div>\n",
			want: Opener{Align: "center"},
		},
		{
			name: "center 标签默认居中",
			src:  "<center>\n\n居中\n\n</center>\n",
			want: Opener{Align: "center"},
		},
	}
	for _, tc := range cases {
		d := prepare(tc.src)
		if len(d.Regions) != 1 {
			t.Fatalf("%s: regions = %d", tc.name, len(d.Regions))
		}
		if got := d.Regions[0].Opener(); got != tc.want {
			t.Errorf("%s: %+v，要 %+v", tc.name, got, tc.want)
		}
	}
}

// 改了再整理：口令沿用，没动过的围栏行一个字不变；正文里写出了这个口令就换。
func TestNextKeepsToken(t *testing.T) {
	src := "---\na: 1\n---\n\n<details>\n\nx\n\n</details>\n\nend\n"
	a := prepare(src)
	b := a.Next(src + "more\n")
	if b.token != a.token || b.Src != a.Src+"more\n" {
		t.Errorf("口令 %q → %q；Src=%q", a.token, b.token, b.Src)
	}
	if c := b.Next(src + b.token + "\n"); c.token == b.token || len(c.Regions) != 2 {
		t.Errorf("正文里有口令还沿用：%q", c.token)
	}
	if d := a.Next("plain\n"); d.token != "" || d.Src != "plain\n" {
		t.Errorf("没有要整理的：%+v", d)
	}
}
