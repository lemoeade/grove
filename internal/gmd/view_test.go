package gmd

import (
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"github.com/lemoeade/grove/internal/css"
	"github.com/lemoeade/grove/internal/testutil"
)

// show 在一个 w×h 的无头窗口里画 src，返回 Tester。
func show(t *testing.T, src string, o *Options, w, h int, dark bool) *wui.Tester {
	t.Helper()
	if o == nil {
		o = &Options{}
	}
	view := func(c *wui.Context) {
		wui.Scroll(c).Width(float32(w)).Height(float32(h)).Children(func() {
			wui.Column(c).FillWidth().Padding(16, 24).Children(func() { View(c, src, o) })
		})
	}
	tt := wui.NewTester(view, w, h)
	tt.SetDark(dark)
	tt.Frame()
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	return tt
}

func find(t *testing.T, tt *wui.Tester, s string) wui.Rect {
	t.Helper()
	rc, ok := tt.Find(s)
	if !ok {
		t.Fatalf("界面上没有 %q；texts=%q", s, tt.Texts())
	}
	return rc
}

func shot(t *testing.T, tt *wui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("WORKBENCH_SHOT")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

// at 是截图里 (x, y)（点）那一个像素的颜色。
func at(tt *wui.Tester, x, y float32) (r, g, b uint8) {
	s := scaleOf(tt)
	c := tt.Image().RGBAAt(int(x*s), int(y*s))
	return c.R, c.G, c.B
}

var testW = 900

func scaleOf(tt *wui.Tester) float32 {
	return float32(tt.Image().Bounds().Dx()) / float32(testW)
}

func TestMarkdownBasics(t *testing.T) {
	src := "# 标题一\n\n一段 **粗体** 和 `代码`，还有[链接](https://example.com)。\n\n" +
		"- 第一项\n- 第二项\n\n1. 甲\n2. 乙\n\n| 名字 | 值 |\n|---|---|\n| a | 1 |\n\n```go\nfunc main() {}\n```\n\n> 引用的话\n"
	tt := show(t, src, nil, testW, 700, false)
	for _, s := range []string{"标题一", "第一项", "第二项", "名字", "引用的话"} {
		find(t, tt, s)
	}
	if !tt.HasText("func main() {}") && !tt.HasText("func") {
		t.Fatalf("代码块没画出来：%q", tt.Texts())
	}
	if a, b := find(t, tt, "第一项"), find(t, tt, "第二项"); b.Y <= a.Y {
		t.Fatalf("列表项没往下排：%v %v", a, b)
	}
}

// cpptLike 是照架构文档常见写法造的一段带样式的 HTML：<style> 里的 class、三列的 grid 卡片、flex 一行、
// 左边框着色的提示、带底色的表头、行内的小圆点、::before 的记号、display:none 的不显示。
const cpptLike = `# 架构

<style>
.arch { display: grid; grid-template-columns: repeat(3, 1fr); gap: 12px; margin: 8px 0; }
.card { background: #e8f1ff; border: 1px solid #9ab8e8; border-radius: 8px; padding: 10px 12px; }
.card h4 { margin: 0 0 4px; color: #1d4ed8; font-size: 15px; }
.card.warn { background: #fff4e5; border-color: #f0b46a; }
.row { display: flex; gap: 8px; align-items: center; }
.pill { background: #2563eb; color: white; border-radius: 999px; padding: 2px 10px; }
.note { border-left: 4px solid #22c55e; background: #f0fdf4; padding: 6px 10px; }
.dot { display: inline-block; width: 10px; height: 10px; border-radius: 50%; background: #ef4444; margin-right: 6px; }
.tag::before { content: "▶ "; color: #9333ea; }
.hidden { display: none; }
table.t { border-collapse: collapse; }
table.t th { background: #334155; color: #fff; padding: 4px 8px; }
table.t td { border: 1px solid #cbd5e1; padding: 4px 8px; }
</style>

<div class="arch">
  <div class="card"><h4>接入层</h4>网关与鉴权</div>
  <div class="card"><h4>服务层</h4>订单服务</div>
  <div class="card warn"><h4>存储层</h4>主从数据库</div>
</div>

<div class="row"><span class="pill">步骤一</span><span class="pill">步骤二</span><span class="tag">尾巴</span></div>

<div class="note"><span class="dot"></span>注意：写操作走主库<span class="hidden">看不见的字</span></div>

<table class="t"><tr><th>模块</th><th>负责人</th></tr><tr><td>网关</td><td>甲组</td></tr></table>

正文接着往下。
`

func TestHTMLCSS(t *testing.T) {
	for _, dark := range []bool{false, true} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			tt := show(t, cpptLike, nil, testW, 760, dark)
			shot(t, tt, "gmd-html-"+name+".png")
			// grid：三张卡片一行，从左到右
			a, b, c := find(t, tt, "接入层"), find(t, tt, "服务层"), find(t, tt, "存储层")
			if !(a.X < b.X && b.X < c.X) || abs(a.Y-b.Y) > 2 || abs(b.Y-c.Y) > 2 {
				t.Fatalf("grid 的三张卡片没排成一行：%v %v %v", a, b, c)
			}
			if b.X-a.X < 200 {
				t.Fatalf("1fr 的三列没铺满：%v %v", a, b)
			}
			body := find(t, tt, "网关与鉴权")
			if body.Y <= a.Y {
				t.Fatalf("卡片正文该在标题下面：%v %v", a, body)
			}
			// 卡片的底色画出来了（标题左上方一点，在卡片的内边距里）
			if r, g, bl := at(tt, a.X-4, a.Y+2); !(bl > r && bl > 200 && g > 200) {
				t.Fatalf("卡片底色不对：%d %d %d", r, g, bl)
			}
			if r, g, bl := at(tt, c.X-4, c.Y+2); !(r > 240 && bl < 240) {
				t.Fatalf("warn 卡片的底色不对：%d %d %d", r, g, bl)
			}
			// flex：两个胶囊同一行
			p1, p2 := find(t, tt, "步骤一"), find(t, tt, "步骤二")
			if abs(p1.Y-p2.Y) > 2 || p2.X <= p1.X+p1.W {
				t.Fatalf("flex 一行不对：%v %v", p1, p2)
			}
			// ::before 的记号
			if !tt.HasText("▶ ") && !tt.HasText("▶") {
				found := false
				for _, s := range tt.Texts() {
					found = found || strings.Contains(s, "▶")
				}
				if !found {
					t.Fatalf("::before 没画：%q", tt.Texts())
				}
			}
			// display:none
			for _, s := range tt.Texts() {
				if strings.Contains(s, "看不见的字") {
					t.Fatal("display:none 的还画出来了")
				}
			}
			// 表格
			m, g := find(t, tt, "模块"), find(t, tt, "网关")
			if g.Y <= m.Y {
				t.Fatalf("表格的行不对：%v %v", m, g)
			}
			// HTML 前后的 Markdown 照常
			find(t, tt, "架构")
			end := find(t, tt, "正文接着往下。")
			if end.Y <= g.Y {
				t.Fatalf("HTML 后面的段落位置不对：%v", end)
			}
		})
	}
}

