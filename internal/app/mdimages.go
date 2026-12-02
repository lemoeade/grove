package app

import (
	"bytes"
	"container/list"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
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
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/render"
)

// 这个文件是 Markdown 预览里的图片：本地文件、data: 地址、网上的（https，徽章、截图）。读好的放进一个进程级的缓存
// （几个窗口、几个预览共用，按像素字节数挤），读的时候在后台 goroutine 里，读好了叫界面重画。
// 带文字的 SVG（shields.io 那种徽章）mygo 画不了字，交给窗口的渲染器（internal/render，WebKit）画成位图。

// 图片的几个上限。
const (
	imageMaxBytes   = 8 << 20  // 一张图片文件最大多少字节（再大的不读）
	imageCacheBytes = 48 << 20 // 缓存里的图片一共占多少字节（位图按像素算）
	imageTimeout    = 15 * time.Second
	imageRetry      = time.Minute     // 网上的读不到：过这么久再试
	imageFetchers   = 6               // 同时取几张网上的
	imageDecoders   = 4               // 同时读、解几张（本地文件和取回来的）：一页几百张图也不会一起占着内存
	imageHold       = 2 * time.Second // 这么久里画过（或刚读好）的不挤：屏幕上的图一张就超过上限时，挤掉了下一帧又得重读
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

var (
	errRemoteOff = errors.New("remote images are off")
	errInsecure  = errors.New("http images are not loaded")
)

// RemoteImagesOff 是图片读不出来是因为设置里关了网上的图片（预览里换一句提示）。
func RemoteImagesOff(err error) bool { return errors.Is(err, errRemoteOff) }

type imageEntry struct {
	key     string
	done    bool
	img     *MDImage
	bytes   int
	expires time.Time // 网上的读不到：到点当没有
	used    time.Time // 最后一次拿去画（或读好）的时候
}

type imageCache struct {
	mu    sync.Mutex
	lru   *list.List // *imageEntry，前面是最近用的
	m     map[string]*list.Element
	bytes int
	sem   chan struct{} // 取网上的图片的名额（imageFetchers）
	dec   chan struct{} // 读、解图片的名额（imageDecoders）
}

// PreviewImage 是 d 的预览里地址 u 的图片：读好了给（ok 为 true，读不出来时 Err 不为空）；没读过就在后台读，
// 读好了叫界面重画。在主线程上调。
func (md MDMod) PreviewImage(d *docs.Doc, u string) (*MDImage, bool) {
	key, remote, err := md.imageKey(d.Dir(), u)
	if err != nil {
		return &MDImage{Err: err}, true
	}
	var rend *render.Renderer
	var scale float32
	if rend = md.Renderer(); rend != nil {
		scale = rend.Scale(2) * md.prefs().ZoomFactor()
		key += fmt.Sprintf("|%g", scale) // 带字的 SVG 按这个密度画
	}
	images := md.a.W.Proc.shared.images
	images.mu.Lock()
	if e, ok := images.m[key]; ok {
		en := e.Value.(*imageEntry)
		if !en.done {
			images.mu.Unlock()
			return nil, false
		}
		if now := time.Now(); en.expires.IsZero() || now.Before(en.expires) {
			images.lru.MoveToFront(e)
			en.used = now
			if images.bytes > imageCacheBytes {
				images.trim(now) // 先前屏幕上的图撑过了上限：没在画的现在挤掉
			}
			images.mu.Unlock()
			return en.img, true
		}
		images.drop(e)
	}
	en := &imageEntry{key: key}
	images.m[key] = images.lru.PushFront(en)
	images.mu.Unlock()

	fetch := md.a.W.Proc.FetchImage // 后台 goroutine 别读 a
	dir := d.Dir()
	// 读好的图放进进程共用的缓存，回主线程只是让它重画一帧：缓存不跟着工作区走，所以不挂会取消的 scope
	core.Do(keepScope(md.a), func(context.Context) {
		img := loadImage(images, fetch, dir, u, rend, scale)
		images.mu.Lock()
		en.done, en.img, en.used = true, img, time.Now()
		en.bytes = imageCost(img)
		if img.Err != nil && remote {
			en.expires = time.Now().Add(imageRetry)
		}
		if e, ok := images.m[key]; ok && e.Value == en {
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

// imageKey 是缓存里认 u 的键：本地文件是绝对路径加修改时间和大小（改了图片重读），网上的是地址本身。
func (md MDMod) imageKey(dir, u string) (key string, remote bool, err error) {
	switch {
	case strings.HasPrefix(u, "data:"):
		return u, false, nil
	case isRemote(u):
		if md.a.W.Shared.Settings.NoRemoteImages {
			return "", true, errRemoteOff
		}
		if strings.HasPrefix(strings.ToLower(u), "http:") {
			return "", true, errInsecure
		}
		return u, true, nil
	case strings.Contains(u, "://"):
		return "", false, fmt.Errorf("unsupported image address %s", u)
	}
	p := localPath(dir, u)
	fi, err := os.Stat(p)
	if err != nil {
		return "", false, err
	}
	return fmt.Sprintf("%s|%d|%d", p, fi.ModTime().UnixNano(), fi.Size()), false, nil
}

func isRemote(u string) bool {
	l := strings.ToLower(u)
	return strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "http://")
}

// localPath 是相对 dir 的图片地址的磁盘路径（去掉 file:、?查询 和 #片段，解码 %xx）。
func localPath(dir, u string) string {
	p := strings.TrimPrefix(u, "file://")
	p = strings.TrimPrefix(p, "file:")
	p, _, _ = strings.Cut(p, "#")
	p, _, _ = strings.Cut(p, "?")
	if s, err := url.PathUnescape(p); err == nil {
		p = s
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(dir, filepath.FromSlash(p))
	}
	return p
}

// loadImage 读一张图片并解码（网上的用 fetch 取，同时在取的不超过 sem 的容量）。rend 不为空时带字的 SVG 交给它画成 scale 倍的位图。
func loadImage(c *imageCache, fetch func(string) ([]byte, error), dir, u string, rend *render.Renderer, scale float32) *MDImage {
	var data []byte
	var err error
	if isRemote(u) {
		c.sem <- struct{}{}
		data, err = fetch(u)
		<-c.sem
	}
	c.dec <- struct{}{}
	defer func() { <-c.dec }()
	switch {
	case strings.HasPrefix(u, "data:"):
		data, err = decodeDataURL(u)
	case isRemote(u):
	default:
		p := localPath(dir, u)
		var fi os.FileInfo
		if fi, err = os.Stat(p); err == nil && fi.Size() > imageMaxBytes {
			err = fmt.Errorf("image too large: %d bytes", fi.Size())
		} else if err == nil {
			data, err = os.ReadFile(p)
		}
	}
	if err != nil {
		return &MDImage{Err: err}
	}
	return decodeImage(data, rend, scale)
}

// decodeImage 把图片文件解成能画的：位图（PNG、JPEG、GIF、WebP、BMP）或 SVG。
func decodeImage(data []byte, rend *render.Renderer, scale float32) *MDImage {
	if isSVG(data) {
		if rend != nil && bytes.Contains(data, []byte("<text")) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*imageTimeout)
			res, ok := rend.Wait(ctx, render.Request{Kind: render.SVG, Src: string(data), Scale: scale})
			cancel()
			switch {
			case ok && res.Bitmap != nil:
				return &MDImage{Src: res.Bitmap, W: res.W, H: res.H}
			case ok && res.Err != "":
				return &MDImage{Err: errors.New(res.Err)}
			}
			// 渲染器忙不过来、关了：退回不画字的
		}
		svg, err := ui.ParseSVG(data)
		if err != nil {
			return &MDImage{Err: err}
		}
		w, h := svg.Size()
		return &MDImage{Src: svg, W: w, H: h, svg: len(data)}
	}
	if err := docs.CheckPixels(data); err != nil {
		return &MDImage{Err: err} // 图头写着几万×几万的：不解码（文件大小的上限管不住压缩得很小的）
	}
	bmp, err := ui.DecodeBitmap(data)
	if err != nil {
		return &MDImage{Err: err}
	}
	w, h := bmp.Size()
	return &MDImage{Src: bmp, W: float32(w), H: float32(h)}
}

// isSVG 看开头像不像 SVG（网上的徽章地址常常没有 .svg 后缀）。
func isSVG(data []byte) bool {
	head := data[:min(len(data), 1024)]
	head = bytes.TrimLeft(bytes.TrimPrefix(head, []byte("\xef\xbb\xbf")), " \t\r\n")
	return bytes.HasPrefix(head, []byte("<svg")) || (bytes.HasPrefix(head, []byte("<?xml")) || bytes.HasPrefix(head, []byte("<!")) || bytes.HasPrefix(head, []byte("<!--"))) && bytes.Contains(head, []byte("<svg"))
}

// decodeDataURL 解 data:[类型][;base64],数据。
func decodeDataURL(u string) ([]byte, error) {
	meta, payload, ok := strings.Cut(strings.TrimPrefix(u, "data:"), ",")
	if !ok {
		return nil, errors.New("bad data URL")
	}
	if strings.HasSuffix(meta, ";base64") {
		return base64.StdEncoding.DecodeString(strings.TrimRight(payload, "\n"))
	}
	s, err := url.PathUnescape(payload)
	return []byte(s), err
}

var imageClient = &http.Client{Timeout: imageTimeout}

// fetchImage 取网上的一张图片：只 GET，不带 Cookie，最多 imageMaxBytes。
func fetchImage(u string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Grove")
	req.Header.Set("Accept", "image/*")
	resp, err := imageClient.Do(req)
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

// trim 挤掉最久没用的直到在上限里。还在读的、imageHold 里画过或刚读好的不挤（屏幕上的图就是超了上限也留着，
// 不然一张 4032×3024 的照片读好就被挤掉，每帧重读、永远画不出来）。images.mu 锁着。
func (c *imageCache) trim(now time.Time) {
	for e := c.lru.Back(); e != nil && c.bytes > imageCacheBytes; {
		prev := e.Prev()
		if en := e.Value.(*imageEntry); en.done && now.Sub(en.used) >= imageHold {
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

// ForgetImages 清空图片缓存（测试用）。
func (p *Process) ForgetImages() {
	images := p.shared.images
	images.mu.Lock()
	images.lru.Init()
	clear(images.m)
	images.bytes = 0
	images.mu.Unlock()
}
