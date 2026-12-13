package uikit

import (
	"slices"

	ui "github.com/egoist/mygo/ui"
)

// Pulse 把应用的普通状态接到 mygo v1 的视图上。
//
// 应用（internal/app）的状态是普通的字段，改了不会告诉谁；v0 每个事件之后整个窗口重建一遍，所以用不着。v1 的视图只建
// 一次，跟着信号走。窗口有一个 Pulse：事件处理完、a.W.Update 跑完就 Beat 一下，界面用 Read / ReadList 读的地方
// 各自重读一遍，读出来和上次一样的到此为止，只有变了的才改元素。
//
//	branch := uikit.Read(p, func() string { return repo.Branch() })
//	ui.Text(branch)
//	rows := uikit.ReadList(p, func() []rowView { return treeRowViews(a) })
//	ui.List(rows, rowKey, treeRow)
//
// 读出来的要是值，不是指向应用状态的指针：指针没换、里面的字段变了，比出来是一样的，界面就不动了。列表的一行也是：
// 把这一行画出来的东西都放进一个能比较的结构里（rowView）。
type Pulse struct{ n *ui.Signal[int] }

func NewPulse() *Pulse { return &Pulse{ui.NewSignal(0)} }

// Beat 说应用的状态可能变了。只在主线程上调；一个事件里调几次只算一次。
func (p *Pulse) Beat() { p.n.Update(func(n int) int { return n + 1 }) }

// Follow 让正在跑的绑定跟着每次 Beat 重跑。
func (p *Pulse) Follow() { p.n.Get() }

// Do 跑 fn，再 Beat：界面的事件处理都包在它里面。
func (p *Pulse) Do(fn func()) func() {
	return func() {
		fn()
		p.Beat()
	}
}

// Read 是跟着应用走的一个值：每次 Beat 重读，变了才告诉用它的地方。read 里读的信号变了也会重读。
func Read[T comparable](p *Pulse, read func() T) *ui.Memo[T] {
	return ui.NewMemo(func() T { p.n.Get(); return read() })
}

// ReadList 是跟着应用走的一列值。它留一份自己的拷贝：应用常常就地改切片，留着原来那份的话和它自己比总是一样。
func ReadList[T comparable](p *Pulse, read func() []T) *ui.Memo[[]T] {
	return ui.NewMemoFunc(func() []T { p.n.Get(); return slices.Clone(read()) }, slices.Equal)
}