// 暗色主题里：卡片是作者写的浅底、字是主题的浅色时，字换成看得清的深色。
func TestHTMLContrast(t *testing.T) {
	src := `<div style="background:#ffffff;padding:8px">白底上的字</div>`
	tt := show(t, src, nil, testW, 200, true)
	rc := find(t, tt, "白底上的字")
	img := tt.Image()
	s := scaleOf(tt)
	dark := 0
	for y := int(rc.Y * s); y < int((rc.Y+rc.H)*s); y++ {
		for x := int(rc.X * s); x < int((rc.X+rc.W)*s); x++ {
			c := img.RGBAAt(x, y)
			if int(c.R)+int(c.G)+int(c.B) < 200 {
				dark++
			}
		}
	}
	if dark < 20 {
		t.Fatalf("白底上的字没换成深色（深像素 %d 个）", dark)
	}
}

func TestDocCSS(t *testing.T) {
	src := "<style>.a{color:red}</style>\n\n```html\n<style>.b{color:blue}</style>\n```\n"
	got := DocCSS(src)
	if !strings.Contains(got, ".a{color:red}") || strings.Contains(got, ".b") {
		t.Fatalf("DocCSS = %q", got)
	}
	if DocCSS("# 没有样式\n") != "" {
		t.Fatal("没有 <style> 该是空的")
	}
}

