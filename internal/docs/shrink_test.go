package docs

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

// turnJPEG 在 JPEG 里插一段写着方向 o 的 EXIF。
func turnJPEG(jpg []byte, o uint16, bo binary.AppendByteOrder) []byte {
	tiff := []byte("II*\x00")
	if bo.String() == "BigEndian" {
		tiff = []byte("MM\x00*")
	}
	tiff = bo.AppendUint32(tiff, 8)
	tiff = bo.AppendUint16(tiff, 1)
	tiff = bo.AppendUint16(tiff, 0x0112)
	tiff = bo.AppendUint16(tiff, 3)
	tiff = bo.AppendUint32(tiff, 1)
	tiff = bo.AppendUint16(tiff, o)
	tiff = append(tiff, 0, 0, 0, 0, 0, 0)
	seg := append([]byte("Exif\x00\x00"), tiff...)
	out := append([]byte{0xff, 0xd8, 0xff, 0xe1}, binary.BigEndian.AppendUint16(nil, uint16(len(seg)+2))...)
	return append(append(out, seg...), jpg[2:]...)
}

func near(a, b uint8, by int) bool { return max(int(a)-int(b), int(b)-int(a)) <= by }

// 缩出来的和整张铺成 RGBA 再一块块平均的一样（差一点舍入）。
func TestShrinkPhoto(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 331, 217))
	for y := range 217 {
		for x := range 331 {
			src.SetRGBA(x, y, color.RGBA{uint8(40 + x/2), uint8(220 - y/2), uint8(60 + (x+y)/4), 255})
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, src, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	full, err := jpeg.Decode(bytes.NewReader(b.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	got := ShrinkPhoto(b.Bytes(), 100)
	if got == nil || got.Rect != image.Rect(0, 0, 100, 65) {
		t.Fatalf("缩成了 %v", got)
	}
	for y := range 65 {
		for x := range 100 {
			var sum [3]int
			n := 0
			for sy := y * 217 / 65; sy < (y+1)*217/65; sy++ {
				for sx := x * 331 / 100; sx < (x+1)*331/100; sx++ {
					r, g, b, _ := full.At(sx, sy).RGBA()
					sum[0], sum[1], sum[2], n = sum[0]+int(r>>8), sum[1]+int(g>>8), sum[2]+int(b>>8), n+1
				}
			}
			c := got.RGBAAt(x, y)
			if !near(c.R, uint8(sum[0]/n), 3) || !near(c.G, uint8(sum[1]/n), 3) || !near(c.B, uint8(sum[2]/n), 3) || c.A != 255 {
				t.Fatalf("(%d, %d) 是 %v，应约为 %v", x, y, c, [3]int{sum[0] / n, sum[1] / n, sum[2] / n})
			}
		}
	}

	if ShrinkPhoto(b.Bytes(), 331) != nil || ShrinkPhoto(b.Bytes(), 0) != nil {
		t.Error("不用缩的该是 nil")
	}
	if ShrinkPhoto(b.Bytes()[:b.Len()/2], 100) != nil {
		t.Error("坏了的该是 nil，错由 mygo 的解码报")
	}
	var p bytes.Buffer
	png.Encode(&p, src)
	if ShrinkPhoto(p.Bytes(), 100) != nil {
		t.Error("PNG 不归这里缩")
	}
}

// 8 种 EXIF 方向都转正：原图左上红、右上绿、左下蓝、右下白，看转完四个角各是什么。
func TestShrinkPhotoTurned(t *testing.T) {
	red, green, blue, white := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 255, 0, 255}, color.RGBA{0, 0, 255, 255}, color.RGBA{255, 255, 255, 255}
	src := image.NewRGBA(image.Rect(0, 0, 320, 160))
	for y := range 160 {
		for x := range 320 {
			c := [2][2]color.RGBA{{red, green}, {blue, white}}[y/80][x/160]
			src.SetRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, src, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	for o, want := range map[uint16][4]color.RGBA{ // 左上、右上、左下、右下
		1: {red, green, blue, white},
		2: {green, red, white, blue},
		3: {white, blue, green, red},
		4: {blue, white, red, green},
		5: {red, blue, green, white},
		6: {blue, red, white, green},
		7: {white, green, blue, red},
		8: {green, white, red, blue},
	} {
		for _, bo := range []binary.AppendByteOrder{binary.LittleEndian, binary.BigEndian} {
			got := ShrinkPhoto(turnJPEG(b.Bytes(), o, bo), 80)
			size := image.Rect(0, 0, 80, 40)
			if o >= 5 {
				size = image.Rect(0, 0, 40, 80)
			}
			if got == nil || got.Rect != size {
				t.Fatalf("方向 %d：%v，应是 %v", o, got, size)
			}
			w, h := size.Dx(), size.Dy()
			for i, at := range []image.Point{{4, 4}, {w - 5, 4}, {4, h - 5}, {w - 5, h - 5}} {
				c := got.RGBAAt(at.X, at.Y)
				if !near(c.R, want[i].R, 6) || !near(c.G, want[i].G, 6) || !near(c.B, want[i].B, 6) {
					t.Errorf("方向 %d 的第 %d 个角是 %v，应是 %v", o, i+1, c, want[i])
				}
			}
		}
	}
}
