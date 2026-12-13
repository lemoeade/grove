package mdprep

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/lemoeade/grove/internal/testutil"
)

func lineCount(s string) int { return strings.Count(s, "\n") }

// front matter 换成围栏代码块，行数不变；读出顶层键值、列表连起来。
func TestFrontMatter(t *testing.T) {
	src := "---\ntitle: \"Grove 指南\"\ntags: [a, b]\nauthors:\n  - 甲\n  - 乙\n---\n\n# 正文\n"
	d := Prepare(src)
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
	if len(d.token) != 16 {
		t.Fatalf("有 Region 时应无条件生成 8 字节十六进制口令：got %q", d.token)
	}
	if !strings.HasPrefix(d.Src, "```"+Lang+" 0 "+d.token+"\n") || !strings.Contains(d.Src, "\n```\n\n# 正文") {
		t.Fatalf("src = %q", d.Src)
	}
	info0 := Lang + " 0 " + d.token
	r := d.Region(info0, d.Regions[0].Code)
	if r == nil || d.Region(info0, "别的") != nil || d.Region(Lang+" 0", d.Regions[0].Code) != nil || d.Region("go", "") != nil {
		t.Fatal("Region 认错")
	}

	toml := Prepare("+++\ntitle = 'x'\n[params]\ndraft = true\n+++\n正文\n")
	if len(toml.Regions) != 1 || !slices.Equal(toml.Regions[0].Meta, []KV{{"title", "x"}, {"params.draft", "true"}}) {
		t.Fatalf("toml = %+v", toml.Regions)
	}
	// 分隔线加 setext 标题不是 front matter（没有 Region 时不生成口令）
	for _, s := range []string{"---\n\n标题\n---\n", "---\n---\n", "正文\n---\na: b\n---\n"} {
		if d := Prepare(s); len(d.Regions) != 0 || d.Src != s || d.token != "" {
			t.Fatalf("%q 被当成 front matter：%+v token=%q", s, d.Regions, d.token)
		}
	}
}

// 跨块的 <details>、<div align>：开头、结尾那一行换成围栏，中间原样；嵌套的同名标签配平；代码块里的不算。
func TestContainers(t *testing.T) {
	src := "# 标题\n\n<details>\n<summary>更多</summary>\n\n正文 **粗**\n\n<details><summary>里面</summary>\n\n内层\n\n</details>\n\n```\n</details>\n```\n\n</details>\n\n<div align=\"center\">\n\n![logo](logo.png)\n\n</div>\n尾\n"
	d := Prepare(src)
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
	inner := Prepare(det.Body)
	if len(inner.Regions) != 1 || inner.Regions[0].Body != "\n内层\n\n" {
		t.Fatalf("inner = %+v", inner.Regions)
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
		if d := Prepare(s); len(d.Regions) != 0 || d.Src != s {
			t.Fatalf("%q 被整理了：%+v", s, d.Regions)
		}
	}
}

// 链接引用定义、脚注。
func TestDefsFootnotes(t *testing.T) {
	d := Prepare("见 [文档][doc]。\n\n[doc]: https://example.com \"标题\"\n  [x]: /y\n```\n[no]: z\n```\n")
	if d.Defs != "[doc]: https://example.com \"标题\"\n[x]: /y\n" || d.Footnotes {
		t.Fatalf("defs = %q footnotes = %v", d.Defs, d.Footnotes)
	}
	if d := Prepare("正文[^1]\n\n[^1]: 脚注\n"); !d.Footnotes || d.Defs != "" {
		t.Fatalf("footnotes = %v defs = %q", d.Footnotes, d.Defs)
	}
	plain := "# 普通\n\n正文\n"
	if d := Prepare(plain); d.Src != plain || len(d.Regions) != 0 {
		t.Fatal("没有要整理的也改了")
	}
}

