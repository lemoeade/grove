package git

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func benchStatusData(n int) []byte {
	var b bytes.Buffer
	b.Grow(n * 140)
	b.WriteString("# branch.oid 0123456789abcdef0123456789abcdef01234567\x00")
	b.WriteString("# branch.head main\x00")
	b.WriteString("# branch.upstream origin/main\x00")
	b.WriteString("# branch.ab +3 -1\x00")
	const shaA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const shaB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	const shaC = "cccccccccccccccccccccccccccccccccccccccc"
	for i := range n {
		switch i % 20 {
		case 0, 1: // 重命名（2 RM / 2 R.）
			xy := "RM"
			if i%40 == 0 {
				xy = "R."
			}
			fmt.Fprintf(&b, "2 %s N... 100644 100644 100644 %s %s R100 internal/pkg_%02d/new_%04d.go\x00internal/pkg_%02d/old_%04d.go\x00",
				xy, shaA, shaB, i%50, i, i%50, i)
		case 2: // 冲突（u UU）
			fmt.Fprintf(&b, "u UU N... 100644 100644 100644 100644 %s %s %s internal/pkg_%02d/conflict_%04d.go\x00",
				shaA, shaB, shaC, i%50, i)
		case 3, 4, 5: // 未跟踪（含目录）
			if i%60 == 3 {
				fmt.Fprintf(&b, "? untracked_dir_%04d/\x00", i)
			} else {
				fmt.Fprintf(&b, "? internal/pkg_%02d/untracked_%04d.go\x00", i%50, i)
			}
		default: // 普通变更（.M / M. / MM / 子模块）
			xy := ".M"
			sub := "N..."
			switch i % 7 {
			case 0:
				xy = "M."
			case 1:
				xy = "MM"
			case 2:
				sub = "SC.U"
			}
			fmt.Fprintf(&b, "1 %s %s 100644 100644 100644 %s %s internal/pkg_%02d/file_%04d.go\x00",
				xy, sub, shaA, shaB, i%50, i)
		}
	}
	return b.Bytes()
}

func BenchmarkParseStatus_5000(b *testing.B) {
	data := benchStatusData(5000)
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		st := parseStatus(data)
		if st.Count != 5000 {
			b.Fatalf("count = %d", st.Count)
		}
	}
}

func benchBlameData(lines, commits int) []byte {
	var b bytes.Buffer
	b.Grow(lines * 130)
	hashes := make([]string, commits)
	for i := range commits {
		if i == commits-1 {
			hashes[i] = ZeroHash
		} else {
			hashes[i] = fmt.Sprintf("%040x", i+1)
		}
	}
	authors := []string{"Alice Chen", "Bob Smith", "Charlie Wu", "Diana Patel", "Eve Lin", "Frank Zhao", "Grace Kim", "Henry Park"}
	emails := []string{"alice@example.com", "bob@example.com", "charlie@example.com", "diana@example.com", "eve@example.com", "frank@example.com", "grace@example.com", "henry@example.com"}
	tzs := []string{"+0800", "-0500", "+0000"}
	seen := make([]bool, commits)
	const srcLine = "\t\tif err := processItem(ctx, item, opts); err != nil { return err }\n"
	for i := range lines {
		ci := (i / 20) % commits
		if i%37 == 0 {
			ci = (i * 7) % commits
		}
		h := hashes[ci]
		if !seen[ci] {
			seen[ci] = true
			a := authors[ci%len(authors)]
			e := emails[ci%len(emails)]
			tz := tzs[ci%len(tzs)]
			if h == ZeroHash {
				a = "Not Committed Yet"
				e = "not.committed.yet"
			}
			fmt.Fprintf(&b, "%s %d %d 1\n", h, i+1, i+1)
			fmt.Fprintf(&b, "author %s\n", a)
			fmt.Fprintf(&b, "author-mail <%s>\n", e)
			fmt.Fprintf(&b, "author-time %d\n", 1700000000+int64(ci)*3600)
			fmt.Fprintf(&b, "author-tz %s\n", tz)
			fmt.Fprintf(&b, "committer %s\n", a)
			fmt.Fprintf(&b, "committer-mail <%s>\n", e)
			fmt.Fprintf(&b, "committer-time %d\n", 1700000000+int64(ci)*3600)
			fmt.Fprintf(&b, "committer-tz %s\n", tz)
			fmt.Fprintf(&b, "summary feat(core): update handler #%d for batch processing\n", ci)
			if ci > 0 && h != ZeroHash {
				fmt.Fprintf(&b, "previous %s internal/core/handler.go\n", hashes[ci-1])
			} else if ci == 0 {
				b.WriteString("boundary\n")
			}
			b.WriteString("filename internal/core/handler.go\n")
			b.WriteString(srcLine)
		} else {
			fmt.Fprintf(&b, "%s %d %d\n", h, i+1, i+1)
			b.WriteString(srcLine)
		}
	}
	return b.Bytes()
}

func BenchmarkParseBlame_10000(b *testing.B) {
	data := benchBlameData(10000, 500)
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		bl, err := ParseBlame(data)
		if err != nil || len(bl.Lines) != 10000 {
			b.Fatalf("lines=%d err=%v", len(bl.Lines), err)
		}
	}
}

