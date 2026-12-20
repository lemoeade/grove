package app

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/render"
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
	img, _ := decodeNative(data, squeeze{})
	if img == nil || img.Err == nil || img.Src != nil || !strings.Contains(img.Err.Error(), "20000×20000") {
		t.Errorf("太大的图：%+v", img)
	}
}

// 一张解出来超过缓存上限（48 MB）的图（4032×3024 的手机照片就是）：读好了要能拿到，不能一读好就被挤掉、每帧重读、永远画不出来。
// 不在画了的，过了两轮就挤掉。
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
	images.pass()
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
	load := a.MD().ImageSource(d)
	wait("图读好", func() bool {
		src, _, _, err, ok := load("a.png")
		return ok && err == nil && src != nil
	})
	images := a.W.Proc.shared.images
	images.mu.Lock()
	n, size := len(images.m), images.bytes
	images.mu.Unlock()
	if n != 1 || size == 0 {
		t.Errorf("没进共用的缓存：%d 张，%d 字节", n, size)
	}
	if _, _, _, err, ok := load("http://example.com/x.png"); !ok || err == nil {
		t.Errorf("http: 的图：ok=%v err=%v", ok, err)
	}
}

// 矢量图按源文件大小记进缓存：三张 4 MB 的 SVG（导出的图表）不能只当 64 KiB 一张，怎么读都挤不满 48 MB、一直留着。
// 不在画了、过了两轮，缓存要回到上限以内。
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
	images.pass()
	if images.bytes > imageCacheBytes || len(images.m) >= len(names) {
		t.Fatalf("三张大 SVG 都留着：%d 张，记了 %d MB（上限 %d MB）", len(images.m), images.bytes>>20, imageCacheBytes>>20)
	}
}

type fakeSVGBackend struct {
	calls atomic.Int32
}

func (f *fakeSVGBackend) Render(_ context.Context, q render.Request, _ int) (render.Output, error) {
	f.calls.Add(1)
	w := max(1, int(20*q.Scale))
	h := max(1, int(10*q.Scale))
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h)))
	return render.Output{PNG: b.Bytes(), W: 20, H: 10}, nil
}

func (f *fakeSVGBackend) Close() {}

