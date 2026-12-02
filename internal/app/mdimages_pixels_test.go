package app

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/testutil"
)

// Markdown 预览里的图：图头写着 20000×20000、文件只有几十字节的 PNG 不解码，给错（不分配 1.6 GB 的位图）。
func TestMDImageTooManyPixels(t *testing.T) {
	var b bytes.Buffer
	png.Encode(&b, image.NewGray(image.Rect(0, 0, 1, 1)))
	data := b.Bytes()
	ihdr := data[8+4 : 8+4+4+13]
	binary.BigEndian.PutUint32(ihdr[4:], 20000)
	binary.BigEndian.PutUint32(ihdr[8:], 20000)
	binary.BigEndian.PutUint32(data[8+4+4+13:], crc32.ChecksumIEEE(ihdr))
	img := decodeImage(data, nil, 1)
	if img.Err == nil || img.Src != nil || !strings.Contains(img.Err.Error(), "20000×20000") {
		t.Errorf("太大的图：%+v", img)
	}
}

// 一张解出来超过缓存上限（48 MB）的图（4032×3024 的手机照片就是）：读好了要能拿到，不能一读好就被挤掉、每帧重读、永远画不出来。
// 不在画了的，过了 imageHold 再有别的读好就挤掉。
func TestMDImageBiggerThanCache(t *testing.T) {
	dir := t.TempDir()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 3600, 3500))); err != nil { // 位图 50.4 MB
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "big.png"), b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	a, wait := newTestApp(t, testutil.Workspace(t, dir))
	a.W.Proc.ForgetImages()
	t.Cleanup(a.W.Proc.ForgetImages)
	d := docs.NewPath(filepath.Join(dir, "README.md"))
	var img *MDImage
	wait("大图读好", func() bool {
		got, ok := a.MD().PreviewImage(d, "big.png")
		img = got
		return ok
	})
	if img.Err != nil || img.W != 3600 || img.H != 3500 {
		t.Fatalf("大图：%+v", img)
	}

	images := a.W.Proc.shared.images
	images.mu.Lock()
	defer images.mu.Unlock()
	images.trim(time.Now())
	if len(images.m) != 1 {
		t.Fatalf("刚画过的被挤掉了：%d", len(images.m))
	}
	images.trim(time.Now().Add(imageHold))
	if len(images.m) != 0 || images.bytes != 0 {
		t.Fatalf("不画了还留着：%d 张，%d 字节", len(images.m), images.bytes)
	}
}

// 预览自己没接手的图（HTML 块里的 <img>、表格、嵌套的正文）走 Options.Image，和预览自己画的图同一个进程级缓存：
// 有字节上限，不在 gmd 的 Options 里各留一份；http: 的照样不读。
func TestMDOptionsImageShared(t *testing.T) {
	dir := t.TempDir()
	var b bytes.Buffer
	png.Encode(&b, image.NewGray(image.Rect(0, 0, 3, 2)))
	if err := os.WriteFile(filepath.Join(dir, "a.png"), b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	a, wait := newTestApp(t, testutil.Workspace(t, dir))
	a.W.Proc.ForgetImages()
	t.Cleanup(a.W.Proc.ForgetImages)
	d := docs.NewPath(filepath.Join(dir, "README.md"))
	o := a.MD().MarkdownOptions(d)
	if o.Image == nil || o.LoadImage != nil {
		t.Fatal("预览选项该给 Image、不给 LoadImage")
	}
	wait("图读好", func() bool {
		src, err, ok := o.Image("a.png")
		return ok && err == nil && src != nil
	})
	images := a.W.Proc.shared.images
	images.mu.Lock()
	n, size := len(images.m), images.bytes
	images.mu.Unlock()
	if n != 1 || size == 0 {
		t.Errorf("没进共用的缓存：%d 张，%d 字节", n, size)
	}
	if _, err, ok := o.Image("http://example.com/x.png"); !ok || err == nil {
		t.Errorf("http: 的图：ok=%v err=%v", ok, err)
	}
}

// 矢量图按源文件大小记进缓存：三张 4 MB 的 SVG（导出的图表）不能只当 64 KiB 一张，怎么读都挤不满 48 MB、一直留着。
// 不在画了、过了 imageHold，缓存要回到上限以内。
func TestMDImageSVGCost(t *testing.T) {
	dir := t.TempDir()
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100">`)
	for b.Len() < 4<<20 {
		b.WriteString(`<path d="M1 1L9 9L1 9Z" fill="#336699"/>`)
	}
	b.WriteString(`</svg>`)
	names := []string{"a.svg", "b.svg", "c.svg"}
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a, wait := newTestApp(t, testutil.Workspace(t, dir))
	a.W.Proc.ForgetImages()
	t.Cleanup(a.W.Proc.ForgetImages)
	d := docs.NewPath(filepath.Join(dir, "README.md"))
	for _, n := range names {
		var img *MDImage
		wait(n+" 读好", func() bool {
			got, ok := a.MD().PreviewImage(d, n)
			img = got
			return ok
		})
		if img.Err != nil || img.W != 100 {
			t.Fatalf("%s：%+v", n, img)
		}
		if c := imageCost(img); c < 4<<20 {
			t.Fatalf("%s 记了 %d 字节，源文件就有 4 MB", n, c)
		}
	}
	images := a.W.Proc.shared.images
	images.mu.Lock()
	defer images.mu.Unlock()
	images.trim(time.Now().Add(imageHold))
	if images.bytes > imageCacheBytes || len(images.m) >= len(names) {
		t.Fatalf("三张大 SVG 都留着：%d 张，记了 %d MB（上限 %d MB）", len(images.m), images.bytes>>20, imageCacheBytes>>20)
	}
}