func TestWantsCSS(t *testing.T) {
	cases := []struct {
		src, css string
		want     bool
	}{
		{`<p align="center"><img src="x.png"></p>`, "", false},
		{`<div class="card">x</div>`, "", false},
		{`<div class="card">x</div>`, ".card{}", true},
		{`<div style="background:#eee">x</div>`, "", true},
		{`<div style="text-align:center">x</div>`, "", false},
		{`<style>.x{}</style><div>x</div>`, "", true},
	}
	for _, c := range cases {
		if got := WantsCSS(c.src, c.css); got != c.want {
			t.Errorf("WantsCSS(%q, %q) = %v", c.src, c.css, got)
		}
	}
}

// 只有 <style> 的 HTML 块不占地方：上下两段之间和没有它时一样近。
func TestInvisibleBlock(t *testing.T) {
	plain := show(t, "上一段\n\n下一段\n", nil, testW, 200, false)
	styled := show(t, "上一段\n\n<style>.x{color:red}</style>\n\n下一段\n", nil, testW, 200, false)
	gap := func(tt *wui.Tester) float32 { return find(t, tt, "下一段").Y - find(t, tt, "上一段").Y }
	if g1, g2 := gap(plain), gap(styled); abs(g1-g2) > 1 {
		t.Fatalf("只有 <style> 的块占了地方：%v vs %v", g1, g2)
	}
}

