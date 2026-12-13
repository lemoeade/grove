package app

import (
	"bytes"
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/egoist/mygo/ui"
	"golang.org/x/net/http/httpproxy"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/render"
)

// 这个文件是 Markdown 预览里的图片：本地文件、data: 地址、网上的（https，徽章、截图）。读好的放进一个进程级的缓存
// （几个窗口、几个预览共用，按像素字节数挤），读的时候在后台 goroutine 里，读好了叫界面重画。
// 带文字的 SVG（shields.io 那种徽章）mygo 画不了字，交给窗口的渲染器（internal/render，WebKit）画成位图。

// 图片的几个上限。
const (
	imageMaxBytes     = 8 << 20                  // 一张图片文件最大多少字节（再大的不读）
	maxDataURLBytes   = imageMaxBytes*4/3 + 1024 // data: 地址的字符上限，防止解码前就爆内存
	imageCacheBytes   = 48 << 20                 // 缓存里的图片一共占多少字节（位图按像素算）
	imageIdleBytes    = 4 << 20                  // 空闲缩减（TrimIdleImages）时保留的字节上限，避免闲置 Markdown 会话长期钉住 48 MB
	imageHardMaxBytes = 2 * imageCacheBytes      // 就算都在 imageHold 内也绝不超过的硬上限，防屏幕大图无界撑爆内存
	imageMaxEntries   = 256                      // 缓存条目数硬上限
	imagePathTTL      = 1500 * time.Millisecond  // 本地图片路径解析与 stat 键缓存有效期，避免每帧主线程 EvalSymlinks + Stat
	imagePathCacheMax = 512                      // 本地路径键缓存上限
	imageDataKeyMax   = 128                      // 长 data: URL 哈希键缓存上限
	imageTimeout      = 15 * time.Second
	imageRetry        = time.Minute     // 网上的读不到：过这么久再试
	imageFetchers     = 6               // 同时取几张网上的
	imageDecoders     = 4               // 同时读、解几张（本地文件和取回来的）：一页几百张图也不会一起占着内存
	imageHold         = 2 * time.Second // 这么久里画过（或刚读好）的不挤：屏幕上的图一张就超过上限时，挤掉了下一帧又得重读
)

// MDImage 是预览里的一张图片：Src 拿去画，W、H 是它本来的大小（DIP）；读不出来时 Err 不为空。
type MDImage struct {
	Src  ui.ImageSource
	W, H float32
	Err  error
	svg  int // 矢量图（*ui.SVG）的源文件有多少字节：缓存按它估占多少内存（imageCost）
}

// svgCostFactor 是解析好的 SVG 大约占源文件几倍的内存（路径上每个数、每个节点的属性都摊成结构体）：估的，宁多勿少。
const svgCostFactor = 4

// imageCost 是缓存里一张图记多少字节：位图按像素；矢量图按源文件大小估（至少 64 KiB）。以前矢量图一律记 64 KiB，
// 一批几 MB 的导出图表怎么也挤不满 imageCacheBytes，本地文件又不过期，就一直留在内存里。
func imageCost(img *MDImage) int {
	n := 256
	switch s := img.Src.(type) {
	case *ui.Bitmap:
		w, h := s.Size()
		n += w * h * 4
	case *ui.SVG:
		n += max(64<<10, img.svg*svgCostFactor)
	}
	return n
}

// imgErr 是图片读不出来的原因：按当前界面语言延迟翻译（包初始化早于 i18n.Set）。
type imgErr string

func (e imgErr) Error() string { return i18n.T(string(e)) }

var (
	errRemoteOff error = imgErr("设置里关了网上的图片")
	errInsecure  error = imgErr("不读 http 的图片（只读 https）")
)

// RemoteImagesOff 是图片读不出来是因为设置里关了网上的图片（预览里换一句提示）。
func RemoteImagesOff(err error) bool { return errors.Is(err, errRemoteOff) }

// imgCacheKey 是图片缓存键：PNG/JPEG/原生 SVG 的 scale 为 0（界面缩放不失效、不重复解码），
// 仅原生解析失败改走 WebKit 兜底渲染的 SVG 按像素密度 scale 单独入键。
type imgCacheKey struct {
	key   string
	scale float32
}

