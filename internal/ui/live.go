package ui

import (
	"time"
	"unsafe"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/uikit"
)

// 这个文件把应用的状态接到界面上。
//
// 应用（internal/app）的状态是普通的字段，改了不会告诉谁；mygo v1 的视图只建一次，跟着信号走。每个窗口有一个
// uikit.Pulse：窗口里的输入处理完、命令跑完、后台的活儿回到主线程之后它跳一下（beat），界面用 read / readList / look /
// when / remake 读的地方各自重读一遍，读出来变了的才改元素。
//
//	wui.Text(read(func() string { return r.Name }))            // 一个值
//	when(func() bool { return a.W.Lay.Sidebar }, sidebarView)  // 有没有
//	wui.For(readList(func() []segVM {…}), segKey, segView)     // 一列
//	remake(func() crumbVM {…}, func(vm crumbVM) {…})           // 一小块一起重做
//	el.Style(look(func() style.Attr {…}))                      // 跟着状态变的样子
//
// 读出来的要是值（能 == 的结构），不是指向应用状态的指针：指针没换、里面的字段变了，比出来是一样的，界面就不动。
//
// 哪些不用管：窗口和浮层里的点击、按键、打字、菜单都有 observe 接着，处理函数里直接改应用就行。指针移动、滚动、拖动的
// 回调和计时器不算，它们改了应用的状态要自己包一层 act。
//
// 深浅、强调色、语言、快捷键变了，整个窗口重建（rootKey）：这些一年变不了几回，界面里就能直接写
// i18n.T(…)、theme().Text，不用处处跟着。

// winHook 是一个窗口的内容（主窗口、设置、关于各一个 wui.Context）和应用之间的接头。
type winHook struct {
	c       *wui.Context
	pulse   *uikit.Pulse
	before  func()      // 每次跳之前：应用的 BeginFrame
	after   func() bool // 界面改完之后：应用的 EndFrame，真为还要再跳一次
	pending bool
	wake    time.Time   // 排着的下一次定时跳（wakeIn）
	unwake  func()      // 取消它
	palette wui.Element // 开着的命令面板：编辑器预看一行时让开它（gedview.go）
}

// hooks 是开着的窗口；建元素时按 wui.Current() 找到自己的（都在主线程上）。
var hooks = map[*wui.Context]*winHook{}

// hook 是正在建的这个窗口的接头。
func hook() *winHook {
	h := hooks[wui.Current()]
	if h == nil {
		panic("ui: 不在 live 建的窗口里")
	}
	return h
}

// live 建一个跟着应用走的窗口内容。view 在窗口的生命里只跑一次。
func live(before func(), after func() bool, view func(h *winHook)) {
	c := wui.Current()
	h := &winHook{c: c, pulse: uikit.NewPulse(), before: before, after: after}
	hooks[c] = h
	wui.OnCleanup(func() { delete(hooks, c) })
	if before != nil {
		wui.Untrack(func() bool { before(); return true })
	}
	view(h)
	h.settle()
}

// changed 排一次跳：这个事件处理完之后。一个事件里调几次只跳一次。
func (h *winHook) changed() {
	if h.pending {
		return
	}
	h.pending = true
	h.c.Post(func() {
		h.pending = false
		if h.before != nil {
			h.before()
		}
		h.pulse.Beat()
		h.settle()
	})
}

// changedAll 让所有开着的窗口都跳一下：设置是大家一份，设置窗口里改了每个窗口都要跟上。
func changedAll() {
	for _, h := range hooks {
		h.changed()
	}
}

// ChangedAll 是给 cmd/workbench 的 changedAll：设置改了、更新有了消息时，设置和关于窗口也跟上。只在主线程上调。
func ChangedAll() { changedAll() }

// settle 等界面改完再收尾。
func (h *winHook) settle() {
	if h.after != nil {
		h.c.Post(func() {
			if h.after() {
				h.changed()
			}
		})
	}
}

// wakeIn 过 d 再跳一次：读的东西跟着时间变（"在读"读满一会儿才显示）。读的函数里可以调；只留最早的那一次，
// 到时候大家都重读，还要等的自己再排。
func (h *winHook) wakeIn(d time.Duration) {
	at := h.c.Now().Add(d)
	if !h.wake.IsZero() && !at.Before(h.wake) {
		return
	}
	if h.unwake != nil {
		h.unwake()
	}
	h.wake = at
	h.unwake = h.c.After(d, func() {
		h.wake = time.Time{}
		h.changed()
	})
}

// observe 让 el 里的输入处理完之后跳一下。窗口的根和每个浮层（对话框、补全、悬停卡）的根都要。
func observe(el wui.Element) wui.Element {
	h := hook()
	return el.ObserveInput(func(wui.InputEvent) { h.changed() })
}

// act 包住 observe 接不到的回调（指针移动、滚动、拖放、计时器、焦点变化）：跑完 fn 跳一下。
func act(fn func()) func() { return hook().act(fn) }

func (h *winHook) act(fn func()) func() {
	return func() { fn(); h.changed() }
}

// act1 同 act，回调带一个参数。
func act1[T any](fn func(T)) func(T) {
	h := hook()
	return func(v T) { fn(v); h.changed() }
}

// act2 同 act，回调带两个参数。
func act2[T, U any](fn func(T, U)) func(T, U) {
	h := hook()
	return func(v T, u U) { fn(v, u); h.changed() }
}

// read 是跟着应用走的一个值。
func read[T comparable](fn func() T) *wui.Memo[T] { return uikit.Read(hook().pulse, fn) }

