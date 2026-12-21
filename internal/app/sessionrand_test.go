package app

import (
	"fmt"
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

// 随便开标签、分屏、拖、再开一份、换编码、关掉重开：每一步之后组和标签都说得通（一个标签只在一组里、没有空的组、
// 有键盘的组在树里），存会话再打开和存之前一样：分法、每组的标签和当前的、固定、十六进制、编码、光标在哪行。
func TestSessionRandom(t *testing.T) {
	for seed := range uint64(4) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { sessionRandom(t, rand.New(rand.NewPCG(seed, 3))) })
	}
}

func sessionRandom(t *testing.T, rng *rand.Rand) {
	root, ws := testutil.TempRepo(t)
	outside := filepath.Join(t.TempDir(), "out.txt")
	for p, s := range map[string]string{filepath.Join(root, "bin.dat"): "\x00\x01\x02bin\x00", filepath.Join(root, "x.go"): "package x\n\nfunc f() {}\n", outside: "外\n面\n的\n"} {
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	head := strings.TrimSpace(testutil.GitOut(t, root, "rev-parse", "HEAD"))
	stateDir := t.TempDir()
	a, wait := newTestAppIn(t, ws, stateDir)
	t.Cleanup(func() { a.Close() })
	var log []string
	dump := func() string {
		var b strings.Builder
		var walk func(n *EdNode, in string)
		walk = func(n *EdNode, in string) {
			if n.Leaf == nil {
				fmt.Fprintf(&b, "%s左右 %v %.2f\n", in, n.Row, n.Ratio)
				walk(n.A, in+"  ")
				walk(n.B, in+"  ")
				return
			}
			ds, sel := a.Ed().GroupDocs(n.Leaf)
			fmt.Fprintf(&b, "%s组 键盘 %v 当前 %d\n", in, n.Leaf == a.Ed().FocusedGroup(), sel)
			for _, d := range ds {
				k, line := d.Key(), -1
				k.Copy = 0 // 第几份会重排，看不出来
				if d.Buf != nil {
					line = d.CaretPos().Line
				}
				fmt.Fprintf(&b, "%s - %v 固定 %v 十六进制 %v 编码 %q 行 %d 说明 %q\n", in, k, d.Pinned, d.Hex, d.ForcedEnc, line, d.Info)
			}
		}
		walk(a.Ed().Editors(), "")
		return b.String()
	}
	check := func() {
		t.Helper()
		wait("读完", func() bool {
			return !slices.ContainsFunc(a.Ed().AllDocs(), func(d *docs.Doc) bool { return d.Loading })
		})
		keys := map[docs.Key]bool{}
		for _, g := range a.Ed().Groups() {
			ds, sel := a.Ed().GroupDocs(g)
			if len(ds) == 0 && a.Ed().Split() || sel >= len(ds) || sel < 0 && len(ds) > 0 {
				t.Fatalf("一组 %d 个标签，当前 %d\n%s\n%s", len(ds), sel, strings.Join(log, "\n"), dump())
			}
			for _, d := range ds {
				if keys[d.Key()] {
					t.Fatalf("%v 有两个\n%s\n%s", d.Key(), strings.Join(log, "\n"), dump())
				}
				keys[d.Key()] = true
			}
		}
		if !slices.Contains(a.Ed().Groups(), a.Ed().FocusedGroup()) {
			t.Fatalf("有键盘的组不在树里\n%s", strings.Join(log, "\n"))
		}
	}
	step := func() string {
		ed, r := a.Ed(), a.Ws.Repos[0]
		all, gs := ed.AllDocs(), ed.Groups()
		file := []string{"a.txt", "README.md", "u.txt", "bin.dat", "x.go"}[rng.IntN(5)]
		op := rng.IntN(22)
		if op < 4 || len(all) == 0 {
			ed.OpenFile(r, file, rng.IntN(2) == 0)
			return "打开 " + file
		}
		d, g, side := all[rng.IntN(len(all))], gs[rng.IntN(len(gs))], SideCenter+Side(rng.IntN(5))
		name := d.Title
		switch op {
		case 4:
			ed.OpenDiff(r, git.Change{Kind: git.Unstaged, Path: "a.txt", Code: 'M'}, rng.IntN(2) == 0)
			return "Diff"
		case 5:
			ed.OpenVersion(r, git.Change{Kind: git.InCommit, Commit: head, Path: "a.txt", Code: 'M'})
			return "历史版本"
		case 6:
			ed.OpenPath(outside)
			return "仓库外的"
		case 7, 8, 9:
			ed.DropDoc(d, g, side)
			return fmt.Sprintf("拖 %s 到第 %d 组的 %d", name, slices.Index(gs, g), side)
		case 10:
			ed.DropOnTab(d, all[rng.IntN(len(all))])
			return "拖到标签上 " + name
		case 11:
			ds, _ := ed.GroupDocs(g)
			ed.SelectIn(g, rng.IntN(len(ds)))
			return "切标签"
		case 12:
			ed.FocusGroup(g)
			return "切组"
		case 13:
			ed.CloseDoc(d)
			return "关 " + name
		case 14, 15:
			ed.OpenMirror(d)
			return "再开一份 " + name
		case 16:
			if a.MD().CanHex(d) {
				a.MD().SetHex(d, !d.Hex)
			}
			return "十六进制 " + name
		case 17:
			ed.PinTab(d)
			return "固定 " + name
		case 18:
			ed.ReopenClosed()
			return "重新打开关掉的"
		case 19:
			if d.Buf != nil {
				d.GoTo(text.Pos{Line: rng.IntN(d.Buf.LineCount())})
			}
			return "光标 " + name
		case 20:
			if d.IsFile() && !d.Hex && d.Buf != nil {
				ed.ReopenWithEncoding(d, textenc.GB18030)
			}
			return "换编码 " + name
		}
		if rng.IntN(3) == 0 {
			ed.MergeGroups()
			return "合并组"
		}
		ed.Back()
		return "后退"
	}
	for range 3 {
		for range 14 {
			log = append(log, step())
			check()
		}
		before := dump()
		a.Flush()
		a.Close()
		a, wait = newTestAppIn(t, ws, stateDir)
		a.Space().restoreTabs()
		log = append(log, "存、重开")
		check()
		if after := dump(); after != before {
			t.Fatalf("%s\n存之前\n%s\n重开\n%s", strings.Join(log, "\n"), before, after)
		}
	}
}