type imageEntry struct {
	key     imgCacheKey
	done    bool
	img     *MDImage
	bytes   int
	expires time.Time // 网上的读不到：到点当没有
	used    time.Time // 最后一次拿去画（或读好）的时候
}

type imgPathKey struct {
	root, dir, u string
}

type imgPathVal struct {
	realPath  string
	key       string
	mtime     int64
	size      int64
	err       error
	checkedAt time.Time
}

type imageCache struct {
	mu       sync.Mutex
	lru      *list.List // *imageEntry，前面是最近用的
	m        map[imgCacheKey]*list.Element
	bytes    int
	sem      chan struct{} // 取网上的图片的名额（imageFetchers）
	dec      chan struct{} // 读、解图片的名额（imageDecoders）
	pathKeys map[imgPathKey]imgPathVal
	dataKeys map[string]string
}

// PreviewImage 是 d 的预览里地址 u 的图片：读好了给（ok 为 true，读不出来时 Err 不为空）；没读过就在后台读，
// 读好了叫界面重画。在主线程上调。
func (md MDMod) PreviewImage(d *docs.Doc, u string) (*MDImage, bool) {
	root, dir := d.Root, d.Dir()
	baseKey, remote, err := md.imageKey(root, dir, u)
	if err != nil {
		return &MDImage{Err: err}, true
	}
	var rend *render.Renderer
	var scale float32
	if rend = md.Renderer(); rend != nil {
		scale = rend.Scale(2) * md.prefs().ZoomFactor()
	}
	k0 := imgCacheKey{key: baseKey}
	ks := imgCacheKey{key: baseKey, scale: scale}
	images := md.a.W.Proc.shared.images
	images.mu.Lock()
	e, ok := images.m[k0]
	if !ok && scale > 0 {
		e, ok = images.m[ks]
	}
	if ok {
		en := e.Value.(*imageEntry)
		if !en.done {
			images.mu.Unlock()
			return nil, false
		}
		if now := time.Now(); en.expires.IsZero() || now.Before(en.expires) {
			images.lru.MoveToFront(e)
			en.used = now
			if images.bytes > imageCacheBytes || images.lru.Len() > imageMaxEntries {
				images.trim(now) // 先前屏幕上的图撑过了上限：没在画的现在挤掉
			}
			images.mu.Unlock()
			return en.img, true
		}
		images.drop(e)
	}
	en := &imageEntry{key: k0}
	images.m[k0] = images.lru.PushFront(en)
	images.mu.Unlock()

	fetch := md.a.W.Proc.FetchImage // 后台 goroutine 别读 a
	// 读好的图放进进程共用的缓存，回主线程只是让它重画一帧：缓存不跟着工作区走，所以不挂会取消的 scope
	core.Do(keepScope(md.a), func(context.Context) {
		img, scaled := loadImage(images, fetch, root, dir, u, rend, scale)
		images.mu.Lock()
		en.done, en.img, en.used = true, img, time.Now()
		en.bytes = imageCost(img)
		if retryLater(img, remote) {
			en.expires = en.used.Add(imageRetry)
		}
		if e, ok := images.m[k0]; ok && e.Value == en {
			if scaled && scale > 0 {
				delete(images.m, k0)
				if old, exists := images.m[ks]; exists {
					images.drop(old)
				}
				en.key = ks
				images.m[ks] = e
			}
			images.bytes += en.bytes
			images.trim(en.used)
		}
		images.mu.Unlock()
	}, func() {})
	return nil, false
}

// ImageSource 是给预览的 gmd.Options.Image（预览里自己没接手的图片：HTML 块里的 <img>、表格、嵌套的正文）：
// 和预览自己画的图走同一个进程级缓存（imageCacheBytes 封顶、同时读的有数），不再每个视图各留一份没上限的。主线程上调。
func (md MDMod) ImageSource(d *docs.Doc) func(string) (ui.ImageSource, error, bool) {
	return func(u string) (ui.ImageSource, error, bool) {
		img, ok := md.PreviewImage(d, u)
		if !ok {
			return nil, nil, false
		}
		return img.Src, img.Err, true
	}
}