// 界面缩放 / 显示器像素密度变化时：位图 PNG 与原生解析的 SVG 走 scale=0 键直接命中缓存，不重复解码、不翻倍占内存；
// 只有原生解析失败走 WebKit 兜底渲染的 SVG 才按 scale 单独入键并在缩放变化时按新密度重画。
func TestMDImageZoomDoesNotRedecode(t *testing.T) {
	dir := t.TempDir()
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, image.NewGray(image.Rect(0, 0, 16, 12))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pic.png"), pngBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "vec.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="32" height="16"><rect width="32" height="16" fill="#369"/></svg>`), 0o644); err != nil {
		t.Fatal(err)
	}
	// 故意写一个以 <svg 开头但原生 ParseSVG 无法解析的 SVG，触发 WebKit 兜底分支
	if err := os.WriteFile(filepath.Join(dir, "fallback.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg"><broken`), 0o644); err != nil {
		t.Fatal(err)
	}

	a, wait := newTestApp(t, testutil.Workspace(t, dir))
	t.Cleanup(a.Close)
	a.W.Proc.ForgetImages()
	t.Cleanup(a.W.Proc.ForgetImages)
	fb := &fakeSVGBackend{}
	a.W.RenderOpen = func() (render.Backend, error) { return fb, nil }
	d := docs.NewPath(filepath.Join(dir, "README.md"))

	var png1, svg1, fb1 *MDImage
	wait("PNG 读好", func() bool {
		got, ok := a.MD().PreviewImage(d, "pic.png")
		png1 = got
		return ok
	})
	wait("原生 SVG 读好", func() bool {
		got, ok := a.MD().PreviewImage(d, "vec.svg")
		svg1 = got
		return ok
	})
	wait("兜底 SVG 读好", func() bool {
		got, ok := a.MD().PreviewImage(d, "fallback.svg")
		fb1 = got
		return ok
	})
	if png1.Err != nil || svg1.Err != nil || fb1.Err != nil {
		t.Fatalf("初始加载失败：png=%v svg=%v fb=%v", png1.Err, svg1.Err, fb1.Err)
	}
	if fb.calls.Load() != 1 {
		t.Fatalf("兜底 SVG 应只渲染 1 次，实际 %d 次", fb.calls.Load())
	}

	// 改界面缩放与显示器像素密度：PNG 与原生 SVG 必须同步零重解直接命中同一个 Src；兜底 SVG 应按新 scale 重画
	a.W.Shared.Settings.Zoom = 2
	a.MD().Renderer().SeenScale(1)
	png2, okPNG := a.MD().PreviewImage(d, "pic.png")
	svg2, okSVG := a.MD().PreviewImage(d, "vec.svg")
	if !okPNG || png2.Src != png1.Src {
		t.Fatalf("缩放后 PNG 未直接命中缓存：ok=%v same=%v", okPNG, png2 != nil && png2.Src == png1.Src)
	}
	if !okSVG || svg2.Src != svg1.Src {
		t.Fatalf("缩放后原生 SVG 未直接命中缓存：ok=%v same=%v", okSVG, svg2 != nil && svg2.Src == svg1.Src)
	}
	var fb2 *MDImage
	wait("缩放后兜底 SVG 重画", func() bool {
		got, ok := a.MD().PreviewImage(d, "fallback.svg")
		fb2 = got
		return ok
	})
	if fb2.Err != nil || fb2.Src == fb1.Src || fb.calls.Load() != 2 {
		t.Fatalf("缩放后兜底 SVG 应按新密度重画：err=%v same=%v calls=%d", fb2.Err, fb2.Src == fb1.Src, fb.calls.Load())
	}
	images := a.W.Proc.shared.images
	images.mu.Lock()
	n := len(images.m)
	images.mu.Unlock()
	if n != 4 { // pic.png(scale=0), vec.svg(scale=0), fallback.svg(scale1), fallback.svg(scale2)
		t.Fatalf("缓存条目数=%d，期望 4（PNG 与原生 SVG 不因缩放复制）", n)
	}
}

// TrimIdleImages 回收超过 maxAge 未使用的已完成图片至空闲预算（imageIdleBytes）以内，保留最近用过的条目。
func TestMDImageTrimIdle(t *testing.T) {
	dir := t.TempDir()
	a, wait := newTestApp(t, testutil.Workspace(t, dir))
	t.Cleanup(a.Close)
	a.W.Proc.ForgetImages()
	t.Cleanup(a.W.Proc.ForgetImages)

	now := time.Now()
	images := a.W.Proc.shared.images
	images.mu.Lock()
	entries := []*imageEntry{
		{key: imgCacheKey{key: "old1"}, done: true, bytes: 3 << 20, used: now.Add(-5 * time.Minute)},
		{key: imgCacheKey{key: "old2"}, done: true, bytes: 3 << 20, used: now.Add(-4 * time.Minute)},
		{key: imgCacheKey{key: "recent"}, done: true, bytes: 3 << 20, used: now.Add(-10 * time.Second)},
	}
	for _, en := range entries {
		images.m[en.key] = images.lru.PushFront(en)
		images.bytes += en.bytes
	}
	images.mu.Unlock()

	a.MD().TrimIdleImages(2 * time.Minute)
	images.mu.Lock()
	if images.bytes > imageIdleBytes {
		t.Fatalf("空闲缩减后仍超预算：%d > %d", images.bytes, imageIdleBytes)
	}
	if _, ok := images.m[imgCacheKey{key: "recent"}]; !ok {
		t.Fatal("最近使用过的条目不应被空闲缩减挤掉")
	}
	if _, ok := images.m[imgCacheKey{key: "old1"}]; ok {
		t.Fatal("最旧的空闲条目未被挤掉")
	}
	images.mu.Unlock()

	// 地址是源码的一截（parser 给的），键得抄一份，不然文件关了整篇源码还留在内存里；data: 地址自己就是键，
	// 它的长度也算进预算（图再小、解不开也占着）
	a.W.Proc.ForgetImages()
	d := docs.NewPath(filepath.Join(dir, "a.md"))
	u := "data:image/svg+xml," + strings.Repeat("x", imageIdleBytes)
	local := strings.Clone("pic.png")
	wait("内嵌的图读完", func() bool { _, ok := a.MD().PreviewImage(d, u); return ok })
	wait("本地的图读完", func() bool { _, ok := a.MD().PreviewImage(d, local); return ok })
	images.mu.Lock()
	for k := range images.m {
		if unsafe.StringData(k.key) == unsafe.StringData(u) {
			t.Error("图片缓存的键没抄一份")
		}
	}
	for k := range images.pathKeys {
		if unsafe.StringData(k.u) == unsafe.StringData(local) {
			t.Error("路径缓存的键没抄一份")
		}
	}
	images.mu.Unlock()
	a.MD().TrimIdleImages(0)
	images.mu.Lock()
	defer images.mu.Unlock()
	if len(images.m) != 0 {
		t.Errorf("%d 字节的 data: 地址没算进预算：还留着 %d 条，记的是 %d 字节", len(u), len(images.m), images.bytes)
	}
}

