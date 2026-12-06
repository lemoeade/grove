package keys

import (
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestPrimaryModAndLabels(t *testing.T) {
	if got := primaryModFor("darwin"); got != ui.Super {
		t.Fatalf("darwin 主修饰键 = %v，要 Super", got)
	}
	for _, goos := range []string{"linux", "windows", "freebsd"} {
		if got := primaryModFor(goos); got != ui.Ctrl {
			t.Fatalf("%s 主修饰键 = %v，要 Ctrl", goos, got)
		}
	}
	if runtime.GOOS == "darwin" && PrimaryMod() != ui.Super {
		t.Fatalf("PrimaryMod() = %v", PrimaryMod())
	}

	// macOS 下 Label / Accel / PlatformLabel 保持完全一致
	if got := Label(ui.Shift|ui.Super, ui.KeyP); got != "⇧⌘P" {
		t.Fatalf("Label = %q", got)
	}
	if got := Accel(ui.Super|ui.Alt, ui.KeyL); got != "Cmd+Alt+L" {
		t.Fatalf("Accel = %q", got)
	}
	if got := LabelFor("darwin", ui.Shift|ui.Super, ui.KeyP); got != "⇧⌘P" {
		t.Fatalf("LabelFor(darwin) = %q", got)
	}
	if runtime.GOOS == "darwin" && PlatformLabel(ui.Shift|ui.Super, ui.KeyP) != Label(ui.Shift|ui.Super, ui.KeyP) {
		t.Fatal("macOS 下 PlatformLabel 应与 Label 一致")
	}

	// 非 macOS 平台显示
	if got := LabelFor("linux", ui.Ctrl|ui.Shift, ui.KeyP); got != "Ctrl+Shift+P" {
		t.Fatalf("LabelFor(linux) = %q", got)
	}
	if got := LabelFor("windows", ui.Super|ui.Alt, ui.KeyEnter); got != "Alt+Win+Enter" {
		t.Fatalf("LabelFor(windows) = %q", got)
	}
	if got := LabelFor("linux", ui.Super, ui.KeySpace); got != "Super+Space" {
		t.Fatalf("LabelFor(linux super) = %q", got)
	}
	if got := LabelFor("linux", ui.Ctrl, 0); got != "" {
		t.Fatalf("key=0 应为空串，得 %q", got)
	}
}