// imageKey 是缓存里认 u 的键：本地文件是绝对路径加修改时间和大小（经 1.5s TTL 缓存避免每帧主线程 stat / EvalSymlinks），
// 网上的是地址本身，长 data: 用 SHA-256（同样缓存，避免每帧重算哈希）。
func (md MDMod) imageKey(root, dir, u string) (key string, remote bool, err error) {
	images := md.a.W.Proc.shared.images
	switch {
	case hasPrefixFoldASCII(u, "data:"):
		if len(u) > maxDataURLBytes {
			return "", false, errors.New(i18n.T("图片太大"))
		}
		if len(u) > 256 {
			return images.dataKey(u), false, nil
		}
		return u, false, nil
	case isRemote(u):
		if md.a.W.Shared.Settings.NoRemoteImages {
			return "", true, errRemoteOff
		}
		if hasPrefixFoldASCII(u, "http:") {
			return "", true, errInsecure
		}
		return u, true, nil
	case strings.Contains(u, "://"), hasPrefixFoldASCII(u, "file:"):
		return "", false, errors.New(i18n.Tf("不支持的图片地址：%s", u))
	}
	pk := imgPathKey{root: root, dir: dir, u: u}
	now := time.Now()
	images.mu.Lock()
	if v, ok := images.pathKeys[pk]; ok && now.Sub(v.checkedAt) < imagePathTTL {
		images.mu.Unlock()
		if v.err != nil {
			return "", false, v.err
		}
		return v.key, false, nil
	}
	images.mu.Unlock()

	val := imgPathVal{checkedAt: now}
	p, err := localPath(root, dir, u)
	if err != nil {
		val.err = err
	} else {
		val.realPath = p
		fi, serr := os.Stat(p)
		switch {
		case serr != nil:
			val.err = serr
		case !fi.Mode().IsRegular():
			val.err = files.ErrNotRegular
		default:
			val.mtime, val.size = fi.ModTime().UnixNano(), fi.Size()
			val.key = fmt.Sprintf("%s|%d|%d", p, val.mtime, val.size)
		}
	}
	images.mu.Lock()
	if images.pathKeys == nil {
		images.pathKeys = map[imgPathKey]imgPathVal{}
	}
	if len(images.pathKeys) >= imagePathCacheMax {
		for k, v := range images.pathKeys {
			if now.Sub(v.checkedAt) >= imagePathTTL {
				delete(images.pathKeys, k)
			}
		}
		if len(images.pathKeys) >= imagePathCacheMax {
			clear(images.pathKeys)
		}
	}
	images.pathKeys[pk] = val
	images.mu.Unlock()
	if val.err != nil {
		return "", false, val.err
	}
	return val.key, false, nil
}

// dataKey 缓存长 data: URL 的 SHA-256 键（上限 imageDataKeyMax），避免每帧在主线程对大 base64 重复哈希。
func (c *imageCache) dataKey(u string) string {
	c.mu.Lock()
	if k, ok := c.dataKeys[u]; ok {
		c.mu.Unlock()
		return k
	}
	c.mu.Unlock()
	sum := sha256.Sum256(unsafe.Slice(unsafe.StringData(u), len(u)))
	k := fmt.Sprintf("data:sha256:%x", sum)
	c.mu.Lock()
	if c.dataKeys == nil || len(c.dataKeys) >= imageDataKeyMax {
		c.dataKeys = map[string]string{}
	}
	c.dataKeys[u] = k
	c.mu.Unlock()
	return k
}

// hasPrefixFoldASCII 不分配地判断 s 是否以全小写 ASCII 前缀 prefix 开头。
func hasPrefixFoldASCII(s, prefix string) bool {
	if len(s) < len(prefix) {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != prefix[i] {
			return false
		}
	}
	return true
}

func isRemote(u string) bool {
	return hasPrefixFoldASCII(u, "https://") || hasPrefixFoldASCII(u, "http://")
}

