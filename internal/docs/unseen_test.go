package docs

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
)

// diffOf 是一个读好了 old → nw 的 Diff 标签。
func diffOf(ch git.Change, old, nw string) *Doc {
	d := NewDiff("/r", ch)
	d.ApplyDiff(d.Start(), git.DiffContent{OldName: ch.Path, NewName: ch.Path, Old: []byte(old), New: []byte(nw)}, nil)
	return d
}

// 两边的行里看不出来的改动写成一句；看得出来的什么都不写。
func TestUnseen(t *testing.T) {
	edit := git.Change{Kind: git.Unstaged, Path: "a.txt", Code: 'M'}
	moved := git.Change{Kind: git.Staged, Path: "b.txt", Orig: "a.txt", Code: 'R'}
	copied := git.Change{Kind: git.Staged, Path: "b.txt", Orig: "a.txt", Code: 'C'}
	sides := git.Change{Kind: git.Conflict, Path: "a.txt", Code: 'S'}
	for _, c := range []struct {
		name    string
		ch      git.Change
		old, nw string
		want    string
	}{
		{"改了字", edit, "a\nb\n", "a\nc\n", ""},
		{"新文件", edit, "", "a\r\nb", ""},
		{"换行符", edit, "a\r\nb\r\n", "a\nb\n", "换行符从 CRLF 改成了 LF · 文字没有变"},
		{"换行符和字", edit, "a\nb\n", "a\r\nc\r\n", "换行符从 LF 改成了 CRLF"},
		{"几行的换行符", edit, "a\nb\nc\n", "a\nb\r\nc\n", "有几行的换行符变了 · 文字没有变"},
		{"去掉末尾的换行", edit, "a\nb\n", "a\nb", "末尾的换行去掉了"},
		{"加上末尾的换行", edit, "a\nb", "a\nb\n", "末尾加上了换行"},
		{"BOM", edit, "a\n", "\xef\xbb\xbfa\n", "编码从 UTF-8 改成了 UTF-8 BOM · 文字没有变"},
		{"改名", moved, "a\n", "a\n", "从 a.txt 改名 · 内容没有变"},
		{"改名又改字", moved, "a\nb\nc\n", "a\nb\nd\n", "从 a.txt 改名"},
		{"复制", copied, "a\n", "a\n", "从 a.txt 复制 · 内容没有变"},
		{"改名的空文件", moved, "", "", "从 a.txt 改名"},
		{"空文件", edit, "", "", ""},
		{"冲突的两边", sides, "a\r\nb\r\n", "a\nb", "换行符不同：左边 CRLF，右边 LF · 只有左边末尾有换行"},
		{"改名、几行的换行符", moved, "a\nb\nc\n", "a\nb\r\nc\n", "从 a.txt 改名 · 有几行的换行符变了 · 文字没有变"},
		{"冲突的两边只差换行符", sides, "a\r\nb\r\n", "a\nb\n", "换行符不同：左边 CRLF，右边 LF · 两边的文字一样"},
		{"冲突的两边差几行换行符", sides, "a\nb\nc\n", "a\nb\r\nc\n", "有几行的换行符不同 · 两边的文字一样"},
		{"冲突的两边一样", sides, "a\n", "a\n", "两边的内容一样"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got, spaces := diffOf(c.ch, c.old, c.nw).Unseen(); got != c.want || spaces {
				t.Errorf("Unseen() = %q %v，想要 %q", got, spaces, c.want)
			}
		})
	}
}

// 权限变了：内容一样时才说得出来。
func TestUnseenMode(t *testing.T) {
	d := NewDiff("/r", git.Change{Kind: git.Unstaged, Path: "run.sh", Code: 'M'})
	d.ApplyDiff(d.Start(), git.DiffContent{Old: []byte("a\n"), New: []byte("a\n"), OldMode: "644", NewMode: "755"}, nil)
	if got, _ := d.Unseen(); got != "权限从 644 改成了 755 · 内容没有变" {
		t.Error(got)
	}
	d.ApplyDiff(d.Start(), git.DiffContent{OldMode: "644", NewMode: "755"}, nil)
	if got, _ := d.Unseen(); got != "权限从 644 改成了 755" || !d.DiffEmpty() {
		t.Error("空文件：", got, d.DiffEmpty())
	}
}

// 只有行首行尾的空白不同，又忽略着它们：说出来，给“显示空白改动”；不忽略时改动就在眼前。
func TestUnseenSpaces(t *testing.T) {
	d := diffOf(git.Change{Kind: git.Unstaged, Path: "a.go", Code: 'M'}, "a\n\tb\n", "a\n\t\tb\n")
	if got, spaces := d.Unseen(); got != "" || spaces {
		t.Error("没忽略空白时也说了：", got)
	}
	d.DiffModel.Trim = true
	if got, spaces := d.Unseen(); got != "只有行首行尾的空白不同，现在没有显示" || !spaces {
		t.Error(got, spaces)
	}
	d = diffOf(git.Change{Kind: git.Unstaged, Path: "a.go", Code: 'M'}, "a\nx\n", "a\ny\n")
	if d.DiffModel.Trim = true; d.DiffModel.Hunks() == nil {
		t.Fatal("没有改动")
	}
	if got, spaces := d.Unseen(); got != "" || spaces {
		t.Error("有别的改动时也说了：", got)
	}
}

// 加了几行、删了几行和 git 数的一样：带着换行比每一行，对上的（不在改动里的）两行换行也一样才算没变。
func TestStatsLikeGit(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	some := func() string {
		var b strings.Builder
		for range rnd.IntN(6) {
			b.WriteString([]string{"a", "b", "c", ""}[rnd.IntN(4)] + "\n")
		}
		return b.String() + []string{"", "", "a", "b"}[rnd.IntN(4)]
	}
	for range 5000 {
		old, nw := some(), some()
		m := newDiffModel(text.NewBuffer(old), text.NewBuffer(nw), nil)
		ol, nl := textenc.SplitLines(old), textenc.SplitLines(nw)
		wantAdd, wantDel := strings.Count(nw, "\n"), strings.Count(old, "\n") // git 的行：最后一行没有换行的也是一行
		if ol[len(ol)-1] != "" {
			wantDel++
		}
		if nl[len(nl)-1] != "" {
			wantAdd++
		}
		oi, ni := 0, 0
		same := func(to int) {
			for ; oi < to; oi, ni = oi+1, ni+1 {
				if ol[oi] != "" && ol[oi] == nl[ni] {
					wantAdd, wantDel = wantAdd-1, wantDel-1
				}
			}
		}
		for _, h := range m.Hunks() {
			same(h.OldStart)
			oi, ni = h.OldEnd, h.NewEnd
		}
		same(len(ol))
		if add, del := m.Stats(); add != wantAdd || del != wantDel {
			t.Fatalf("%q → %q：+%d −%d，想要 +%d −%d（%v）", old, nw, add, del, wantAdd, wantDel, m.Hunks())
		}
	}
}
