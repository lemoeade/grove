package langclient

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/snippets"
	"github.com/lemoeade/grove/internal/text"
)

// 没有片段以光标前的词开头时，既没有补全项也没有 Offer。
func TestSnippetCompletionsMiss(t *testing.T) {
	_, lm := newHost(t)
	d := docs.NewFile("/tmp/r", "main.go")
	d.Buf = text.NewBuffer("package main\n\nfunc main() {\n\tzzz\n}\n")
	d.SetLang("Go")
	req := text.CompletionRequest{Offset: d.Buf.Len() - 3, Prefix: "zzz", Version: d.Buf.Version()}
	items, offer := lm.snippetCompletions(d, req)
	if len(items) != 0 || offer != nil {
		t.Fatalf("不应匹配片段：%v %v", items, offer)
	}
}

// 片段目录在主线程上不碰磁盘（设置页每帧都问 Snippets、SnippetDirExists，慢的卷上会卡住画面）：第一次用先只有内置的、
// 目录在后台读；之后过了一秒看目录变没变、变了重读、目录在不在，都在后台，读好了换上。问的那一下拿到的是手上那份。
func TestSnippetsReadInBackground(t *testing.T) {
	h, lm := newHost(t)
	h.state = t.TempDir()
	dir := filepath.Join(h.state, "snippets")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "go.json"), []byte(`{"hello": {"prefix": "hel", "body": "hi"}}`), 0o644)
	has := func(set *snippets.Set, prefix string) bool {
		return slices.ContainsFunc(set.For("go"), func(sn snippets.Snippet) bool { return sn.Prefix == prefix && sn.File })
	}
	first := lm.Snippets()
	if has(first, "hel") || lm.SnippetDirExists() {
		t.Error("第一次用不该在主线程上读片段目录")
	}
	if len(first.For("go")) == 0 {
		t.Error("第一次用也该先有内置的")
	}
	h.wait("后台读好片段目录", func() bool { return has(lm.Snippets(), "hel") && lm.SnippetDirExists() })

	// 改了文件：问的那一下还是手上那份，后台重读好了才换
	cur := lm.Snippets()
	os.WriteFile(filepath.Join(dir, "go.json"), []byte(`{"bye": {"prefix": "bye", "body": "bye"}}`), 0o644)
	h.st.snipCheck = time.Time{} // 不等那一秒
	if got := lm.Snippets(); got != cur {
		t.Error("改了文件不该在主线程上重读")
	}
	h.wait("后台重读", func() bool { return has(lm.Snippets(), "bye") })

	// 目录删了：在不在也是后台看的
	os.RemoveAll(dir)
	h.st.snipCheck = time.Time{}
	lm.Snippets()
	if !lm.SnippetDirExists() {
		t.Error("目录在不在不该在主线程上看")
	}
	h.wait("后台看到目录没了", func() bool { lm.Snippets(); return !lm.SnippetDirExists() })
}
