package app

import (
	"cmp"
	"context"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
)

// 行级暂存的配对规则在临时仓库里走一遍：旧的十行里 3、4 改成 3x、4x、4y（前两行配对，4y 没配对），8 删了。
// 暂存（改索引那份旧的）、取消暂存（改索引那份新的）、丢弃（改工作区）选中不同的行，git apply 之后的结果和手算的一样；
// 只选了没改的行时补丁是空的。
func TestLinesEdits(t *testing.T) {
	join := func(l ...string) string { return strings.Join(l, "\n") + "\n" }
	old := join("1", "2", "3", "4", "5", "6", "7", "8", "9", "10")
	nw := join("1", "2", "3x", "4x", "4y", "5", "6", "7", "9", "10")
	m := &docs.DiffModel{Old: text.NewBuffer(old), New: text.NewBuffer(nw)}
	hunks := m.Hunks()
	if want := []text.DiffHunk{{OldStart: 2, OldEnd: 4, NewStart: 2, NewEnd: 5}, {OldStart: 7, OldEnd: 8, NewStart: 8, NewEnd: 8}}; len(hunks) != 2 || hunks[0] != want[0] || hunks[1] != want[1] {
		t.Fatalf("diff 的块是 %+v，要 %+v", hunks, want)
	}
	newSide := func(a, b int) text.DiffLineRange {
		return text.DiffLineRange{Side: text.DiffNew, Start: a, End: b}
	}
	oldSide := func(a, b int) text.DiffLineRange {
		return text.DiffLineRange{Side: text.DiffOld, Start: a, End: b}
	}

	patchOf := func(t *testing.T, base, other string, sel text.DiffLineRange, toOld bool) string {
		to, ok := git.ReplaceLines([]byte(base), []byte(other), linesEdits(m, sel, toOld)...)
		if !ok {
			t.Fatal("行号超出范围")
		}
		return git.Patch("f.txt", []byte(base), to)
	}
	r := testutil.NewRepo(t, "lines")
	r.Write("f.txt", old)
	r.Commit("初始")
	for _, tc := range []struct {
		name  string
		sel   text.DiffLineRange
		toOld bool
		want  string
	}{
		{"暂存配了对的一行", newSide(3, 3), true, join("1", "2", "3", "4x", "5", "6", "7", "8", "9", "10")},
		{"暂存没配对的一行", newSide(4, 4), true, join("1", "2", "3", "4", "4y", "5", "6", "7", "8", "9", "10")},
		{"暂存整块新的", newSide(2, 4), true, join("1", "2", "3x", "4x", "4y", "5", "6", "7", "8", "9", "10")},
		{"暂存删掉的一行", oldSide(7, 7), true, join("1", "2", "3", "4", "5", "6", "7", "9", "10")},
		{"暂存旧的一边的一行（配了对的）", oldSide(2, 2), true, join("1", "2", "4", "5", "6", "7", "8", "9", "10")},
		{"取消暂存配了对的一行", newSide(3, 3), false, join("1", "2", "3x", "4", "4y", "5", "6", "7", "9", "10")},
		{"取消暂存没配对的一行", newSide(4, 4), false, join("1", "2", "3x", "4x", "5", "6", "7", "9", "10")},
		{"取消暂存删掉的一行", oldSide(7, 7), false, join("1", "2", "3x", "4x", "4y", "5", "6", "7", "8", "9", "10")},
		{"取消暂存旧的一边配了对的一行", oldSide(2, 2), false, join("1", "2", "3", "3x", "4x", "4y", "5", "6", "7", "9", "10")},
		{"取消暂存两块各选一些", newSide(4, 9), false, join("1", "2", "3x", "4x", "5", "6", "7", "9", "10")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := nw
			if tc.toOld {
				base = old
			}
			r.Write("f.txt", base)
			r.Git("add", "f.txt")
			other := old
			if tc.toOld {
				other = nw
			}
			patch := patchOf(t, base, other, tc.sel, tc.toOld)
			if out, err := git.RunOp(context.Background(), r.Root, patch, "apply", "--check", "--cached", "-"); err != nil {
				t.Fatalf("--check: %v\n%s\n补丁:\n%s", err, out, patch)
			}
			if out, err := git.RunOp(context.Background(), r.Root, patch, "apply", "--cached", "-"); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if got := string(git.Blob(r.Root, "", "f.txt")); got != tc.want {
				t.Errorf("索引里是 %q，要 %q\n补丁:\n%s", got, tc.want, patch)
			}
		})
	}

	// 丢弃：工作区（新的）上去掉选中的没配对的那一行
	r.Write("f.txt", nw)
	patch := patchOf(t, nw, old, newSide(4, 4), false)
	if out, err := git.RunOp(context.Background(), r.Root, patch, "apply", "-"); err != nil {
		t.Fatalf("丢弃: %v\n%s", err, out)
	}
	if got, _ := os.ReadFile(filepath.Join(r.Root, "f.txt")); string(got) != join("1", "2", "3x", "4x", "5", "6", "7", "9", "10") {
		t.Errorf("丢弃后工作区是 %q", got)
	}

	// 只选了没改的行
	for _, sel := range []text.DiffLineRange{newSide(0, 1), oldSide(4, 6), newSide(9, 9)} {
		if es := linesEdits(m, sel, true); len(es) != 0 {
			t.Errorf("%+v 选的都是没改的行，却有改动 %+v", sel, es)
		}
	}
}