func abs(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// 表格照浏览器的自动表格布局（VS Code 的预览就是）：列放得下时按内容宽、不铺满；放不下时整张表就是这一栏宽，
// 列按要的宽成比例让，长的那列多折几行，不会有一列挤成一字一行、整张表横着滚出去；折不开的也放不下才横着滚。
func TestTableAutoLayout(t *testing.T) {
	long := strings.Repeat("这一列写得很长，说明数据从哪里来、谁负责、出了问题找谁；", 4)
	src := "| 事实 | 来源 | 说明 |\n|---|---|---|\n" +
		"| 当前训练容器可写层用量 | kubelet stats/summary 的 workspace.rootfs | " + long + " |\n" +
		"| 节点、Pod、HAMi 设备和占用 | K8s API / HAMi 注解 | 短 |\n"
	tt := show(t, src, nil, testW, 700, false)
	shot(t, tt, "gmd-table.png")
	h1, h2, h3 := find(t, tt, "事实"), find(t, tt, "来源"), find(t, tt, "说明")
	right := float32(testW - 24)
	if !(h1.X < h2.X && h2.X < h3.X) || h3.X > right-100 {
		t.Fatalf("三列没都放进这一栏：%v %v %v", h1, h2, h3)
	}
	// 第三列最宽（要的最多），第一、二列不比它宽
	if w3, w1 := right-h3.X, h2.X-h1.X; w3 < w1 {
		t.Fatalf("长的那列反而窄：第一列 %v，第三列 %v", w1, w3)
	}
	// 短行不被撑高：第二行（“节点…”）紧跟着第一行的长文字下面，长文字只折了几行
	r1, r2 := find(t, tt, "当前训练容器可写层用量"), find(t, tt, "节点、Pod、HAMi 设备和占用")
	if r2.Y-r1.Y > 8*r1.H {
		t.Fatalf("第一行太高（长的那列挤窄了）：%v → %v", r1, r2)
	}

	// 放得下的小表按内容宽，不铺满一栏
	tt = show(t, "| 甲 | 乙 |\n|---|---|\n| 1 | 2 |\n", nil, testW, 300, false)
	if a, b := find(t, tt, "甲"), find(t, tt, "乙"); b.X-a.X > 120 {
		t.Fatalf("小表被撑宽了：%v %v", a, b)
	}

	// 折不开的长串放不下：横着滚，最后一列在这一栏右边外面
	tok := strings.Repeat("abcdefghij", 12)
	tt = show(t, "| x | y |\n|---|---|\n| "+tok+" | "+tok+"z |\n", nil, testW, 300, false)
	tt.Frame()
	if rc := find(t, tt, tok+"z"); rc.X < float32(testW)*0.75 { // Find 给的是滚动视口里看得见的那截
		t.Fatalf("折不开的第一列被挤窄了（第二列从 %v 起）", rc.X)
	}
}

// Block 钩子在块前面放的东西有一帧没一帧（Grove 的跳转记号）：后面的表格照样排，不因为 ID 挪了拿到别人的框、
// 以为放不下，一帧缩到最窄（高出一大截）。
func TestBlockHookSteady(t *testing.T) {
	long := strings.Repeat("这一格写得很长，第二列窄的时候折成好多行；", 3)
	var b strings.Builder
	b.WriteString("| 入口 | 内容 |\n|---|---|\n")
	for i := range 8 {
		b.WriteString("| [入口](a.md) | " + long + strings.Repeat("。", i) + " |\n")
	}
	extra := false
	var heights []float32
	o := &Options{Block: func(c *wui.Context, d *parser.Document, i int) bool {
		if d.Block(i).Kind == parser.Table {
			probe := wui.Box(c).Absolute().Top(0).Bottom(0).Left(0).Right(0) // 量表格这一块多高；放在前面，自己的 ID 不挪
			if h := probe.Bounds().H; h > 0 {
				heights = append(heights, h)
			}
			if extra {
				wui.Box(c).Absolute().Width(1).Height(1)
			}
		}
		return false
	}}
	tt := show(t, b.String(), o, testW, 700, false)
	for k := range 6 {
		extra = k%2 == 0
		tt.Frame()
	}
	if len(heights) < 4 {
		t.Fatalf("表格没排几帧：%v", heights)
	}
	for _, h := range heights {
		if abs(h-heights[0]) > 1 {
			t.Fatalf("钩子多放一个东西时表格重排了：%v", heights)
		}
	}
}

// 表格的 colspan 夹在 1 到 1000（HTML 标准），列数不超过 css.MaxTracks：
// <td colspan="200000000"> 不变成两亿条轨道（每帧都要建），表格照常画出来。
func TestHTMLTableColspanCap(t *testing.T) {
	for v, want := range map[string]int{"": 1, "0": 1, "-3": 1, "x": 1, "4": 4, "1000": 1000, "200000000": 1000} {
		h := parseHTML(`<table><tr><td colspan="` + v + `">a</td></tr></table>`)
		var td *hnode
		var walk func([]*hnode)
		walk = func(ns []*hnode) {
			for _, n := range ns {
				if n.tag == "td" {
					td = n
				}
				walk(n.kids)
			}
		}
		walk(h)
		if td == nil {
			t.Fatalf("colspan=%q：没有 td", v)
		}
		if got := colspan(td); got != want {
			t.Errorf("colspan=%q：%d，要 %d", v, got, want)
		}
	}
	src := "<table><tr><td colspan=\"200000000\">宽格子</td><td>右边</td></tr>" +
		"<tr><td>" + strings.Repeat(`x</td><td colspan="1000">`, 3) + "末尾</td></tr></table>\n\n正文。\n"
	tt := show(t, src, nil, testW, 400, false)
	find(t, tt, "宽格子")
	find(t, tt, "正文。")
}

// 表格一行一行排：短的行不接在上一行后面；rowspan 跨下去的格子占着下面几行的那一列，下面的格子往右让；
// rowspan="0" 跨到最后一行；标题在第一行。
func TestHTMLTableRows(t *testing.T) {
	src := `<table><caption>标题</caption>` +
		`<tr><td>甲</td></tr>` +
		`<tr><td rowspan="2">乙乙乙乙</td><td>丙</td><td rowspan="0">丁</td></tr>` +
		`<tr><td>戊</td></tr>` +
		`<tr><td>己</td><td>庚</td></tr></table>`
	tt := show(t, src, nil, testW, 400, false)
	cap, a, b, c, d, e, f, g := find(t, tt, "标题"), find(t, tt, "甲"), find(t, tt, "乙乙乙乙"), find(t, tt, "丙"), find(t, tt, "丁"), find(t, tt, "戊"), find(t, tt, "己"), find(t, tt, "庚")
	if cap.Y >= a.Y {
		t.Errorf("标题不在第一行：标题 y=%v，甲 y=%v", cap.Y, a.Y)
	}
	if abs(b.X-a.X) > 1 || b.Y <= a.Y {
		t.Errorf("第二行的乙没在甲下面：甲 %+v 乙 %+v", a, b)
	}
	if abs(e.X-c.X) > 1 || e.Y <= c.Y {
		t.Errorf("乙跨两行，第三行的戊该在丙下面：丙 %+v 戊 %+v", c, e)
	}
	if abs(f.X-a.X) > 1 || f.Y <= e.Y || abs(g.X-c.X) > 1 {
		t.Errorf("第四行从第一列排起：甲 %+v 己 %+v 丙 %+v 庚 %+v", a, f, c, g)
	}
	if d.X <= c.X {
		t.Errorf("丁该在第三列：丙 %+v 丁 %+v", c, d)
	}
}

// planOf 解析 src、算好样式，排出里面第一张表。
func planOf(t *testing.T, src string) (*htmlState, *hnode, *tablePlan) {
	t.Helper()
	st := newState()
	st.o = &Options{}
	st.th.FontSize = 16
	hs := st.layoutHTML(src, css.ParseSheet(""))
	var table *hnode
	var walk func([]*hnode)
	walk = func(ns []*hnode) {
		for _, n := range ns {
			if table == nil && n.tag == "table" {
				table = n
			}
			walk(n.kids)
		}
	}
	walk(hs.roots)
	if table == nil {
		t.Fatal("没有 table")
	}
	return hs, table, hs.tablePlan(table)
}

// 排表格不再每帧建一张行 × 列的占位表，每列只记“被上面的格子占到第几行”：排出来的位置要和用二维占位表排的一模一样，
// 且任何跨行跨列的格子之间都不会重叠（跨行跨列、rowspan="0"、参差的行）。一张表只排一次。
func TestHTMLTablePlan(t *testing.T) {
	type pos struct{ row, col, cols, span int }
	// dense 是用二维 taken[行][列] 占位表的参考实现：推进 c 直到 c..c+colspan-1 全空，且检验绝无重叠。
	dense := func(p *tablePlan) []pos {
		var out []pos
		taken := map[[2]int]bool{}
		for ri, row := range p.rows {
			c := 0
			for _, cell := range row.kids {
				if cell.tag == "" || cell.display() != "table-cell" {
					continue
				}
				n := colspan(cell)
				for {
					free := true
					for dc := range n {
						if taken[[2]int{ri, c + dc}] {
							c = c + dc + 1
							free = false
							break
						}
					}
					if free {
						break
					}
				}
				span := rowspan(cell)
				if span == 0 || ri+span > len(p.rows) {
					span = len(p.rows) - ri
				}
				for dr := range span {
					for dc := range n {
						if taken[[2]int{ri + dr, c + dc}] {
							t.Fatalf("格子在 (%d, %d) 重叠", ri+dr, c+dc)
						}
						taken[[2]int{ri + dr, c + dc}] = true
					}
				}
				out = append(out, pos{ri, c, n, span})
				c += n
			}
		}
		return out
	}
	td := func(cs, rs int) string {
		return `<td colspan="` + itoa(cs) + `" rowspan="` + itoa(rs) + `">x</td>`
	}
	tables := []string{
		`<table><tr>` + td(1, 1) + `</tr><tr>` + td(1, 2) + td(1, 1) + td(1, 0) + `</tr><tr>` + td(1, 1) + `</tr><tr>` + td(1, 1) + td(1, 1) + `</tr></table>`,
		// 第二行的宽格子（colspan=3）不能压在上面跨下来的第 1–2 列上，要往右避开到第 3 列
		`<table><tr>` + td(1, 1) + td(2, 3) + `</tr><tr>` + td(3, 2) + `</tr><tr>` + td(1, 1) + td(1, 1) + `</tr><tr>` + td(1, 1) + td(1, 1) + td(1, 1) + td(1, 1) + `</tr></table>`,
		`<table><thead><tr>` + td(2, 0) + td(1, 1) + `</tr></thead><tbody><tr>` + td(1, 5) + `</tr><tr></tr><tr>` + td(4, 1) + td(1, 1) + `</tr></tbody></table>`,
	}
	// 再来一批随便凑的
	seed := uint32(7)
	rnd := func(n int) int {
		seed = seed*1664525 + 1013904223
		return int(seed>>16) % n
	}
	for range 40 {
		var b strings.Builder
		b.WriteString("<table>")
		for range 2 + rnd(8) {
			b.WriteString("<tr>")
			for range rnd(5) {
				b.WriteString(td(1+rnd(4), rnd(5)))
			}
			b.WriteString("</tr>")
		}
		b.WriteString("</table>")
		tables = append(tables, b.String())
	}
	for _, src := range tables {
		hs, table, p := planOf(t, src)
		var got []pos
		for _, c := range p.cells {
			got = append(got, pos{c.row, c.col, c.cols, c.span})
		}
		if want := dense(p); !slices.Equal(got, want) {
			t.Errorf("%s\n排成 %v\n该是   %v", src, got, want)
		}
		if hs.tablePlan(table) != p {
			t.Error("同一张表排了两次")
		}
	}
}

// 行数 × 列数不超过 maxTableCells：三万行、每行一个 colspan="1000" 的格子，以前每帧建三千万格的占位表
// （Grid 自己还要一张），现在列数的上限跟着行数降，行都还在。小表不受影响。
func TestHTMLTableCellsCap(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<table><tr><td colspan="1000" rowspan="0">宽格子</td><td>右边</td></tr>`)
	for range maxTableRows - 1 {
		b.WriteString(`<tr><td colspan="1000" rowspan="2">x</td></tr>`)
	}
	b.WriteString("</table>")
	src := b.String()
	_, _, p := planOf(t, src)
	if len(p.rows) != maxTableRows || p.cols == 0 || len(p.rows)*p.cols > maxTableCells {
		t.Fatalf("%d 行 × %d 列，超过 %d 格", len(p.rows), p.cols, maxTableCells)
	}
	for _, c := range p.cells {
		if c.col+c.cols > p.cols || c.row+c.span > len(p.rows) {
			t.Fatalf("格子 %+v 出了 %d 行 × %d 列", c, len(p.rows), p.cols)
		}
	}
	if _, _, small := planOf(t, `<table><tr><td colspan="1000">a</td><td>b</td></tr><tr><td>c</td></tr></table>`); small.cols != css.MaxTracks {
		t.Errorf("两行的表列数不该降：%d 列", small.cols)
	}

	if testutil.Race {
		return // 下面量的是分配，-race 下画三万行要二十多秒，不多跑一遍
	}
	// 画起来每帧不再分配行 × 列那么多：以前五帧 500 多 MB，现在二十几 MB（三万个格子自己的元素）。
	tt := show(t, src+"\n\n正文。\n", nil, testW, 400, false)
	find(t, tt, "宽格子")
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	for range 5 {
		tt.Frame()
	}
	runtime.ReadMemStats(&m1)
	if mb := (m1.TotalAlloc - m0.TotalAlloc) >> 20; mb > 100 {
		t.Errorf("三万行的表画五帧分配了 %d MB", mb)
	}
}

// 只有 <style> 的 HTML 块不占地方：接手 HTML 块（Options.HTML，Grove 的预览总是给）时也一样，下面的标题不多隔一块。
func TestInvisibleHTMLWithHook(t *testing.T) {
	src := "# A\n\n<style>p { color: red }</style>\n\n# B\n"
	y := func(o *Options) float32 {
		tt := show(t, src, o, testW, 400, false)
		return find(t, tt, "B").Y
	}
	plain := y(nil)
	hooked := y(&Options{HTML: func(c *wui.Context, html string) {}}) // Grove 的钩子给 <style> 什么都不画
	if hooked != plain {
		t.Fatalf("heading B at %v with Options.HTML, %v without", hooked, plain)
	}
}

// 空代码块不会因块数计算公式（(0+31)/32 == 0 != 1）每帧重建；非空代码块在 doc/源码未变时跳过逐行扫描；
// 主题变化和流式追加仍能正常更新高亮。
func TestCodeHighlightCachingAndEmptyBlock(t *testing.T) {
	st := newState()
	st.o = &Options{}
	st.th = *markdown.DefaultTheme(&wui.Theme{})
	st.doc = parser.New(parser.Default)

	// 1. 空代码块：二次 highlight 不得清空/重建 chunk
	st.doc.Set("```go\n```\n")
	cs := st.codeState(1)
	st.highlight(cs, 1)
	if len(cs.chunks) != 1 || !cs.chunks[0].ok || len(cs.chunks[0].spans) != 1 {
		t.Fatalf("空代码块初始化异常：%+v", cs.chunks)
	}
	// 在 span 里塞一个哨兵标记：如果下一帧错误重建了，哨兵会被冲掉
	cs.chunks[0].spans[0].Text = "SENTINEL"
	st.highlight(cs, 1)
	if cs.chunks[0].spans[0].Text != "SENTINEL" {
		t.Fatal("空代码块在源码未变时每帧重建了 chunk")
	}
	// 即使其他块变动导致 d.Source() 改变（走逐行比较路径），空代码块仍不应重建
	st.doc.Set("```go\n```\n\n尾巴\n")
	st.highlight(cs, 1)
	if cs.chunks[0].spans[0].Text != "SENTINEL" {
		t.Fatal("无关段落变动时，空代码块不应重建 chunk")
	}

	// 2. 非空代码块：源码未变时直接命中 (doc, src) 快路径，不逐行比对；追加新行后增量更新；主题变化（chunks 清零）后重建
	st.doc.Set("```go\nvar a = 1\nvar b = 2\n```\n")
	cs2 := st.codeState(1)
	st.highlight(cs2, 1)
	if len(cs2.lines) != 2 || len(cs2.chunks) != 1 {
		t.Fatalf("非空代码块状态异常：lines=%d chunks=%d", len(cs2.lines), len(cs2.chunks))
	}
	// 篡改 cs2.lines[0]：若快路径命中不会扫描 lines，哨兵保持原样
	cs2.lines[0] = "TAMPERED"
	cs2.chunks[0].spans[0].Text = "KEPT"
	st.highlight(cs2, 1)
	if cs2.chunks[0].spans[0].Text != "KEPT" {
		t.Fatal("源码未变时应直接命中快路径跳过逐行扫描")
	}
	// 恢复后流式追加新行：触发重建并包含新行
	cs2.lines[0] = "var a = 1"
	st.doc.Set("```go\nvar a = 1\nvar b = 2\nvar c = 3\n```\n")
	st.highlight(cs2, 1)
	if len(cs2.lines) != 3 || cs2.lines[2] != "var c = 3" {
		t.Fatalf("流式追加未更新：%q", cs2.lines)
	}
	// 主题变更清空 cs2.chunks 后，即使源码未变也会按新配色重建 chunk
	cs2.chunks = cs2.chunks[:0]
	st.highlight(cs2, 1)
	if len(cs2.chunks) != 1 || !cs2.chunks[0].ok {
		t.Fatalf("主题变更后未重建 chunk：%+v", cs2.chunks)
	}
}

// numberNotes 与 HTMLBlock 的 invisible 结果按 (doc, src) 缓存：文档未变时不重复遍历全块或跑正则，文档变化时失效重算。
func TestViewPerFrameCaches(t *testing.T) {
	st := newState()
	st.o = &Options{}
	st.doc = parser.New(parser.Default)
	st.doc.Set("正文[^a]\n\n<style>.x{color:red}</style>\n\n<div>可见</div>\n\n[^a]: 注释一\n")

	st.numberNotes()
	if got := st.noteNumber("a"); got != 1 {
		t.Fatalf("首次编号 = %d，要 1", got)
	}
	// 放一个哨兵验证二次调用未重扫
	st.notes["sentinel"] = 99
	st.numberNotes()
	if st.notes["sentinel"] != 99 {
		t.Fatal("文档未变时 numberNotes 不应重复遍历清空重建")
	}

	// 找到两个 HTMLBlock 并验证 isInvisibleHTML 缓存
	var styleIdx, divIdx int
	for i := 1; i < st.doc.Len(); i++ {
		if st.doc.Block(i).Kind == parser.HTMLBlock {
			if strings.Contains(st.doc.Lines(i), "<style>") {
				styleIdx = i
			} else {
				divIdx = i
			}
		}
	}
	if styleIdx == 0 || divIdx == 0 {
		t.Fatalf("未找到 HTMLBlock：style=%d div=%d", styleIdx, divIdx)
	}
	if !st.isInvisibleHTML(styleIdx) || st.isInvisibleHTML(divIdx) {
		t.Fatal("isInvisibleHTML 初始判断不对")
	}
	// 翻转缓存条目验证未重跑正则
	st.invis[styleIdx] = false
	if st.isInvisibleHTML(styleIdx) {
		t.Fatal("文档未变时 isInvisibleHTML 应命中缓存")
	}

	// 文档源码变化（含流式追加）：两个缓存都必须失效并重算
	st.doc.Set(st.doc.Source() + "\n[^b]: 注释二\n")
	st.numberNotes()
	if _, stale := st.notes["sentinel"]; stale || st.noteNumber("b") != 2 {
		t.Fatalf("源码变化后 numberNotes 未重算：%+v", st.notes)
	}
	if !st.isInvisibleHTML(styleIdx) {
		t.Fatal("源码变化后 isInvisibleHTML 缓存未失效重算")
	}
}

// 回归测试：Markdown 代码块经 highlight.LanguageNamed 查找语言，Vue 代码块能正常分词高亮。
func TestVueCodeBlockHighlighted(t *testing.T) {
	st := newState()
	st.o = &Options{}
	st.th = *markdown.DefaultTheme(&wui.Theme{})
	st.doc = parser.New(parser.Default)
	st.doc.Set("```vue\n<template><div class=\"box\">{{ msg }}</div></template>\n<script setup>\nconst msg = 'hi'\n</script>\n```\n")

	cs := st.codeState(1)
	if cs.tok == nil {
		t.Fatal("vue 代码块未获取到分词器")
	}
	st.highlight(cs, 1)
	totalToks := 0
	for _, ts := range cs.toks {
		totalToks += len(ts)
	}
	if totalToks == 0 {
		t.Fatal("vue 代码块未产生语法高亮 token")
	}
	if len(cs.chunks) == 0 || len(cs.chunks[0].spans) <= 1 {
		t.Fatalf("vue 代码块未生成高亮 span：%+v", cs.chunks)
	}
}

