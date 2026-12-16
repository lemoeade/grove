package app

import "testing"

type cancelableTestDialog struct {
	canceled int
}

func (*cancelableTestDialog) dialog() {}

func (d *cancelableTestDialog) cancel() { d.canceled++ }

// TestDismissCallsCancel 验证 Dismiss 和 dismissIf 会调用被关对话框的 cancel 钩子。
func TestDismissCallsCancel(t *testing.T) {
	a := Blank()
	d1 := &cancelableTestDialog{}
	d2 := &cancelableTestDialog{}
	keep := &Alert{Title: "保留"}

	a.Win().ShowDialog(d1)
	a.Win().Dismiss(d1)
	if d1.canceled != 1 {
		t.Fatalf("Dismiss 后 canceled = %d，期望 1", d1.canceled)
	}
	// 不在栈里的再次 Dismiss 不应重复调 cancel
	a.Win().Dismiss(d1)
	if d1.canceled != 1 {
		t.Fatalf("重复 Dismiss 后 canceled = %d，期望 1", d1.canceled)
	}

	a.Win().ShowDialog(keep)
	a.Win().ShowDialog(d2)
	a.Win().dismissIf(func(d Dialog) bool { _, ok := d.(*Alert); return !ok })
	if d2.canceled != 1 {
		t.Fatalf("dismissIf 后 canceled = %d，期望 1", d2.canceled)
	}
	if !a.Win().Shown(keep) || a.Win().Shown(d2) {
		t.Fatalf("dismissIf 结果不对：dialogs=%+v", a.Win().Dialogs())
	}
}
