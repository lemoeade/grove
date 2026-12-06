package ui

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// SVG 预览按缓冲区解析、缓冲区变了才重解；解析失败报错但留着上一张；text / foreignObject / image 记成画不出来的；
// 换了缓冲区（重读）重解。
func TestSVGPreview(t *testing.T) {
	src := `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20"><rect width="40" height="20" fill="red"/><text x="1" y="10">hi</text><svg:image href="x.png"/></svg>`
	d := &docs.Doc{Kind: docs.File, Document: &docs.Document{Buf: text.NewBuffer(src)}}
	img, errText, missing := svgParsed(d)
	if img == nil || errText != "" {
		t.Fatalf("解析：%v %q", img, errText)
	}
	if w, h := img.Size(); w != 40 || h != 20 {
		t.Errorf("大小 %v×%v", w, h)
	}
	if strings.Join(missing, ",") != "text,image" {
		t.Errorf("画不出来的 %q", missing)
	}
	if again, _, _ := svgParsed(d); again != img {
		t.Error("缓冲区没变也重解析了")
	}
	uitest.Buf(d).Set(`<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20"><rect`)
	broken, errText, missing := svgParsed(d)
	if errText == "" || broken != img || len(missing) != 0 {
		t.Errorf("坏了的：图 %v（应留着上一张）、错 %q、画不出来的 %q", broken == img, errText, missing)
	}
	uitest.SetBuf(d, text.NewBuffer(`<svg xmlns="http://www.w3.org/2000/svg" width="8" height="4"></svg>`))
	if n, errText, _ := svgParsed(d); n == nil || errText != "" {
		t.Fatalf("换了缓冲区：%v %q", n, errText)
	} else if w, _ := n.Size(); w != 8 {
		t.Errorf("换了缓冲区还是旧的图：宽 %v", w)
	}
}

// 位图在第一次要的时候解码、同一张图不重解；图头对、后面坏了的解不出来，给说明。
func TestBitmapOf(t *testing.T) {
	var b bytes.Buffer
	png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 3, 2)))
	d := &docs.Doc{Kind: docs.File, Document: &docs.Document{}}
	img := &docs.Image{Data: b.Bytes(), W: 3, H: 2}
	bm, errText := bitmapOf(d, 0, img)
	if bm == nil || errText != "" {
		t.Fatalf("解码：%v %q", bm, errText)
	}
	if w, h := bm.Size(); w != 3 || h != 2 {
		t.Errorf("大小 %v×%v", w, h)
	}
	if again, _ := bitmapOf(d, 0, img); again != bm {
		t.Error("同一张图又解码了")
	}
	cut := &docs.Image{Data: b.Bytes()[:b.Len()/2], W: 3, H: 2}
	if bm, errText := bitmapOf(d, 0, cut); bm != nil || errText == "" {
		t.Errorf("坏了的图：%v %q", bm, errText)
	}
	if bm, errText := bitmapOf(d, 1, nil); bm != nil || errText != "" {
		t.Errorf("没有图：%v %q", bm, errText)
	}
	// 图头写的像素超过上限：不解码（这几个字节解得出来，解了就会给位图）
	huge := &docs.Image{Data: b.Bytes(), W: 20000, H: 20000}
	if bm, errText := bitmapOf(d, 0, huge); bm != nil || !strings.Contains(errText, "20000×20000") {
		t.Errorf("太大的图：%v %q", bm, errText)
	}
}

// svgMissing 认带前缀的、后面跟空白 / 斜杠 / > 的元素名，不认更长的名字和闭合标签。
func TestSVGMissing(t *testing.T) {
	for src, want := range map[string]string{
		`<svg><text x="1">a</text></svg>`:         "text",
		`<svg:text/><svg:image>`:                  "text,image",
		`<foreignObject>`:                         "foreignObject",
		`<textPath/><images/><text`:               "",
		`<image href="a"/><text>b</text><image/>`: "image,text",
		"<rect/>\n<text\tx='0'>":                  "text",
		`</text>`:                                 "",
	} {
		if got := strings.Join(svgMissing(src), ","); got != want {
			t.Errorf("%q：%q，应为 %q", src, got, want)
		}
	}
}