// 随机的两份文字（三种换行混着、末尾有没有换行）：一块块暂存完和工作区的一样（换行只看认成几行）；
// 从新的一边选中一块两边的全部行取消暂存，那一块回到旧的样子。补丁每次都打得出来的那份全文由 git.Patch 的测试保证。
func TestStageRandomLines(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 21))
	doc := func() string {
		var b strings.Builder
		for range rng.IntN(7) {
			b.WriteString([]string{"a", "b", "c", "", "d"}[rng.IntN(5)] + []string{"\n", "\n", "\r\n", "\r"}[rng.IntN(4)])
		}
		return b.String() + []string{"", "e"}[rng.IntN(2)]
	}
	for i := range 3000 {
		hunksOf := func(old, nw string) []text.DiffHunk { // Diff 标签里的，编辑器里改动标记的（空文件算没有行）
			if i%2 == 0 {
				return (&docs.DiffModel{Old: text.NewBuffer(old), New: text.NewBuffer(nw)}).Hunks()
			}
			return (&docs.HunkTracker{}).Hunks(text.NewBuffer(old), text.NewBuffer(nw))
		}
		old, nw := doc(), doc()
		index := old
		for _, h := range slices.Backward(hunksOf(old, nw)) { // 从后往前，前面几块的行号不变
			d := &docs.Doc{}
			d.Raw, d.Change.Path = [2][]byte{[]byte(index), []byte(nw)}, "f"
			to, ok := git.ReplaceLines(d.Raw[0], likeIndex(d.Raw[0], d.Raw[1]), git.LineEdit{Start: h.OldStart, End: h.OldEnd, From: h.NewStart, To: h.NewEnd})
			if patch, pok := hunkPatch(d, h, true); !ok || !pok || patch == "" {
				t.Fatalf("%q → %q：%+v 没有补丁", index, nw, h)
			}
			index = string(to)
		}
		if textenc.LF(index) != textenc.LF(nw) {
			t.Fatalf("%q → %q：都暂存了是 %q", old, nw, index)
		}

		m := &docs.DiffModel{Old: text.NewBuffer(old), New: text.NewBuffer(nw)}
		for _, h := range hunksOf(old, nw) { // 每一块：取消新的一边全部的行、旧的一边对面空着的行，合起来就是整块取消
			var es []git.LineEdit
			if i%2 == 0 { // 选行只在 Diff 标签里
				es = linesEdits(m, text.DiffLineRange{Side: text.DiffNew, Start: h.NewStart, End: h.NewEnd - 1}, false)
				for hk, rows := range m.Rows() {
					for _, r := range rows {
						if hk == h && r.New < 0 {
							es = append(es, linesEdits(m, text.DiffLineRange{Side: text.DiffOld, Start: r.Old, End: r.Old}, false)...)
						}
					}
				}
				slices.SortStableFunc(es, func(a, b git.LineEdit) int { return cmp.Or(a.Start-b.Start, a.End-b.End) })
			}
			byLines, ok := git.ReplaceLines([]byte(nw), []byte(old), es...)
			whole, _ := git.ReplaceLines([]byte(nw), []byte(old), git.LineEdit{Start: h.NewStart, End: h.NewEnd, From: h.OldStart, To: h.OldEnd})
			if i%2 == 0 && (!ok || string(byLines) != string(whole)) {
				t.Fatalf("%q → %q：%+v 按行取消是 %q，整块取消是 %q", old, nw, h, byLines, whole)
			}
			buf := text.NewBuffer(nw) // 能改的 Diff 里丢弃这一块，改的是缓冲区
			docs.RevertHunk(text.NewBuffer(old), buf, h)
			if textenc.LF(buf.String()) != textenc.LF(string(whole)) {
				t.Fatalf("%q → %q：%+v 丢弃是 %q，取消暂存是 %q", old, nw, h, buf.String(), whole)
			}
		}
	}
}

