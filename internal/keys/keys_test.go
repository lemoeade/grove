package keys

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestLabels(t *testing.T) {
	if got := Label(ui.Shift|ui.Super, ui.KeyP); got != "⇧⌘P" {
		t.Errorf("Label = %q", got)
	}
	if got := Accel(ui.Super|ui.Alt, ui.KeyL); got != "Cmd+Alt+L" {
		t.Errorf("Accel = %q", got)
	}
}