// readList 是跟着应用走的一列值。
func readList[T comparable](fn func() []T) *wui.Memo[[]T] { return uikit.ReadList(hook().pulse, fn) }

// listID 认一片切片：是不是同一片，不看里面。
type listID struct {
	at unsafe.Pointer
	n  int
}

func idOf[T any](xs []T) listID { return listID{unsafe.Pointer(unsafe.SliceData(xs)), len(xs)} }

// readSame 同 readList，给应用没变时交回同一片、变了整片换掉的（rowCache）：只看是不是那一片，几万行的不抄也不挨个比。
func readSame[T any](fn func() []T) *wui.Memo[[]T] {
	p := hook().pulse
	return wui.NewMemoFunc(func() []T { p.Follow(); return fn() }, func(a, b []T) bool { return idOf(a) == idOf(b) })
}

// when 在 cond 为真时建 then，为假时建 otherwise（可以没有）。
func when(cond func() bool, then func(), otherwise ...func()) {
	wui.Show(read(cond), then, otherwise...)
}

// remake 按 key 读出来的值建一块，值变了整块重做。块要小：里面的输入框、开着的菜单、按到一半的点击会跟着没掉，
// 这些东西放在外面，或者只把会变的字和颜色用 read / look 跟上。
func remake[K comparable](key func() K, build func(k K)) {
	wui.DynamicOn(read(key).Get, build)
}

// look 是跟着应用走的一份样式。
func look(fn func() style.Attr) style.Attr {
	p := hook().pulse
	return style.Dynamic(func() style.Attr { p.Follow(); return fn() })
}

// onBeat 现在、以及每次跳完界面改好之后跑 fn：照应用的请求给焦点、滚列表。fn 里读的不跟。
func onBeat(fn func()) {
	p := hook().pulse
	n := 0
	wui.Watch(func() int { p.Follow(); n++; return n }, func(_, _ int) { fn() })
}

// takeFocus 在应用把键盘给 el 的请求来了时给它：take 是 TakeFocus 那几个。
func takeFocus(el wui.Element, take func() bool) wui.Element {
	onBeat(func() {
		if take() {
			el.Focus()
		}
	})
	return el
}

// bound 是接着应用的一个字段的信号，给输入框、开关、分段这些控件用：应用改了字段信号跟上，用户改了控件就写回字段再
// 调 edited（可以没有）。p 每次重新取，字段换了地方（换仓库、换标签）也对。
func bound[T comparable](p func() *T, edited func()) *wui.Signal[T] {
	return boundTo(func() T { return *p() }, func(v T) {
		*p() = v
		if edited != nil {
			edited()
		}
	})
}

// boundTo 同 bound，读写各是一个函数（设置表的 Get / Set）。set 存的和 v 不一样（整理过、收进了范围）时信号换成存下的。
func boundTo[T comparable](get func() T, set func(v T)) *wui.Signal[T] {
	sig := wui.NewSignal(get())
	wui.Watch(read(get).Get, func(v, _ T) { sig.Set(v) })
	h := hook()
	wui.Watch(sig.Get, func(v, _ T) {
		if get() == v {
			return
		}
		set(v)
		sig.Set(get())
		h.changed()
	})
	return sig
}

// theme 是建元素的这一刻的主题。换深浅、换风格时整个窗口重建，所以建的时候读一次就够；Draw 里用 p.Theme()。
func theme() *wui.Theme { return wui.Untrack(wui.Current().Theme) }

// listReqs 照做应用对列表 l 的请求（app.ListDo）：滚到一行、扩选到一行。
func listReqs[T any, K comparable](take func(l app.ListID, built bool) (app.ListReq, bool), l app.ListID, list *wui.ListElement[T, K]) {
	onBeat(func() {
		for _, built := range [...]bool{false, true} {
			r, ok := take(l, built)
			if !ok {
				continue
			}
			switch r.Op {
			case app.ScrollIntoView:
				list.ScrollTo(r.Row, 0)
			case app.ScrollStart:
				list.ScrollTo(r.Row, style.Start)
			case app.ScrollCenter:
				list.ScrollTo(r.Row, style.Center)
			case app.ExtendTo:
				list.ExtendTo(r.Row)
			}
		}
	})
}

// scoped1 让拖放的回调只活到建它的作用域收掉为止（scoped2 带两个参数）。窗口按节点的位置登记拖动源和放下的目标，
// 元素没了也不去掉，要等那个位置又被用上：直接交出去的闭包会把关掉的标签的整份文档（文字、高亮、撤销历史）、关掉的
// 终端的回滚留在内存里。所以 Drag / OnDrop / OnDragOver 这一类的回调都要包一层。
func scoped1[T any](fn func(T)) func(T) {
	wui.OnCleanup(func() { fn = nil })
	return func(v T) {
		if fn != nil {
			fn(v)
		}
	}
}

// scoped2 同 scoped1，回调带两个参数。
func scoped2[T, U any](fn func(T, U)) func(T, U) {
	wui.OnCleanup(func() { fn = nil })
	return func(v T, u U) {
		if fn != nil {
			fn(v, u)
		}
	}
}

// dragFrom 让 el 拖得走：开始拖时拖着的是 value 交回来的（nil 不拖），dragging 报开始和结束。不直接 el.Drag(d)：
// 同 scoped1，元素没了窗口还留着 d。
func dragFrom(el wui.Element, value func() any, dragging func(bool)) wui.Element {
	wui.OnCleanup(func() { value = nil })
	return el.DragFrom(func() any {
		if value == nil {
			return nil
		}
		return value()
	}).OnDragging(scoped1(dragging))
}
