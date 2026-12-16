package docs

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
)

// ShrinkPhoto 解码 data，缩到最长的那边 side 个像素，按 EXIF 转正；不是照片那种格式（YCbCr：JPEG、有损的 WebP）、
// 不用缩、解不出来时是 nil，照常走 mygo 的 DecodeBitmapScaled。
//
// mygo 的做法是先把整张铺成 RGBA 再缩（竖拍的还要整张再转一份）：4800 万像素多占 195 MB 到 390 MB。解码器给的 YCbCr
// 只有它的三分之一多一点，这里直接从它缩。要紧的是峰值：Go 堆还给系统的页常常还算在 footprint 里（docs/mygo-pitfalls.md）。
func ShrinkPhoto(data []byte, side int) *image.RGBA {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.ColorModel != color.YCbCrModel || side <= 0 || max(cfg.Width, cfg.Height) <= side {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	src, ok := img.(*image.YCbCr)
	if !ok {
		return nil
	}
	w, h := src.Rect.Dx(), src.Rect.Dy()
	sw, sh := side, max(h*side/w, 1)
	if h > w {
		sw, sh = max(w*side/h, 1), side
	}
	o := exifOrientation(data)
	dw, dh := sw, sh
	if o >= 5 {
		dw, dh = sh, sw
	}
	out := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range sh {
		y0 := src.Rect.Min.Y + y*h/sh
		y1 := max(src.Rect.Min.Y+(y+1)*h/sh, y0+1)
		for x := range sw {
			x0 := src.Rect.Min.X + x*w/sw
			x1 := max(src.Rect.Min.X+(x+1)*w/sw, x0+1)
			r, g, b := averageYCbCr(src, x0, y0, x1, y1)
			dx, dy := turned(o, x, y, sw, sh)
			i := out.PixOffset(dx, dy)
			p := out.Pix[i : i+4 : i+4]
			p[0], p[1], p[2], p[3] = r, g, b, 255
		}
	}
	return out
}

// averageYCbCr 是 src 里 [x0, x1)×[y0, y1) 这一块的平均颜色。换算成 RGB 是线性的，先平均再换算只换一次。
func averageYCbCr(src *image.YCbCr, x0, y0, x1, y1 int) (r, g, b uint8) {
	lum := 0
	for y := y0; y < y1; y++ {
		i := src.YOffset(x0, y)
		for _, v := range src.Y[i : i+x1-x0] {
			lum += int(v)
		}
	}
	// 色度的格子比亮度的疏：取盖着这一块的那几格
	cb, cr, rows := 0, 0, 0
	first, last := src.COffset(x0, y0), src.COffset(x1-1, y0)
	for i := first; i <= src.COffset(x0, y1-1); i += src.CStride {
		for k := range last - first + 1 {
			cb += int(src.Cb[i+k])
			cr += int(src.Cr[i+k])
		}
		rows++
	}
	n, m := (x1-x0)*(y1-y0), (last-first+1)*rows
	return color.YCbCrToRGB(uint8((lum+n/2)/n), uint8((cb+m/2)/m), uint8((cr+m/2)/m))
}

// turned 是 w×h 的图里 (x, y) 这点按 EXIF 方向 o 转正之后在哪。
func turned(o, x, y, w, h int) (int, int) {
	switch o {
	case 2:
		return w - 1 - x, y
	case 3:
		return w - 1 - x, h - 1 - y
	case 4:
		return x, h - 1 - y
	case 5:
		return y, x
	case 6:
		return h - 1 - y, x
	case 7:
		return h - 1 - y, w - 1 - x
	case 8:
		return y, w - 1 - x
	}
	return x, y
}

// exifOrientation 是 JPEG 的 EXIF 里写的方向（1 到 8），没有是 0。
func exifOrientation(jpg []byte) int {
	if len(jpg) < 4 || jpg[0] != 0xff || jpg[1] != 0xd8 {
		return 0
	}
	for i := 2; i+4 <= len(jpg) && jpg[i] == 0xff; {
		marker, size := jpg[i+1], int(binary.BigEndian.Uint16(jpg[i+2:]))
		if marker == 0xda || size < 2 || i+2+size > len(jpg) { // 后面是图的数据了
			return 0
		}
		if seg := jpg[i+4 : i+2+size]; marker == 0xe1 && len(seg) > 14 && string(seg[:6]) == "Exif\x00\x00" {
			return tiffOrientation(seg[6:])
		}
		i += 2 + size
	}
	return 0
}

// tiffOrientation 读 TIFF 第一个 IFD 里的 Orientation（0x0112，SHORT）。
func tiffOrientation(t []byte) int {
	var bo binary.ByteOrder = binary.LittleEndian
	switch string(t[:2]) {
	case "II":
	case "MM":
		bo = binary.BigEndian
	default:
		return 0
	}
	ifd := int(bo.Uint32(t[4:]))
	if ifd < 8 || ifd+2 > len(t) {
		return 0
	}
	n := int(bo.Uint16(t[ifd:]))
	for e := ifd + 2; e+12 <= len(t) && n > 0; e, n = e+12, n-1 {
		if bo.Uint16(t[e:]) == 0x0112 && bo.Uint16(t[e+2:]) == 3 {
			if o := int(bo.Uint16(t[e+8:])); o <= 8 {
				return o
			}
			return 0
		}
	}
	return 0
}
