package linediff

import (
	"fmt"
	"strings"
	"testing"
)

// makeBenchLines 生成 n 行贴近真实代码（含缩进、空行、重复大括号与唯一行）的文本。
func makeBenchLines(n int) []string {
	lines := make([]string, n)
	for i := range n {
		switch i % 10 {
		case 0:
			lines[i] = fmt.Sprintf("func handler%d(ctx context.Context, req *Request) error {", i/10)
		case 1:
			lines[i] = fmt.Sprintf("\tval := compute(%d, req.ID)", i)
		case 2:
			lines[i] = "\tif val == 0 {"
		case 3:
			lines[i] = "\t\treturn nil"
		case 4:
			lines[i] = "\t}"
		case 5:
			lines[i] = fmt.Sprintf("\treq.SetField(%d, val)", i)
		case 6:
			lines[i] = "\tif err := req.Validate(); err != nil {"
		case 7:
			lines[i] = fmt.Sprintf("\t\treturn fmt.Errorf(\"step %d: %%w\", err)", i)
		case 8:
			lines[i] = "\t}"
		case 9:
			lines[i] = "}"
		}
	}
	return lines
}

// BenchmarkAlign50k_2Pct 测试 50,000 行文本在 2% 分散改动、2% 局部改动和完全相同下的 Align 性能。
func BenchmarkAlign50k_2Pct(b *testing.B) {
	const total = 50000
	base := makeBenchLines(total)

	scattered := append([]string(nil), base...)
	for i := 0; i < total; i += 50 { // 约 2%（1000 处）分散改动
		scattered[i] = base[i] + " // modified"
	}

	localized := append([]string(nil), base...)
	for i := total/2 - 500; i < total/2+500; i++ { // 中间连续 1000 行（2%）改动
		localized[i] = base[i] + " // localized"
	}

	b.Run("Scattered", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = Align(base, scattered)
		}
	})
	b.Run("Localized", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = Align(base, localized)
		}
	})
	b.Run("Identical", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = Align(base, base)
		}
	})
}

// BenchmarkWordsLongLine 测试行内词级比对在 2 KB 代码长行和 10 KB 压缩单行上的性能。
func BenchmarkWordsLongLine(b *testing.B) {
	var codeA, codeB strings.Builder
	for i := range 60 {
		fmt.Fprintf(&codeA, "item_%d: computeValue(alpha_%d, beta_%d), ", i, i, i)
		if i == 25 || i == 42 {
			fmt.Fprintf(&codeB, "item_%d: computeUpdated(alpha_%d, gamma_%d), ", i, i, i)
		} else {
			fmt.Fprintf(&codeB, "item_%d: computeValue(alpha_%d, beta_%d), ", i, i, i)
		}
	}
	lineA, lineB := codeA.String(), codeB.String()

	var minA, minB strings.Builder
	for i := range 400 {
		fmt.Fprintf(&minA, "a%d=b%d+c%d;", i, i, i)
		if i%3 == 1 {
			fmt.Fprintf(&minB, "x%d=y%d*z%d;", i, i, i)
		} else {
			fmt.Fprintf(&minB, "a%d=b%d+c%d;", i, i, i)
		}
	}
	miniA, miniB := minA.String(), minB.String()

	b.Run("Code2KB", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_, _ = Words(lineA, lineB)
		}
	})
	b.Run("Minified10KB", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_, _ = Words(miniA, miniB)
		}
	})
}

// BenchmarkDiffHunks50k_2Pct 测试 DiffHunks 直接输出改动块（跳过并排 Row 切片）的性能。
func BenchmarkDiffHunks50k_2Pct(b *testing.B) {
	const total = 50000
	base := makeBenchLines(total)

	scattered := append([]string(nil), base...)
	for i := 0; i < total; i += 50 {
		scattered[i] = base[i] + " // modified"
	}

	localized := append([]string(nil), base...)
	for i := total/2 - 500; i < total/2+500; i++ {
		localized[i] = base[i] + " // localized"
	}

	b.Run("Scattered", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = DiffHunks(base, scattered, false)
		}
	})
	b.Run("Localized", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = DiffHunks(base, localized, false)
		}
	})
	b.Run("Identical", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = DiffHunks(base, base, false)
		}
	})
}