// 后台隐藏标签裁剪：超过 warmTabs（6）个标签时，最老的隐藏标签释放排字与解码位图缓存，
// 切回去时无缝重新解码、重画（保留缩放与滚动，docs.Image.Data 不动）。
func TestBackgroundTabCacheTrimming(t *testing.T) {
	repo := testutil.NewRepo(t, "trim")
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 8, 6))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo.Root, "pic.png"), pngBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := range warmTabs + 1 {
		repo.Write(fmt.Sprintf("f%d.go", i), fmt.Sprintf("package p\n\nfunc F%d() int { return %d }\n", i, i))
	}
	repo.Commit("init")

	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]

	pic := a.Ed().OpenFile(r, "pic.png", true)
	wait("pic 解码", func() bool { return viewOf(pic).bm[0].bm != nil })
	if w, h := viewOf(pic).bm[0].bm.Size(); w != 8 || h != 6 {
		t.Fatalf("初始位图大小 %v×%v，应为 8×6", w, h)
	}

	var codeDocs []*docs.Doc
	for i := range warmTabs + 1 {
		d := a.Ed().OpenFile(r, fmt.Sprintf("f%d.go", i), true)
		wait(fmt.Sprintf("f%d.go 加载", i), func() bool { return uitest.Buf(d) != nil && viewOf(d).ed != nil })
		tt.Frame()
		codeDocs = append(codeDocs, d)
	}

	// 现在一共 warmTabs+2 个标签：pic 与 f0.go 已跌出最近 6 个，应被裁剪；f1..f6 保持热缓存
	if !viewOf(pic).trimmed || viewOf(pic).bm[0].bm != nil || viewOf(pic).bm[0].of != nil {
		t.Errorf("最老的图片标签未释放位图缓存：trimmed=%v bm=%v", viewOf(pic).trimmed, viewOf(pic).bm[0].bm != nil)
	}
	if !viewOf(codeDocs[0]).trimmed {
		t.Errorf("跌出 warmTabs 的代码标签 f0.go 未被裁剪")
	}
	for i := 1; i < len(codeDocs); i++ {
		if viewOf(codeDocs[i]).trimmed {
			t.Errorf("最近使用的 f%d.go 不应被裁剪", i)
		}
	}

	// 切回已裁剪的图片标签和代码标签：应无缝重新解码与重画
	a.Ed().OpenFile(r, "pic.png", true)
	tt.Frame()
	if viewOf(pic).trimmed || viewOf(pic).bm[0].bm == nil {
		t.Fatalf("切回图片标签后未重新解码：trimmed=%v bm=%v", viewOf(pic).trimmed, viewOf(pic).bm[0].bm != nil)
	}
	if w, h := viewOf(pic).bm[0].bm.Size(); w != 8 || h != 6 {
		t.Errorf("重新解码后大小 %v×%v，应为 8×6", w, h)
	}
	a.Ed().OpenFile(r, "f0.go", true)
	tt.Frame()
	if viewOf(codeDocs[0]).trimmed || viewOf(codeDocs[0]).ed == nil {
		t.Errorf("切回代码标签 f0.go 后应恢复热状态：trimmed=%v", viewOf(codeDocs[0]).trimmed)
	}
}

