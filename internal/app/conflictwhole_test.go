package app

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
)

// wholeApp 是停在合并里的一个仓库，file 的冲突已经在眼前；beat 画一帧再等到 ok。
func wholeApp(t *testing.T, repo *testutil.Repo, op git.Ongoing) (a *App, r *Repo, d *docs.Doc, beat func(string, func() bool)) {
	t.Helper()
	a, r, wait := ongoingApp(t, repo, op)
	d = a.Ops().OpenConflict(r, r.Status.Changes[0], true)
	beat = func(what string, ok func() bool) {
		t.Helper()
		wait(what, func() bool { a.BeginFrame(); return ok() })
	}
	beat("看清是哪一种", func() bool { return !d.Loading && a.Ops().WholeOf(d).Kind != WholeLook })
	return a, r, d, beat
}

func dot(c color.Color) string {
	im := image.NewRGBA(image.Rect(0, 0, 4, 4))
	im.Set(1, 1, c)
	var b bytes.Buffer
	if err := png.Encode(&b, im); err != nil {
		panic(err)
	}
	return b.String()
}

// 一边删了、一边改了：说得出是哪边删的。保留不问；删除先问，取消了不动；两样都算解决了，标签留在原处。
func TestKeepOrDrop(t *testing.T) {
	for _, c := range []struct {
		name, ours, theirs string
		lost               ConflictSide
		drop               bool
	}{
		{"他们删了，保留", "1\n我的\n", "", InSide, false},
		{"他们删了，删除", "1\n我的\n", "", InSide, true},
		{"我们删了，保留", "", "1\n他们的\n", HeadSide, false},
		{"我们删了，删除", "", "1\n他们的\n", HeadSide, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			repo := testutil.ConflictRepo(t, "c", "c.txt", "1\n2\n", c.ours, c.theirs)
			a, r, d, beat := wholeApp(t, repo, git.Merging)
			if got := a.Ops().WholeOf(d); got != (Whole{Kind: WholeOne, Lost: c.lost}) {
				t.Fatalf("是 %+v", got)
			}
			if st := a.Ops().OngoingStep(r, nil); st.Kind != StepKeep || a.Ops().PrimaryStep(r, nil) || !a.Ops().PrimaryStep(r, d) {
				t.Errorf("横幅上不该有主按钮：%+v", st)
			}
			if !c.drop {
				a.Ops().KeepFile(r, "c.txt")
			} else {
				a.Ops().DropFile(r, "c.txt")
				if ask := a.Win().Confirming(); ask == nil || !strings.Contains(ask.Title, "c.txt") {
					t.Fatalf("删除没问：%+v", ask)
				}
				a.Win().Cancel()
				if r.Ops.Busy != "" || r.Status.Conflicts != 1 {
					t.Fatal("取消了还是动了")
				}
				a.Ops().DropFile(r, "c.txt")
				a.Win().Accept()
			}
			beat("解决了", func() bool { return idle(r)() && r.Status.Conflicts == 0 })
			if a.Win().Confirming() != nil {
				t.Error("保留不用问")
			}
			_, err := os.Stat(filepath.Join(r.Root, "c.txt"))
			if gone := os.IsNotExist(err); gone != c.drop || a.Ops().ConflictDropped(d) != c.drop {
				t.Errorf("文件没了 %v，记着删掉了 %v，应为 %v", gone, a.Ops().ConflictDropped(d), c.drop)
			}
			if a.Ed().CurrentDoc() != d || !a.Ops().ConflictDone(d) {
				t.Error("标签应留在原处，冲突条接着说下一步")
			}
		})
	}
}

// 只有一边有的文件在工作区里又被删了：保留是从有它的那边拿出来；删除没什么可丢，不问。
func TestKeepGone(t *testing.T) {
	setup := func() (*App, *Repo, *docs.Doc, func(string, func() bool)) {
		repo := testutil.ConflictRepo(t, "c", "c.txt", "1\n2\n", "", "1\n他们的\n")
		if err := os.Remove(filepath.Join(repo.Root, "c.txt")); err != nil {
			t.Fatal(err)
		}
		return wholeApp(t, repo, git.Merging)
	}
	a, r, d, beat := setup()
	if d.IsFile() || a.Ops().WholeOf(d).Kind != WholeOne {
		t.Fatalf("应是它的 Diff，说只有一边有：%+v", a.Ops().WholeOf(d))
	}
	a.Ops().KeepFile(r, "c.txt")
	beat("拿出来了", func() bool { return idle(r)() && r.Status.Conflicts == 0 })
	if b, err := os.ReadFile(filepath.Join(r.Root, "c.txt")); err != nil || string(b) != "1\n他们的\n" {
		t.Errorf("拿出来的是 %q %v", b, err)
	}

	a, r, _, beat = setup()
	a.Ops().DropFile(r, "c.txt")
	if a.Win().Confirming() != nil {
		t.Error("本来就没有了，不用问")
	}
	beat("删掉了", func() bool { return idle(r)() && r.Status.Conflicts == 0 })
}

