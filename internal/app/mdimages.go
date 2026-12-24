package app

import (
	"bytes"
	"container/list"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/render"
	"github.com/lemoeade/grove/internal/textenc"
)

// 这个文件是 Markdown 预览里的图片：本地文件、data: 地址、网上的（https，徽章、截图）。读好的放进一个进程级的缓存
// （几个窗口、几个预览共用，按像素字节数挤），读的时候在后台 goroutine 里，读好了叫界面重画。
// SVG 由 mygo 画（带文字的徽章也是）；它解析不了的才交给窗口的渲染器（internal/render，WebKit）画成位图。

// 图片的几个上限。
const (
	imageMaxBytes     = 8 << 20                  // 一张图片文件最大多少字节（再大的不读）
	maxDataURLBytes   = imageMaxBytes*4/3 + 1024 // data: 地址的字符上限，防止解码前就爆内存
	imageCacheBytes   = 48 << 20                 // 缓存里的图片一共占多少字节（位图按像素算）
	imageIdleBytes    = 4 << 20                  // 空闲缩减（TrimIdleImages）时保留的字节上限，避免闲置 Markdown 会话长期钉住 48 MB
	imageHardMaxBytes = 2 * imageCacheBytes      // 就算都在 imageHold 内位图也不超过的硬上限：放不下的缩小了再放（trim）
	imageMaxEntries   = 256                      // 不在画的最多留几张
	imagePathTTL      = 1500 * time.Millisecond  // 本地图片路径解析与 stat 键缓存有效期，避免每帧主线程 EvalSymlinks + Stat
	imagePathCacheMax = 512                      // 本地路径键缓存上限
	imageTimeout      = 15 * time.Second
	imageRetry        = time.Minute     // 网上的读不到：过这么久再试
	imageFetchers     = 6               // 同时取几张网上的
	imageDecoders     = 4               // 同时读、解几张（本地文件和取回来的）：一页几百张图也不会一起占着内存
	imageHold         = 2 * time.Second // 这么久里画过（或刚读好）的不挤；隔这么久再要图算新的一轮（imageCache.ask）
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
	errRemoteOff  error = imgErr("设置里关了网上的图片")
	errInsecure   error = imgErr("不读 http 的图片（只读 https）")
	errTooLarge   error = imgErr("图片太大")
	errBadAddress error = imgErr("不支持这样的图片地址")
	errBadData    error = imgErr("图片的 data: 地址写错了")
	errRedirects  error = imgErr("重定向超过 5 次，停下了")
	errNotImage   error = imgErr("认不出这种图片，或者文件坏了")
)

// imgSaid 是带着名字、数字的原因，说清楚了，照原话给人看。
type imgSaid string

func (e imgSaid) Error() string { return string(e) }

// imgStatus 是网站没给图，回的是别的状态（"404 Not Found"）。
type imgStatus struct {
	code int
	text string
}

func (e imgStatus) Error() string { return e.text }

// imgFetchErr 是从网上取图没取成（和取到了、解不出来分开）。
type imgFetchErr struct{ error }

func (e imgFetchErr) Unwrap() error { return e.error }

// ImageProblem 说 d 里写的图 u 为什么读不出来，一句话：本地的路径从仓库写起，网上的只说是哪个网站。
func (md MDMod) ImageProblem(d *docs.Doc, u string, err error) string {
	if err == nil {
		return ""
	}
	if strings.TrimSpace(u) == "" {
		return i18n.T("没写图片的地址")
	}
	var known imgErr
	var said imgSaid
	var status imgStatus
	var fetch imgFetchErr
	switch {
	case errors.As(err, &known):
		return known.Error()
	case errors.As(err, &said):
		return said.Error()
	case errors.As(err, &status):
		if status.code == http.StatusNotFound || status.code == http.StatusGone {
			return i18n.Tf("%s 上没有这张图", imageHost(u))
		}
		return i18n.Tf("%s 没给图，回的是 %s", imageHost(u), status.text)
	case errors.As(err, &fetch):
		return i18n.Tf("没连上 %s", imageHost(u))
	case errors.Is(err, fs.ErrNotExist):
		return i18n.Tf("找不到 %s", imagePath(d.Root, d.Dir(), u))
	case errors.Is(err, fs.ErrPermission):
		return i18n.Tf("没有权限读 %s", imagePath(d.Root, d.Dir(), u))
	}
	for _, e := range []error{files.ErrOutsideRoot, files.ErrDotGit, files.ErrNotRegular} {
		if errors.Is(err, e) {
			return e.Error()
		}
	}
	return i18n.Tf("读不出图片：%v", err)
}