// TestDeepPseudo：嵌套到层数上限的元素也有 ::before 时不崩（伪元素那一层没有 box，以前画的时候空指针、整个应用崩掉）。
func TestDeepPseudo(t *testing.T) {
	src := "<style>div::before{content:'x'} div::after{content:'y'}</style>\n\n" +
		strings.Repeat("<div>", 70) + "deep" + strings.Repeat("</div>", 70) + "\n"
	tt := show(t, src, nil, 600, 400, false)
	// 超过上限的那几层（连同里面的 "deep"）本来就不解析；上限以内的伪元素照画
	if !slices.Contains(tt.Texts(), "x") || !slices.Contains(tt.Texts(), "y") {
		t.Fatalf("上限以内的伪元素该画出来：%q", tt.Texts())
	}
}

// TestPreAuthorBox：代码块样子的 <pre>（作者没写底色、边框）也照作者写的高度、最小高度画（以前只认宽度、圆角、内边距）。
func TestPreAuthorBox(t *testing.T) {
	below := func(style string) float32 {
		src := "<div><pre" + style + "><code>abc</code></pre><p>after</p></div>\n"
		return find(t, show(t, src, nil, 600, 800, false), "after").Y
	}
	plain := below("")
	for _, st := range []string{` style="height:300px"`, ` style="min-height:300px"`} {
		if got := below(st); got-plain < 200 {
			t.Errorf("%s：后面的段落在 %v，没加高的在 %v", st, got, plain)
		}
	}
}
