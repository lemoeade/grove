package app

import (
	"strings"
	"syscall"
	"testing"

	"github.com/lemoeade/grove/internal/lsp/lsptest"
)

// ufImmutable 是 macOS 的 UF_IMMUTABLE（chflags uchg）：权限位不变，写的时候 EPERM。syscall 里没有这个常量。
const ufImmutable = 0x2

// 应用到一半写盘失败：核对都过了（权限、内容、路径没变），写 gamma/def.go 时失败。前面的照样改了（开着的缓冲区、
// 写了盘的 other.go），def.go 原样；弹“重构没写完”说哪个文件；“撤销上次重构”只记写成了的 other.go。
func TestRefactorPartialWrite(t *testing.T) {
	f := newRenameFix(t, lsptest.Config{})
	a, wait := f.a, f.wait
	prev := f.rename(t, "Common")
	if err := syscall.Chflags(f.defAbs, ufImmutable); err != nil {
		t.Skipf("设不了 uchg：%v", err)
	}
	t.Cleanup(func() { syscall.Chflags(f.defAbs, 0) }) // 不然 TempDir 删不掉

	a.LSP().ApplyRefactor(prev)
	if a.Win().Alerting() == nil || a.Win().AlertShown().Title != "重构没写完" || !strings.Contains(a.Win().AlertShown().Msg, "def.go") {
		t.Fatalf("弹框 %v %q %q", a.Win().Alerting() != nil, a.Win().AlertShown().Title, a.Win().AlertShown().Msg)
	}
	if got := diskOf(t, f.defAbs); got != fixDef {
		t.Fatalf("写失败的 def.go 变成了 %q", got)
	}
	if got := diskOf(t, f.otherAbs); got != strings.ReplaceAll(fixOther, "Shared", "Common") {
		t.Fatalf("前面写成了的 other.go：%q", got)
	}
	if !strings.Contains(f.main.Buf.String(), "Common") || !strings.Contains(f.use.Buf.String(), "Common") {
		t.Fatal("开着的缓冲区该改了")
	}
	if a.Ed().GroupOf(prev) != nil || a.Ws.lsps.edit.plan != nil {
		t.Fatal("写了一部分之后预览该关掉（不能再应用一次）")
	}
	if !strings.Contains(a.Ws.Toast, "改了 3 个文件") {
		t.Errorf("提示 %q", a.Ws.Toast)
	}
	if u := a.Ws.Search.lastReplace; u == nil || !u.refactor || len(u.files) != 1 || u.files[0].rel != "other.go" {
		t.Fatalf("撤销该只记 other.go：%+v", u)
	}
	a.Win().Dismiss(a.Win().Alerting())
	a.Search().UndoReplace()
	confirm(t, a, wait, "撤销上次重构？")
	if diskOf(t, f.otherAbs) != fixOther || diskOf(t, f.defAbs) != fixDef {
		t.Fatal("撤销后没回到原样")
	}
}
