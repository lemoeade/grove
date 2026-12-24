package langclient

import (
	"fmt"
	"slices"
	"testing"

	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/text"
)

// 合并后的列表：一共不超过 200 个，片段都在；词里和服务器的名字重复的拿掉。
func TestMergeCompletions(t *testing.T) {
	var ents []*lspComplEntry
	for i := range 250 {
		l := fmt.Sprintf("s%03d", i)
		ents = append(ents, &lspComplEntry{it: lsp.CompletionItem{Label: l}, text: l})
	}
	snips := []text.Completion{{Label: "for", Kind: text.CompletionSnippet}, {Label: "if", Kind: text.CompletionSnippet}}
	words := []text.Completion{{Label: "s001"}, {Label: "zeta"}}
	out, byKey := mergeCompletions(ents, snips, words)
	if len(out) != lspComplMax || out[len(out)-1].Label != "if" || out[len(out)-2].Label != "for" || len(byKey) != lspComplMax-2 {
		t.Errorf("封顶：%d 项，末尾 %q", len(out), labels(out[len(out)-3:]))
	}
	out, _ = mergeCompletions(ents[:3], snips, words)
	if got := labels(out); !slices.Equal(got, []string{"s000", "s001", "s002", "for", "if", "zeta"}) {
		t.Errorf("去重：%q", got)
	}
}

// lspcomplete.go：lspExtraEdits 排序、拒绝重叠/越界编辑，并要求光标后的附加编辑满足 x.Start >= en0。
func TestLSPExtraEdits(t *testing.T) {
	typed := text.Edits{{OldStart: 12, OldEnd: 12, NewStart: 12, NewEnd: 14}} // 请求以后在光标处打了两个字
	// 正常：乱序传入一条 st 之前和一条 en0 之后的编辑，返回排序结果与正确 shift
	es, shift := lspExtraEdits([]lsp.Edit{
		{Start: 20, End: 22, NewText: "Z"},
		{Start: 0, End: 2, NewText: "IMPORT"},
	}, 10, 15, 28, typed)
	if len(es) != 2 || shift != 4 || es[0].Start != 0 || es[1].Start != 22 || es[1].End != 24 {
		t.Fatalf("正常附加编辑结果不对：es=%+v shift=%d", es, shift)
	}

	// 两条彼此重叠的附加编辑：拒绝
	if es, shift := lspExtraEdits([]lsp.Edit{
		{Start: 0, End: 5, NewText: "a"},
		{Start: 3, End: 7, NewText: "b"},
	}, 10, 12, 30, nil); len(es) != 0 || shift != 0 {
		t.Fatalf("重叠附加编辑应被拒绝：es=%+v shift=%d", es, shift)
	}

	// 落在 [cur0, en0) 区间（与主替换尾端 ReplaceEnd 重叠）的编辑：拒绝
	if es, shift := lspExtraEdits([]lsp.Edit{
		{Start: 13, End: 14, NewText: "x"},
	}, 10, 15, 30, nil); len(es) != 0 || shift != 0 {
		t.Fatalf("落在 ReplaceEnd 之前的附加编辑应被拒绝：es=%+v shift=%d", es, shift)
	}

	// 越界 / 负偏移编辑：拒绝
	if es, _ := lspExtraEdits([]lsp.Edit{{Start: 25, End: 35, NewText: "x"}}, 10, 12, 30, nil); len(es) != 0 {
		t.Fatalf("越界编辑应被拒绝：%+v", es)
	}
	if es, _ := lspExtraEdits([]lsp.Edit{{Start: -1, End: 1, NewText: "x"}}, 10, 12, 30, nil); len(es) != 0 {
		t.Fatalf("负偏移编辑应被拒绝：%+v", es)
	}
}

// 自动配对补上的右半：只有右括号和引号。
func TestIsClosers(t *testing.T) {
	if !isClosers(")]") || isClosers("x)") || isClosers("") {
		t.Error("isClosers")
	}
}