// 两边都改了、没有标记的（图片、二进制）：来回换，标签跟着换，一直还算冲突；标记不问。手工改过的换掉之前先问。
func TestTakeSide(t *testing.T) {
	for _, c := range []struct {
		name, file, base, ours, theirs string
		kind                           WholeKind
	}{
		{"图片", "logo.png", dot(color.Black), dot(color.White), dot(color.RGBA{255, 0, 0, 255}), WholeImage},
		{"二进制", "c.bin", "1\x00\n2\n", "1\x00\n我的\n", "1\x00\n他们的\n", WholeBinary},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, r, d, beat := wholeApp(t, testutil.ConflictRepo(t, "c", c.file, c.base, c.ours, c.theirs), git.Merging)
			full := filepath.Join(r.Root, c.file)
			is := func(now ConflictSide) func() bool {
				return func() bool {
					w := a.Ops().WholeOf(d)
					return idle(r)() && w.Kind == c.kind && w.Now == now && r.Status.Conflicts == 1
				}
			}
			beat("停下时是我们的", is(HeadSide))
			for _, side := range []ConflictSide{InSide, HeadSide, InSide} {
				a.Ops().TakeSide(r, c.file, side)
				beat("换过去", is(side))
				want := map[ConflictSide]string{HeadSide: c.ours, InSide: c.theirs}[side]
				if b, _ := os.ReadFile(full); string(b) != want {
					t.Fatalf("换成 %v 以后磁盘上是 %q", side, b)
				}
				if d.Image != nil && string(d.Image.Data) != want {
					t.Error("标签里的图没跟着换")
				}
			}
			if a.Win().Confirming() != nil || a.Said().Text != "" {
				t.Errorf("来回换不用问、眼前的也不用说：%q", a.Said().Text)
			}

			if err := os.WriteFile(full, []byte(c.base+"手工"), 0o644); err != nil {
				t.Fatal(err)
			}
			a.Ops().TakeSide(r, c.file, HeadSide)
			beat("先问", func() bool { return a.Win().Confirming() != nil })
			a.Win().Cancel()
			if b, _ := os.ReadFile(full); string(b) != c.base+"手工" {
				t.Error("取消了还是盖掉了")
			}
			a.Ops().TakeSide(r, c.file, HeadSide)
			beat("再问", func() bool { return a.Win().Confirming() != nil })
			a.Win().Accept()
			beat("换回来了", is(HeadSide))

			a.Ops().MarkResolved(d)
			beat("标记了", func() bool { return idle(r)() && r.Status.Conflicts == 0 })
			if a.Win().Confirming() != nil {
				t.Error("标记不用再问")
			}
		})
	}
}

// 有标记的文件从右键菜单整个换成一边：git 写的标记不算手工改过，不问；编辑器里没保存的、磁盘上手工改过的先问。
// 不在眼前的说一声，能接着标记为已解决。
func TestTakeSideText(t *testing.T) {
	a, r, wait := ongoingApp(t, testutil.ConflictsRepo(t, "c", "a.txt", "b.txt"), git.Merging)
	read := func(rel string) string {
		b, _ := os.ReadFile(filepath.Join(r.Root, rel))
		return string(b)
	}
	a.Ops().TakeSide(r, "a.txt", InSide)
	wait("换了", func() bool { return idle(r)() && read("a.txt") == "1\n他们的\n3\n" })
	if s := a.Said(); s.Text != "a.txt 换成了 feature 的" || s.Action != "标记为已解决" {
		t.Errorf("说的是 %+v", s)
	}
	a.TakeSaid()
	a.Ops().MarkResolvedPath(r, "a.txt")
	wait("标记了", func() bool { return idle(r)() && r.Status.Conflicts == 1 })

	d := a.Ed().OpenFile(r, "b.txt", true)
	wait("读文件", func() bool { return d.Buf != nil && !d.Loading })
	a.Ops().ResolveConflict(d, 0, docs.TakeOurs) // 只在编辑器里，没保存
	if !d.Modified() {
		t.Fatal("应有没保存的")
	}
	a.Ops().TakeSide(r, "b.txt", InSide)
	wait("先问", func() bool { return a.Win().Confirming() != nil })
	a.Win().Accept()
	wait("标签也换了", func() bool { return idle(r)() && !d.Loading && !d.Modified() && d.Buf.String() == "1\n他们的\n3\n" })
	wait("说得出是哪边的", func() bool { a.BeginFrame(); return a.Ops().WholeOf(d).Now == InSide })
	a.TakeSaid()
	a.Ops().TakeSide(r, "b.txt", InSide)
	wait("已经是了", func() bool { return a.Said().Kind == SayingNot })
}