// localPath 是相对 dir 的本地图片路径（去掉 ?查询 和 #片段，解码 %xx）；
// 拒绝 file:、绝对路径、逃出仓库根（仓库外文件为文档目录）或经过 .git 的路径。
func localPath(root, dir, u string) (string, error) {
	if hasPrefixFoldASCII(u, "file:") {
		return "", errors.New(i18n.Tf("不支持的图片地址：%s", u))
	}
	p, _, _ := strings.Cut(u, "#")
	p, _, _ = strings.Cut(p, "?")
	if s, err := url.PathUnescape(p); err == nil {
		p = s
	}
	if p == "" || dir == "" || filepath.IsAbs(p) {
		return "", errors.New(i18n.Tf("不支持的图片地址：%s", u))
	}
	cand := filepath.Join(dir, filepath.FromSlash(p))
	base := root
	if base == "" {
		base = dir
	}
	real, _, err := files.ConfinedPath(base, cand)
	if err != nil {
		return "", err
	}
	return real, nil
}

// readLocalImage 安全读取本地图片：校验路径在仓库/目录内、是普通文件且不超过 imageMaxBytes，
// 经 files.OpenRegular 避免 FIFO 阻塞，并通过 LimitReader 防止设备文件/竞争写爆内存。
func readLocalImage(root, dir, u string) ([]byte, error) {
	p, err := localPath(root, dir, u)
	if err != nil {
		return nil, err
	}
	f, fi, err := files.OpenRegular(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if fi.Size() > imageMaxBytes {
		return nil, errors.New(i18n.T("图片太大"))
	}
	data, err := io.ReadAll(io.LimitReader(f, imageMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > imageMaxBytes {
		return nil, errors.New(i18n.T("图片太大"))
	}
	return data, nil
}

// loadImage 读一张图片并解码（网上的用 fetch 取，同时在取的不超过 sem 的容量）。
// 原生解析失败的 SVG 才在释放解码名额 c.dec 之后交给 WebKit 渲染器兜底，避免在 rend.Wait 上长期占着解码槽。
// scaled 为真表示结果依赖像素密度 scale（走了 WebKit 兜底渲染），需按 scale 入键。
func loadImage(c *imageCache, fetch func(string) ([]byte, error), root, dir, u string, rend *render.Renderer, scale float32) (*MDImage, bool) {
	var data []byte
	var err error
	remote := isRemote(u)
	if remote {
		c.sem <- struct{}{}
		data, err = fetch(u)
		<-c.sem
		if err != nil {
			return &MDImage{Err: err}, false
		}
	}
	c.dec <- struct{}{}
	switch {
	case hasPrefixFoldASCII(u, "data:"):
		data, err = decodeDataURL(u)
	case remote:
	default:
		data, err = readLocalImage(root, dir, u)
	}
	if err != nil {
		<-c.dec
		return &MDImage{Err: err}, false
	}
	img, svgErr := decodeNative(data)
	<-c.dec
	if svgErr == nil {
		return img, false
	}
	return renderSVGFallback(data, rend, scale, svgErr), rend != nil && scale > 0
}

// decodeNative 先用 mygo 原生解码位图或 SVG（mygo 已原生支持 SVG <text>，不必唤醒 WebKit）；
// 仅当是 SVG 且原生解析失败时返回非 nil 的 svgErr 交给渲染器兜底。
func decodeNative(data []byte) (img *MDImage, svgErr error) {
	if isSVG(data) {
		svg, err := render.ParseSVG(data)
		if err != nil {
			return nil, err
		}
		w, h := svg.Size()
		return &MDImage{Src: svg, W: w, H: h, svg: len(data)}, nil
	}
	if err := docs.CheckPixels(data); err != nil {
		return &MDImage{Err: err}, nil // 图头写着几万×几万的：不解码（文件大小的上限管不住压缩得很小的）
	}
	bmp, err := ui.DecodeBitmap(data)
	if err != nil {
		return &MDImage{Err: err}, nil
	}
	w, h := bmp.Size()
	return &MDImage{Src: bmp, W: float32(w), H: float32(h)}, nil
}

// renderSVGFallback 在 ui.ParseSVG 失败且窗口有 WebKit 渲染器时兜底渲染为位图。
func renderSVGFallback(data []byte, rend *render.Renderer, scale float32, parseErr error) *MDImage {
	if rend != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*imageTimeout)
		res, ok := rend.Wait(ctx, render.Request{Kind: render.SVG, Src: string(data), Scale: scale})
		cancel()
		switch {
		case ok && res.Bitmap != nil:
			return &MDImage{Src: res.Bitmap, W: res.W, H: res.H}
		case ok && res.Err != "":
			return &MDImage{Err: errors.New(res.Err)}
		}
	}
	return &MDImage{Err: retryErr{parseErr}} // 没有渲染器（图表渲染关着、还没起来）或它没答上：过一会再试
}

// retryErr 是这次没成、过一会可能就成的错（不是图本身坏了）：缓存里跟网上的图一样 imageRetry 后再试，不钉死。
type retryErr struct{ error }

func (e retryErr) Unwrap() error { return e.error }

// retryLater 是 img 的错过一会该再试：网上的图（网可能好了）和 retryErr。
func retryLater(img *MDImage, remote bool) bool {
	var re retryErr
	return img.Err != nil && (remote || errors.As(img.Err, &re))
}

// decodeImage 把图片文件解成能画的：位图（PNG、JPEG、GIF、WebP、BMP）或 SVG。
func decodeImage(data []byte, rend *render.Renderer, scale float32) *MDImage {
	if img, svgErr := decodeNative(data); svgErr == nil {
		return img
	} else {
		return renderSVGFallback(data, rend, scale, svgErr)
	}
}

// isSVG 看开头像不像 SVG（网上的徽章地址常常没有 .svg 后缀）。
func isSVG(data []byte) bool {
	head := data[:min(len(data), 1024)]
	head = bytes.TrimLeft(bytes.TrimPrefix(head, []byte("\xef\xbb\xbf")), " \t\r\n")
	return bytes.HasPrefix(head, []byte("<svg")) || (bytes.HasPrefix(head, []byte("<?xml")) || bytes.HasPrefix(head, []byte("<!")) || bytes.HasPrefix(head, []byte("<!--"))) && bytes.Contains(head, []byte("<svg"))
}

// decodeDataURL 解 data:[类型][;base64],数据，限制输入与解码后大小。
func decodeDataURL(u string) ([]byte, error) {
	if len(u) > maxDataURLBytes {
		return nil, errors.New(i18n.T("图片太大"))
	}
	if !hasPrefixFoldASCII(u, "data:") {
		return nil, errors.New(i18n.T("图片的 data: 地址写错了"))
	}
	meta, payload, ok := strings.Cut(u[len("data:"):], ",")
	if !ok {
		return nil, errors.New(i18n.T("图片的 data: 地址写错了"))
	}
	var data []byte
	var err error
	if strings.HasSuffix(strings.ToLower(meta), ";base64") {
		data, err = base64.StdEncoding.DecodeString(strings.TrimRight(payload, "\n"))
	} else {
		var s string
		s, err = url.PathUnescape(payload)
		data = []byte(s)
	}
	if err != nil {
		return nil, err
	}
	if len(data) > imageMaxBytes {
		return nil, errors.New(i18n.T("图片太大"))
	}
	return data, nil
}

// isSafeImageIP 报告图片可以连的地址：拦本机回环、链路本地（含云主机的 169.254.169.254 元数据）、多播、未指定和保留段
// （含 IPv4 映射的 IPv6），防 README 里的图片去碰本机上的服务。内网（10/8、172.16/12、192.168/16、fc00::/7）和
// 100.64/10（运营商 NAT、Tailscale）放行：公司 GitLab / Gitea、tailnet 上的图片是正常用法，预览只读图片、不带 Cookie。
func isSafeImageIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsLoopback() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	if ip.Is4() {
		b := ip.As4()
		if b[0] == 0 || b[0] >= 240 {
			return false
		}
	}
	return true
}

