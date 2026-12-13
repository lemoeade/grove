package render

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"io"
	"net/url"
	"strings"

	"github.com/egoist/mygo/ui"
)

// ParseSVG 解一张 SVG 图片。mygo 不画 <image>，而 shields.io 徽章的 logo 就是一张 data: 地址的 SVG：先把这种换成
// 嵌套的 <svg>（inlineSVGImages），别的照 mygo 的解。画不出来的还剩哪些看 Unsupported。
func ParseSVG(data []byte) (*ui.SVG, error) {
	if in := inlineSVGImages(data); in != nil {
		if g, err := ui.ParseSVG(in); err == nil {
			return g, nil
		}
	}
	return ui.ParseSVG(data)
}

const svgDataURL = "data:image/svg+xml"

// inlineSVGImages 把 data 里 href 是 data:image/svg+xml 的 <image> 换成画同样东西的嵌套 <svg>；没有这样的图、
// 或者 XML 读不下去时返回 nil。
func inlineSVGImages(data []byte) []byte {
	if !bytes.Contains(data, []byte(svgDataURL)) {
		return nil
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	var out bytes.Buffer
	copied := int64(0)
	for {
		from := dec.InputOffset()
		tok, err := dec.RawToken()
		if err != nil {
			break
		}
		el, ok := tok.(xml.StartElement)
		if !ok || el.Name.Local != "image" {
			continue
		}
		nested := nestedSVG(el.Copy())
		if nested == "" {
			continue
		}
		for depth := 1; depth > 0; { // 走到它的闭合标签（自闭合的紧跟着一个）
			tok, err := dec.RawToken()
			if err != nil {
				return nil
			}
			switch tok.(type) {
			case xml.StartElement:
				depth++
			case xml.EndElement:
				depth--
			}
		}
		out.Write(data[copied:from])
		out.WriteString(nested)
		copied = dec.InputOffset()
	}
	if copied == 0 {
		return nil
	}
	out.Write(data[copied:])
	return out.Bytes()
}

// nestedSVG 是 <image> 元素 el 换成的嵌套 <svg>；不是 SVG 的图、解不开的是 ""。
func nestedSVG(el xml.StartElement) string {
	var href string
	var place, group strings.Builder
	for _, a := range el.Attr {
		switch a.Name.Local {
		case "href":
			href = strings.TrimSpace(a.Value)
		case "x", "y", "width", "height", "preserveAspectRatio":
			writeAttr(&place, a)
		case "transform", "opacity", "clip-path", "mask", "style", "class", "display", "visibility":
			writeAttr(&group, a)
		}
	}
	src := svgFromDataURL(href)
	if src == nil {
		return ""
	}
	dec := xml.NewDecoder(bytes.NewReader(src))
	dec.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	for {
		tok, err := dec.RawToken()
		if err != nil {
			return ""
		}
		root, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		start, end := dec.InputOffset(), bytes.LastIndex(src, []byte("</"))
		if root.Name.Local != "svg" || int64(end) < start {
			return ""
		}
		var b strings.Builder
		b.WriteString("<g" + group.String() + "><svg" + place.String())
		has := map[string]string{}
		for _, a := range root.Attr {
			has[a.Name.Local] = a.Value
			switch a.Name.Local {
			case "x", "y", "width", "height", "preserveAspectRatio", "id", "class":
			default:
				writeAttr(&b, a)
			}
		}
		if has["viewBox"] == "" {
			w, h := strings.TrimSuffix(has["width"], "px"), strings.TrimSuffix(has["height"], "px")
			if w == "" || h == "" || strings.HasSuffix(w, "%") || strings.HasSuffix(h, "%") {
				return ""
			}
			writeAttr(&b, xml.Attr{Name: xml.Name{Local: "viewBox"}, Value: "0 0 " + w + " " + h})
		}
		// 图片里是自己的一份文档，不跟外面的填充、描边走（徽章外面那层是 fill="#fff"）
		for _, d := range [][2]string{{"fill", "#000"}, {"stroke", "none"}} {
			if _, ok := has[d[0]]; !ok {
				writeAttr(&b, xml.Attr{Name: xml.Name{Local: d[0]}, Value: d[1]})
			}
		}
		b.WriteString(">")
		b.Write(src[start:end])
		b.WriteString("</svg></g>")
		return b.String()
	}
}

// writeAttr 接一个属性（名字带原来的前缀）。
func writeAttr(b *strings.Builder, a xml.Attr) {
	b.WriteByte(' ')
	if a.Name.Space != "" {
		b.WriteString(a.Name.Space + ":")
	}
	b.WriteString(a.Name.Local + `="`)
	_ = xml.EscapeText(b, []byte(a.Value))
	b.WriteByte('"')
}

// svgFromDataURL 是 data:image/svg+xml 地址里的 SVG 源码，别的地址、解不开的为 nil。
func svgFromDataURL(u string) []byte {
	meta, payload, ok := strings.Cut(u, ",")
	if !ok || !strings.HasPrefix(strings.ToLower(meta), svgDataURL) {
		return nil
	}
	if strings.HasSuffix(strings.ToLower(meta), ";base64") {
		payload = strings.Map(func(r rune) rune {
			if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '=' {
				return -1
			}
			return r
		}, payload)
		src, err := base64.RawStdEncoding.DecodeString(payload)
		if err != nil {
			return nil
		}
		return src
	}
	s, err := url.PathUnescape(payload)
	if err != nil {
		return nil
	}
	return []byte(s)
}