// 变基时 HEAD 那边是上游：两边叫什么跟着反过来，--ours 换出来的仍是 HEAD 那边的。
func TestTakeSideRebase(t *testing.T) {
	a, r, wait := ongoingApp(t, testutil.RebaseRepo(t, "rebase"), git.Rebasing)
	if head, in := ConflictNames(r); head != "main" || in != "topic" {
		t.Fatalf("HEAD 那边 %q，合进来的 %q", head, in)
	}
	rel := r.Status.Changes[0].Path
	want, err := git.Run(r.Root, "show", ":2:"+rel)
	if err != nil {
		t.Fatal(err)
	}
	a.Ops().TakeSide(r, rel, HeadSide)
	wait("换了", func() bool {
		b, _ := os.ReadFile(filepath.Join(r.Root, rel))
		return idle(r)() && bytes.Equal(b, want)
	})
	if s := a.Said(); !strings.HasSuffix(s.Text, "换成了 main 的") {
		t.Errorf("说的是 %q", s.Text)
	}
}

// 两边各改了名：原来的名字哪边都没有，直接标记就行；新名字各只有一边有。
func TestBothMoved(t *testing.T) {
	repo := testutil.NewRepo(t, "moved")
	repo.Write("a.txt", "1\n2\n3\n4\n5\n6\n")
	repo.Commit("init")
	repo.Git("switch", "-q", "-c", "feature")
	repo.Git("mv", "a.txt", "theirs.txt")
	repo.Commit("他们的")
	repo.Git("switch", "-q", "main")
	repo.Git("mv", "a.txt", "ours.txt")
	repo.Commit("我们的")
	repo.GitFails("merge", "feature")

	a, r, wait := ongoingApp(t, repo, git.Merging)
	for rel, want := range map[string]Whole{
		"a.txt":      {Kind: WholeNone},
		"ours.txt":   {Kind: WholeOne, Lost: InSide, Moved: true},
		"theirs.txt": {Kind: WholeOne, Lost: HeadSide, Moved: true},
	} {
		ch, _ := conflictAtPath(r, rel)
		d := a.Ops().OpenConflict(r, ch, true)
		wait(rel, func() bool { a.BeginFrame(); return !d.Loading })
		if got := a.Ops().WholeOf(d); got != want {
			t.Errorf("%s: %+v，应为 %+v", rel, got, want)
		}
	}
	a.Ops().MarkResolvedPath(r, "a.txt")
	wait("原来的名字", func() bool { return idle(r)() && r.Status.Conflicts == 2 })
	a.Ops().TakeSide(r, "theirs.txt", HeadSide) // 那一边没有它：就是删掉，先问
	if a.Win().Confirming() == nil {
		t.Fatal("没问")
	}
	a.Win().Accept()
	wait("删了", func() bool { return idle(r)() && r.Status.Conflicts == 1 })
	a.Ops().KeepFile(r, "ours.txt")
	wait("留下", func() bool { return idle(r)() && r.Status.Conflicts == 0 })
	if a.Win().Confirming() != nil {
		t.Error("多问了")
	}
}

// 两边都有的文件在工作区里没有了：标记就是删掉它，照样先问；换成一边的是把它拿回来。
func TestMissingBoth(t *testing.T) {
	repo := testutil.ConflictRepo(t, "c", "c.txt", "1\n2\n", "1\n我的\n", "1\n他们的\n")
	if err := os.Remove(filepath.Join(repo.Root, "c.txt")); err != nil {
		t.Fatal(err)
	}
	a, r, d, beat := wholeApp(t, repo, git.Merging)
	if got := a.Ops().WholeOf(d).Kind; got != WholeMissing {
		t.Fatalf("是 %v", got)
	}
	a.Ops().MarkResolved(d)
	beat("问", func() bool { return a.Win().Confirming() != nil })
	if ask := a.Win().Confirming(); ask.Button != "按删除提交" {
		t.Errorf("按钮 %q", ask.Button)
	}
	a.Win().Cancel()
	a.Ops().TakeSide(r, "c.txt", HeadSide)
	beat("拿回来了", func() bool {
		b, _ := os.ReadFile(filepath.Join(r.Root, "c.txt"))
		return idle(r)() && string(b) == "1\n我的\n" && r.Status.Conflicts == 1
	})
}
