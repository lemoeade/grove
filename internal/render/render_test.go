package render

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/testutil"
)

// fake 是假的后端：Src 以 bad 开头是源码错（Mermaid 那样的多行），boom 开头是后端坏了，late 开头是到时候没画完，taint 开头是这一张在页面里没画成（Retry），slow 开头等 release，
// vec 开头给一张矢量（只有路径的 SVG）；别的画一张 len(Src)×10 乘 20 DIP 的 PNG（按 Scale 放大，最多 maxPixels 个像素）。记下渲染的顺序。
type fake struct {
	mu      sync.Mutex
	order   []string
	closed  int
	release chan struct{}
	onClose func() // Close 里调：模拟 WebView.Destroy 要等主线程，而主线程每帧要 r.mu
}

func (f *fake) Render(ctx context.Context, q Request, maxPixels int) (Output, error) {
	f.mu.Lock()
	f.order = append(f.order, q.Src)
	f.mu.Unlock()
	switch {
	case strings.HasPrefix(q.Src, "bad"):
		return Output{}, &SourceError{Msg: "Parse error on line 1:\n" + q.Src + "\n---^\nExpecting 'STR', got 'EOF'"}
	case strings.HasPrefix(q.Src, "boom"):
		return Output{}, errors.New("page gone")
	case strings.HasPrefix(q.Src, "late"):
		return Output{}, fmt.Errorf("eval: %w", context.DeadlineExceeded)
	case strings.HasPrefix(q.Src, "taint"):
		return Output{}, &SourceError{Msg: "The operation is insecure.", Retry: true}
	case strings.HasPrefix(q.Src, "slow"):
		<-f.release
	}
	w, h := float32(len(q.Src)*10), float32(20)
	if strings.HasPrefix(q.Src, "vec") {
		svg := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%g" height="%g" viewBox="0 0 %g %g">`+
			`<path d="M0 0H%g V%g Z" fill="currentColor"/></svg>`, w, h, w, h, w, h)
		return Output{SVG: svg, W: w, H: h, Depth: 4}, nil
	}
	scale := min(float64(q.Scale), math.Sqrt(float64(maxPixels)/float64(w*h)))
	return Output{PNG: pngOf(int(float64(w)*scale), int(float64(h)*scale)), W: w, H: h, Depth: 4}, nil
}

func (f *fake) Close() {
	f.mu.Lock()
	f.closed++
	fn := f.onClose
	f.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (f *fake) rendered() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.order...)
}

var pngs sync.Map // [2]int → []byte：大的编码慢，-race 下更慢；不压缩，解码时才不用一个字节一个字节还原

func pngOf(w, h int) []byte {
	if b, ok := pngs.Load([2]int{w, h}); ok {
		return b.([]byte)
	}
	img := image.NewRGBA(image.Rect(0, 0, max(w, 1), max(h, 1)))
	img.Set(0, 0, color.RGBA{255, 0, 255, 255})
	var b bytes.Buffer
	(&png.Encoder{CompressionLevel: png.NoCompression}).Encode(&b, img)
	pngs.Store([2]int{w, h}, b.Bytes())
	return b.Bytes()
}