// 验证 Pass-2 UI 热点缓存与祖先链：gedDiffView.Hunks 复用切片、edChanges/edSquiggles 命中与失效、
// mdPaletteFor 按主题缓存、ancestors 走 Parent O(depth)。
func TestPerfCachesUI(t *testing.T) {
	// 1. gedDiffView.Hunks 缓存与缓冲区变更失效
	oldBuf := text.NewBuffer("a\nb\nc\n")
	newBuf := text.NewBuffer("a\nB\nc\n")
	g := ged.NewDiff()
	g.SetBuffers(oldBuf, newBuf, nil)
	dv := &gedDiffView{Diff: g}
	h1 := dv.Hunks()
	h2 := dv.Hunks()
	if len(h1) != 1 || unsafe.SliceData(h1) != unsafe.SliceData(h2) {
		t.Fatalf("gedDiffView.Hunks 重复调用应命中缓存：len=%d same=%v", len(h1), unsafe.SliceData(h1) == unsafe.SliceData(h2))
	}
	g.SetBuffers(oldBuf, text.NewBuffer("a\nb\nc\nd\n"), nil)
	h3 := dv.Hunks()
	if len(h3) != 1 || h3[0] == h1[0] {
		t.Errorf("缓冲区变了之后 Hunks 缓存应失效：h1=%+v h3=%+v", h1, h3)
	}

	// 2. edChanges / edSquiggles 缓存命中及编辑、诊断、主题失效
	d := &docs.Doc{Kind: docs.File, Document: &docs.Document{Buf: text.NewBuffer("alpha\nbeta\n"), Base: text.NewBuffer("alpha\n")}}
	hs := []text.DiffHunk{{OldStart: 1, OldEnd: 1, NewStart: 1, NewEnd: 2}}
	c1 := edChanges(hs, d)
	c2 := edChanges(hs, d)
	if len(c1) != 1 || unsafe.SliceData(c1) != unsafe.SliceData(c2) {
		t.Fatalf("edChanges 重复调用应命中缓存")
	}
	uitest.Buf(d).Edit(text.Edit{Start: 0, End: 0, Text: "// "})
	c3 := edChanges(hs, d)
	if unsafe.SliceData(c3) == unsafe.SliceData(c1) {
		t.Errorf("缓冲区版本变了之后 edChanges 应失效")
	}

	d.SetDiagnostics(uitest.Buf(d).Snapshot(), []text.Diagnostic{{Start: 0, End: 3, Severity: text.SeverityError, Message: "err"}})
	light, dark := fullCodeTheme(wui.LightTheme()), fullCodeTheme(wui.DarkTheme())
	s1 := edSquiggles(d, light)
	s2 := edSquiggles(d, light)
	if len(s1) != 1 || unsafe.SliceData(s1) != unsafe.SliceData(s2) {
		t.Fatalf("edSquiggles 重复调用应命中缓存")
	}
	s3 := edSquiggles(d, dark)
	if len(s3) != 1 || unsafe.SliceData(s3) == unsafe.SliceData(s1) {
		t.Errorf("主题切换后 edSquiggles 应失效")
	}
	d.SetDiagnostics(uitest.Buf(d).Snapshot(), nil)
	if got := edSquiggles(d, dark); len(got) != 0 {
		t.Errorf("清空诊断后 edSquiggles 应为空，实际 %d", len(got))
	}

	// 3. mdPaletteFor 按主题缓存与失效
	ws := &winState{}
	lt, dt := wui.LightTheme(), wui.DarkTheme()
	p1, p2 := mdPaletteFor(ws, lt), mdPaletteFor(ws, lt)
	if p1 == "" || p1 != p2 || ws.mdPal != p1 {
		t.Fatalf("mdPaletteFor 应缓存浅色配色")
	}
	if p3 := mdPaletteFor(ws, dt); p3 == p1 || p3 != mdPalette(dt) {
		t.Errorf("切换深色后 mdPaletteFor 应更新配色")
	}

	// 4. ancestors 走 TreeRow.Parent（O(depth)）
	repo := &app.Repo{Name: "r"}
	rows := []app.TreeRow{
		{Repo: repo, Root: true, Parent: -1, Row: files.Row{Dir: true, Open: true}},
		{Repo: repo, Parent: 0, Row: files.Row{Path: "a", Depth: 1, Dir: true, Open: true}},
		{Repo: repo, Parent: 1, Row: files.Row{Path: "a/b", Depth: 2, Dir: true, Open: true}},
		{Repo: repo, Parent: 2, Row: files.Row{Path: "a/b/c.go", Depth: 3}},
	}
	got := ancestors(rows, 3)
	if len(got) != 3 || got[0] != 0 || got[1] != 1 || got[2] != 2 {
		t.Errorf("ancestors(3) = %v，期望 [0 1 2]", got)
	}

	// 5. mdStringsFor 与 hexColorFor 缓存命中及切换语言 / 颜色失效
	origLang := i18n.Lang()
	t.Cleanup(func() { i18n.Set(origLang) })
	i18n.Set("zh")
	sZh := mdStringsFor(ws)
	if sZh.Details != "详情" || !ws.mdStrReady || mdStringsFor(ws) != sZh {
		t.Fatalf("mdStringsFor 中文缓存异常：%+v", sZh)
	}
	i18n.Set("en")
	sEn := mdStringsFor(ws)
	if sEn.Details != "Details" || sEn == sZh {
		t.Fatalf("切换英文后 mdStringsFor 未更新：%+v", sEn)
	}
	h1c := hexColorFor(ws, lt.Text)
	if h1c == "" || h1c != hexColorFor(ws, lt.Text) || ws.mdHexStr != h1c {
		t.Fatalf("hexColorFor 未缓存：%q", h1c)
	}
	if h2c := hexColorFor(ws, dt.Text); h2c == h1c || h2c != hexColor(dt.Text) {
		t.Fatalf("颜色变化后 hexColorFor 未更新：%q", h2c)
	}
}

