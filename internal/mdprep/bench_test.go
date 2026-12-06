package mdprep

import (
	"fmt"
	"strings"
	"testing"
)

var benchDocSink *Doc

// buildPlainMarkdown100KB 构造约 100KB 的普通技术 Markdown（含表格分隔线、代码块、尖括号与链接定义，不含 front matter 与跨块容器）。
func buildPlainMarkdown100KB() string {
	var b strings.Builder
	b.Grow(105 << 10)
	b.WriteString("# Grove Architecture Guide\n\n")
	for i := 0; b.Len() < 100<<10; i++ {
		fmt.Fprintf(&b, "## Section %d: Subsystem Overview\n\n", i)
		b.WriteString("This section describes how components interact across repositories. See [docs][ref-doc] and <https://example.com/guide> for background.\n\n")
		b.WriteString("- Ensure `count < limit` before scheduling background work.\n")
		b.WriteString("- Keep idle memory below 100 MB across workspaces.\n")
		b.WriteString("- Handle `key: value` metadata cleanly without allocating extra buffers.\n\n")
		b.WriteString("| Metric | Budget | Notes |\n| --- | --- | --- |\n| Startup | 200ms | Cold launch |\n| Refresh | 50ms | Incremental watch |\n\n")
		b.WriteString("```go\nfunc process(n int) bool {\n\treturn n > 0 && n < 1024\n}\n```\n\n---\n\n")
	}
	b.WriteString("[ref-doc]: https://example.com/docs \"Documentation\"\n")
	return b.String()
}

// buildContainerMarkdown100KB 构造约 100KB 的富容器 Markdown（含 front matter、<details>、<div align="center">、<blockquote> 与嵌套段落）。
func buildContainerMarkdown100KB() string {
	var b strings.Builder
	b.Grow(105 << 10)
	b.WriteString("---\ntitle: \"Grove Release Notes\"\ntags: [macos, go, git]\nauthors:\n  - Alice\n  - Bob\n---\n\n")
	b.WriteString("<div align=\"center\">\n<img src=\"logo.png\" width=\"120\">\n\n# Grove Workbench\n\nFast native multi-repo workbench :rocket:\n\n</div>\n\n")
	for i := 0; b.Len() < 100<<10; i++ {
		fmt.Fprintf(&b, "<details%s>\n<summary>Change group <b>#%d</b> &amp; notes</summary>\n\n", func() string {
			if i%3 == 0 {
				return " open"
			}
			return ""
		}(), i)
		b.WriteString("Detailed explanation for this release entry with `inline:code` and [link](https://example.com/item).\n\n")
		b.WriteString("1. First item with performance metrics.\n2. Second item covering verification steps.\n\n")
		b.WriteString("```sh\nGOTOOLCHAIN=auto go test ./...\n```\n\n</details>\n\n")
		if i%2 == 0 {
			b.WriteString("<div align=\"right\">\n\nUpdated for milestone build.\n\n</div>\n\n")
		}
	}
	return b.String()
}

func BenchmarkPrepare100KB(b *testing.B) {
	plain := buildPlainMarkdown100KB()
	containers := buildContainerMarkdown100KB()

	b.Run("Plain", func(b *testing.B) {
		b.SetBytes(int64(len(plain)))
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			benchDocSink = Prepare(plain)
		}
	})

	b.Run("Containers", func(b *testing.B) {
		b.SetBytes(int64(len(containers)))
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			benchDocSink = Prepare(containers)
		}
	})
}
