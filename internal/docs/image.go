package docs

import (
	"bytes"
	"errors"
	"image"
	_ "image/gif" // decodeImage
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	_ "golang.org/x/image/bmp" // decodeImage
	_ "golang.org/x/image/webp"

	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
)

// 图片（二）和十六进制视图：图片的大小、缩放的档、图片 diff，二进制文件按十六进制看。SVG 预览和位图在界面里（ui）。

// IsSVG 是不是 SVG（按文本开，⇧⌘V 预览）。
func IsSVG(name string) bool { return strings.EqualFold(filepath.Ext(name), ".svg") }

// ZoomSteps 是 + / − 一档档走的倍数；PixelZoom 起按像素格画（看得清每个像素）。
var ZoomSteps = []float32{0.1, 0.25, 0.5, 0.75, 1, 1.5, 2, 3, 4, 6, 8, 12, 16}

const PixelZoom = 4

// ZoomStep 是从 cur 往大（up）或往小走一档：适应时 cur 是适应的倍数，走到挨着它的那档。
func ZoomStep(cur float32, up bool) float32 {
	if up {
		for _, z := range ZoomSteps {
			if z > cur*1.001 {
				return z
			}
		}
		return ZoomSteps[len(ZoomSteps)-1]
	}
	for i := len(ZoomSteps) - 1; i >= 0; i-- {
		if ZoomSteps[i] < cur*0.999 {
			return ZoomSteps[i]
		}
	}
	return ZoomSteps[0]
}

// Image 是读好的一张图：原样的字节（界面第一次画的时候解码成位图，见 ui）和图头里写的大小
// （没按 EXIF 的方向转）。读的时候只看图头：认得出格式、大小对得上才算图片。
type Image struct {
	Data []byte
	W, H int
}

// MaxImagePixels 是解码成位图的图片最多多少像素（宽×高）：位图按每像素 4 字节放，解码时还要再多一份，
// 5000 万像素约 200 MB。图头写的大小超过它的不解码：一个几 KB 的 PNG 可以写着 20000×20000（1.6 GB）。
const MaxImagePixels = 50_000_000

// TooManyPixels 是 w×h 的图超过 MaxImagePixels 时给的错（没超过是 nil）。
func TooManyPixels(w, h int) error {
	if int64(w)*int64(h) <= MaxImagePixels {
		return nil
	}
	return errors.New(i18n.Tf("%d×%d 像素，超过 %d 百万像素的上限", w, h, MaxImagePixels/1_000_000))
}

// CheckPixels 在解码 data 之前看图头写的大小（TooManyPixels）；图头认不出的给 nil，留给解码器报错。
func CheckPixels(data []byte) error {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return TooManyPixels(cfg.Width, cfg.Height)
}

// decodeImage 看 data 的图头（PNG、JPEG、GIF、WebP、BMP）。
func decodeImage(data []byte) (*Image, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return &Image{Data: data, W: cfg.Width, H: cfg.Height}, nil
}

// HexMax 是十六进制视图最多显示的字节数：1 MB 的 dump 大约 5 MB 文字。
const HexMax = 1 << 20

// HexLine 是十六进制 dump 一行的宽（不算换行）：8 位偏移、两格、两组 8 字节（每个字节后面一格，两组中间多一格）、一格、|ASCII|。
const HexLine = 8 + 2 + 3*16 + 1 + 1 + 18

// HexDump 是 data 的十六进制 dump，每行 16 字节：
//
//	00000000  48 65 6c 6c 6f 20 77 6f  72 6c 64 0a 00 00 00 00  |Hello world.....|
//
// 不可打印的字节在右边写成 "."，最后一行不满的照样对齐。
func HexDump(data []byte) string {
	const digits = "0123456789abcdef"
	lines := (len(data) + 15) / 16
	b := make([]byte, 0, lines*(HexLine+1))
	for off := 0; off < len(data); off += 16 {
		row := data[off:min(off+16, len(data))]
		for s := 28; s >= 0; s -= 4 {
			b = append(b, digits[off>>s&0xf])
		}
		b = append(b, ' ', ' ')
		for i := range 16 {
			if i == 8 {
				b = append(b, ' ')
			}
			if i < len(row) {
				b = append(b, digits[row[i]>>4], digits[row[i]&0xf], ' ')
			} else {
				b = append(b, ' ', ' ', ' ')
			}
		}
		b = append(b, ' ', '|')
		for _, c := range row {
			if c < 0x20 || c > 0x7e {
				c = '.'
			}
			b = append(b, c)
		}
		b = append(b, '|', '\n')
	}
	return string(b)
}

