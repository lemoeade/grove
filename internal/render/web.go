package render

import (
	"bytes"
	"compress/gzip"
	"context"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
)

// assets 是渲染页和它要的脚本（mermaid.js、MathJax 4 和它的 TeX 扩展、字体分片，版本和许可证见
// assets/LICENSES），从 wbrender:// 协议给 web view（不在 Go 这边拼几 MB 的字符串，页面自己按需加载）。
// 脚本压成 .gz 放着（16 MB 压到 5 MB），给的时候解开。
//
//go:embed assets
var assets embed.FS

const (
	scheme  = "wbrender"
	pageURL = scheme + "://localhost/page.html"
)

// Register 注册渲染页的协议 wbrender://。mygo 要在建窗口之前注册（main 里调一次）。
func Register() error {
	sub, err := fs.Sub(assets, "assets")
	if err != nil {
		return err
	}
	store := assetHandler(sub)
	if err := mygo.Protocol.Handle(scheme, store); err != nil {
		return err
	}
	registeredAssets.Store(store)
	return nil
}

// registeredAssets 指向当前注册给 wbrender:// 协议的资源缓存，供 webBackend 在生命周期结束时清空。
var registeredAssets atomic.Pointer[assetStore]

// assetStore 给 fsys 里的文件：有原样的给原样的，没有就找 <名字>.gz 解开了给；别的（目录、找不到）404。
// 解压后的内容只在 WebView 存活期间缓存在内存里，避免重连时反复解压；最后一个 WebView 关闭（含 IdleClose）时
// 清空缓存，避免空闲时常驻几 MB–几十 MB 的未压缩脚本。
type assetStore struct {
	fsys   fs.FS
	mu     sync.RWMutex
	cache  map[string][]byte
	active int
	epoch  uint64
}

func assetHandler(fsys fs.FS) *assetStore {
	return &assetStore{fsys: fsys}
}