// isSVG 看第一个元素：前面的 XML 声明、DOCTYPE、授权说明多长都不要紧；注释里提到 <svg、里面嵌着 <svg 的网页不是。
func TestIsSVG(t *testing.T) {
	const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"/>`
	license := "<!--\n" + strings.Repeat("Licensed under the Apache License, Version 2.0 (the \"License\");\n", 40) + "-->\n"
	doctype := "<!DOCTYPE svg PUBLIC \"-//W3C//DTD SVG 1.1//EN\" \"http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd\" [\n<!ENTITY ns_svg \"http://www.w3.org/2000/svg\">\n]>\n"
	for s, want := range map[string]bool{
		svg:                                   true,
		"\xef\xbb\xbf \n" + svg:               true,
		license + svg:                         true,
		"<!-- -----\n  Logo\n----- -->" + svg: true, // 注释里不该有 --，画得出来就认
		"<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?>\n" + license + doctype + svg: true,
		"<!DOCTYPE html><html><body>" + svg + "</body></html>":                        false,
		"<!-- <svg> --><html></html>":                                                 false,
		"<!-- <svg>":                                                                  false,
		"\x89PNG\r\n\x1a\n<svg>":                                                      false,
		"":                                                                            false,
	} {
		if got := isSVG([]byte(s)); got != want {
			t.Errorf("isSVG(%.60q) = %v，要 %v", s, got, want)
		}
	}
}

// isRemote 不分大小写。
func TestMDImageRemotePrefix(t *testing.T) {
	for _, tc := range []struct {
		u    string
		want bool
	}{
		{"https://example.com/a.png", true},
		{"HTTPS://EXAMPLE.COM/A.PNG", true},
		{"http://example.com/a.png", true},
		{"Http://example.com/a.png", true},
		{"file:///tmp/a.png", false},
		{"data:image/png;base64,AA==", false},
		{"a.png", false},
	} {
		if got := isRemote(tc.u); got != tc.want {
			t.Errorf("isRemote(%q) = %v，要 %v", tc.u, got, tc.want)
		}
	}
}