// checkImageHost 解析 host 并核对全部地址都能连（isSafeImageIP），返回解析出的地址。
func checkImageHost(ctx context.Context, host string) ([]netip.Addr, error) {
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, errors.New(i18n.Tf("%s 解析不出地址", host))
	}
	for _, ip := range ips {
		if !isSafeImageIP(ip) {
			return nil, errors.New(i18n.Tf("不连本机或链路本地地址 %s", ip.Unmap()))
		}
	}
	return ips, nil
}

// imgProxyKey 是图片请求 ctx 里记的这次走的代理地址（host:port）：safeDialContext 连的正是它时不按图片地址的规矩拦
// （代理多半在 127.0.0.1 上），别的连接照拦。
type imgProxyKey struct{}

// checkedProxy 包一层 proxy（平常是 imageProxy：HTTPS_PROXY / ALL_PROXY / NO_PROXY）：
// 走代理时目标由代理去连，这里先在本机解析一次目标主机核对地址；本机解析不出来（只有代理那边解析得了）的交给代理。
func checkedProxy(proxy func(*http.Request) (*url.URL, error)) func(*http.Request) (*url.URL, error) {
	return func(req *http.Request) (*url.URL, error) {
		u, err := proxy(req)
		if err != nil || u == nil {
			return u, err
		}
		host := req.URL.Hostname()
		if ip, perr := netip.ParseAddr(host); perr == nil {
			if !isSafeImageIP(ip) {
				return nil, errors.New(i18n.Tf("不连本机或链路本地地址 %s", ip.Unmap()))
			}
		} else if _, herr := checkImageHost(req.Context(), host); herr != nil {
			var dnsErr *net.DNSError
			if !errors.As(herr, &dnsErr) {
				return nil, herr
			}
		}
		return u, nil
	}
}

