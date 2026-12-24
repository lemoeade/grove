package langclient

import (
	"slices"
	"testing"

	"github.com/lemoeade/grove/internal/lsp"
)

// 列表的挑法、排法：只有命令而不在白名单的、什么都不做的不列；按分组，组里推荐的（能用的）在前；都不列时为空（提示“没有代码操作”）。
func TestCodeActionList(t *testing.T) {
	list := lspActionList([]lsp.CodeAction{
		{Title: "src", Kind: lsp.KindSource, HasEdit: true},
		{Title: "tool", Command: "x.run"},
		{Title: "allowed", Kind: lsp.KindRefactorExtract, Command: "x.edit", Allowed: true},
		{Title: "nothing"},
		{Title: "fix", Kind: lsp.KindQuickFix, HasEdit: true},
		{Title: "pref", Kind: lsp.KindRefactor, HasEdit: true, Preferred: true},
		{Title: "off", Kind: lsp.KindQuickFix, Disabled: "no", Preferred: true},
		{Title: "lazy", NeedsResolve: true},
	})
	sortActions(list)
	var got []string
	for _, it := range list {
		got = append(got, it.a.Title+"/"+it.off)
	}
	if want := []string{"fix/", "off/no", "pref/", "allowed/", "src/", "lazy/"}; !slices.Equal(got, want) {
		t.Fatalf("列表 %q，要 %q", got, want)
	}
	if l := lspActionList([]lsp.CodeAction{{Title: "tool", Command: "x.run"}}); len(l) != 0 {
		t.Fatal("只有不允许的命令时该为空")
	}
}
