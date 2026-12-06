package emoji

import (
	"fmt"
	"strings"
	"testing"
)

var benchReplaceSink string

// buildTechDoc100KB 构造约 100KB 的技术 Markdown 文档，含 URL、行内代码、数学公式、大量普通冒号与少量 emoji 短代码。
func buildTechDoc100KB() string {
	var b strings.Builder
	b.Grow(105 << 10)
	b.WriteString("# Service Runbook :rocket:\n\n")
	for i := 0; b.Len() < 100<<10; i++ {
		fmt.Fprintf(&b, "## Endpoint %d: `GET /api/v1/items/:id:`\n\n", i)
		b.WriteString("Request URL: https://api.example.com:8443/v1/repos/:owner:/commits?since=2026-01-01T12:30:00Z and [docs](https://docs.example.com/api/:id:).\n")
		b.WriteString("Use `config:reload`, `mode:fast`, and ``nested `tick:1` code`` when running locally at 127.0.0.1:8080.\n")
		b.WriteString("Complexity: $f : X \\to Y$ satisfies $T(n) = O(n \\log n)$ while budget stays under $10 and $20.\n")
		b.WriteString("Status notes: check latency, inspect logs, and watch error rate for regressions.\n")
		if i%5 == 0 {
			b.WriteString("Release check passed :tada: and ready to ship :+1:\n")
		}
		b.WriteString("\n```yaml\nservice: worker\ntimeout: 30s\nendpoint: https://internal:9000/:tada:\n```\n\n")
	}
	return b.String()
}

func BenchmarkEmojiReplace100KB(b *testing.B) {
	doc := buildTechDoc100KB()
	// 预热短代码表，避免首次 sync.Once 计入单次迭代。
	_, _ = Lookup("tada")

	b.SetBytes(int64(len(doc)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		benchReplaceSink = Replace(doc)
	}
}
