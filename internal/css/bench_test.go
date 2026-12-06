package css

import (
	"fmt"
	"strings"
	"testing"
)

var (
	benchSheetSink *Sheet
	benchStyleSink *Style
)

// buildBenchSheet500 构造一份包含约 500 条规则的真实样式表，覆盖类选择器、组合符、属性选择器、简写与自定义属性。
func buildBenchSheet500() string {
	var b strings.Builder
	b.WriteString("/* 基准测试样式表 */\n")
	b.WriteString(`:root {
	--bg: #ffffff;
	--fg: #1f2328;
	--muted: #656d76;
	--border: #d0d7de;
	--accent: #0969da;
	--surface: #f6f8fa;
	--radius: 6px;
	--gap: 12px;
	--pad-x: 16px;
	--pad-y: 10px;
	--link: var(--accent);
}
`)
	baseRules := []string{
		`body { color: var(--fg); background: var(--bg); font: 400 14px/1.5 -apple-system, sans-serif; margin: 0; padding: 16px 24px }`,
		`.page { max-width: 960px; margin: 0 auto; padding: 12px 16px; background: #ffffff }`,
		`.section { margin: 16px 0; padding: 12px 16px; border: 1px solid #d0d7de; border-radius: 6px }`,
		`.section > header { display: flex; gap: 8px 12px; padding: 8px 12px; border-bottom: 1px solid #d0d7de }`,
		`.card { background: #f6f8fa; border: 1px solid #d0d7de; border-radius: 6px; padding: 12px 16px; margin: 8px 0; overflow: hidden }`,
		`.card.featured { border: 2px solid #0969da; background: #ddf4ff }`,
		`.card > .card-title { font: 600 16px/1.4 sans-serif; margin: 0 0 8px 0; color: #1f2328 }`,
		`.card .card-body { padding: 4px 0; line-height: 1.6; overflow: auto hidden }`,
		`.card .meta { color: #656d76; font-size: 12px; display: flex; gap: 8px }`,
		`.badge { display: inline-block; padding: 2px 8px; border-radius: 12px; font-size: 12px; font-weight: 600; border: 1px solid #d0d7de }`,
		`.badge.info { color: #0969da; background: #ddf4ff; border-color: #54aeff }`,
		`.badge.warn { color: #9a6700; background: #fff8c5; border-color: #d4a72c }`,
		`.btn { display: inline-block; padding: 6px 12px; border: 1px solid #d0d7de; border-radius: 6px; text-decoration: none }`,
		`.btn.primary { background: #1f883d; color: #ffffff; border-color: #1a7f37 }`,
		`.list { margin: 8px 0; padding: 0 0 0 20px; list-style: disc outside }`,
		`.list > li { margin: 4px 0; padding: 2px 4px }`,
		`.list > li + li { border-top: 1px solid #eaeef2 }`,
		`.list > li:first-child { font-weight: bold }`,
		`table.grid { width: 100%; border-collapse: collapse; margin: 12px 0; border: 1px solid #d0d7de }`,
		`table.grid th, table.grid td { padding: 6px 10px; border: 1px solid #d0d7de; text-align: left }`,
		`table.grid tr:nth-child(2n+1) { background: #f6f8fa }`,
		`a.link { color: var(--link); text-decoration: underline }`,
		`code.inline { padding: 2px 5px; border-radius: 4px; background: #eff1f3; font-size: 0.9em }`,
		`.row { display: flex; flex: 1 0 auto; gap: 12px }`,
		`.col { flex: 1 1 0%; padding: 4px 8px }`,
		`[data-tags~="urgent"] { border-left: 3px solid #cf222e; padding-left: 10px }`,
		`[data-role="note"] { background: #fff8c5; padding: 8px 12px; border-radius: 4px }`,
		`p.lead { font-size: 1.15em; margin: 8px 0 12px; color: #24292f }`,
		`.card .footer { margin: 8px 0 0; padding: 6px 0 0; border-top: 1px solid #d0d7de }`,
		`.muted { color: #656d76; font-size: 0.875em }`,
	}
	for _, r := range baseRules {
		b.WriteString(r)
		b.WriteByte('\n')
	}
	// 补足到约 500 条规则：包含大量页面未命中的组件/工具类，模拟真实大型样式表。
	for i := len(baseRules); i < 500; i++ {
		switch i % 8 {
		case 0:
			fmt.Fprintf(&b, "/* 规则 %d */\n.util-%d { margin: %dpx %dpx; padding: %dpx %dpx; border: 1px solid #d0d7de }\n",
				i, i, (i%4)*4, (i%3)*8, (i%3)*2, (i%4)*4)
		case 1:
			fmt.Fprintf(&b, ".panel-%d > .head h3 { font: 600 14px/1.4 sans-serif; color: #1f2328; margin: 0 0 6px }\n", i)
		case 2:
			fmt.Fprintf(&b, ".card.theme-%d .card-body { background: #f6f8fa; border-radius: 4px 8px; overflow: hidden auto }\n", i)
		case 3:
			fmt.Fprintf(&b, ".box-%d { --pad: %dpx; padding: var(--pad); border-radius: 6px; flex: 1 1 auto }\n", i, 4+(i%5)*2)
		case 4:
			fmt.Fprintf(&b, "div.wrap-%d > ul.list li + li { padding: 2px 6px; text-decoration: underline dotted }\n", i)
		case 5:
			fmt.Fprintf(&b, "#widget-%d { gap: 8px 16px; border-top: 1px solid #d0d7de; background: #ffffff }\n", i)
		case 6:
			fmt.Fprintf(&b, "section[data-tags~=\"tag-%d\"] p { color: #57606a; margin: 4px 0 }\n", i)
		case 7:
			fmt.Fprintf(&b, ".card .tag-%d, .badge.tag-%d { padding: 2px 6px; border: 1px solid #d0d7de; border-radius: 4px }\n", i, i)
		}
	}
	return b.String()
}

