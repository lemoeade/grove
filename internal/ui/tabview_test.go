package ui

import (
	"bytes"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/docs"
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