// CodeLinkVer 在稳态保持不变，在后台检查完成、RecheckCodeLinks（含连续两次调用）或路径变更后立即变化。
func TestMDCodeLinkVer(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ok.go"), []byte("package p\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, wait := newTestApp(t, testutil.Workspace(t, dir))
	t.Cleanup(a.Close)
	d := docs.NewPath(filepath.Join(dir, "README.md"))

	v0 := a.MD().CodeLinkVer(d)
	if a.MD().CodeLinkVer(d) != v0 {
		t.Fatal("稳态下 CodeLinkVer 不应漂移")
	}
	// 触发后台检查 ok.go
	a.MD().CodeLink(d, "ok.go", "ok.go")
	wait("ok.go 检查完成", func() bool {
		_, ok := a.MD().CodeLink(d, "ok.go", "ok.go")
		return ok
	})
	v1 := a.MD().CodeLinkVer(d)
	if v1 == v0 {
		t.Fatalf("后台检查完成后 CodeLinkVer 未更新：%d", v1)
	}
	a.MD().RecheckCodeLinks(d)
	v2 := a.MD().CodeLinkVer(d)
	a.MD().RecheckCodeLinks(d)
	v3 := a.MD().CodeLinkVer(d)
	if v2 == v1 || v3 == v2 {
		t.Fatalf("RecheckCodeLinks 后 CodeLinkVer 未递增变化：v1=%d v2=%d v3=%d", v1, v2, v3)
	}
	d2 := docs.NewPath(filepath.Join(dir, "OTHER.md"))
	if a.MD().CodeLinkVer(d2) == v0 {
		t.Fatal("不同文件路径的 CodeLinkVer 不应碰撞")
	}
}