// hostPort 是 https 网址 u 连过去的 host:port。
func hostPort(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = "443"
	}
	return net.JoinHostPort(u.Hostname(), port)
}

// proxyAddr 是代理网址连过去的 host:port（没写端口时按协议补默认的）。
func proxyAddr(u *url.URL) string {
	port := u.Port()
	if port == "" {
		switch strings.ToLower(u.Scheme) {
		case "https":
			port = "443"
		case "socks5", "socks5h":
			port = "1080"
		default:
			port = "80"
		}
	}
	return net.JoinHostPort(u.Hostname(), port)
}

// safeDialContext 先解析并核对目标主机的全部 IP，再用解析出的 IP 字面量直连（防 DNS 重绑定）；连代理时直接连。
func safeDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: imageTimeout, KeepAlive: 30 * time.Second}
	if p, _ := ctx.Value(imgProxyKey{}).(string); p != "" && p == addr { // 连这次的代理：目标地址已在 checkedProxy 里核对过
		return dialer.DialContext(ctx, network, addr)
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, err := checkImageHost(ctx, host)
	if err != nil {
		return nil, err
	}
	var lastErr error
	for _, ip := range ips {
		conn, derr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		if derr == nil {
			return conn, nil
		}
		lastErr = derr
	}
	return nil, lastErr
}

func newImageClient(proxy func(*http.Request) (*url.URL, error)) *http.Client {
	return &http.Client{
		Timeout: imageTimeout,
		Transport: &http.Transport{
			Proxy:               checkedProxy(proxy),
			DialContext:         safeDialContext,
			ForceAttemptHTTP2:   true,
			MaxIdleConns:        10,
			IdleConnTimeout:     30 * time.Second,
			TLSHandshakeTimeout: 10 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New(i18n.T("重定向超过 5 次，停下了"))
			}
			if !strings.EqualFold(req.URL.Scheme, "https") {
				return errInsecure
			}
			// 重定向到代理自己的地址（不走代理直连时）不放过：那次连接会被当成连代理、不核对地址
			if p, _ := req.Context().Value(imgProxyKey{}).(string); p != "" && p == hostPort(req.URL) {
				return errors.New(i18n.Tf("不连本机或链路本地地址 %s", req.URL.Hostname()))
			}
			return nil
		},
	}
}

var imageClient = newImageClient(imageProxy)

// proxyConfig 是按环境变量走的代理：HTTPS_PROXY / NO_PROXY 同 http.ProxyFromEnvironment；没设 HTTPS_PROXY 时用
// ALL_PROXY（Clash / Surge 常这样给 SOCKS 代理，Go 的标准库不认它）。
func proxyConfig(getenv func(string) string) *httpproxy.Config {
	env := func(names ...string) string {
		for _, n := range names {
			if v := getenv(n); v != "" {
				return v
			}
		}
		return ""
	}
	c := &httpproxy.Config{
		HTTPProxy:  env("HTTP_PROXY", "http_proxy"),
		HTTPSProxy: env("HTTPS_PROXY", "https_proxy"),
		NoProxy:    env("NO_PROXY", "no_proxy"),
		CGI:        getenv("REQUEST_METHOD") != "",
	}
	if c.HTTPSProxy == "" {
		c.HTTPSProxy = env("ALL_PROXY", "all_proxy")
	}
	return c
}