// eventually 等 cond 成立（后台 goroutine 在渲染），最多 5 秒（-race 下放宽）。
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(testutil.Budget(5 * time.Second)); !cond(); {
		if time.Now().After(end) {
			t.Fatalf("等不到：%s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// newFake 是用 fake 当后端的渲染器，opens 数建了几次，wakes 数叫了几次重画。
func newFake(t *testing.T) (*Renderer, *fake, func() (opens, wakes int)) {
	f := &fake{release: make(chan struct{})}
	var mu sync.Mutex
	opens, wakes := 0, 0
	r := New(func() (Backend, error) {
		mu.Lock()
		opens++
		mu.Unlock()
		return f, nil
	}, func() {
		mu.Lock()
		wakes++
		mu.Unlock()
	})
	t.Cleanup(r.Close)
	return r, f, func() (int, int) {
		mu.Lock()
		defer mu.Unlock()
		return opens, wakes
	}
}

// 渲染器：没有的先排队、后台画好叫重画；同一张再要直接给；换主题 / 缩放先给旧的顶着（大小一样）；
// 源码错记着、后端照用；后端坏了关掉，那个错 30 秒后再试、再建后端；行内公式好了 Gen 加一；Idle 之后销毁后端；
// 后来的先画；Close 之后什么都不给、不再叫重画。
func TestRenderCache(t *testing.T) {
	r, f, counts := newFake(t)
	q := Request{Kind: Mermaid, Src: "graph TD; A-->B", Scale: 2}
	if _, ok := r.Get(q); ok || !r.Pending(q) {
		t.Fatal("第一次要该排队")
	}
	var res Result
	eventually(t, "图画好", func() bool { res, _ = r.Get(q); return res.Bitmap != nil })
	if w, h := res.Bitmap.Size(); res.W != 150 || res.H != 20 || w != 300 || h != 40 || res.Err != "" {
		t.Fatalf("结果 %+v，位图 %d×%d", res, w, h)
	}
	if opens, wakes := counts(); opens != 1 || wakes == 0 || !r.Alive() {
		t.Fatalf("建了 %d 次后端，叫了 %d 次重画", opens, wakes)
	}
	r.Get(q)
	if n := len(f.rendered()); n != 1 {
		t.Fatalf("同一张又画了：%d", n)
	}

	// 换深色：先给浅色的顶着，再换成深色的
	dq := q
	dq.Dark = true
	if got, ok := r.Get(dq); !ok || got.Bitmap != res.Bitmap {
		t.Fatal("换主题时没给旧的顶着")
	}
	eventually(t, "深色画好", func() bool { got, _ := r.Get(dq); return got.Bitmap != res.Bitmap })
	// Mermaid 不看字号：字号不同也是同一张
	sq := q
	sq.Size = 20
	if got, ok := r.Get(sq); !ok || got.Bitmap != res.Bitmap || r.Pending(sq) {
		t.Fatal("Mermaid 换字号不该重画")
	}

	// 源码错：头一行接上最后一行（中间的源码和箭头不要），记着，后端照用
	bad := Request{Kind: Mermaid, Src: "bad graph", Scale: 2}
	r.Get(bad)
	eventually(t, "源码错", func() bool { got, _ := r.Get(bad); return got.Err != "" })
	if got, _ := r.Get(bad); got.Err != "Parse error on line 1: Expecting 'STR', got 'EOF'" || got.Bitmap != nil || !r.Alive() {
		t.Fatalf("源码错：%+v，后端 %v", got, r.Alive())
	}
	n := len(f.rendered())
	r.Get(bad)
	if len(f.rendered()) != n || r.Pending(bad) {
		t.Error("源码错又画了一次")
	}

	// 后端坏了：关掉；那个错过一阵再试（这里把时候往前拨），再建后端
	boom := Request{Kind: Math, Src: "boom", Scale: 2, Size: 14, Color: "#000000"}
	r.Get(boom)
	eventually(t, "后端坏了", func() bool { got, _ := r.Get(boom); return got.Err == "page gone" })
	eventually(t, "坏了的后端关掉", func() bool { return !r.Alive() })
	if f.mu.Lock(); f.closed != 1 {
		t.Fatalf("关了 %d 次", f.closed)
	}
	f.mu.Unlock()
	if r.Pending(boom) {
		t.Error("不到时候不该再试")
	}
	r.mu.Lock()
	r.cache[keyOf(boom)].Value.(*entry).expires = time.Now().Add(-time.Second)
	r.mu.Unlock()
	if _, ok := r.Get(boom); ok {
		t.Error("过了时候的错还给")
	}
	eventually(t, "再建后端再试", func() bool { o, _ := counts(); return o == 2 })

	// 行内公式：没有可顶的，好了 Gen 加一
	gen := r.Gen()
	in := Request{Kind: Inline, Src: "x^2", Scale: 2, Size: 14, Color: "#000000"}
	if _, ok := r.Get(in); ok {
		t.Fatal("行内第一次要不该有")
	}
	eventually(t, "行内好了 Gen 加一", func() bool { return r.Gen() > gen })
	if got, ok := r.Get(in); !ok || got.Depth != 4 {
		t.Fatalf("行内：%+v", got)
	}
	// 换颜色先拿旧的顶着，好了照样重排：段落里画着的还是旧的那张
	gen = r.Gen()
	cq := in
	cq.Color = "#ffffff"
	if _, ok := r.Get(cq); !ok {
		t.Error("换颜色没有旧的顶着")
	}
	eventually(t, "换颜色画好、Gen 加一", func() bool { return !r.Pending(cq) && r.Gen() > gen })

	// 后来的先画：slow 堵着时排 a、b、c，放开后 c、b、a
	slow := Request{Kind: Mermaid, Src: "slow", Scale: 1}
	r.Get(slow)
	eventually(t, "slow 在画", func() bool { s := f.rendered(); return s[len(s)-1] == "slow" })
	for _, s := range []string{"a", "b", "c"} {
		r.Get(Request{Kind: Mermaid, Src: s, Scale: 1})
	}
	f.release <- struct{}{}
	eventually(t, "三张画完", func() bool { return !r.Pending(Request{Kind: Mermaid, Src: "a", Scale: 1}) })
	if s := f.rendered(); strings.Join(s[len(s)-4:], " ") != "slow c b a" {
		t.Errorf("顺序：%q", s)
	}

	// 没活 Idle 之后销毁后端，缓存留着
	_, entries, _ := statsOf(r)
	r.mu.Lock()
	r.Idle = 20 * time.Millisecond
	r.mu.Unlock()
	r.Get(Request{Kind: Mermaid, Src: "last", Scale: 1})
	eventually(t, "闲了销毁后端", func() bool { return !r.Alive() && !r.Pending(q) })
	if _, e, _ := statsOf(r); e != entries+1 {
		t.Errorf("销毁后端不该清缓存：%d → %d", entries, e)
	}
	if got, ok := r.Get(q); !ok || got.Bitmap != res.Bitmap {
		t.Error("销毁后端后缓存里的没了")
	}

	// Close 时正在画的：画完不放进缓存、不叫重画
	r.Get(Request{Kind: Mermaid, Src: "slow2", Scale: 1})
	eventually(t, "slow2 在画", func() bool { s := f.rendered(); return s[len(s)-1] == "slow2" && r.Alive() })
	r.Close()
	_, wakes := counts()
	f.release <- struct{}{}
	eventually(t, "后台停了", func() bool { r.mu.Lock(); defer r.mu.Unlock(); return !r.running })
	if _, w := counts(); w != wakes {
		t.Error("关了还叫重画")
	}
	if _, ok := r.Get(q); ok || r.Alive() {
		t.Error("关了还给")
	}
	if _, e, b := statsOf(r); e != 0 || b != 0 {
		t.Errorf("关了缓存还有 %d 张 %d 字节", e, b)
	}
}

func statsOf(r *Renderer) (renders, entries, bytes int) {
	renders, _, entries, bytes = r.Stats()
	return
}

// 缓存上限：超了条数、字节数挤最久没用的；正在显示的（inUse 之内取过的）不挤，闲下来再挤。
func TestRenderEvict(t *testing.T) {
	r, _, _ := newFake(t)
	old := time.Now().Add(-time.Minute)
	big := decode(t, pngOf(1024, 1024)) // 解一次，几张共用（解码慢，放的时候不能超过 inUse）
	put := func(i int, large bool) key {
		k := keyOf(Request{Kind: Mermaid, Src: strings.Repeat("x", i+1), Scale: 1})
		res := Result{W: 1, H: 1}
		if large {
			res.Bitmap = big
		}
		r.mu.Lock()
		r.store(k, res, false)
		r.mu.Unlock()
		return k
	}
	age := func() {
		r.mu.Lock()
		for e := r.lru.Front(); e != nil; e = e.Next() {
			e.Value.(*entry).used = old
		}
		r.mu.Unlock()
	}

	// 条数：都是刚放的（正在显示）不挤，超了上限也留着
	for i := range maxEntries + 10 {
		put(i, false)
	}
	if _, e, _ := statsOf(r); e != maxEntries+10 {
		t.Fatalf("正在显示的被挤了：%d", e)
	}
	// 都放了一阵了：再放一张时挤到上限，挤掉的是最早的
	age()
	last := put(maxEntries+10, false)
	if _, e, _ := statsOf(r); e != maxEntries {
		t.Fatalf("挤完 %d 张", e)
	}
	r.mu.Lock()
	_, first := r.cache[keyOf(Request{Kind: Mermaid, Src: "x", Scale: 1})]
	_, kept := r.cache[last]
	r.mu.Unlock()
	if first || !kept {
		t.Errorf("挤错了：最早的还在 %v，刚放的在 %v", first, kept)
	}

	// 字节数：1024×1024 一张 4 MB，放 10 张都在显示时超 32 MB 留着；闲下来挤到 32 MB 以内
	r.mu.Lock()
	r.lru.Init()
	clear(r.cache)
	clear(r.near)
	r.bytes = 0
	r.mu.Unlock()
	for i := range 10 {
		put(i, true)
	}
	if _, _, b := statsOf(r); b <= maxBytes {
		t.Fatalf("10 张才 %d 字节", b)
	}
	age()
	r.idle()
	if _, e, b := statsOf(r); b > maxBytes || e != 7 {
		t.Errorf("闲下来挤完 %d 张 %d 字节", e, b)
	}
}

func decode(t *testing.T, b []byte) *ui.Bitmap {
	t.Helper()
	bmp, err := ui.DecodeBitmap(b)
	if err != nil {
		t.Fatal(err)
	}
	return bmp
}

// 后端建不起来：那一张记下错；5 秒之内别的不再试（不排队），过了再试。
func TestRenderOpenFail(t *testing.T) {
	tries := 0
	var mu sync.Mutex
	r := New(func() (Backend, error) {
		mu.Lock()
		tries++
		mu.Unlock()
		return nil, errors.New("no window")
	}, func() {})
	defer r.Close()
	q := Request{Kind: Mermaid, Src: "graph TD; A", Scale: 1}
	r.Get(q)
	eventually(t, "记下错", func() bool { got, _ := r.Get(q); return got.Err == "no window" })
	other := Request{Kind: Mermaid, Src: "graph LR; B", Scale: 1}
	if _, ok := r.Get(other); ok || r.Pending(other) {
		t.Error("刚建不起来又排队")
	}
	r.mu.Lock()
	r.lastFail = time.Now().Add(-openRetry)
	r.mu.Unlock()
	r.Get(other)
	eventually(t, "过了再试", func() bool { mu.Lock(); defer mu.Unlock(); return tries == 2 })
}

// Wait 在后台 goroutine 里等到这一张画好：画好了直接给缓存里的，源码错也返回（带 Err），到点、关了返回 false。
func TestWait(t *testing.T) {
	r, f, _ := newFake(t)
	q := Request{Kind: SVG, Src: "<svg/>", Scale: 2}
	res, ok := r.Wait(context.Background(), q)
	if !ok || res.Bitmap == nil || res.W != 60 || res.H != 20 {
		t.Fatalf("Wait = %+v %v", res, ok)
	}
	if res2, ok := r.Wait(context.Background(), q); !ok || res2.Bitmap != res.Bitmap || len(f.rendered()) != 1 {
		t.Fatalf("第二次又画了：%v", f.rendered())
	}
	if res, ok := r.Wait(context.Background(), Request{Kind: SVG, Src: "bad svg", Scale: 2}); !ok || res.Err == "" {
		t.Fatalf("源码错：%+v %v", res, ok)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, ok := r.Wait(ctx, Request{Kind: SVG, Src: "slow", Scale: 2}); ok {
		t.Fatal("没到点就给了")
	}
	done := make(chan bool)
	go func() {
		_, ok := r.Wait(context.Background(), Request{Kind: SVG, Src: "slow2", Scale: 2})
		done <- ok
	}()
	eventually(t, "排上 slow2", func() bool { return r.Pending(Request{Kind: SVG, Src: "slow2", Scale: 2}) })
	r.Close()
	close(f.release)
	select {
	case ok := <-done:
		if ok {
			t.Fatal("关了还给")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("关了 Wait 还在等")
	}
}

// 队列满了被挤掉的那张，等它的 Wait 醒来再排一次，画好了要拿得到。以前第二次等到了不再看缓存，直接说没有：
// 一屏公式（一百多个）加一张要 WebKit 画的 SVG，图画好了也显示成读不了，一分钟后重试才出来。
func TestWaitAfterQueueOverflow(t *testing.T) {
	r, f, _ := newFake(t)
	r.Get(Request{Kind: Math, Src: "slow", Scale: 1}) // 后端先卡在这一张上，后面的都排着
	eventually(t, "开始画 slow", func() bool { return len(f.rendered()) == 1 })
	q := Request{Kind: SVG, Src: "<svg/>", Scale: 2}
	type got struct {
		res Result
		ok  bool
	}
	done := make(chan got, 1)
	go func() {
		res, ok := r.Wait(context.Background(), q)
		done <- got{res, ok}
	}()
	eventually(t, "排上 SVG", func() bool { return r.Pending(q) })
	for i := range maxQueue { // 第 maxQueue 张把最早排的 SVG 挤出队列
		r.Get(Request{Kind: Inline, Src: fmt.Sprint("x", i), Scale: 1, Size: 14})
	}
	eventually(t, "Wait 醒来再排一次", func() bool { return r.Pending(q) })
	close(f.release)
	select {
	case g := <-done:
		if !g.ok || g.res.Bitmap == nil || g.res.W != 60 {
			t.Fatalf("被挤掉过一次的那张画好了，Wait 给的是 %+v %v", g.res, g.ok)
		}
	case <-time.After(testutil.Budget(5 * time.Second)):
		t.Fatal("Wait 一直没回来")
	}
	if n := len(slices.DeleteFunc(f.rendered(), func(s string) bool { return s != q.Src })); n != 1 {
		t.Fatalf("SVG 画了 %d 次", n)
	}
}

// 矢量的公式：解析成 ui.SVG，没有位图；换主题、缩放、字色都还是这一张，不再画。换了 Mermaid 的配色要重画，先拿旧的顶着。
func TestRenderVector(t *testing.T) {
	r, f, _ := newFake(t)
	q := Request{Kind: Math, Src: "vec x^2", Scale: 2, Size: 14, Color: "#000000"}
	var res Result
	eventually(t, "矢量好了", func() bool { res, _ = r.Get(q); return res.Vector != nil })
	if res.Bitmap != nil || res.Image() != res.Vector || res.W != 70 || res.H != 20 || res.Depth != 4 {
		t.Fatalf("矢量结果 %+v", res)
	}
	for _, c := range []func(*Request){
		func(q *Request) { q.Dark = true; q.Color = "#ffffff" },
		func(q *Request) { q.Scale = 1 },
	} {
		q2 := q
		c(&q2)
		if got, ok := r.Get(q2); !ok || got.Vector != res.Vector || r.Pending(q2) {
			t.Fatalf("矢量换主题 / 缩放又排了队：%+v", q2)
		}
	}
	if n := len(f.rendered()); n != 1 {
		t.Fatalf("矢量画了 %d 次", n)
	}
	q3 := q
	q3.Macros = `\def\x{y}` // 另一篇文章里的同一条公式，宏不一样：不是同一张，也不拿那张顶着
	if got, ok := r.Get(q3); ok || !r.Pending(q3) {
		t.Fatalf("宏不一样的拿了旧的：%+v", got)
	}
	r.mu.Lock()
	if r.bytes <= 0 {
		t.Error("矢量没算进缓存的字节数")
	}
	r.mu.Unlock()

	m := Request{Kind: Mermaid, Src: "graph TD; A-->B", Scale: 2, Palette: Palette{Bg: "#ffffff", Fg: "#000000"}.JSON()}
	var old Result
	eventually(t, "图好了", func() bool { old, _ = r.Get(m); return old.Bitmap != nil })
	m.Palette = Palette{Bg: "#1e1e1e", Fg: "#eeeeee"}.JSON()
	if got, ok := r.Get(m); !ok || got.Bitmap != old.Bitmap || !r.Pending(m) {
		t.Fatal("换配色该先拿旧的顶着、再画")
	}
	eventually(t, "新配色画好", func() bool { got, _ := r.Get(m); return got.Bitmap != nil && got.Bitmap != old.Bitmap })
}

// Palette.JSON 是渲染页认的键（bg、fg……），零值的也写上。
func TestPaletteJSON(t *testing.T) {
	got := Palette{Bg: "#ffffff", Fg: "#111111", Line: "#666666", Accent: "#0969da", Muted: "#888888",
		Surface: "#f6f6f6", Surface2: "#eeeeee", Border: "#dddddd"}.JSON()
	want := `{"bg":"#ffffff","fg":"#111111","line":"#666666","accent":"#0969da","muted":"#888888","surface":"#f6f6f6","surface2":"#eeeeee","border":"#dddddd"}`
	if got != want {
		t.Fatalf("Palette.JSON = %s", got)
	}
}

// 销毁后端（闲了、后端坏了、Close）不锁着 r.mu：WebView.Destroy 等主线程做完，主线程每帧都要 r.mu。
func TestCloseBackendUnlocked(t *testing.T) {
	r, f, _ := newFake(t)
	f.onClose = func() { r.Gen() } // 锁着 r.mu 调 Close 的话这里死锁
	closes := func() int { f.mu.Lock(); defer f.mu.Unlock(); return f.closed }

	r.mu.Lock()
	r.Idle = 20 * time.Millisecond
	r.mu.Unlock()
	r.Get(Request{Kind: Mermaid, Src: "a", Scale: 1})
	eventually(t, "闲了销毁后端", func() bool { return closes() == 1 && !r.Alive() })

	r.Get(Request{Kind: Mermaid, Src: "boom", Scale: 1})
	eventually(t, "后端坏了销毁", func() bool { return closes() == 2 })

	r.Get(Request{Kind: Mermaid, Src: "slow", Scale: 1})
	eventually(t, "slow 在画", func() bool { s := f.rendered(); return s[len(s)-1] == "slow" && r.Alive() })
	done := make(chan struct{})
	go func() { r.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close 锁着 r.mu 销毁后端")
	}
	f.release <- struct{}{}
	if n := closes(); n != 3 {
		t.Errorf("销毁了 %d 次", n)
	}
}

// 页面里没画成的（canvas 导不出、图片解不开）：后端照用，那个错过一阵再试，不像源码错那样一直记着。
func TestRenderRetryError(t *testing.T) {
	r, f, counts := newFake(t)
	q := Request{Kind: Mermaid, Src: "taint", Scale: 2}
	r.Get(q)
	eventually(t, "没画成", func() bool { got, _ := r.Get(q); return got.Err != "" })
	if got, _ := r.Get(q); got.Err != "The operation is insecure." || !got.Retry || !r.Alive() || r.Pending(q) {
		t.Fatalf("没画成：%+v，后端 %v", got, r.Alive())
	}
	bad := Request{Kind: Mermaid, Src: "bad", Scale: 2} // 源码的错不是过一会就好的
	if got, ok := r.Wait(context.Background(), bad); !ok || got.Err == "" || got.Retry {
		t.Fatalf("源码错：%+v %v", got, ok)
	}
	if f.mu.Lock(); f.closed != 0 {
		t.Errorf("后端没坏，不该关：关了 %d 次", f.closed)
	}
	f.mu.Unlock()
	r.mu.Lock()
	en := r.cache[keyOf(q)].Value.(*entry)
	if en.expires.IsZero() {
		r.mu.Unlock()
		t.Fatal("这种错该过一阵再试，不该一直记着")
	}
	en.expires = time.Now().Add(-time.Second)
	r.mu.Unlock()
	if _, ok := r.Get(q); ok {
		t.Error("过了时候的错还给")
	}
	eventually(t, "再试", func() bool { return len(f.rendered()) == 3 })
	if o, _ := counts(); o != 1 {
		t.Errorf("不该重建后端：建了 %d 次", o)
	}

	// 到时候还没画完的：说等了多久（不是 context deadline exceeded），后端关掉
	late := Request{Kind: Mermaid, Src: "late", Scale: 2}
	r.Get(late)
	eventually(t, "没画完", func() bool { got, _ := r.Get(late); return got.Err == "过了 20 秒还没画完" && got.Retry })
	eventually(t, "没画完的后端关掉", func() bool { return !r.Alive() })
}

// 渲染页抛的错按前缀分：grove:page: 是页面坏了（不是源码错），grove:retry: 过一阵再试，别的是源码错。
func TestEvalError(t *testing.T) {
	var se *SourceError
	if err := evalError("Error: grove:page:cannot load mermaid.min.js"); errors.As(err, &se) || err.Error() != "cannot load mermaid.min.js" {
		t.Errorf("页面坏了：%#v", err)
	}
	if err := evalError("Error: grove:retry:The operation is insecure."); !errors.As(err, &se) || !se.Retry || se.Msg != "The operation is insecure." {
		t.Errorf("过一阵再试：%#v", err)
	}
	if err := evalError("Error: Parse error on line 1:"); !errors.As(err, &se) || se.Retry || se.Msg != "Parse error on line 1:" {
		t.Errorf("源码错：%#v", err)
	}
	if err := evalError(OldWebKit); !errors.As(err, &se) || se.Retry || se.Msg != OldWebKit {
		t.Errorf("老 WebKit 照旧当源码错：%#v", err)
	}
}

// 后端刚建不起来时 Wait 不排队、直接给那个错：错要在锁里读（渲染的 goroutine 重试时在锁里改它），-race 下不报数据竞争；
// 给的错和 ok 是同一次读的。
func TestWaitOpenErrLocked(t *testing.T) {
	r := New(func() (Backend, error) { return nil, errors.New("no window") }, func() {})
	defer r.Close()
	r.mu.Lock()
	r.openErr, r.lastFail = "no window", time.Now()
	r.mu.Unlock()
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() { // 像重试那样在锁里换掉错
		defer close(done)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			r.mu.Lock()
			r.openErr, r.lastFail = fmt.Sprintf("no window %d", i), time.Now()
			r.mu.Unlock()
		}
	}()
	q := Request{Kind: Mermaid, Src: "graph TD; A", Scale: 1}
	for range 2000 {
		res, ok := r.Wait(context.Background(), q)
		if !ok || !strings.HasPrefix(res.Err, "no window") || !res.Retry {
			t.Fatalf("Wait = %+v %v", res, ok)
		}
	}
	close(stop)
	<-done
}

// 一直在显示的图合起来超过硬上限（窗口被盖住、不出帧时，一篇里的图每一拍都全问一遍）：几轮以后都拿得到、不再重画，
// 大小不变。只挤不缩的话，挤掉的马上又排进队列，WebKit 就一直画下去。
func TestRenderOverHardCap(t *testing.T) {
	r, f, _ := newFake(t)
	var qs []Request
	for i := range 9 { // 每张 1000×20 DIP、10000×200 像素：8 MB，一共 72 MB
		qs = append(qs, Request{Kind: Mermaid, Src: strings.Repeat("x", 98) + fmt.Sprintf("%02d", i), Scale: 10})
	}
	ask := func() bool {
		all := true
		for _, q := range qs {
			res, ok := r.Get(q)
			if ok && (res.Err != "" || res.W != 1000 || res.H != 20) {
				t.Fatalf("%+v", res)
			}
			all = all && ok
		}
		return all
	}
	eventually(t, "都画好", ask)
	n := len(f.rendered())
	for range 3 {
		if !ask() {
			t.Fatal("都画好了又挤掉了")
		}
	}
	if got := len(f.rendered()); got != n {
		t.Errorf("都画好了还在重画：%d 次变 %d 次", n, got)
	}
	if _, _, _, nbytes := r.Stats(); nbytes > hardMaxBytes {
		t.Errorf("占了 %d 字节，硬上限 %d", nbytes, hardMaxBytes)
	}
}

// 窗口闲了一分钟再动一下：正在显示的图这期间没人取过，可还在屏幕上。闲下来（idle）、又画好一张时都不挤它们；
// 这一轮没取的才挤。
func TestRenderKeptBetweenBeats(t *testing.T) {
	r, f, _ := newFake(t)
	r.Idle = time.Hour
	var qs []Request
	for i := range 5 { // 每张 8 MB，一共 40 MB，超过 maxBytes
		qs = append(qs, Request{Kind: Mermaid, Src: strings.Repeat("x", 98) + fmt.Sprintf("%02d", i), Scale: 10})
	}
	ask := func(qs []Request) (n int) {
		for _, q := range qs {
			if _, ok := r.Get(q); ok {
				n++
			}
		}
		return n
	}
	eventually(t, "都画好", func() bool { return ask(qs) == len(qs) })
	quiet := func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		for e := r.lru.Front(); e != nil; e = e.Next() {
			en := e.Value.(*entry)
			en.used = en.used.Add(-time.Minute)
		}
		r.round = r.round.Add(-time.Minute)
	}
	settle := func() {
		eventually(t, "停下来", func() bool { r.mu.Lock(); defer r.mu.Unlock(); return !r.running })
	}
	settle()
	n := len(f.rendered())
	quiet()
	r.idle()
	if got := ask(qs); got != len(qs) || len(f.rendered()) != n {
		t.Fatalf("隔了一分钟再取：%d 张里只剩 %d 张，重画了 %d 张", len(qs), got, len(f.rendered())-n)
	}
	// 换主题：新的一张张画出来的时候，还没轮到的一直拿旧的顶着，不闪回代码块
	quiet()
	dark := slices.Clone(qs)
	for i := range dark {
		dark[i].Dark = true
	}
	eventually(t, "深色的都画好", func() bool {
		if got := ask(dark); got != len(dark) {
			t.Fatalf("换主题的时候 %d 张里只有 %d 张有图", len(dark), got)
		}
		return len(f.rendered()) >= n+len(dark)
	})
	settle()
	if ask(dark); len(f.rendered()) != n+len(dark) {
		t.Errorf("换主题画了 %d 张，应为 %d 张", len(f.rendered())-n, len(dark))
	}
	qs = dark
	quiet()
	ask(qs[:1]) // 滚走了，只剩一张
	r.idle()
	if _, _, _, nbytes := r.Stats(); nbytes > maxBytes {
		t.Errorf("不显示的还留着：%d 字节", nbytes)
	}
}

// Wait 的 ctx 取消后，对应的 waiter 通道会从 r.waiters[k] 里摘掉，不会在长队列上越积越多。
func TestWaitCancelRemovesWaiter(t *testing.T) {
	r, f, _ := newFake(t)
	q := Request{Kind: SVG, Src: "slow-waiter", Scale: 1}
	r.Get(q)
	eventually(t, "slow-waiter 在画", func() bool {
		s := f.rendered()
		return len(s) > 0 && s[len(s)-1] == "slow-waiter"
	})
	for range 10 {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
		if _, ok := r.Wait(ctx, q); ok {
			cancel()
			t.Fatal("超时不该返回 ok")
		}
		cancel()
	}
	r.mu.Lock()
	left := len(r.waiters[keyOf(q)])
	_, hasKey := r.waiters[keyOf(q)]
	r.mu.Unlock()
	if left != 0 || hasKey {
		t.Errorf("取消后的 waiter 未清理：剩 %d 个（hasKey=%v）", left, hasKey)
	}
	close(f.release)
}

// Scale 在没画过时是 fallback，画过以后是 SeenScale 记下的。
func TestScale(t *testing.T) {
	r, _, _ := newFake(t)
	if got := r.Scale(2); got != 2 {
		t.Errorf("没画过时 Scale(2) = %v", got)
	}
	r.SeenScale(2.5)
	if got := r.Scale(1); got != 2.5 {
		t.Errorf("SeenScale(2.5) 以后 Scale(1) = %v", got)
	}
}

// TrimIdle 只挤掉超过 maxAge 未使用的旧条目直到总字节降到 idleMaxBytes 以内，保留活跃条目不动。
func TestTrimIdle(t *testing.T) {
	r, _, _ := newFake(t)
	// 每张 512×512 = 1 MiB（+64B），放 8 张（约 8 MiB > idleMaxBytes 4 MiB）：前 5 张老化，后 3 张活跃。
	bmp := decode(t, pngOf(512, 512))
	oldTime := time.Now().Add(-10 * time.Minute)
	put := func(name string, used time.Time) key {
		k := keyOf(Request{Kind: Mermaid, Src: name, Scale: 1})
		r.mu.Lock()
		r.store(k, Result{Bitmap: bmp, W: 512, H: 512}, false)
		r.cache[k].Value.(*entry).used = used
		r.mu.Unlock()
		return k
	}
	var oldKeys [5]key
	for i := range oldKeys {
		oldKeys[i] = put(fmt.Sprintf("old-%d", i), oldTime)
	}
	var freshKeys [3]key
	for i := range freshKeys {
		freshKeys[i] = put(fmt.Sprintf("fresh-%d", i), time.Now())
	}

	r.TrimIdle(time.Minute)
	_, _, entries, nbytes := r.Stats()
	if nbytes > idleMaxBytes {
		t.Fatalf("TrimIdle 后仍占 %d 字节（%d 条），超过 idleMaxBytes %d", nbytes, entries, idleMaxBytes)
	}
	// 3 张活跃条目（约 3 MiB）必须全部保留，旧条目最多留到不超过 4 MiB（即 0 张，因 3+1 > 4 MiB + header）
	r.mu.Lock()
	for i, k := range freshKeys {
		if _, ok := r.cache[k]; !ok {
			r.mu.Unlock()
			t.Fatalf("活跃条目 fresh-%d 不应被 TrimIdle 挤掉", i)
		}
	}
	r.mu.Unlock()

	// 若活跃条目本身就超过 idleMaxBytes，TrimIdle 也不挤活跃条目
	for i := range 3 {
		put(fmt.Sprintf("extra-fresh-%d", i), time.Now())
	}
	_, _, beforeEntries, beforeBytes := r.Stats()
	if beforeBytes <= idleMaxBytes {
		t.Fatalf("前置条件不足：活跃总字节仅 %d", beforeBytes)
	}
	r.TrimIdle(time.Minute)
	_, _, afterEntries, afterBytes := r.Stats()
	if afterEntries != beforeEntries || afterBytes != beforeBytes {
		t.Fatalf("活跃条目被误挤：%d(%d B) -> %d(%d B)", beforeEntries, beforeBytes, afterEntries, afterBytes)
	}
}
