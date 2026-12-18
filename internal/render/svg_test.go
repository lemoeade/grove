package render

import (
	"encoding/base64"
	"image/color"
	"net/url"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

const svgDataURL = "data:image/svg+xml"

// shields.io 徽章的 logo 是 data: 地址的 SVG：mygo 的 ParseSVG 自己画（<image> 里的 SVG 是另一份文档，不跟外面的
// 填充走）。预览、图片标签直接用它，这里看着 mygo 升级后别丢了。
func TestParseSVGDrawsEmbeddedLogo(t *testing.T) {
	const red = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="red"><rect width="24" height="24"/></svg>`
	const plain = `<?xml version="1.0"?><!-- logo --><svg xmlns="http://www.w3.org/2000/svg" width="24px" height="24px"><rect width="24" height="24"/></svg>`
	b64 := func(s string) string { return svgDataURL + ";base64," + base64.StdEncoding.EncodeToString([]byte(s)) }
	badge := func(img string) string {
		return `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="90" height="20">` +
			`<rect width="90" height="20" fill="#555"/><g fill="#fff">` + img + `<rect x="40" width="10" height="20"/></g></svg>`
	}
	at := func(href string) string { return `x="5" y="3" width="14" height="14" ` + href }
	r, black, grey, white := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 0, 255}, color.RGBA{0x55, 0x55, 0x55, 255}, color.RGBA{255, 255, 255, 255}
	for name, c := range map[string]struct {
		img  string
		want color.RGBA // logo 中间的颜色
	}{
		"xlink:href": {`<image ` + at(`xlink:href="`+b64(red)+`"`) + `/>`, r},
		"href、闭合标签":  {`<image ` + at(`href="`+b64(red)+`"`) + `><title>x</title></image>`, r},
		"百分号编码":      {`<image ` + at(`href="`+svgDataURL+`,`+url.PathEscape(red)+`"`) + `/>`, r},
		"没有 viewBox，不跟外面的白色走": {`<image ` + at(`href="`+b64(plain)+`"`) + `/>`, black},
		"解不开的照旧不画":            {`<image ` + at(`href="`+svgDataURL+`;base64,!!"`) + `/>`, grey},
		"位图照旧不画":              {`<image ` + at(`href="data:image/png;base64,AAAA"`) + `/>`, grey},
	} {
		g, err := ui.ParseSVG([]byte(badge(c.img)))
		if err != nil {
			t.Errorf("%s：%v", name, err)
			continue
		}
		im := g.Image(90, 20, color.Black)
		if got := im.RGBAAt(12, 10); got != c.want {
			t.Errorf("%s：logo 处是 %v，应为 %v", name, got, c.want)
		}
		if got := im.RGBAAt(45, 10); got != white {
			t.Errorf("%s：后面的图形是 %v，应为白色", name, got)
		}
		if left := strings.Contains(strings.Join(g.Unsupported(), " "), "<image>"); left != (c.want == grey) {
			t.Errorf("%s：Unsupported = %q", name, g.Unsupported())
		}
	}
}
