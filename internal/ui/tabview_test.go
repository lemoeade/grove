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

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/render"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// SVG 预览按缓冲区解析、缓冲区变了才重解；解析失败报错但留着上一张；text / foreignObject / image 记成画不出来的；
// 换了缓冲区（重读）重解。
func TestSVGPreview(t *testing.T) {
	src := `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20"><rect width="40" height="20" fill="red"/><text x="1" y="10">hi</text><image href="x.png"/></svg>`
	d := &docs.Doc{Kind: docs.File, Document: &docs.Document{Buf: text.NewBuffer(src)}}
	img, errText, missing := svgParsed(d)
	if img == nil || errText != "" {
		t.Fatalf("解析：%v %q", img, errText)
	}
	if w, h := img.Size(); w != 40 || h != 20 {
		t.Errorf("大小 %v×%v", w, h)
	}
	if strings.Join(missing, ",") != "<image>" {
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
	none := wui.Size{}
	b0 := bitmapOf(d, 0, img, none)
	bm := b0.full
	if bm == nil || b0.err != "" {
		t.Fatalf("解码：%v %q", bm, b0.err)
	}
	if b0.w != 3 || b0.h != 2 || b0.small != nil {
		t.Errorf("大小 %v×%v，缩小的 %v", b0.w, b0.h, b0.small != nil)
	}
	if bitmapOf(d, 0, img, none).full != bm {
		t.Error("同一张图又解码了")
	}
	cut := &docs.Image{Data: b.Bytes()[:b.Len()/2], W: 3, H: 2}
	if b := bitmapOf(d, 0, cut, none); b.picture().src != nil || b.err == "" {
		t.Errorf("坏了的图：%+v", b)
	}
	if b := bitmapOf(d, 1, nil, none); b.picture().src != nil || b.err != "" {
		t.Errorf("没有图：%+v", b)
	}
	// 图头写的像素超过上限：不解码（这几个字节解得出来，解了就会给位图）
	huge := &docs.Image{Data: b.Bytes(), W: 20000, H: 20000}
	if b := bitmapOf(d, 0, huge, none); b.picture().src != nil || !strings.Contains(b.err, "20000×20000") {
		t.Errorf("太大的图：%+v", b)
	}
}

// missingNames：文字 mygo 会画，不说；重复的、只差字距的不说；没有专门说法的照原样写。
func TestSVGMissingNames(t *testing.T) {
	for src, want := range map[string]string{
		`<text x="1" textLength="9">a</text>`:                          "",
		`<foreignObject/><image href="a.png"/>`:                        "内嵌 HTML、内嵌图",
		`<rect><animate/><animateTransform/></rect>`:                   "动画",
		`<rect filter="url(#f)"/>`:                                     "滤镜",
		`<pattern id="p"/><rect width="1" height="1" fill="url(#p)"/>`: "图案填充",
		`<text word-spacing="3">a</text>`:                              "word-spacing",
	} {
		g, err := render.ParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9">` + src + `</svg>`))
		if err != nil {
			t.Fatal(err)
		}
		if got := missingNames(g.Unsupported()); got != want {
			t.Errorf("%s：%q，应为 %q（%q）", src, got, want, g.Unsupported())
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
	wait("pic 解码", func() bool { return viewOf(pic).bm[0].full != nil })
	if w, h := viewOf(pic).bm[0].full.Size(); w != 8 || h != 6 {
		t.Fatalf("初始位图大小 %v×%v，应为 8×6", w, h)
	}

	var codeDocs []*docs.Doc
	for i := range warmTabs + 1 {
		d := a.Ed().OpenFile(r, fmt.Sprintf("f%d.go", i), true)
		wait(fmt.Sprintf("f%d.go 加载", i), func() bool { return uitest.Buf(d) != nil })
		tt.Frame()
		codeDocs = append(codeDocs, d)
	}

	// 现在一共 warmTabs+2 个标签：pic 与 f0.go 已跌出最近 6 个，应被裁剪；f1..f6 保持热缓存
	if !viewOf(pic).trimmed || viewOf(pic).bm[0].full != nil || viewOf(pic).bm[0].of != nil {
		t.Errorf("最老的图片标签未释放位图缓存：trimmed=%v bm=%v", viewOf(pic).trimmed, viewOf(pic).bm[0].full != nil)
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
	if viewOf(pic).trimmed || viewOf(pic).bm[0].full == nil {
		t.Fatalf("切回图片标签后未重新解码：trimmed=%v bm=%v", viewOf(pic).trimmed, viewOf(pic).bm[0].full != nil)
	}
	if w, h := viewOf(pic).bm[0].full.Size(); w != 8 || h != 6 {
		t.Errorf("重新解码后大小 %v×%v，应为 8×6", w, h)
	}
	a.Ed().OpenFile(r, "f0.go", true)
	tt.Frame()
	if viewOf(codeDocs[0]).trimmed {
		t.Errorf("切回代码标签 f0.go 后应恢复热状态：trimmed=%v", viewOf(codeDocs[0]).trimmed)
	}
}

// 后台隐藏的 SVG 预览标签跌出 warmTabs 后释放画好的图（和 PreviewSource），缩放留着；切回去照着重来。
// Markdown 预览的见 TestBackgroundMarkdownTabTrimming。
func TestBackgroundSVGTabTrimming(t *testing.T) {
	repo := testutil.NewRepo(t, "svgtrim")
	repo.Write("pic.svg", `<svg xmlns="http://www.w3.org/2000/svg" width="48" height="24"><rect width="48" height="24" fill="#369"/></svg>`)
	for i := range warmTabs + 1 {
		repo.Write(fmt.Sprintf("c%d.go", i), fmt.Sprintf("package p\n\nfunc C%d() int { return %d }\n", i, i))
	}
	repo.Commit("init")

	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	svgDoc := a.Ed().OpenFile(r, "pic.svg", true)
	wait("pic.svg 就绪", func() bool { return uitest.Buf(svgDoc) != nil })
	a.Exec("view.markdownPreview")
	wait("pic.svg 预览", func() bool { return viewOf(svgDoc).svg.img != nil })
	mustClick(t, tt, "放大")
	zoom := viewOf(svgDoc).img.zoom.Peek()
	if zoom <= 1 {
		t.Fatalf("放大后 %v", zoom)
	}

	for i := range warmTabs + 1 {
		d := a.Ed().OpenFile(r, fmt.Sprintf("c%d.go", i), true)
		wait(fmt.Sprintf("c%d.go", i), func() bool { return uitest.Buf(d) != nil })
		tt.Frame()
	}
	if v := viewOf(svgDoc); !v.trimmed || v.svg.img != nil || v.svg.src != "" {
		t.Fatalf("隐藏的 SVG 预览未释放缓存：trimmed=%v img=%v src=%d", v.trimmed, v.svg.img != nil, len(v.svg.src))
	}
	a.Ed().OpenFile(r, "pic.svg", true)
	wait("pic.svg 恢复", func() bool {
		v := viewOf(svgDoc)
		return !v.trimmed && v.svg.img != nil
	})
	if got := viewOf(svgDoc).img.zoom.Peek(); got != zoom {
		t.Errorf("切回去缩放从 %v 变成 %v", zoom, got)
	}
}

// 后台隐藏的 Markdown 预览标签跌出 warmTabs 后应释放重缓存（整理的结果、源码），滚到哪留着，切回时照着恢复。
// SVG 预览的见 TestBackgroundSVGTabTrimming。
func TestBackgroundMarkdownTabTrimming(t *testing.T) {
	repo := testutil.NewRepo(t, "mdtrim")
	var bigMD strings.Builder
	bigMD.WriteString("# 大预览\n\n<style>.x { color: #336699; }</style>\n\n")
	for i := range 900 {
		fmt.Fprintf(&bigMD, "第 %d 段，写长一点让文档超过分段阈值以便验证后台裁剪。\n\n", i+1)
	}
	repo.Write("big.md", bigMD.String())
	for i := range warmTabs + 1 {
		repo.Write(fmt.Sprintf("c%d.go", i), fmt.Sprintf("package p\n\nfunc C%d() int { return %d }\n", i, i))
	}
	repo.Commit("init")

	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	mdDoc := a.Ed().OpenFile(r, "big.md", true)
	wait("big.md 就绪", func() bool { return uitest.Buf(mdDoc) != nil })
	a.Exec("view.markdownPreview")
	ready := func() bool { v := docs.ExtIf(mdDoc, mdViewKey()); return v != nil && v.prep != nil && v.raw != "" }
	wait("big.md 预览", ready)
	mustText(t, tt, "第 1 段，写长一点让文档超过分段阈值以便验证后台裁剪。")
	tt.Scroll(700, 500, 0, 3000)
	tt.Frame()
	tt.Frame()
	seen := func() (out []string) {
		for _, s := range tt.Texts() {
			if strings.HasPrefix(s, "第 ") && strings.HasSuffix(s, "裁剪。") {
				if _, ok := tt.Visible(s); ok {
					out = append(out, s)
				}
			}
		}
		return out
	}
	before := seen()
	if len(before) == 0 || strings.HasPrefix(before[0], "第 1 段") {
		t.Fatalf("没滚下去：%q", before)
	}

	for i := range warmTabs + 1 {
		d := a.Ed().OpenFile(r, fmt.Sprintf("c%d.go", i), true)
		wait(fmt.Sprintf("c%d.go", i), func() bool { return uitest.Buf(d) != nil })
		tt.Frame()
	}
	if !viewOf(mdDoc).trimmed || ready() {
		t.Fatalf("隐藏的 Markdown 预览未释放重缓存：trimmed=%v", viewOf(mdDoc).trimmed)
	}

	a.Ed().OpenFile(r, "big.md", true)
	wait("big.md 恢复", ready)
	tt.Frame()
	tt.Frame()
	if after := seen(); len(after) == 0 || after[0] != before[0] {
		t.Errorf("切回来滚到了 %.1q，原来在 %.1q", after, before)
	}
}