// imageProxy 是网图请求走的代理（proxyConfig）：每次现读环境变量，网图很少、读过的进缓存，不值得另留一份。
func imageProxy(req *http.Request) (*url.URL, error) {
	return proxyConfig(os.Getenv).ProxyFunc()(req.URL)
}

// fetchImage 取网上的一张图片：只 GET https，不带 Cookie，最多 imageMaxBytes，禁止重定向到非 https 或连本机、链路本地地址；
// 照环境变量走代理（proxyConfig）。
func fetchImage(u string) ([]byte, error) {
	return fetchImageWith(imageClient, imageProxy, u)
}

// fetchImageWith 是用 client（Transport 的代理照 proxy）取 u 的 fetchImage；走代理时把代理地址记进请求的 ctx。
func fetchImageWith(client *http.Client, proxy func(*http.Request) (*url.URL, error), u string) ([]byte, error) {
	parsed, err := url.Parse(u)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(parsed.Scheme, "https") {
		return nil, errInsecure
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Grove")
	req.Header.Set("Accept", "image/*")
	if pu, perr := proxy(req); perr == nil && pu != nil {
		req = req.WithContext(context.WithValue(req.Context(), imgProxyKey{}, proxyAddr(pu)))
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, imageMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > imageMaxBytes {
		return nil, errors.New(i18n.T("图片太大"))
	}
	return data, nil
}

// trim 挤掉最久没用的直到在上限里。第一轮尊重 imageHold（屏幕上的单张大图不至于刚读好就被挤掉）；
// 若可视图片合计仍超过硬上限（imageHardMaxBytes）或条目数超限（imageMaxEntries），第二轮强制从最久未用端回收，防止内存无界增长。images.mu 锁着。
func (c *imageCache) trim(now time.Time) {
	for e := c.lru.Back(); e != nil && (c.bytes > imageCacheBytes || c.lru.Len() > imageMaxEntries); {
		prev := e.Prev()
		if en := e.Value.(*imageEntry); en.done && now.Sub(en.used) >= imageHold {
			c.drop(e)
		}
		e = prev
	}
	for e := c.lru.Back(); e != nil && (c.bytes > imageHardMaxBytes || c.lru.Len() > imageMaxEntries); {
		prev := e.Prev()
		if en := e.Value.(*imageEntry); en.done {
			c.drop(e)
		}
		e = prev
	}
}

func (c *imageCache) drop(e *list.Element) {
	en := e.Value.(*imageEntry)
	c.lru.Remove(e)
	if c.m[en.key] == e {
		delete(c.m, en.key)
	}
	if en.done {
		c.bytes -= en.bytes
	}
}

// trimIdle 缩减空闲图片缓存：把距今超过 maxAge 未画过的已完成条目从最旧端挤掉，直到总字节降到 imageIdleBytes 以内。
func (c *imageCache) trimIdle(now time.Time, maxAge time.Duration) {
	if maxAge < 0 {
		maxAge = 0
	}
	cutoff := now.Add(-maxAge)
	c.mu.Lock()
	defer c.mu.Unlock()
	for e := c.lru.Back(); e != nil && c.bytes > imageIdleBytes; {
		prev := e.Prev()
		if en := e.Value.(*imageEntry); en.done && en.used.Before(cutoff) {
			c.drop(e)
		}
		e = prev
	}
}

// TrimIdleImages 缩减进程级图片缓存（没有 Markdown 预览可见时调用），释放超过 maxAge 未使用的位图与矢量缓存至空闲预算内。
func (md MDMod) TrimIdleImages(maxAge time.Duration) {
	md.a.W.Proc.shared.images.trimIdle(time.Now(), maxAge)
}

// ForgetImages 清空图片缓存（测试用）。
func (p *Process) ForgetImages() {
	images := p.shared.images
	images.mu.Lock()
	images.lru.Init()
	clear(images.m)
	clear(images.pathKeys)
	clear(images.dataKeys)
	images.bytes = 0
	images.mu.Unlock()
}