func (s *assetStore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	s.mu.RLock()
	data, ok := s.cache[name]
	epoch := s.epoch
	s.mu.RUnlock()
	if !ok {
		var err error
		data, err = readAsset(s.fsys, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		s.mu.Lock()
		// 仅在仍有存活 WebView 且代际未变时写入缓存，避免空闲后晚到的请求把几 MB 解压脚本留在内存里
		if s.epoch == epoch && s.active > 0 {
			if s.cache == nil {
				s.cache = map[string][]byte{}
			}
			s.cache[name] = data
		}
		s.mu.Unlock()
	}
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}

// retain 登记一个存活中的 WebView。
func (s *assetStore) retain() {
	s.mu.Lock()
	s.active++
	s.mu.Unlock()
}

// release 登记一个 WebView 已销毁；没有存活中的 WebView 时清空解压缓存。
func (s *assetStore) release() {
	s.mu.Lock()
	if s.active > 0 {
		s.active--
	}
	if s.active == 0 {
		s.epoch++
		s.cache = nil
	}
	s.mu.Unlock()
}

// cachedStats 返回当前缓存里的文件数与总字节数（测试用）。
func (s *assetStore) cachedStats() (entries, totalBytes int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, b := range s.cache {
		entries++
		totalBytes += len(b)
	}
	return entries, totalBytes
}

// readAsset 读 fsys 里的 name，没有就读 name.gz 解开。
func readAsset(fsys fs.FS, name string) ([]byte, error) {
	if name == "" || strings.HasSuffix(name, ".gz") {
		return nil, fs.ErrNotExist
	}
	if st, err := fs.Stat(fsys, name); err == nil {
		if st.IsDir() {
			return nil, fs.ErrNotExist
		}
		return fs.ReadFile(fsys, name)
	}
	f, err := fsys.Open(name + ".gz")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	data, err := io.ReadAll(zr)
	if err != nil {
		return nil, err
	}
	if err := zr.Close(); err != nil {
		return nil, err
	}
	return data, nil
}

// webBackend 是看不见的 web view：建了不放 ui.WebView 元素，它就只在后台跑页面。
type webBackend struct {
	v     *mygo.WebView
	store *assetStore
	once  sync.Once
}

// webViewOptions 是渲染页的 WebView 选项：按不可信页面隔离（不能调 Go 绑定、收不到广播、默认拒绝权限与弹窗）。
func webViewOptions() mygo.WebViewOptions {
	return mygo.WebViewOptions{
		Transparent: true,
		Page:        mygo.PageOptions{Untrusted: true},
	}
}

// allowNavigate 只放行首次加载本地渲染页，加载完成后一律拦截页面内导航。
func allowNavigate(rawURL string, loaded bool) bool {
	return !loaded && rawURL == pageURL
}

// hardenPage 显式加固渲染页：禁止后续导航、弹窗、下载与任何设备权限。
func hardenPage(p *mygo.Page, loaded *atomic.Bool) {
	p.OnWillNavigate(func(e *mygo.NavigateEvent) {
		if !allowNavigate(e.URL, loaded.Load()) {
			e.PreventDefault()
		}
	})
	p.SetWindowOpenHandler(func(mygo.WindowOpenRequest) *mygo.WindowOptions {
		return nil
	})
	p.OnWillDownload(func(e *mygo.DownloadEvent) {
		e.PreventDefault()
	})
	p.SetPermissionHandler(func(mygo.PermissionRequest) bool {
		return false
	})
}

// WebView 是在 win（要是 Content 窗口）里建 web view 的后端，给 New 用。建好、渲染页加载完才返回（在后台 goroutine 里等）。
func WebView(win *mygo.Window) func() (Backend, error) {
	return func() (Backend, error) {
		if win == nil || win.IsDestroyed() {
			return nil, errors.New("no window")
		}
		v, err := win.NewWebView(webViewOptions())
		if err != nil {
			return nil, err
		}
		store := registeredAssets.Load()
		if store != nil {
			store.retain()
		}
		p := v.Page()
		var initialLoaded atomic.Bool
		hardenPage(p, &initialLoaded)
		loaded := make(chan error, 1)
		var once sync.Once
		done := func(err error) { once.Do(func() { loaded <- err }) }
		off1 := p.OnDidFinishLoad(func() {
			initialLoaded.Store(true)
			done(nil)
		})
		off2 := p.OnDidFailLoad(func(e *mygo.LoadError) { done(e) })
		defer off1()
		defer off2()
		if err := p.LoadURL(pageURL); err != nil {
			v.Destroy()
			if store != nil {
				store.release()
			}
			return nil, err
		}
		select {
		case err = <-loaded:
		case <-time.After(10 * time.Second):
			err = errors.New("render page did not load")
		}
		if err != nil {
			v.Destroy()
			if store != nil {
				store.release()
			}
			return nil, err
		}
		return &webBackend{v: v, store: store}, nil
	}
}

// validRequest 校验传给页面的浮点参数，拦截 NaN / Inf / 负数，避免拼出非法 JS 或溢出。
func validRequest(q Request) error {
	if !finiteNonNeg(float64(q.Scale)) {
		return &SourceError{Msg: fmt.Sprintf("invalid render scale: %v", q.Scale)}
	}
	if !finiteNonNeg(float64(q.Size)) {
		return &SourceError{Msg: fmt.Sprintf("invalid render size: %v", q.Size)}
	}
	return nil
}

func finiteNonNeg(f float64) bool {
	return !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0
}

func finitePos32(f float64) (float32, bool) {
	if math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 {
		return 0, false
	}
	f32 := float32(f)
	if math.IsNaN(float64(f32)) || math.IsInf(float64(f32), 0) || f32 <= 0 {
		return 0, false
	}
	return f32, true
}

// parseRenderOutput 校验并解出 wbRender 返回的结果（宽高必须是有限正数，depth 有限非负）。
func parseRenderOutput(v any) (Output, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return Output{}, errors.New("bad result from the render page")
	}
	wf, _ := m["w"].(float64)
	hf, _ := m["h"].(float64)
	w, okW := finitePos32(wf)
	h, okH := finitePos32(hf)
	if !okW || !okH {
		return Output{}, fmt.Errorf("invalid picture dimensions from the render page: %v x %v", wf, hf)
	}
	var depth float32
	if df, hasDepth := m["depth"].(float64); hasDepth {
		if !finiteNonNeg(df) || math.IsInf(float64(float32(df)), 0) {
			return Output{}, fmt.Errorf("invalid picture depth from the render page: %v", df)
		}
		depth = float32(df)
	}
	out := Output{W: w, H: h, Depth: depth}
	if s, _ := m["svg"].(string); s != "" {
		out.SVG = s
		return out, nil
	}
	s, _ := m["png"].(string)
	var err error
	if out.PNG, err = base64.StdEncoding.DecodeString(s); err != nil || len(out.PNG) == 0 {
		return Output{}, fmt.Errorf("bad picture from the render page: %v", err)
	}
	return out, nil
}

// Render 在页面里跑 wbRender（page.js）：公式是 SVG 文本，别的解出 PNG。脚本抛的错是源码的错（SourceError）。
func (b *webBackend) Render(ctx context.Context, q Request, maxPixels int) (Output, error) {
	if err := validRequest(q); err != nil {
		return Output{}, err
	}
	code := fmt.Sprintf("wbRender(%s, %s, %t, %g, %g, %s, %d, %s)", js(q.Kind), js(q.Src), q.Dark, q.Scale, q.Size, js(q.Color),
		maxPixels, js(q.Palette))
	v, err := b.v.Page().EvalContext(ctx, code)
	if err != nil {
		var ee *mygo.EvalError
		if errors.As(err, &ee) {
			return Output{}, evalError(ee.Message)
		}
		return Output{}, err
	}
	return parseRenderOutput(v)
}

// evalError 把页面脚本抛的错分开（前缀见 page.js）：grove:page: 是页面坏了（普通错误，后端关掉重建），
// grove:retry: 是这一张没画成、过一会儿再试，别的是源码的错。
func evalError(msg string) error {
	msg = strings.TrimPrefix(msg, "Error: ") // WebKit 给的带 Error: 前缀
	if m, ok := strings.CutPrefix(msg, "grove:page:"); ok {
		return errors.New(m)
	}
	if m, ok := strings.CutPrefix(msg, "grove:retry:"); ok {
		return &SourceError{Msg: m, Retry: true}
	}
	return &SourceError{Msg: msg}
}

func (b *webBackend) Close() {
	b.once.Do(func() {
		if b.v != nil && !b.v.IsDestroyed() {
			b.v.Destroy()
		}
		if b.store != nil {
			b.store.release()
		}
	})
}

// js 是 s 的 JavaScript 字符串字面量。
func js(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