// 一个 HTML 块里外层没配上时里层自己配；注释里的标签不算；很多没闭的开标签一趟走完（以前每个都扫到文件尾）。
func TestContainersOnePass(t *testing.T) {
	d := Prepare("<div>\n<div>\n\n正文\n\n</div>\n")
	if len(d.Regions) != 1 || d.Regions[0].Line != 1 || d.Regions[0].Body != "\n正文\n\n" {
		t.Fatalf("inner opener: %+v", d.Regions)
	}
	d = Prepare("<details>\n\n<!-- </details> -->\n\n</details>\n")
	if len(d.Regions) != 1 || d.Regions[0].Lines != 5 {
		t.Fatalf("comment: %+v", d.Regions)
	}
	// 一段前后的链接定义照收，段里的不收（段里的另外整理）
	d = Prepare("[a]: /a\n\n<div>\n\n[b]: /b\n\n</div>\n\n[c]: /c\n")
	if len(d.Regions) != 1 || d.Defs != "[a]: /a\n[c]: /c\n" {
		t.Fatalf("defs = %q regions %+v", d.Defs, d.Regions)
	}

	var b strings.Builder
	for range 20000 {
		b.WriteString("<div>\n\n正文 <p class=x>\n\n")
	}
	b.WriteString("<details>\n\n尾\n\n</details>\n")
	start := time.Now()
	d = Prepare(b.String())
	if el := time.Since(start); el > testutil.Budget(500*time.Millisecond) {
		t.Fatalf("20000 unclosed tags took %v", el)
	}
	if len(d.Regions) != 1 || d.Regions[0].Tag != "details" {
		t.Fatalf("regions = %d", len(d.Regions))
	}
}