// HexOffset 是十六进制 dump 里 p（行、列，列按字节）指的那个字节的偏移：在十六进制两组或右边 ASCII 列里是那个字节，
// 在偏移列和空白处是那一行的第一个字节。
func HexOffset(p text.Pos) int64 {
	i := 0
	switch c := p.Col; {
	case c >= 10 && c < 34:
		i = (c - 10) / 3
	case c >= 35 && c < 59:
		i = 8 + (c-35)/3
	case c >= 61 && c < 77:
		i = c - 61
	}
	return int64(p.Line)*16 + int64(i)
}

// Grouped 是 12,345,678 这样三位一组的数。
func Grouped(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// hexify 把读到的 data 做成十六进制 dump（前 HexMax 字节）放进缓冲区：Total 是一共多少字节。
func (l *Loaded) hexify(data []byte) {
	l.Hex, l.Total, l.Big = true, int64(len(data)), false
	l.Text = HexDump(data[:min(len(data), HexMax)])
	l.Buf = text.NewBuffer(l.Text)
	l.Text = ""
}

// ReadHexFile 读磁盘上文件的前 HexMax 字节做成十六进制 dump（以十六进制查看、重读十六进制标签）；
// 开头有 NUL 的记成二进制（Enc == Binary：没有别的看法，切不回文本）。可以在后台调用。
func ReadHexFile(abs string) Loaded {
	var l Loaded
	l.Info, l.Err = os.Stat(abs)
	if l.Err != nil {
		return l
	}
	if l.Note = sizeNote(l.Info.Size(), false, true); l.Note != "" {
		return l
	}
	f, _, err := files.OpenRegular(abs)
	if err != nil {
		l.Err = err
		return l
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, HexMax))
	if err != nil {
		l.Err = err
		return l
	}
	l.hexify(data)
	l.Total, l.Size = max(l.Info.Size(), int64(len(data))), int64(len(data))
	if textenc.IsBinary(data) {
		l.Enc = textenc.Binary
	}
	return l
}

// ReadHexVersion 是 ReadHexFile 的历史版本：读提交里的那份。
func ReadHexVersion(root string, ch git.Change) Loaded {
	var l Loaded
	data, err := git.Run(root, "cat-file", "blob", ch.Commit+":"+ch.Path)
	if err != nil {
		l.Err, l.Gone = err, GoneCommit(root, ch.Commit)
		return l
	}
	if l.Note = sizeNote(int64(len(data)), false, false); l.Note != "" {
		return l
	}
	l.hexify(data)
	l.Size = int64(len(data))
	if textenc.IsBinary(data) {
		l.Enc = textenc.Binary
	}
	return l
}

// applyHex 把十六进制 dump 放进标签：只读、没有对比基准、纯文本。
func (d *Doc) applyHex(l Loaded) {
	d.Image, d.Hex, d.HexTotal = nil, true, l.Total
	d.Enc, d.Big, d.Lossy, d.Broken = l.Enc, false, false, false
	l.Base, l.BaseSum = nil, Sum{}
	d.setText(l)
	d.readOnly = true
}

// HexOnly 是十六进制视图是这个标签唯一的看法：二进制、又不是图片（切回去还是十六进制，"以十六进制查看"不让关）。
func (d *Doc) HexOnly() bool { return d.Hex && d.Enc == textenc.Binary && !IsImage(d.Name()) }

// HexNote 是十六进制视图顶栏左边那句："十六进制 · 1,234 字节"。
func (d *Doc) HexNote() string {
	return i18n.Tf("十六进制 · %s 字节", Grouped(d.HexTotal))
}

// ImgSide 是图片 diff 的一边：Image 为 nil 是这边没有（新加 / 删掉的）或 Err 解不出来；Size 是字节数。
type ImgSide struct {
	Image *Image
	Name  string
	Size  int
	Err   string
}

// imgSides 把 diff 两边的字节解成图（主线程上，和 ApplyFile 解图一样）：空的是这边没有。
func imgSides(dc git.DiffContent) *[2]ImgSide {
	var s [2]ImgSide
	for i, data := range [2][]byte{dc.Old, dc.New} {
		s[i].Name, s[i].Size = dc.OldName, len(data)
		if i == 1 {
			s[i].Name = dc.NewName
		}
		if len(data) == 0 {
			continue
		}
		img, err := decodeImage(data)
		if err != nil {
			s[i].Err = i18n.Tf("图片解码失败：%s", err.Error())
			continue
		}
		s[i].Image = img
	}
	return &s
}