func benchLogData(n int) []byte {
	var b bytes.Buffer
	b.Grow(n * 260)
	unixDate := strings.Contains(logFormat, "%at")
	authors := []string{"Alice Chen", "Bob Smith", "Charlie Wu", "Diana Patel", "Eve Lin", "Frank Zhao"}
	emails := []string{"alice@example.com", "bob@example.com", "charlie@example.com", "diana@example.com", "eve@example.com", "frank@example.com"}
	for i := range n {
		h := fmt.Sprintf("%040x", i+1)
		sh := h[:7]
		var parents string
		switch {
		case i == n-1:
			parents = ""
		case i%7 == 0 && i+2 < n:
			parents = fmt.Sprintf("%040x %040x", i+2, i+3)
		default:
			parents = fmt.Sprintf("%040x", i+2)
		}
		var dateStr string
		if unixDate {
			dateStr = fmt.Sprintf("%d", 1760000000-int64(i)*1800)
		} else {
			dateStr = "2026-10-01T09:30:00+08:00"
		}
		var refs string
		switch i {
		case 0:
			refs = "HEAD -> main, origin/main, origin/HEAD"
		case 15:
			refs = "tag: v1.4.0, release/1.4"
		case 40:
			refs = "origin/feat/perf"
		}
		var body string
		switch i % 10 {
		case 0:
			body = "Refactor hot path to avoid extra allocations.\n\nCo-Authored-By: Claude <noreply@anthropic.com>\n"
		case 3:
			body = "Detailed explanation of the change across modules.\nTested with race detector.\n"
		case 7:
			body = "Pair programming session.\n\nCo-authored-by: Bob Smith <bob@example.com>\nCo-authored-by: Codex <codex@openai.com>\n"
		}
		fmt.Fprintf(&b, "%s\x1f%s\x1f%s\x1f%s\x1f%s\x1f%s\x1f%s\x1ffix(git): optimize commit #%d parsing\x1f%s\x00",
			h, sh, parents, authors[i%len(authors)], emails[i%len(emails)], dateStr, refs, i, body)
	}
	return b.Bytes()
}

func BenchmarkParseLog_500(b *testing.B) {
	data := benchLogData(500)
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		cs := parseLog(data)
		if len(cs) != 500 {
			b.Fatalf("commits = %d", len(cs))
		}
	}
}

func benchDiffTreeData(n int) []byte {
	var b bytes.Buffer
	b.Grow(n * 180)
	const shaA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const shaB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	// --raw 段
	for i := range n {
		switch i % 10 {
		case 0: // 重命名
			fmt.Fprintf(&b, ":100644 100644 %s %s R100\x00internal/pkg_%02d/old_%04d.go\x00internal/pkg_%02d/new_%04d.go\x00",
				shaA, shaB, i%40, i, i%40, i)
		case 1: // 新增
			fmt.Fprintf(&b, ":000000 100644 %s %s A\x00internal/pkg_%02d/add_%04d.go\x00",
				ZeroHash, shaB, i%40, i)
		case 2: // 删除
			fmt.Fprintf(&b, ":100644 000000 %s %s D\x00internal/pkg_%02d/del_%04d.go\x00",
				shaA, ZeroHash, i%40, i)
		default: // 修改
			fmt.Fprintf(&b, ":100644 100644 %s %s M\x00internal/pkg_%02d/file_%04d.go\x00",
				shaA, shaB, i%40, i)
		}
	}
	// --numstat 段（与 --raw 同顺序）
	for i := range n {
		switch i % 10 {
		case 0:
			fmt.Fprintf(&b, "5\t3\t\x00internal/pkg_%02d/old_%04d.go\x00internal/pkg_%02d/new_%04d.go\x00",
				i%40, i, i%40, i)
		case 1:
			fmt.Fprintf(&b, "42\t0\tinternal/pkg_%02d/add_%04d.go\x00", i%40, i)
		case 2:
			fmt.Fprintf(&b, "0\t19\tinternal/pkg_%02d/del_%04d.go\x00", i%40, i)
		case 5: // 二进制
			fmt.Fprintf(&b, "-\t-\tinternal/pkg_%02d/file_%04d.go\x00", i%40, i)
		default:
			fmt.Fprintf(&b, "%d\t%d\tinternal/pkg_%02d/file_%04d.go\x00", (i%30)+1, (i%12)+1, i%40, i)
		}
	}
	return b.Bytes()
}

func BenchmarkParseDiffTree_2000(b *testing.B) {
	data := benchDiffTreeData(2000)
	from := "1111111111111111111111111111111111111111"
	to := "2222222222222222222222222222222222222222"
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		fs := parseDiffTree(data, from, to)
		if len(fs) != 2000 {
			b.Fatalf("files = %d", len(fs))
		}
	}
}

func benchFileData(lines int) (old, nw []byte) {
	var a, c bytes.Buffer
	a.Grow(lines * 52)
	c.Grow(lines * 52)
	for i := range lines {
		line := fmt.Sprintf("func handler_%05d(x int) int { return x + %05d }\n", i, i)
		a.WriteString(line)
		if i >= 5000 && i < 5005 {
			fmt.Fprintf(&c, "func handler_%05d(x int) int { return x * %05d }\n", i, i+1)
		} else {
			c.WriteString(line)
		}
	}
	return a.Bytes(), c.Bytes()
}

func BenchmarkHunkPatch_10000(b *testing.B) {
	old, nw := benchFileData(10000)
	b.ReportAllocs()
	b.SetBytes(int64(len(old)))
	for b.Loop() {
		staged, ok := ReplaceLines(old, 5000, 5005, nw, 5000, 5005)
		if !ok {
			b.Fatal("ReplaceLines failed")
		}
		patch := HunkPatch("internal/pkg/bigfile.go", old, staged)
		if patch == "" {
			b.Fatal("empty patch")
		}
	}
}