// imageHost 是网上的图 u 在哪个网站上。
func imageHost(u string) string {
	if p, err := url.Parse(u); err == nil && p.Host != "" {
		return p.Host
	}
	return u
}

// imagePath 是写着 u 的本地图片给人看的路径：从仓库的根写起，仓库外的文件从文件所在的目录写起。
func imagePath(root, dir, u string) string {
	p := imageFile(u)
	if root == "" {
		return p
	}
	if rel, err := filepath.Rel(root, filepath.Join(dir, filepath.FromSlash(p))); err == nil {
		return filepath.ToSlash(rel)
	}
	return p
}

// imageFile 是图片地址 u 里的路径：去掉 ?查询 和 #片段，解码 %xx。
func imageFile(u string) string {
	p, _, _ := strings.Cut(u, "#")
	p, _, _ = strings.Cut(p, "?")
	if s, err := url.PathUnescape(p); err == nil {
		p = s
	}
	return p
}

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
	key       string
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
	squeezed map[string]squeeze // 键同 imgCacheKey.key
	round    time.Time          // 这一轮要图是什么时候开始的（trim）
}

// squeeze 是在画着却放不下、刚挤掉的一张位图（trim）：马上又要它，就缩到最长边 side 再解，版面上还是 w×h。
type squeeze struct {
	side int
	w, h float32
	at   time.Time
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
		scale = rend.Scale(2) * md.a.Prefs().ZoomFactor()
	}
	k0 := imgCacheKey{key: baseKey}
	ks := imgCacheKey{key: baseKey, scale: scale}
	images := md.a.W.Proc.shared.images
	images.mu.Lock()
	now := time.Now()
	images.ask(now)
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
		if en.expires.IsZero() || now.Before(en.expires) {
			images.lru.MoveToFront(e)
			en.used = now
			images.mu.Unlock()
			return en.img, true
		}
		images.drop(e)
	}
	k0.key = strings.Clone(baseKey) // 地址是源码的一截，直接当键的话文件关了整篇源码都放不掉
	en := &imageEntry{key: k0}
	images.m[k0] = images.lru.PushFront(en)
	sq := images.squeezed[baseKey]
	delete(images.squeezed, baseKey)
	if now.Sub(sq.at) >= imageHold {
		sq = squeeze{} // 早不画了，现在多半放得下
	}
	images.mu.Unlock()

	fetch := md.a.W.Proc.FetchImage // 后台 goroutine 别读 a
	// 读好的图放进进程共用的缓存，回主线程只是让它重画一帧：缓存不跟着工作区走，所以不挂会取消的 scope
	core.Do(keepScope(md.a), func(context.Context) {
		img, scaled := loadImage(images, fetch, root, dir, u, sq, rend, scale)
		images.mu.Lock()
		en.done, en.img, en.used = true, img, time.Now()
		en.bytes = imageCost(img) + len(en.key.key) // data: 地址自己就是键，可能比图还大
		if retryLater(img, remote) {
			en.expires = en.used.Add(imageRetry)
		}
		if e, ok := images.m[k0]; ok && e.Value == en {
			if scaled && scale > 0 {
				delete(images.m, k0)
				if old, exists := images.m[ks]; exists {
					images.drop(old)
				}
				ks.key = k0.key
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
func (md MDMod) ImageSource(d *docs.Doc) func(string) (ui.ImageSource, float32, float32, error, bool) {
	return func(u string) (ui.ImageSource, float32, float32, error, bool) {
		img, ok := md.PreviewImage(d, u)
		if !ok {
			return nil, 0, 0, nil, false
		}
		return img.Src, img.W, img.H, img.Err, true
	}
}

// imageKey 是缓存里认 u 的键：本地文件是绝对路径加修改时间和大小（pathKey），
// 网上的和 data: 的是地址本身。
func (md MDMod) imageKey(root, dir, u string) (key string, remote bool, err error) {
	switch {
	case hasPrefixFold(u, "data:"):
		if len(u) > maxDataURLBytes {
			return "", false, errTooLarge
		}
		return u, false, nil
	case isRemote(u):
		if md.a.W.Shared.Settings.NoRemoteImages {
			return "", true, errRemoteOff
		}
		if hasPrefixFold(u, "http:") {
			return "", true, errInsecure
		}
		return u, true, nil
	case strings.Contains(u, "://"), hasPrefixFold(u, "file:"):
		return "", false, errBadAddress
	}
	key, err = md.a.W.Proc.shared.images.pathKey(imgPathKey{root: root, dir: dir, u: u})
	return key, false, err
}

// pathKey 是本地图片 pk 的键，imagePathTTL 里看过的不再看磁盘（错也记着）。
func (c *imageCache) pathKey(pk imgPathKey) (string, error) {
	now := time.Now()
	c.mu.Lock()
	v, ok := c.pathKeys[pk]
	c.mu.Unlock()
	if ok && now.Sub(v.checkedAt) < imagePathTTL {
		return v.key, v.err
	}
	v = imgPathVal{checkedAt: now}
	v.key, v.err = statKey(pk) // 可能慢：不锁着

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pathKeys == nil {
		c.pathKeys = map[imgPathKey]imgPathVal{}
	}
	if len(c.pathKeys) >= imagePathCacheMax {
		maps.DeleteFunc(c.pathKeys, func(_ imgPathKey, v imgPathVal) bool { return now.Sub(v.checkedAt) >= imagePathTTL })
		if len(c.pathKeys) >= imagePathCacheMax {
			clear(c.pathKeys)
		}
	}
	pk.u = strings.Clone(pk.u) // 同 PreviewImage 的键
	c.pathKeys[pk] = v
	return v.key, v.err
}

// statKey 看磁盘：绝对路径加修改时间和大小。
func statKey(pk imgPathKey) (string, error) {
	p, err := localPath(pk.root, pk.dir, pk.u)
	if err != nil {
		return "", err
	}
	fi, err := os.Stat(p)
	switch {
	case err != nil:
		return "", err
	case !fi.Mode().IsRegular():
		return "", files.ErrNotRegular
	}
	return fmt.Sprintf("%s|%d|%d", p, fi.ModTime().UnixNano(), fi.Size()), nil
}

// hasPrefixFold 是 s 以 prefix 开头（不分大小写）。
func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

func isRemote(u string) bool {
	return hasPrefixFold(u, "https://") || hasPrefixFold(u, "http://")
}

// localPath 是相对 dir 的本地图片路径（去掉 ?查询 和 #片段，解码 %xx）；
// 拒绝 file:、绝对路径、逃出仓库根（仓库外文件为文档目录）或经过 .git 的路径。
func localPath(root, dir, u string) (string, error) {
	if hasPrefixFold(u, "file:") {
		return "", errBadAddress
	}
	p := imageFile(u)
	if p == "" || dir == "" || filepath.IsAbs(p) {
		return "", errBadAddress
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
		return nil, errTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(f, imageMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > imageMaxBytes {
		return nil, errTooLarge
	}
	return data, nil
}

// loadImage 读一张图片并解码（网上的用 fetch 取，同时在取的不超过 sem 的容量）。
// 原生解析失败的 SVG 才在释放解码名额 c.dec 之后交给 WebKit 渲染器兜底，避免在 rend.Wait 上长期占着解码槽。
// sq 不是零值时缩小了解。scaled 为真表示结果依赖像素密度 scale（走了 WebKit 兜底渲染），需按 scale 入键。
func loadImage(c *imageCache, fetch func(string) ([]byte, error), root, dir, u string, sq squeeze, rend *render.Renderer, scale float32) (*MDImage, bool) {
	var data []byte
	var err error
	remote := isRemote(u)
	if remote {
		c.sem <- struct{}{}
		data, err = fetch(u)
		<-c.sem
		if err != nil {
			return &MDImage{Err: imgFetchErr{err}}, false
		}
	}
	c.dec <- struct{}{}
	switch {
	case hasPrefixFold(u, "data:"):
		data, err = decodeDataURL(u)
	case remote:
	default:
		data, err = readLocalImage(root, dir, u)
	}
	if err != nil {
		<-c.dec
		return &MDImage{Err: err}, false
	}
	img, svgErr := decodeNative(data, sq)
	<-c.dec
	if svgErr == nil {
		return img, false
	}
	return renderSVGFallback(data, rend, scale, svgErr), rend != nil && scale > 0
}

// decodeNative 先用 mygo 原生解码位图或 SVG（mygo 已原生支持 SVG <text>，不必唤醒 WebKit）；
// 仅当是 SVG 且原生解析失败时返回非 nil 的 svgErr 交给渲染器兜底。sq 不是零值时位图缩小了解。
func decodeNative(data []byte, sq squeeze) (img *MDImage, svgErr error) {
	if isSVG(data) {
		svg, err := ui.ParseSVG(data)
		if err != nil {
			return nil, err
		}
		w, h := svg.Size()
		return &MDImage{Src: svg, W: w, H: h, svg: len(data)}, nil
	}
	if err := docs.CheckPixels(data); err != nil {
		return &MDImage{Err: imgSaid(err.Error())}, nil // 图头写着几万×几万的：不解码（文件大小的上限管不住压缩得很小的）
	}
	if sq.side > 0 {
		bmp, err := ui.DecodeBitmapScaled(data, sq.side)
		if err != nil {
			return &MDImage{Err: fmt.Errorf("%w: %w", errNotImage, err)}, nil
		}
		return &MDImage{Src: bmp, W: sq.w, H: sq.h}, nil
	}
	bmp, err := ui.DecodeBitmap(data)
	if err != nil {
		return &MDImage{Err: fmt.Errorf("%w: %w", errNotImage, err)}, nil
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
		case ok && res.Retry: // 渲染器建不起来、到时候没画完、页面里没画成：不是图的错，过一会再试
			return &MDImage{Err: retryErr{errors.New(res.Err)}}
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

// isSVG 是 data 的第一个元素是 <svg>（网上的徽章地址常常没有 .svg 后缀，看不了名字）：前面可以有 XML 声明、DOCTYPE
// 和很长的注释（授权说明）。
func isSVG(data []byte) bool {
	data = data[textenc.BOMLen(data):]
	for ok := true; ok; {
		data = bytes.TrimLeft(data, " \t\r\n")
		end := ">"
		switch {
		case bytes.HasPrefix(data, []byte("<!--")):
			end = "-->"
		case bytes.HasPrefix(data, []byte("<?")):
			end = "?>"
		case bytes.HasPrefix(data, []byte("<!")):
			if i := bytes.IndexAny(data, "[>"); i >= 0 && data[i] == '[' { // DOCTYPE 里定义的实体
				_, data, _ = bytes.Cut(data, []byte("]"))
			}
		default:
			return bytes.HasPrefix(data, []byte("<svg"))
		}
		_, data, ok = bytes.Cut(data, []byte(end))
	}
	return false
}

// decodeDataURL 解 data: 地址，限制输入与解码后大小。
func decodeDataURL(u string) ([]byte, error) {
	if len(u) > maxDataURLBytes {
		return nil, errTooLarge
	}
	data, ok := render.DecodeDataURL(u)
	if !ok {
		return nil, errBadData
	}
	if len(data) > imageMaxBytes {
		return nil, errTooLarge
	}
	return data, nil
}

// ask 在每次要图时调。预览不是每一帧都要，窗口有动静了才把露着的图挨个要一遍：离这一轮开始过了 imageHold 就是新的一轮，
// 上一轮要过的还在屏幕上，更早的这时挤掉。c.mu 锁着。
func (c *imageCache) ask(now time.Time) {
	if now.Sub(c.round) >= imageHold {
		c.trim(now)
		c.round = now
	}
}

// trim 挤掉最久没用的直到在上限里，这一轮开始以后、imageHold 里用过的留着。光这些就超过 imageHardMaxBytes 的，从最大的位图挤起，记进
// squeezed：还在画的马上又会来要，那时缩小一半再解，几轮就都放得下。只挤不缩的话，一屏的图合起来超过上限就每一拍都在重读。
// 缩不了的（矢量图、渲染器画的）留着。c.mu 锁着。
func (c *imageCache) trim(now time.Time) {
	keep := now.Add(-imageHold)
	if c.round.Before(keep) {
		keep = c.round
	}
	for e := c.lru.Back(); e != nil && (c.bytes > imageCacheBytes || c.lru.Len() > imageMaxEntries); {
		prev := e.Prev()
		if en := e.Value.(*imageEntry); en.done && en.used.Before(keep) {
			c.drop(e)
		}
		e = prev
	}
	for c.bytes > imageHardMaxBytes {
		e, side := c.biggest()
		if e == nil {
			return
		}
		en := e.Value.(*imageEntry)
		c.drop(e)
		maps.DeleteFunc(c.squeezed, func(_ string, sq squeeze) bool { return now.Sub(sq.at) >= imageHold })
		c.squeezed[en.key.key] = squeeze{side: side / 2, w: en.img.W, h: en.img.H, at: now}
	}
}

// biggest 是缓存里最大的、还能再缩的位图（一样大的取最久没用的）和它的最长边，没有为 nil。
func (c *imageCache) biggest() (big *list.Element, side int) {
	most := 0
	for e := c.lru.Back(); e != nil; e = e.Prev() {
		en := e.Value.(*imageEntry)
		if !en.done || en.bytes <= most || en.key.scale != 0 {
			continue
		}
		if bmp, ok := en.img.Src.(*ui.Bitmap); ok {
			if w, h := bmp.Size(); max(w, h) > 1 {
				big, side, most = e, max(w, h), en.bytes
			}
		}
	}
	return big, side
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
	clear(images.squeezed)
	images.bytes, images.round = 0, time.Time{}
	images.mu.Unlock()
}
