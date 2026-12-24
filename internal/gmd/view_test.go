package gmd

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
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
	return showState(t, newStateFunc(src, o, nil), w, h, dark)
}

// newStateFunc 建一个 View，视图的状态留在 keep 里（可以是 nil）给测试看。
func newStateFunc[V wui.StringValue](src V, o *Options, keep **viewState) func() {
	return func() {
		st := newStateWith(o)
		if keep != nil {
			*keep = st
		}
		st.view(stringReader(src))
	}
}

func showState(t *testing.T, view func(), w, h int, dark bool) *wui.Tester {
	t.Helper()
	tt := wui.NewTester(func() {
		wui.ScrollView().Style(style.Width(w), style.Height(h)).Children(func() {
			wui.Column().Style(style.Padding(16, 24)).Children(view)
		})
	}, float32(w), float32(h))
	t.Cleanup(tt.Close)
	tt.SetDark(dark)
	tt.Frame()
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	return tt
}

func pt(x, y float32) wui.Point { return wui.Point{X: x, Y: y} }

// fillParent 让一个探针盖住它所在的那一块。
var fillParent = style.Of(style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Left(0), style.Right(0))

func find(t *testing.T, tt *wui.Tester, s string) wui.Rect {
	t.Helper()
	rc, ok := tt.Find(s)
	if !ok {
		t.Fatalf("界面上没有 %q；texts=%q", s, tt.Texts())
	}
	return rc
}

