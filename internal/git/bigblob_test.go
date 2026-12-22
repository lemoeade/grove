package git

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// 超过上限的 blob 不整个读进内存：readBlob 收到 limit 字节就停，LoadDiffContent 的每种变更都标 TooLarge。临时仓库。
func TestBigBlobDiff(t *testing.T) {
	t.Parallel()
	r := testutil.NewRepo(t, "big")
	big := strings.Repeat("0123456789abcdef\n", 64<<10) // 1 MB 多
	r.Write("big.txt", big)
	r.Write("small.txt", "a\n")
	r.Commit("init")
	r.Write("big.txt", big+"tail\n")
	r.Git("add", "big.txt")
	r.Write("big.txt", big+"tail\nmore\n")
	head := strings.TrimSpace(r.Git("rev-parse", "HEAD"))

	const limit = 4096
	ctx := context.Background()
	b, err := readBlob(ctx, r.Root, "HEAD:big.txt", limit)
	if !errors.Is(err, errTooLarge) || b != nil {
		t.Fatalf("大 blob：%d 字节，%v", len(b), err)
	}
	if b, err := readBlob(ctx, r.Root, "HEAD:small.txt", limit); err != nil || string(b) != "a\n" {
		t.Fatalf("小 blob：%q，%v", b, err)
	}
	if _, err := readBlob(ctx, r.Root, "HEAD:missing.txt", limit); err == nil || errors.Is(err, errTooLarge) {
		t.Fatalf("不存在的 blob 应报 git 的错：%v", err)
	}
	for _, ch := range []Change{
		{Kind: Staged, Code: 'M', Path: "big.txt"},
		{Kind: Unstaged, Code: 'M', Path: "big.txt"},
		{Kind: Conflict, Code: 'U', Path: "big.txt"},
		{Kind: InCommit, Code: 'A', Path: "big.txt", Commit: head},
	} {
		d, err := LoadDiffContent(ctx, r.Root, ch, limit)
		if err != nil || !d.TooLarge {
			t.Errorf("%v：TooLarge=%v，%v", ch.Kind, d.TooLarge, err)
		}
		if len(d.Old) > limit || len(d.New) > limit {
			t.Errorf("%v：读进了 %d / %d 字节", ch.Kind, len(d.Old), len(d.New))
		}
	}
	d, err := LoadDiffContent(ctx, r.Root, Change{Kind: InCommit, Code: 'A', Path: "small.txt", Commit: head}, limit)
	if err != nil || d.TooLarge || string(d.New) != "a\n" {
		t.Errorf("小文件：%q TooLarge=%v，%v", d.New, d.TooLarge, err)
	}
}
