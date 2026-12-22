package uitest

import (
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"
)

// Tester 是 wui.Tester 加上这边测试的习惯：坐标直接写 x, y；Frame 之前先让界面重读一遍应用的状态（Beat）。
//
// 测试常常直接改应用的字段再 Frame，真窗口里没有这条路：那里只有输入、命令和 a.W.Update 会让界面重读。所以按键、
// 点击、移动这些不在这里 Beat：处理函数漏了通知界面（ui/live.go 的 act），输入之后马上看界面的测试能看出来。
type Tester struct {
	*wui.Tester
	Beat func() // 让界面重读应用的状态；nil 是界面不跟着应用（单独画一个小部件）

	last   wui.Point // ClickAt 上一下点在哪、连着第几下
	clicks int
	loose  bool // 上一个按下的键一路冒到窗口的根都没人接（TypeKeys）
}

// Advance 让钟走 d；走过半秒，下一下点击就不和上一下凑成双击了。
func (t *Tester) Advance(d time.Duration) {
	if d >= 500*time.Millisecond {
		t.clicks = 0
	}
	t.Tester.Advance(d)
}

// ClickAt 在 (x, y) 点一下。钟没走（Advance）、同一个地方接着再点是双击、三击，和真的鼠标一样。
func (t *Tester) ClickAt(x, y float32) {
	p := wui.Point{X: x, Y: y}
	if t.clicks++; p != t.last {
		t.clicks = 1
	}
	if t.last = p; t.clicks == 1 {
		t.Tester.ClickAt(p)
		return
	}
	t.Tester.PressButton(p, 0, t.clicks)
	t.Tester.ReleaseButton(p, 0)
}

// NewTester 画 view（w×h），测试完收掉。
func NewTester(t testing.TB, view func(), w, h float32) *Tester {
	tt := &Tester{}
	tt.Tester = wui.NewTester(func() {
		wui.Current().Root().OnKey(func(wui.KeyEvent) bool {
			tt.loose = true
			return false
		})
		view()
	}, w, h)
	t.Cleanup(tt.Close)
	return tt
}

// Frame 让界面重读应用的状态，再画到没有东西要画（最多几帧：动画不等，用 Advance）。
func (t *Tester) Frame() {
	if t.Beat != nil {
		t.Beat()
	}
	for range 4 {
		t.Tester.Frame()
		if !t.FrameRequested() {
			return
		}
	}
}

// FramePending 报界面是不是还要画。
func (t *Tester) FramePending() bool { return t.FrameRequested() }

func (t *Tester) Move(x, y float32)         { t.MoveTo(wui.Point{X: x, Y: y}) }
func (t *Tester) Press(x, y float32)        { t.PressButton(0, x, y) }
func (t *Tester) Release(x, y float32)      { t.ReleaseButton(0, x, y) }
func (t *Tester) RightClickAt(x, y float32) { t.Tester.RightClickAt(wui.Point{X: x, Y: y}) }

// PressButton 按下指针的一个键（0 主键、1 次键、2 中键），ReleaseButton 松开。
func (t *Tester) PressButton(button int, x, y float32) {
	t.Tester.PressButton(wui.Point{X: x, Y: y}, button, 1)
}

// ReleaseButton 见 PressButton。
func (t *Tester) ReleaseButton(button int, x, y float32) {
	t.Tester.ReleaseButton(wui.Point{X: x, Y: y}, button)
}

// ClickAtWith 按着 mods 在 (x, y) 点一下。
func (t *Tester) ClickAtWith(mods wui.Modifiers, x, y float32) {
	t.HoldModifiers(mods)
	t.ClickAt(x, y)
	t.HoldModifiers(0)
}

// ClickWith 按着 mods 点标着 s 的元素。
func (t *Tester) ClickWith(mods wui.Modifiers, s string) error {
	t.HoldModifiers(mods)
	defer t.HoldModifiers(0)
	return t.Click(s)
}

// Scroll 是触控板在 (x, y) 滚 dx, dy 点；Wheel 是鼠标滚轮。
func (t *Tester) Scroll(x, y, dx, dy float32) { t.Tester.Scroll(wui.Point{X: x, Y: y}, dx, dy) }

// Wheel 见 Scroll。
func (t *Tester) Wheel(x, y, dx, dy float32) {
	t.Tester.Wheel(wui.Point{X: x, Y: y}, dx, dy, false, 0)
}

func (t *Tester) Pinch(x, y, scale float32) { t.Tester.Pinch(wui.Point{X: x, Y: y}, scale) }

func (t *Tester) DropFiles(x, y float32, paths ...string) bool {
	return t.Tester.DropFiles(wui.Point{X: x, Y: y}, paths...)
}

// SetSize 改窗口大小。
func (t *Tester) SetSize(w, h int) { t.Resize(float32(w), float32(h)) }

// TypeKey 按下一个会打字的键：先来按键，再来字。
func (t *Tester) TypeKey(mods wui.Modifiers, key wui.Key, text string) {
	t.KeyPress(mods, key)
	t.Type(text)
	t.KeyRelease(mods, key)
}

// TypeKeys 在有焦点的输入框里一个个敲 s（字母、数字、空格；大写的按着 ⇧），和 macOS 一样：先来按键，没有元素接它才来字。外面的
// 列表、面板接走了键，字就打不进去；Type 直接给字，看不出来。只用在主窗口里的输入框：编辑器、终端自己接键，字照来（TypeKey）。
func (t *Tester) TypeKeys(s string) {
	for _, r := range s {
		key, mods := wui.KeySpace, wui.Modifiers(0)
		switch {
		case r >= 'a' && r <= 'z':
			key = wui.KeyA + wui.Key(r-'a')
		case r >= 'A' && r <= 'Z':
			key, mods = wui.KeyA+wui.Key(r-'A'), wui.Shift
		case r >= '0' && r <= '9':
			key = wui.Key0 + wui.Key(r-'0')
		}
		t.loose = false
		t.KeyPress(mods, key)
		if t.loose {
			t.Type(string(r))
		}
		t.KeyRelease(mods, key)
	}
}

// Access 是读屏念作 name 的元素。
func (t *Tester) Access(name string) (wui.AccessInfo, bool) { return t.AccessNamed(name) }

// Visible 是名字或文字是 s 的元素没被外面裁掉的那部分（窗口的点）；整个被裁掉时 ok 为假。Find 给的是整个框，不管裁没裁。
func (t *Tester) Visible(s string) (wui.Rect, bool) {
	n, ok := t.AccessNamed(s)
	return n.Bounds, ok && n.Bounds.W > 0 && n.Bounds.H > 0
}