// CRLF 换行：front matter（YAML/TOML）与跨块 HTML 容器（<details> / <div align>）经过 CommonMark 解析器后都能正常匹配 Region。
func TestCRLFRegions(t *testing.T) {
	src := "---\r\ntitle: \"CRLF 文档\"\r\ntags: [a, b]\r\n---\r\n\r\n" +
		"<details>\r\n<summary>展开</summary>\r\n\r\n正文\r\n\r\n</details>\r\n\r\n" +
		"<div align=\"center\">\r\n\r\n居中内容\r\n\r\n</div>\r\n"
	d := Prepare(src)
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
	toml := Prepare("+++\r\ntitle = 'win'\r\n+++\r\n正文\r\n")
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
		d := Prepare(src)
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

	// RegionAt 额外校验起始行号
	d := Prepare("头\n\n<details>\n\n体\n\n</details>\n")
	info := Lang + " 0 " + d.token
	if d.RegionAt(info, d.Regions[0].Code, 2) == nil {
		t.Error("RegionAt 正确行号应命中")
	}
	if d.RegionAt(info, d.Regions[0].Code, 99) != nil {
		t.Error("RegionAt 错误行号不应命中")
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
		nd := Prepare(src)
		if len(nd.Regions) != 1 || len(nd.token) != 16 {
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

// 缩进 1–3 格的 <!-- 注释按 CommonMark 识别为注释；单块大量交错开闭标签不再触发 slices.Insert O(N²)。
func TestIndentedCommentsAndInterleavedPerf(t *testing.T) {
	for _, pad := range []string{" ", "  ", "   "} {
		src := pad + "<!--\n<div>\n\n-->\n正文\n\n</div>\n"
		if d := Prepare(src); len(d.Regions) != 0 {
			t.Errorf("缩进 %d 格注释里的 <div> 不该成容器：%+v", len(pad), d.Regions)
		}
		det := "<details>\n\n" + pad + "<!-- </details> -->\n\n</details>\n"
		if d := Prepare(det); len(d.Regions) != 1 || d.Regions[0].Lines != 5 {
			t.Errorf("缩进 %d 格注释里的 </details> 不该提前闭合：%+v", len(pad), d.Regions)
		}
	}

	// 单块内先升后降再升，使 opens 中 base 逆序出现，验证无 O(N²) 退化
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
	start := time.Now()
	_ = Prepare(b.String())
	if took := time.Since(start); took > testutil.Budget(250*time.Millisecond) {
		t.Fatalf("交错开闭标签块花了 %v（疑似 O(N²)）", took)
	}
}

// 预解析容器元数据（ParsedContainer）：覆盖 align、center、details open、summary 去标签/解实体/压空白、剩余 HeadHTML 及零分配复用。
func TestParsedContainer(t *testing.T) {
	cases := []struct {
		name      string
		src       string
		wantAlign string
		wantSum   string
		wantOpen  bool
		wantHead  string
	}{
		{
			name:     "普通 details + summary",
			src:      "<details>\n<summary>点开看细节</summary>\n\n正文\n\n</details>\n",
			wantSum:  "点开看细节",
			wantOpen: false,
		},
		{
			name:     "details open + 富文本 summary + 剩余 img",
			src:      "<details open>\n<summary><b>变更</b> &amp; <i>说明</i></summary>\n<img src=\"x.png\">\n\n正文\n\n</details>\n",
			wantSum:  "变更 & 说明",
			wantOpen: true,
			wantHead: `<img src="x.png">`,
		},
		{
			name:     "details opened 不误判为 open",
			src:      "<details opened>\n<summary>  多\n\t 空白  </summary>\n\n正文\n\n</details>\n",
			wantSum:  "多 空白",
			wantOpen: false,
		},
		{
			name:     "details 换行大写 OPEN 属性与空 summary",
			src:      "<details \n  OPEN=\"\">\n<summary>   </summary>\n\n正文\n\n</details>\n",
			wantSum:  "",
			wantOpen: true,
		},
		{
			name:      "div align=center + 头部图片",
			src:       "<div align=\"center\">\n<img src=\"logo.png\" width=\"120\">\n\n# 标题\n\n</div>\n",
			wantAlign: "center",
			wantHead:  `<img src="logo.png" width="120">`,
		},
		{
			name:      "p ALIGN=middle 归一成 center",
			src:       "<p ALIGN = 'middle'>\n\n正文\n\n</p>\n",
			wantAlign: "center",
		},
		{
			name:      "div align=right",
			src:       "<div align=\"right\">\n\n右对齐\n\n</div>\n",
			wantAlign: "right",
		},
		{
			name:      "data-align 不误判为 align",
			src:       "<div data-align=\"center\">\n\n正文\n\n</div>\n",
			wantAlign: "",
		},
		{
			name:      "center 标签默认居中",
			src:       "<center>\n\n居中\n\n</center>\n",
			wantAlign: "center",
		},
	}
	for _, tc := range cases {
		d := Prepare(tc.src)
		if len(d.Regions) != 1 {
			t.Fatalf("%s: regions = %d", tc.name, len(d.Regions))
		}
		r := &d.Regions[0]
		align, sum, open, head := r.ParsedContainer()
		if align != tc.wantAlign || sum != tc.wantSum || open != tc.wantOpen || head != tc.wantHead {
			t.Errorf("%s: got (%q, %q, %v, %q)，要 (%q, %q, %v, %q)",
				tc.name, align, sum, open, head, tc.wantAlign, tc.wantSum, tc.wantOpen, tc.wantHead)
		}
		if r.Align != align || r.Summary != sum || r.OpenAttr != open || r.HeadHTML != head {
			t.Errorf("%s: 字段与 ParsedContainer() 不一致", tc.name)
		}
	}

	// nil 与手工构造的 Region 都能安全工作
	var nilR *Region
	if a, s, o, h := nilR.ParsedContainer(); a != "" || s != "" || o || h != "" {
		t.Errorf("nil Region 应返回零值：%q %q %v %q", a, s, o, h)
	}
	manual := &Region{Kind: Container, Tag: "details", Open: "<details open><summary>手工</summary><p>头</p>"}
	if a, s, o, h := manual.ParsedContainer(); a != "" || s != "手工" || !o || h != "<p>头</p>" {
		t.Errorf("手工 Region 解析错：%q %q %v %q", a, s, o, h)
	}

	// Prepare 产出的 Region 调 ParsedContainer 零分配；openTag 也零分配
	d := Prepare("<details open>\n<summary>快速</summary>\n\n正文\n\n</details>\n")
	r := &d.Regions[0]
	if allocs := testing.AllocsPerRun(50, func() {
		_, _, _, _ = r.ParsedContainer()
	}); allocs != 0 {
		t.Errorf("ParsedContainer 分配了 %v 次，期望 0 次", allocs)
	}
	if allocs := testing.AllocsPerRun(50, func() {
		_ = openTag("<DETAILS open>")
	}); allocs != 0 {
		t.Errorf("openTag 分配了 %v 次，期望 0 次", allocs)
	}
}

// 改了再整理：口令沿用，没动过的围栏行一个字不变；正文里写出了这个口令就换。
func TestNextKeepsToken(t *testing.T) {
	src := "---\na: 1\n---\n\n<details>\n\nx\n\n</details>\n\nend\n"
	a := Prepare(src)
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