// buildBenchDOM300 构造一棵约 300 个 HTML 元素的树，模拟带卡片、列表与表格的文档片段。
func buildBenchDOM300() (*node, int) {
	root := el("div", "id=app class=page")
	count := 1
	addChild := func(parent *node, tag, cls, id, extraKey, extraVal, style string) *node {
		n := &node{tag: tag, attrs: map[string]string{}}
		if cls != "" {
			n.attrs["class"] = cls
		}
		if id != "" {
			n.attrs["id"] = id
		}
		if extraKey != "" {
			n.attrs[extraKey] = extraVal
		}
		if style != "" {
			n.attrs["style"] = style
		}
		n.parent = parent
		parent.kids = append(parent.kids, n)
		count++
		return n
	}

	// 构造 12 个 section，每个 section 含标题、卡片、列表、表格行等，总节点数凑到 300。
	for s := 0; s < 12 && count < 300; s++ {
		secCls := "section"
		if s%3 == 0 {
			secCls = "section wrap-4"
		}
		sec := addChild(root, "section", secCls, fmt.Sprintf("sec-%d", s), "data-tags", "doc urgent review", "")
		hdr := addChild(sec, "header", "row", "", "", "", "")
		addChild(hdr, "h2", "col", "", "", "", "")
		addChild(hdr, "span", "badge info", "", "", "", "")

		cardCls := "card"
		if s%2 == 0 {
			cardCls = "card featured"
		}
		card := addChild(sec, "div", cardCls, "", "", "", "")
		addChild(card, "div", "card-title", "", "", "", "")
		body := addChild(card, "div", "card-body", "", "", "", "")
		p := addChild(body, "p", "lead", "", "align", "left", "")
		addChild(p, "a", "link", "", "href", "https://example.com", "")
		addChild(p, "code", "inline", "", "", "", "")
		addChild(body, "p", "muted", "", "data-role", "note", "margin-top: 6px")

		ul := addChild(body, "ul", "list", "", "", "", "")
		for li := 0; li < 4 && count < 300; li++ {
			item := addChild(ul, "li", "", "", "", "", "")
			addChild(item, "span", "badge warn", "", "", "", "")
		}

		tbl := addChild(sec, "table", "grid", "", "border", "1", "")
		tbody := addChild(tbl, "tbody", "", "", "", "", "")
		for r := 0; r < 2 && count < 300; r++ {
			tr := addChild(tbody, "tr", "", "", "", "", "")
			addChild(tr, "td", "", "", "align", "left", "")
			addChild(tr, "td", "", "", "valign", "middle", "")
		}
		if count < 300 {
			ft := addChild(card, "div", "footer row", "", "", "", "")
			addChild(ft, "a", "btn primary", "", "href", "#ok", "")
		}
	}
	return root, count
}

func BenchmarkParseSheet500(b *testing.B) {
	src := buildBenchSheet500()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		benchSheetSink = ParseSheet(src)
	}
}

func BenchmarkCompute300Nodes(b *testing.B) {
	sh := ParseSheet(buildBenchSheet500())
	root, _ := buildBenchDOM300()
	// 预先解析每个节点的内联样式，模拟 gmd 布局阶段对整棵 DOM 树做 Compute。
	type flatNode struct {
		n         *node
		parentIdx int
		inline    []Decl
	}
	var nodes []flatNode
	var walk func(n *node, parentIdx int)
	walk = func(n *node, parentIdx int) {
		idx := len(nodes)
		var inl []Decl
		if st := n.attrs["style"]; st != "" {
			inl = ParseDecls(st)
		}
		nodes = append(nodes, flatNode{n: n, parentIdx: parentIdx, inline: inl})
		for _, k := range n.kids {
			walk(k, idx)
		}
	}
	walk(root, -1)
	styles := make([]*Style, len(nodes))

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for j := range nodes {
			var pst *Style
			if p := nodes[j].parentIdx; p >= 0 {
				pst = styles[p]
			}
			styles[j] = Compute(sh, nodes[j].n, "", nodes[j].inline, pst, 16)
		}
		benchStyleSink = styles[len(styles)-1]
	}
}