// boxes 是所有角色为 role 的元素的框。
func boxes(tt *wui.Tester, role wui.AccessRole) (out []wui.Rect) {
	for _, a := range tt.AccessAll() {
		if a.Role == role {
			out = append(out, a.Bounds)
		}
	}
	return out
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

// grayBitmap 是一张 120×40 的灰图。
func grayBitmap() *wui.Bitmap {
	pic := image.NewRGBA(image.Rect(0, 0, 120, 40))
	for i := range pic.Pix {
		pic.Pix[i] = 0x80
	}
	return wui.NewBitmap(pic)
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
	// 整张表都在这一栏里，没有横着滚出去：放不下时表的右边就是这一栏的右边
	if tb := boxes(tt, wui.RoleColumnHeader); len(tb) != 3 || abs(tb[2].X+tb[2].W-(right-1)) > 1 {
		t.Fatalf("表头的三格：%v，右边该在 %v", tb, right-1)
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

// Block 钩子在块前面放的东西时有时没有（Grove 的跳转记号）：后面的表格照样排，高度不变。
func TestBlockHookSteady(t *testing.T) {
	long := strings.Repeat("这一格写得很长，第二列窄的时候折成好多行；", 3)
	var b strings.Builder
	b.WriteString("| 入口 | 内容 |\n|---|---|\n")
	for i := range 8 {
		b.WriteString("| [入口](a.md) | " + long + strings.Repeat("。", i) + " |\n")
	}
	extra := wui.NewSignal(false)
	var heights []float32
	var probe wui.Element
	o := &Options{Block: func(d *parser.Document, i int) bool {
		if d.Block(i).Kind == parser.Table {
			probe = wui.Box().Style(fillParent) // 量表格这一块多高
			if extra.Get() {
				wui.Box().Style(style.Position(style.Absolute), style.Width(1), style.Height(1))
			}
		}
		return false
	}}
	tt := show(t, b.String(), o, testW, 700, false)
	for k := range 6 {
		extra.Set(k%2 == 0)
		tt.Frame()
		heights = append(heights, probe.Bounds().H)
	}
	if heights[0] <= 0 {
		t.Fatalf("没量到表格：%v", heights)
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

	// 写了 display 的 <tbody>、<tr>、<td> 还是行和格子，不能连内容一起没了；flex 的格子里面照 flex 排
	src = `<table><tbody style="display:block"><tr style="display:flex"><td>甲</td><td style="display:flex;gap:20px"><b>乙</b><b>丙</b></td>` +
		`<td style="display:block">丁</td><td style="display:none">戊</td></tr></tbody></table>`
	tt = show(t, src, nil, testW, 400, false)
	a, b, c, d = find(t, tt, "甲"), find(t, tt, "乙"), find(t, tt, "丙"), find(t, tt, "丁")
	if !(a.X < b.X && b.X+b.W+19 < c.X && c.X < d.X) || a.Y != d.Y || tt.HasText("戊") {
		t.Errorf("甲 乙 丙 丁该在一行里，乙丙隔 20：%+v %+v %+v %+v，全部 %q", a, b, c, d, tt.Texts())
	}
}

// planOf 排出 src 里第一张表的格子。
func planOf(t *testing.T, src string) *tablePlan {
	t.Helper()
	return planTable(tableOf(t, src))
}

// tableOf 是 src 里第一张表。
func tableOf(t *testing.T, src string) *hnode {
	t.Helper()
	st := newState()
	st.o = &Options{}
	st.th.FontSize = 16
	var find func([]*hnode) *hnode
	find = func(ns []*hnode) *hnode {
		for _, n := range ns {
			if n.tag == "table" {
				return n
			}
			if h := find(n.kids); h != nil {
				return h
			}
		}
		return nil
	}
	table := find(st.layoutHTML(src, nil).body.kids)
	if table == nil {
		t.Fatal("没有 table")
	}
	return table
}

// 摆格子（placeTable，还没并空行空列）每列只记“被上面的格子占到第几行”：摆出来的位置要和用二维占位表摆的一模一样，
// 且任何跨行跨列的格子之间都不会重叠（跨行跨列、rowspan="0"、参差的行）。
func TestHTMLTablePlan(t *testing.T) {
	type pos struct{ row, col, cols, span int }
	// dense 是用二维 taken[行][列] 占位表的参考实现：推进 c 直到 c..c+colspan-1 全空，且检验绝无重叠。
	dense := func(p *tablePlan) []pos {
		var out []pos
		taken := map[[2]int]bool{}
		for ri, row := range p.rows {
			c := 0
			for _, cell := range row.kids {
				if cell.disp != dispTableCell {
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
		return `<td colspan="` + strconv.Itoa(cs) + `" rowspan="` + strconv.Itoa(rs) + `">x</td>`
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
		p := placeTable(tableOf(t, src))
		var got []pos
		for _, c := range p.cells {
			got = append(got, pos{c.row, c.col, c.cols, c.span})
		}
		if want := dense(p); !slices.Equal(got, want) {
			t.Errorf("%s\n排成 %v\n该是   %v", src, got, want)
		}
	}
}

// 没有格子从它开始的行和列不占 Grid 的轨道，跨过它们的格子少跨几条：colspan="1000" 写"跨到头"的表还是它真有的那几列，
// 空的 <tr>、被上面的 rowspan 占满的行不算行。中间有别的行的格子开始的列留着。
func TestHTMLTablePack(t *testing.T) {
	type pos struct{ row, col, cols, span int }
	for _, tc := range []struct {
		src        string
		rows, cols int
		want       []pos
	}{
		{`<table><tr><td>a</td><td>b</td><td>c</td></tr><tr><td colspan="1000">d</td></tr></table>`, 2, 3,
			[]pos{{0, 0, 1, 1}, {0, 1, 1, 1}, {0, 2, 1, 1}, {1, 0, 3, 1}}},
		{`<table><tr><td colspan="1000">a</td><td>b</td></tr><tr><td>c</td></tr></table>`, 2, 2,
			[]pos{{0, 0, 1, 1}, {0, 1, 1, 1}, {1, 0, 1, 1}}},
		{`<table><tr><td>a</td><td colspan="5">b</td><td>c</td></tr><tr><td colspan="3">d</td><td>e</td></tr></table>`, 2, 4,
			[]pos{{0, 0, 1, 1}, {0, 1, 2, 1}, {0, 3, 1, 1}, {1, 0, 2, 1}, {1, 2, 1, 1}}},
		{`<table><tr><td rowspan="3">a</td><td>b</td></tr><tr></tr><tr><td>c</td></tr></table>`, 2, 2,
			[]pos{{0, 0, 1, 2}, {0, 1, 1, 1}, {1, 1, 1, 1}}},
		{`<table><tr><td rowspan="0" colspan="7">a</td></tr><tr></tr><tr><td>b</td></tr></table>`, 2, 2,
			[]pos{{0, 0, 1, 2}, {1, 1, 1, 1}}},
		{`<table><tr></tr></table>`, 0, 0, nil},
	} {
		p := planOf(t, tc.src)
		var got []pos
		for _, c := range p.cells {
			got = append(got, pos{c.row, c.col, c.cols, c.span})
		}
		if len(p.rows) != tc.rows || p.cols != tc.cols || !slices.Equal(got, tc.want) {
			t.Errorf("%s\n排成 %d 行 %d 列 %v\n该是   %d 行 %d 列 %v", tc.src, len(p.rows), p.cols, got, tc.rows, tc.cols, tc.want)
		}
	}
	// 画出来：宽格子后面的那一格还在它右边，下一行的在它下面
	tt := show(t, `<table><tr><td colspan="1000">宽格子</td><td>右边</td></tr><tr><td>下面</td></tr></table>`, nil, testW, 400, false)
	wide, right, below := find(t, tt, "宽格子"), find(t, tt, "右边"), find(t, tt, "下面")
	if right.X <= wide.X || abs(right.Y-wide.Y) > 1 || abs(below.X-wide.X) > 1 || below.Y <= wide.Y {
		t.Errorf("宽格子 %+v 右边 %+v 下面 %+v", wide, right, below)
	}
}

// 行数 × 列数不超过 maxTableCells：列数的上限跟着行数降，超出的格子不画、跨出去的截短（Grid 要建行 × 列的占位表）。
// 小表不受影响。最多画 maxTableRows 行；三万行、每行一个 colspan="1000" 的格子的表画得出来（原来要排二十秒）。
func TestHTMLTableCellsCap(t *testing.T) {
	limit := maxTableCells / maxTableRows
	p := &tablePlan{rows: make([]*hnode, maxTableRows), cols: 100}
	for r := range p.rows {
		p.cells = append(p.cells, tableCell{row: r, col: 0, cols: 1, span: 1},
			tableCell{row: r, col: limit - 4, cols: 30, span: 1}, tableCell{row: r, col: limit, cols: 60, span: 1})
	}
	if !p.capCols() || p.cols != limit || len(p.cells) != 2*maxTableRows {
		t.Fatalf("%d 行 × %d 列、%d 格，要 %d 列、%d 格", len(p.rows), p.cols, len(p.cells), limit, 2*maxTableRows)
	}
	for _, c := range p.cells {
		if c.cols < 1 || c.col+c.cols > p.cols {
			t.Fatalf("格子 %+v 出了 %d 列", c, p.cols)
		}
	}
	small := &tablePlan{rows: make([]*hnode, 2), cols: css.MaxTracks, cells: []tableCell{{col: css.MaxTracks - 1, cols: 1, span: 1}}}
	if small.capCols() || small.cols != css.MaxTracks || len(small.cells) != 1 {
		t.Errorf("两行的表列数不该降：%d 列 %d 格", small.cols, len(small.cells))
	}

	var b strings.Builder
	b.WriteString(`<table><tr><td colspan="1000" rowspan="0">宽格子</td><td>右边</td></tr>`)
	for range maxTableRows + 10 {
		b.WriteString(`<tr><td colspan="1000" rowspan="2">x</td></tr>`)
	}
	b.WriteString("</table>")
	src := b.String()
	if p := planOf(t, src); len(p.rows) > maxTableRows || len(p.rows)*p.cols > maxTableCells || len(p.cells) == 0 {
		t.Fatalf("%d 行 × %d 列、%d 格", len(p.rows), p.cols, len(p.cells))
	}
	tt := show(t, src+"\n\n正文。\n", nil, testW, 400, false)
	find(t, tt, "宽格子")
	find(t, tt, "正文。")
}

// 链接平时就有下划线：默认的强调色和正文是一个颜色，光靠颜色看不出是链接。Markdown 的、行内代码的、作者 HTML 里的都是；
// 作者写了 text-decoration: none 的照作者。
func TestLinksUnderlined(t *testing.T) {
	st := newState()
	st.o = &Options{}
	st.th = *markdown.DefaultTheme(&wui.Theme{})
	st.doc = parser.New(parser.Default)
	st.doc.Set("before [link](https://e.com) and [`code`](https://e.com) after")
	st.sb.d, st.sb.th, st.sb.block = st.doc, &st.th, 1
	var p para
	st.sb.build(&p, spanStyle{})
	hs := st.layoutHTML(`<p>plain <a href="https://e.com">html <b>bold</b></a> <a style="text-decoration:none" href="https://e.com">bare</a> <a name="x">anchor</a></p>`, nil)
	links := 0
	for _, pc := range append(p.pieces, st.newHTML(hs, nil).pieces(hs.body.kids[0].kids)...) {
		for _, sp := range pc.spans {
			if strings.TrimSpace(sp.text) == "" {
				continue
			}
			if want := pc.id != -1 && sp.text != "bare"; sp.under != want {
				t.Errorf("%q 的下划线是 %v，要 %v", sp.text, sp.under, want)
			}
			if pc.id != -1 {
				links++
			}
		}
	}
	if links != 5 {
		t.Errorf("链接里的字有 %d 截，要 5 截（link、code、html、bold、bare）", links)
	}
}

// 行内的 HTML 标签（<b>、<i> 这些）开着多少个都只记个数：每截字的样式、每个收尾的标签不把开着的从头数一遍。
// 几万个没收尾的 <b>、对不上的 </i> 原来是标签数的平方，五百 KB 的一段话要算十秒。开了又关的照旧。
func TestInlineHTMLTagsLinear(t *testing.T) {
	st := newState()
	st.o = &Options{}
	st.th = *markdown.DefaultTheme(&wui.Theme{})
	st.doc = parser.New(parser.Default)
	build := func(src string) []span {
		st.doc.Set(src)
		st.sb.d, st.sb.th, st.sb.block = st.doc, &st.th, 1
		var p para
		st.sb.build(&p, spanStyle{})
		var out []span
		for _, pc := range p.pieces {
			out = append(out, pc.spans...)
		}
		return out
	}
	strong := int(st.th.StrongWeight)
	type want struct {
		text   string
		weight int
		italic bool
	}
	check := func(src string, wants ...want) {
		t.Helper()
		var got []want
		for _, sp := range build(src) {
			got = append(got, want{sp.text, sp.weight, sp.italic})
		}
		if !slices.Equal(got, wants) {
			t.Errorf("%q\n排成 %+v\n该是 %+v", src, got, wants)
		}
	}
	check("a<b>b</b>c<i>d<b>e</i>f</b>g\n", want{"a", 0, false}, want{"b", strong, false}, want{"c", 0, false},
		want{"d", 0, true}, want{"e", strong, true}, want{"f", strong, false}, want{"g", 0, false})
	// 同一种开了两个，关一个还开着；对不上的收尾标签不管
	check("<b><b>a</b>b</b>c</b></i>d\n", want{"a", strong, false}, want{"b", strong, false}, want{"c", 0, false}, want{"d", 0, false})

	const n = 20000
	start := testutil.CPUTime(t)
	spans := build("a" + strings.Repeat("<b>", n) + strings.Repeat("</i>", n) + strings.Repeat("<i>x", n) + "\n")
	if d := testutil.CPUTime(t) - start; d > testutil.Budget(300*time.Millisecond) {
		t.Errorf("%d 个没收尾的 <b>、</i>、<i> 算了 %v CPU", n, d)
	}
	if last := spans[len(spans)-1]; len(spans) != n+1 || last.weight != strong || !last.italic {
		t.Errorf("%d 截字，最后一截 %+v", len(spans), last)
	}
}

// 代码块没变就不重新分词、排字（空的也算没变）；主题变化和流式追加只重做该重做的几段。
func TestCodeHighlightCachingAndEmptyBlock(t *testing.T) {
	st := newState()
	st.o = &Options{}
	st.th = *markdown.DefaultTheme(&wui.Theme{})
	st.doc = parser.New(parser.Default)

	first := func(cs *codeState) []wui.Span { return cs.chunks[0].spans.Peek() }
	mark := func(cs *codeState, s string) { cs.chunks[0].spans.Set([]wui.Span{{Text: s}}) }

	// 1. 空代码块：二次 highlight 不得清空/重建 chunk
	st.doc.Set("```go\n```\n")
	cs := newCodeState("go")
	st.highlight(cs, 1)
	if len(cs.chunks) != 1 || !cs.chunks[0].ok || len(first(cs)) != 1 {
		t.Fatalf("空代码块初始化异常：%+v", cs.chunks)
	}
	// 在 span 里塞一个哨兵标记：如果错误重建了，哨兵会被冲掉
	mark(cs, "SENTINEL")
	st.highlight(cs, 1)
	// 其他块变动也不该重建
	st.doc.Set("```go\n```\n\n尾巴\n")
	st.highlight(cs, 1)
	if first(cs)[0].Text != "SENTINEL" {
		t.Fatal("空代码块没变，不应重建 chunk")
	}

	// 2. 非空代码块：没变不重建；追加新行后增量更新；主题变化后重建
	st.doc.Set("```go\nvar a = 1\nvar b = 2\n```\n")
	cs2 := newCodeState("go")
	st.highlight(cs2, 1)
	if len(cs2.lines) != 2 || len(cs2.chunks) != 1 {
		t.Fatalf("非空代码块状态异常：lines=%d chunks=%d", len(cs2.lines), len(cs2.chunks))
	}
	mark(cs2, "KEPT")
	st.highlight(cs2, 1)
	if first(cs2)[0].Text != "KEPT" {
		t.Fatal("源码未变时不应重建 chunk")
	}
	st.doc.Set("```go\nvar a = 1\nvar b = 2\nvar c = 3\n```\n")
	st.highlight(cs2, 1)
	if len(cs2.lines) != 3 || cs2.lines[2] != "var c = 3" || first(cs2)[0].Text == "KEPT" {
		t.Fatalf("流式追加未更新：%q", cs2.lines)
	}
	mark(cs2, "KEPT")
	st.thRev++
	st.highlight(cs2, 1)
	if first(cs2)[0].Text == "KEPT" {
		t.Fatal("主题变更后未重建 chunk")
	}

	// 3. 长的代码块追加一行：前面那几段不重新排字
	long := strings.Repeat("x := 1\n", 3*chunkLines)
	st.doc.Set("```go\n" + long + "```\n")
	cs3 := newCodeState("go")
	st.highlight(cs3, 1)
	mark(cs3, "KEPT")
	st.doc.Set("```go\n" + long + "y := 2\n```\n")
	st.highlight(cs3, 1)
	if len(cs3.chunks) != 4 || first(cs3)[0].Text != "KEPT" {
		t.Fatalf("追加一行重建了前面的 chunk：%d 段", len(cs3.chunks))
	}
}

// 回归测试：Markdown 代码块经 highlight.LanguageNamed 查找语言，Vue 代码块能正常分词高亮。
func TestVueCodeBlockHighlighted(t *testing.T) {
	st := newState()
	st.o = &Options{}
	st.th = *markdown.DefaultTheme(&wui.Theme{})
	st.doc = parser.New(parser.Default)
	st.doc.Set("```vue\n<template><div class=\"box\">{{ msg }}</div></template>\n<script setup>\nconst msg = 'hi'\n</script>\n```\n")

	cs := newCodeState("vue")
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
	if len(cs.chunks) == 0 || len(cs.chunks[0].spans.Peek()) <= 1 {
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

// 字最宽排到 Options.TextWidth，靠左；引用、列表里的往右缩了，右边线还是同一条。表格、图片、排了版的 HTML 用满一栏，
// 代码块放不下最长的一行才变宽（TestCodeBoxSize）。
func TestTextWidth(t *testing.T) {
	long := strings.Repeat("word ", 60)
	src := "# " + long + "\n\n" + long + "\n\n> quoted " + long + "\n\n- item " + long + "\n\n  ```\n  in list\n  ```\n\n<p>html " + long + "</p>\n\n" +
		"<table width=\"100%\"><tr><td>cell " + long + "</td></tr></table>\n\n```\ncode " + long + "\n```\n"
	heads := []string{"word word", "quoted", "item", "html", "cell", "code", "in list"}
	boxes := func(limit float32) map[string]wui.Rect {
		tt := show(t, src, &Options{TextWidth: limit}, testW, 1600, false)
		out := map[string]wui.Rect{}
		for _, s := range tt.Texts() {
			for _, h := range heads {
				if _, ok := out[h]; !ok && strings.HasPrefix(strings.TrimSpace(s), h) {
					out[h] = find(t, tt, s)
				}
			}
		}
		if len(out) != len(heads) {
			t.Fatalf("只找到 %v", out)
		}
		return out
	}
	const limit = 400
	free, capped := boxes(0), boxes(limit)
	for i, h := range heads {
		if f, c, edge := free[h], capped[h], capped[heads[0]].X+limit; i < 4 && (c.X+c.W > edge+0.5 || c.X+c.W < edge-60 || f.W < limit*1.5 || c.X != f.X) {
			t.Errorf("%q 不限时 %v，限了是 %v，应靠左、右边到 %v", h, f, c, edge)
		} else if i >= 4 && (c.W != f.W || c.X != f.X) {
			t.Errorf("%q 不限时 %v，限了是 %v，应一样宽", h, f, c)
		}
	}
}

// 行内代码的底比字左右各多出一点，Markdown 的和 HTML 的 <code> 一样多。
func TestCodePad(t *testing.T) {
	st := newState()
	st.o = &Options{}
	st.th = *markdown.DefaultTheme(&wui.Theme{})
	st.doc = parser.New(parser.Default)
	st.doc.Set("a `code` b")
	st.sb.d, st.sb.th, st.sb.block = st.doc, &st.th, 1
	var p para
	st.sb.build(&p, spanStyle{})
	hs := st.layoutHTML("<p>a <code>code</code> b</p>", nil)
	n := 0
	for _, pc := range append(p.pieces, st.newHTML(hs, nil).pieces(hs.body.kids[0].kids)...) {
		for _, sp := range pc.spans {
			want := float32(0)
			if sp.text == "code" {
				n, want = n+1, codePad(&st.th)
			}
			if sp.padX != want {
				t.Errorf("%q 左右多出 %v，要 %v", sp.text, sp.padX, want)
			}
		}
	}
	if n != 2 || codePad(&st.th) <= 0 {
		t.Errorf("有 %d 截代码，要 2 截；多出 %v", n, codePad(&st.th))
	}
}
