package uikit

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
)

type rowView struct {
	id    int
	label string
}

// 应用的普通状态改了、Beat 一下：读出来变了的才改界面；列表里只重做变了的那一行，就地改切片也认得出来。
func TestPulse(t *testing.T) {
	p := NewPulse()
	title := "one"
	rows := []rowView{{1, "a"}, {2, "b"}, {3, "c"}}
	made, shown := map[int]int{}, 0
	tt := ui.NewTester(func() {
		v := Read(p, func() string { return title })
		ui.Text(func() string { shown++; return v.Get() })
		ui.For(ReadList(p, func() []rowView { return rows }), func(r rowView) int { return r.id }, func(r rowView) {
			made[r.id]++
			ui.Text(r.label)
		})
		ui.Button("add").OnClick(func() { rows = append(rows, rowView{4, "d"}); p.Beat(); p.Beat() })
	}, 300, 300)
	defer tt.Close()
	p.Beat()
	tt.Frame()
	if shown != 1 || made[1] != 1 || made[2] != 1 {
		t.Fatalf("什么也没变，界面重做了：%d %v", shown, made)
	}
	title, rows[1].label = "two", "B"
	tt.Frame()
	if tt.HasText("two") {
		t.Fatal("没 Beat 就变了")
	}
	p.Beat()
	tt.Frame()
	if !tt.HasText("two") || !tt.HasText("B") || tt.HasText("b") {
		t.Fatalf("界面没跟上：%q", tt.Texts())
	}
	if made[1] != 1 || made[2] != 2 || made[3] != 1 {
		t.Errorf("每行做了几遍：%v，要只重做第 2 行", made)
	}
	if err := tt.Click("add"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("d") || made[1] != 1 {
		t.Errorf("点了以后：%q %v", tt.Texts(), made)
	}
}

// BenchmarkPulse 是一次 Beat 的价钱：一个窗口里两千处在读，什么也没变。
func BenchmarkPulse(b *testing.B) {
	p := NewPulse()
	state := make([]string, 2000)
	for i := range state {
		state[i] = fmt.Sprint("item ", i)
	}
	tt := ui.NewTester(func() {
		for i := range state {
			ui.Text(Read(p, func() string { return state[i] }))
		}
	}, 300, 300)
	defer tt.Close()
	b.ReportAllocs()
	for b.Loop() {
		p.Beat()
		tt.Frame()
	}
}