// 本机解不了的 SVG、又没有渲染器（图表渲染关着）：错误过一会再试，不永远钉在缓存里；网上的图出错也再试；
// 本地图本身坏了（不是 SVG）不再试。
func TestImageRetryLater(t *testing.T) {
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><foreignObject/><filter id="f"><feTurbulence/></filter><rect filter="url(#f)" width="1" height="1"/></svg>`)
	img := renderSVGFallback(svg, nil, 1, errors.New("parse"))
	if img.Err == nil || !retryLater(img, false) {
		t.Errorf("没渲染器时的 SVG 错该过一会再试：%v", img.Err)
	}
	if img.Err.Error() != "parse" {
		t.Errorf("给人看的还是原来那句：%q", img.Err)
	}
	bad := &MDImage{Err: errors.New("坏图")}
	if retryLater(bad, false) || !retryLater(bad, true) {
		t.Error("本地坏图不再试、网上的再试")
	}

	// 有渲染器、可它这回没画成（建不起来、页面没了、到时候没画完、页面里没画成）：也不是图的错，过一会再试。
	// 以前这些错钉在图片缓存里：渲染器自己 30 秒后肯再试，图却不再来要，一直显示错。SVG 本身的错照旧钉着
	for _, c := range []struct {
		name  string
		open  func() (render.Backend, error)
		msg   string
		retry bool
	}{
		{"建不起来", func() (render.Backend, error) { return nil, errors.New("no window") }, "no window", true},
		{"页面没了", func() (render.Backend, error) { return failBackend{errors.New("page gone")}, nil }, "page gone", true},
		{"没画完", func() (render.Backend, error) { return failBackend{context.DeadlineExceeded}, nil }, "过了 20 秒还没画完", true},
		{"页面里没画成", func() (render.Backend, error) {
			return failBackend{&render.SourceError{Msg: "The operation is insecure.", Retry: true}}, nil
		}, "The operation is insecure.", true},
		{"SVG 的错", func() (render.Backend, error) { return failBackend{&render.SourceError{Msg: "bad svg"}}, nil }, "bad svg", false},
	} {
		rend := render.New(c.open, func() {})
		for range 2 { // 第二次：结果在渲染器的缓存里，或者后端刚建不起来、没排上
			img := renderSVGFallback(svg, rend, 2, errors.New("parse"))
			if img.Err == nil || img.Err.Error() != c.msg || retryLater(img, false) != c.retry {
				t.Errorf("%s：错是 %v，过一会再试 %v，应为 %q、%v", c.name, img.Err, retryLater(img, false), c.msg, c.retry)
			}
		}
		rend.Close()
	}
}

// failBackend 是画什么都给 err 的渲染后端。
type failBackend struct{ err error }

func (b failBackend) Render(context.Context, render.Request, int) (render.Output, error) {
	return render.Output{}, b.err
}
func (failBackend) Close() {}

// 一屏的图合起来超过 imageHardMaxBytes（一篇 README 里的六张 Retina 截图、一张两千多万像素的照片）：预览每一拍都把它们
// 全问一遍，几轮以后要能同时都拿到、不再重读，版面大小还是原来的。以前每读好一张就挤掉另一张，一直占着几个核解码。
func TestMDImagesOverHardCap(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, w, h int) {
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	shots := []string{"a.png", "b.png", "c.png", "d.png", "e.png", "f.png"}
	for _, n := range shots {
		write(n, 2880, 1760)
	}
	write("photo.png", 5600, 4600)
	a, wait := newTestApp(t, testutil.Workspace(t, dir))
	t.Cleanup(a.W.Proc.ForgetImages)
	d := docs.NewPath(filepath.Join(dir, "README.md"))
	images := a.W.Proc.shared.images
	for _, c := range []struct {
		names []string
		w, h  float32
	}{{shots, 2880, 1760}, {[]string{"photo.png"}, 5600, 4600}} {
		a.W.Proc.ForgetImages()
		ask := func() bool {
			all := true
			for _, n := range c.names {
				img, ok := a.MD().PreviewImage(d, n)
				if ok && (img.Err != nil || img.W != c.w || img.H != c.h) {
					t.Fatalf("%s：%+v", n, img)
				}
				all = all && ok
			}
			return all
		}
		wait("都读好", ask)
		for range 3 {
			if !ask() {
				t.Fatalf("%v：都读好了又挤掉了", c.names)
			}
		}
		images.mu.Lock()
		if images.bytes > imageHardMaxBytes {
			t.Errorf("占了 %d MB，上限 %d MB", images.bytes>>20, imageHardMaxBytes>>20)
		}
		images.mu.Unlock()
	}
}

// 窗口闲了一阵再动一下（每分钟刷新相对时间、按一个键）：预览把一屏的图挨个要一遍。要头一张时别的都好久没要过了，可它们还在
// 屏幕上，不能挤掉：合起来超过 imageCacheBytes 的（三张 Retina 截图）以前每动一下就重读两张。真的不画了的，下一轮挤掉。
func TestMDImagesKeptBetweenBeats(t *testing.T) {
	dir := t.TempDir()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 2880, 1760))); err != nil {
		t.Fatal(err)
	}
	names := []string{"a.png", "b.png", "c.png", "d.png"}
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a, wait := newTestApp(t, testutil.Workspace(t, dir))
	a.W.Proc.ForgetImages()
	t.Cleanup(a.W.Proc.ForgetImages)
	d := docs.NewPath(filepath.Join(dir, "README.md"))
	images := a.W.Proc.shared.images
	ask := func(names ...string) (n int) {
		for _, name := range names {
			if _, ok := a.MD().PreviewImage(d, name); ok {
				n++
			}
		}
		return n
	}
	quiet := func() { // 过去一分钟，什么也没画
		images.mu.Lock()
		defer images.mu.Unlock()
		for _, e := range images.m {
			en := e.Value.(*imageEntry)
			en.used = en.used.Add(-time.Minute)
		}
		images.round = images.round.Add(-time.Minute)
	}
	wait("都读好", func() bool { return ask(names...) == len(names) })
	for range 3 {
		quiet()
		if n := ask(names...); n != len(names) {
			t.Fatalf("隔了一分钟再要：%d 张里只剩 %d 张", len(names), n)
		}
	}
	quiet()
	ask("a.png") // 滚走了，只剩一张
	quiet()
	ask("a.png")
	images.mu.Lock()
	defer images.mu.Unlock()
	if images.bytes > imageCacheBytes {
		t.Errorf("不画了的还留着：%d 张，%d MB", len(images.m), images.bytes>>20)
	}
}

// pass 过两轮，缓存里的一张也没再要。c.mu 锁着。
func (c *imageCache) pass() {
	c.ask(time.Now().Add(imageHold))
	c.ask(time.Now().Add(3 * imageHold))
}