// 后台隐藏的 Markdown 预览标签与 SVG 预览标签跌出 warmTabs 后应释放重缓存（prep/raw/chunks/css/svg.img 及 PreviewSource），
// 保留滚动状态 md.list，切回时无缝恢复显示；无 Markdown 预览活跃时周期性触发空闲缓存裁剪。
func TestBackgroundMarkdownAndSVGTabTrimming(t *testing.T) {
	repo := testutil.NewRepo(t, "mdtrim")
	var bigMD strings.Builder
	bigMD.WriteString("# 大预览\n\n<style>.x { color: #336699; }</style>\n\n")
	for i := range 900 {
		fmt.Fprintf(&bigMD, "第 %d 段，写长一点让文档超过分段阈值以便验证后台裁剪。\n\n", i+1)
	}
	repo.Write("big.md", bigMD.String())
	repo.Write("pic.svg", `<svg xmlns="http://www.w3.org/2000/svg" width="48" height="24"><rect width="48" height="24" fill="#369"/></svg>`)
	for i := range warmTabs + 1 {
		repo.Write(fmt.Sprintf("c%d.go", i), fmt.Sprintf("package p\n\nfunc C%d() int { return %d }\n", i, i))
	}
	repo.Commit("init")

	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]

	mdDoc := a.Ed().OpenFile(r, "big.md", true)
	wait("big.md 就绪", func() bool { return uitest.Buf(mdDoc) != nil })
	a.Exec("view.markdownPreview")
	wait("big.md 预览", func() bool {
		mv := viewOf(mdDoc).md
		return mv != nil && mv.prep != nil && len(mv.chunks) > 1 && mv.css != ""
	})
	// 记下列表滚动状态（应跨后台裁剪保留）
	mv := viewOf(mdDoc).md
	mv.list.ScrollTo(3, wui.Start)
	tt.Frame()
	savedFirst, savedLast := mv.list.Visible()
	if savedFirst == 0 && savedLast == 0 {
		t.Fatal("滚动后列表可见范围不应为 0")
	}

	svgDoc := a.Ed().OpenFile(r, "pic.svg", true)
	wait("pic.svg 就绪", func() bool { return uitest.Buf(svgDoc) != nil })
	a.Exec("view.markdownPreview")
	wait("pic.svg 预览", func() bool { return viewOf(svgDoc).svg.img != nil })

	// 再打开 warmTabs+1 个代码标签，把 big.md 与 pic.svg 挤出热缓存
	for i := range warmTabs + 1 {
		d := a.Ed().OpenFile(r, fmt.Sprintf("c%d.go", i), true)
		wait(fmt.Sprintf("c%d.go", i), func() bool { return uitest.Buf(d) != nil && viewOf(d).ed != nil })
		tt.Frame()
	}

	if v := viewOf(mdDoc); !v.trimmed || v.md == nil || v.md.prep != nil || v.md.raw != "" || v.md.chunks != nil || v.md.css != "" || v.md.lines != nil {
		t.Fatalf("隐藏的 Markdown 预览未释放重缓存：trimmed=%v prep=%v raw=%d chunks=%d css=%d",
			v.trimmed, v.md != nil && v.md.prep != nil, len(v.md.raw), len(v.md.chunks), len(v.md.css))
	}
	if first, last := viewOf(mdDoc).md.list.Visible(); first != savedFirst || last != savedLast {
		t.Errorf("裁剪 Markdown 后台缓存不应清空列表滚动状态：(%d,%d) != (%d,%d)", first, last, savedFirst, savedLast)
	}
	if v := viewOf(svgDoc); !v.trimmed || v.svg.img != nil || v.svg.src != "" {
		t.Fatalf("隐藏的 SVG 预览未释放缓存：trimmed=%v img=%v src=%d", v.trimmed, v.svg.img != nil, len(v.svg.src))
	}

	// 验证无 Markdown 预览活跃时，时间推进超过节流间隔后记录了空闲裁剪时间
	ws := winOf(a.W)
	prevTrimAt := ws.mdIdleTrimAt
	tt.Advance(mdIdleTrimInterval + time.Second)
	tt.Frame()
	if !ws.mdIdleTrimAt.After(prevTrimAt) {
		t.Fatalf("无 Markdown 预览活跃且过节流期后未触发空闲裁剪：prev=%v now=%v", prevTrimAt, ws.mdIdleTrimAt)
	}

	// 切回已裁剪的 Markdown 与 SVG 预览：应无缝重新准备与显示
	a.Ed().OpenFile(r, "big.md", true)
	wait("big.md 恢复", func() bool {
		v := viewOf(mdDoc)
		return !v.trimmed && v.md != nil && v.md.prep != nil && len(v.md.chunks) > 1
	})
	a.Ed().OpenFile(r, "pic.svg", true)
	wait("pic.svg 恢复", func() bool {
		v := viewOf(svgDoc)
		return !v.trimmed && v.svg.img != nil
	})
}