// 随便选几行，暂存、取消暂存出来的就是画面上那几行换过去的样子：照着一行行（两边对着放的）数一遍，和补丁用的改动一样。
func TestLinesAsDrawn(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 11))
	names := []string{"total", "count", "order", "price"}
	line := func() string {
		n := names[rng.IntN(4)]
		return []string{"", "}", "return " + n, n + " := load(" + names[rng.IntN(4)] + ")", "if " + n + " > 0 {"}[rng.IntN(5)]
	}
	paired := 0
	for range 4000 {
		old, now := []string{"head"}, []string(nil) // 空的全文 ReplaceLines 当一行也没有，另算
		for range 1 + rng.IntN(9) {
			old = append(old, line())
		}
		for _, l := range old { // 删几行、改几行、插几行
			if rng.IntN(4) > 0 {
				now = append(now, l+[]string{"", "", " // new"}[rng.IntN(3)])
			}
			if rng.IntN(4) == 0 {
				now = append(now, line())
			}
		}
		if len(now) == 0 || now[0] == "" {
			continue
		}
		a, b := strings.Join(old, "\n"), strings.Join(now, "\n")
		m := &docs.DiffModel{Old: text.NewBuffer(a), New: text.NewBuffer(b)}
		for _, side := range []text.DiffSide{text.DiffOld, text.DiffNew} {
			for _, toOld := range []bool{true, false} {
				from := rng.IntN(len(now))
				sel := text.DiffLineRange{Side: side, Start: from, End: from + rng.IntN(4)}
				in := func(l int) bool { return l >= sel.Start && l <= sel.End }

				var want []string
				o, n := 0, 0
				put := func(same int) { // 两处之间没改的
					want = append(want, old[o:o+same]...)
					o, n = o+same, n+same
				}
				for h, rows := range m.Rows() {
					put(h.OldStart - o)
					for _, r := range rows {
						if r.Old >= 0 && r.New >= 0 && r.Old-h.OldStart != r.New-h.NewStart {
							paired++
						}
						oldPicked, newPicked := side == text.DiffOld && r.Old >= 0 && in(r.Old), side == text.DiffNew && r.New >= 0 && in(r.New)
						// 旧的一边的行：暂存时选中它就没了、对面换上来它也没了；取消暂存时选中它、对面被选中才回来
						if r.Old >= 0 && (toOld && !oldPicked && !newPicked || !toOld && (oldPicked || newPicked)) {
							want = append(want, old[r.Old])
						}
						if r.New >= 0 && (toOld && newPicked || !toOld && !newPicked) {
							want = append(want, now[r.New])
						}
					}
					o, n = h.OldEnd, h.NewEnd
				}
				put(len(old) - o)

				base, other := a, b
				if !toOld {
					base, other = b, a
				}
				got, ok := git.ReplaceLines([]byte(base), []byte(other), linesEdits(m, sel, toOld)...)
				if w := strings.Join(want, "\n"); !ok || string(got) != w {
					t.Fatalf("%q → %q，选 %+v（暂存 %v）：得到 %q（%v），应为 %q", a, b, sel, toOld, got, ok, w)
				}
			}
		}
	}
	if paired < 200 {
		t.Errorf("只有 %d 对行错开着对上：没试到", paired)
	}
}
