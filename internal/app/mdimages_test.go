package app

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/render"
	"github.com/lemoeade/grove/internal/testutil"
)

// mdimages.go：本地路径的键缓存 1.5s，图片缓存有条目数上限。
func TestMDImageCacheLimits(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, image.NewGray(image.Rect(0, 0, 2, 2)))
	imgPath := filepath.Join(alpha.Root, "pic.png")
	if err := os.WriteFile(imgPath, pngBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	a, _ := newTestApp(t, ws)
	t.Cleanup(a.Close)
	a.W.Proc.ForgetImages()
	t.Cleanup(a.W.Proc.ForgetImages)

	// 14a. 本地路径键在 1.5s TTL 内命中缓存（改文件后 TTL 内仍回旧键，TTL 过期或 ForgetImages 后更新）
	k1, _, err := a.MD().imageKey(alpha.Root, alpha.Root, "pic.png")
	if err != nil || k1 == "" {
		t.Fatalf("第一次 imageKey 失败：%q %v", k1, err)
	}
	later := time.Now().Add(time.Minute)
	if err := os.WriteFile(imgPath, append(pngBuf.Bytes(), 0, 1, 2), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(imgPath, later, later)
	k2, _, err := a.MD().imageKey(alpha.Root, alpha.Root, "pic.png")
	if err != nil || k2 != k1 {
		t.Fatalf("TTL 内应命中路径键缓存：k1=%q k2=%q err=%v", k1, k2, err)
	}
	// 模拟 TTL 过期
	images := a.W.Proc.shared.images
	images.mu.Lock()
	pk := imgPathKey{root: alpha.Root, dir: alpha.Root, u: "pic.png"}
	v := images.pathKeys[pk]
	v.checkedAt = time.Now().Add(-2 * imagePathTTL)
	images.pathKeys[pk] = v
	images.mu.Unlock()
	k3, _, err := a.MD().imageKey(alpha.Root, alpha.Root, "pic.png")
	if err != nil || k3 == k1 {
		t.Fatalf("TTL 过期后应重新 stat 得到新键：k1=%q k3=%q err=%v", k1, k3, err)
	}

	// 14c. 条目数：在画着的不挤（挤了下一拍又来要），不画了缩回 imageMaxEntries
	now := time.Now()
	a.W.Proc.ForgetImages()
	images.mu.Lock()
	for i := range imageMaxEntries + 50 {
		en := &imageEntry{key: imgCacheKey{key: strings.Repeat("e", 1) + string(rune(0x100+i))}, done: true, bytes: 1024, used: now}
		images.m[en.key] = images.lru.PushFront(en)
		images.bytes += en.bytes
	}
	images.trim(now)
	held := images.lru.Len()
	images.pass()
	left := images.lru.Len()
	images.mu.Unlock()
	if held != imageMaxEntries+50 || left > imageMaxEntries {
		t.Fatalf("在画着时留了 %d 张，过后留了 %d 张（上限 %d）", held, left, imageMaxEntries)
	}
}

// mdimages：原生 SVG <text> 不唤醒 WebKit、SSRF 拦截、本地路径/file:/FIFO 拦截、data: URL 大小限制。
func TestMDImageSources(t *testing.T) {
	// 4a. 原生 SVG <text> 直接由 ui.ParseSVG 解析，绝不唤醒 WebKit Renderer
	var woke atomic.Int32
	rend := render.New(func() (render.Backend, error) {
		woke.Add(1)
		return nil, errors.New("should not wake webkit")
	}, func() {})
	t.Cleanup(rend.Close)

	badge := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="120" height="20"><rect width="120" height="20" fill="#555"/><text x="60" y="14" fill="#fff">passing</text></svg>`)
	img, _ := decodeNative(badge, squeeze{})
	if img == nil {
		img = renderSVGFallback(badge, rend, 2, nil)
	}
	if img.Err != nil || img.Src == nil {
		t.Fatalf("原生解析带 <text> 的 SVG 失败：%+v", img)
	}
	if _, ok := img.Src.(*ui.SVG); !ok {
		t.Fatalf("带 <text> 的 SVG 应返回 *ui.SVG，实际 %T", img.Src)
	}
	if woke.Load() != 0 {
		t.Fatalf("带 <text> 的 SVG 仍唤醒了 WebKit（%d 次）", woke.Load())
	}

	// 4b. SSRF IP 拦截：本机、链路本地（云元数据）、多播、保留段拦；内网和 100.64/10（Tailscale）放行
	blockedIPs := []string{
		"127.0.0.1", "127.255.0.1", "::1",
		"169.254.169.254", "fe80::1",
		"224.0.0.1", "ff02::1",
		"0.0.0.0", "::",
		"240.0.0.1",
		"::ffff:127.0.0.1", "::ffff:169.254.169.254",
	}
	for _, s := range blockedIPs {
		ip := netip.MustParseAddr(s)
		if isSafeImageIP(ip) {
			t.Errorf("非公网 IP %s 应被拦截", s)
		}
	}
	for _, s := range []string{"1.1.1.1", "8.8.8.8", "2606:4700:4700::1111",
		"10.0.0.1", "172.16.0.1", "192.168.1.1", "fc00::1", "fd12:3456::1", "100.64.0.1", "100.100.100.100", "::ffff:10.0.0.1"} {
		ip := netip.MustParseAddr(s)
		if !isSafeImageIP(ip) {
			t.Errorf("公网 / 内网 IP %s 被误拦", s)
		}
	}

	// CheckRedirect：拒绝重定向到 http:// 与超过 5 次重定向
	httpReq, _ := http.NewRequest(http.MethodGet, "http://example.com/a.png", nil)
	if err := imageClient.CheckRedirect(httpReq, []*http.Request{{}}); err == nil {
		t.Error("CheckRedirect 应拒绝降级到 http://")
	}
	httpsReq, _ := http.NewRequest(http.MethodGet, "https://example.com/a.png", nil)
	if err := imageClient.CheckRedirect(httpsReq, make([]*http.Request, 5)); err == nil {
		t.Error("CheckRedirect 应拒绝超过 5 次重定向")
	}
	// fetchImage 拒绝 http:// 与回环地址
	if _, err := fetchImage("http://example.com/a.png"); err == nil {
		t.Error("fetchImage 应拒绝 http://")
	}
	if _, err := fetchImage("https://127.0.0.1:1/a.png"); err == nil {
		t.Error("fetchImage 应拒绝 127.0.0.1")
	}

	// 4c. 本地路径限制：拒绝 file:、绝对路径、仓库外逃逸、.git、FIFO；允许同仓库相对 ../assets/ok.png
	r0 := testutil.NewRepo(t, "mdsec")
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, image.NewGray(image.Rect(0, 0, 2, 2)))
	r0.Write("assets/ok.png", pngBuf.String())
	r0.Write("docs/guide.md", "# guide\n")
	outside := filepath.Join(t.TempDir(), "secret.png")
	_ = os.WriteFile(outside, pngBuf.Bytes(), 0o644)
	_ = os.Symlink(outside, filepath.Join(r0.Root, "docs", "esc.png"))
	fifo := filepath.Join(r0.Root, "docs", "pipe.png")
	testutil.Fifo(t, fifo)
	r0.Commit("init")

	a, _ := newTestApp(t, testutil.Workspace(t, r0.Root))
	t.Cleanup(a.Close)
	docsDir := filepath.Join(r0.Root, "docs")

	for _, bad := range []string{
		"file:/etc/passwd",
		"FILE:/etc/passwd",
		"file:///etc/passwd",
		"/etc/passwd",
		"/dev/zero",
		"../../etc/passwd",
		"../.git/HEAD",
		"../.GIT/HEAD",
		"esc.png",
		"pipe.png",
	} {
		if _, _, err := a.MD().imageKey(r0.Root, docsDir, bad); err == nil {
			t.Errorf("imageKey 应拒绝 %q", bad)
		}
		if _, err := readLocalImage(r0.Root, docsDir, bad); err == nil {
			t.Errorf("readLocalImage 应拒绝 %q", bad)
		}
	}
	if _, _, err := a.MD().imageKey(r0.Root, docsDir, "../assets/ok.png"); err != nil {
		t.Errorf("同仓库内相对路径 ../assets/ok.png 应允许：%v", err)
	}

	// 4d. data: URL 大小上限
	hugeData := "data:image/png;base64," + strings.Repeat("A", maxDataURLBytes+10)
	if _, _, err := a.MD().imageKey(r0.Root, docsDir, hugeData); err == nil {
		t.Error("imageKey 应拒绝超长 data: URL")
	}
	if _, err := decodeDataURL(hugeData); err == nil {
		t.Error("decodeDataURL 应拒绝超长 data: URL")
	}
}

// data: 地址照浏览器的读：base64 里的空白、少了的 =、写成 %2B 的都不要紧，不成对的 %（SVG 里的 width='100%'）照写。
func TestDecodeDataURL(t *testing.T) {
	for u, want := range map[string]string{
		"data:image/png;base64,+/8=":                         "\xfb\xff",
		"data:image/png;base64,+/8":                          "\xfb\xff",
		"data:image/png;base64,\n  +/\r\n\t8=\n":             "\xfb\xff",
		"data:image/png;base64,%2B%2F8%3D":                   "\xfb\xff",
		"DATA:image/svg+xml;charset=utf-8;BASE64,PHN2Zy8+":   "<svg/>",
		"data:image/svg+xml,%3Csvg/%3E":                      "<svg/>",
		"data:image/svg+xml;utf8,<svg width='100%' a='%2'/>": "<svg width='100%' a='%2'/>",
	} {
		if got, err := decodeDataURL(u); err != nil || string(got) != want {
			t.Errorf("decodeDataURL(%q) = %q, %v，应为 %q", u, got, err, want)
		}
	}
	for _, u := range []string{"data:image/png;base64,a*b", "data:image/png", "x:,a"} {
		if got, err := decodeDataURL(u); err == nil {
			t.Errorf("decodeDataURL(%q) = %q，应出错", u, got)
		}
	}
}

// 图读不出来时那句话：本地的说从仓库写起的路径，网上的说是哪个网站，自己不读的说为什么不读。
func TestImageProblem(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	a.W.Proc.ForgetImages()
	t.Cleanup(a.W.Proc.ForgetImages)
	os.MkdirAll(filepath.Join(root, "docs", "images"), 0o755)
	os.WriteFile(filepath.Join(root, "docs", "bad.png"), []byte("不是图"), 0o644)
	a.W.Proc.FetchImage = func(u string) ([]byte, error) {
		switch {
		case strings.HasSuffix(u, "/404.svg"):
			return nil, imgStatus{404, "404 Not Found"}
		case strings.HasSuffix(u, "/503.svg"):
			return nil, imgStatus{503, "503 Service Unavailable"}
		case strings.HasSuffix(u, "/home.svg"):
			return nil, &url.Error{Op: "Get", URL: u, Err: imgSaid("不连本机或链路本地地址 127.0.0.1")}
		case strings.HasSuffix(u, "/page"):
			return []byte("<html></html>"), nil
		}
		return nil, &url.Error{Op: "Get", URL: u, Err: errOffline}
	}
	in := docs.NewFile(root, "docs/guide.md")
	out := docs.NewPath(filepath.Join(t.TempDir(), "note.md"))
	for _, c := range []struct {
		d       *docs.Doc
		u, want string
	}{
		{in, "images/gone.png", "找不到 docs/images/gone.png"},
		{in, "../logo%20big.png?raw=1#x", "找不到 logo big.png"},
		{out, "images/gone.png", "找不到 images/gone.png"},
		{in, "../../x.png", "路径超出仓库根目录"},
		{in, "../.git/config", "不允许访问 .git 目录"},
		{in, "images", "不是普通文件"},
		{in, "bad.png", "认不出这种图片，或者文件坏了"},
		{in, "", "没写图片的地址"},
		{in, "/etc/x.png", "不支持这样的图片地址"},
		{in, "file:///etc/x.png", "不支持这样的图片地址"},
		{in, "data:image/png;base64,***", "图片的 data: 地址写错了"},
		{in, "http://a.test/x.png", "不读 http 的图片（只读 https）"},
		{in, "https://img.shields.io/x.svg", "没连上 img.shields.io"},
		{in, "https://a.test/404.svg", "a.test 上没有这张图"},
		{in, "https://a.test/503.svg", "a.test 没给图，回的是 503 Service Unavailable"},
		{in, "https://a.test/home.svg", "不连本机或链路本地地址 127.0.0.1"},
		{in, "https://a.test/page", "认不出这种图片，或者文件坏了"},
	} {
		load := a.MD().ImageSource(c.d)
		var err error
		wait("读 "+c.u, func() (ok bool) { _, _, _, err, ok = load(c.u); return ok })
		if got := a.MD().ImageProblem(c.d, c.u, err); got != c.want {
			t.Errorf("%q：%q，应为 %q（%v）", c.u, got, c.want, err)
		}
	}
	a.W.Shared.Settings.NoRemoteImages = true
	_, _, _, err, _ := a.MD().ImageSource(in)("https://img.shields.io/x.svg")
	if got := a.MD().ImageProblem(in, "https://img.shields.io/x.svg", err); got != "设置里关了网上的图片" {
		t.Errorf("关了网上的图：%q", got)
	}
	if got := a.MD().ImageProblem(in, "x.png", nil); got != "" {
		t.Errorf("没有错却说 %q", got)
	}
}
