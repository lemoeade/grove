package ged

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/text"
)

// steadyDiff 是挂着的、右边能改的 Diff：两边各是一个缓冲区，每一行的字都不一样。
type steadyDiff struct {
	*Diff
	tt       *tester
	old, now *text.Buffer
	st       Style
}

func newSteady(old, now []string, unified, wrap bool) *steadyDiff {
	s := &steadyDiff{Diff: NewDiff(), old: text.NewBuffer(strings.Join(old, "\n")), now: text.NewBuffer(strings.Join(now, "\n"))}
	s.SetLayout(layoutOf(unified))
	s.st = Style{Code: DefaultTheme(wui.LightTheme()), Font: wui.Font{Family: "monospace", Size: 13}, Buf: s.now, Wrap: wrap}
	s.tt = mounted(s.Diff, func() Style { s.SetBuffers(s.old, s.now, nil); return s.st }, 1000, 300)
	s.frame()
	return s
}

func (s *steadyDiff) frame() {
	s.Refresh()
	s.tt.Frame()
	s.tt.Frame()
}

// stage 把第 i 处改动搬到旧的一边（暂存），像读回来的那样整份换掉。
func (s *steadyDiff) stage(i int) {
	h, old, now := s.Hunks()[i], text.Lines(s.old), text.Lines(s.now)
	s.old.Reset(strings.Join(slices.Concat(old[:h.OldStart], now[h.NewStart:h.NewEnd], old[h.OldEnd:]), "\n"))
	s.frame()
}

// shown 是露着的每一行（字 → 顶离视图顶多高，旧的一边的前面加「旧 」）；看得见的在 [0, h)。
func (s *steadyDiff) shown() map[string]float32 {
	out := map[string]float32{}
	for i := range s.nrows() {
		r := s.row(i)
		if r.Kind == Fold {
			continue
		}
		y := s.RowTop(i) - s.ScrollY
		if r.New >= 0 {
			out[s.lines[1][r.New]] = y
		}
		if r.Old >= 0 {
			out["旧 "+s.lines[0][r.Old]] = y
		}
	}
	return out
}

func numbered(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprint("第 ", i, " 行")
	}
	return out
}

func near(a, b float32) bool { return a-b < 0.5 && b-a < 0.5 }

// 暂存一块、外面暂存了别的块、右边打字、文件在别处改了：正看着的行还在原来的高度，展开过的还展开，当前那处跟着走。
func TestSteadyView(t *testing.T) {
	old := numbered(200)
	now := slices.Clone(old)
	for _, l := range []int{20, 60, 100, 140, 180} {
		now[l] = fmt.Sprint("改了 ", l)
	}
	for _, unified := range []bool{false, true} {
		open := func(t *testing.T, hunk int) *steadyDiff {
			s := newSteady(old, now, unified, false)
			for i := range s.nrows() { // 第 60、100 处中间那段
				if r := s.row(i); r.Kind == Fold && r.Old == 64 {
					s.Collapse().Expand(i)
					break
				}
			}
			s.HunkNav().GoTo(hunk)
			s.frame()
			return s
		}
		check := func(t *testing.T, s *steadyDiff, line string, y float32) {
			t.Helper()
			if got, ok := s.shown()[line]; !ok || !near(got, y) {
				t.Errorf("%q 从 %v 到了 %v（露着 %v）", line, y, got, ok)
			}
			if _, ok := s.shown()["第 80 行"]; !ok {
				t.Error("展开过的折回去了")
			}
		}
		name := map[bool]string{false: "并排", true: "统一"}[unified]
		t.Run(name+"/暂存这一块", func(t *testing.T) {
			s := open(t, 2)
			y := s.shown()["第 98 行"]
			s.stage(2)
			check(t, s, "第 98 行", y)
			if cur, _ := s.HunkNav().Current(); cur != 2 || s.Hunks()[cur].NewStart != 140 {
				t.Errorf("当前那处该是下一块：%d %v", cur, s.Hunks())
			}
			s.stage(3)
			s.HunkNav().GoTo(2)
			s.frame()
			s.stage(2) // 最后一块：当前那处退到前一块
			if s.HunkNav().cur != 1 {
				t.Errorf("最后一块暂存了，当前那处是 %d", s.HunkNav().cur)
			}
		})
		t.Run(name+"/暂存后看下一块", func(t *testing.T) {
			s := open(t, 1) // 第 60 行；中间展开着，下一处 100 在画面外
			s.stage(1)
			y := s.ScrollY
			s.HunkNav().Show()
			s.frame()
			if s.ScrollY <= y || s.HunkNav().cur != 1 || s.Hunks()[1].NewStart != 100 {
				t.Errorf("没露出来的该滚过去：%v → %v，当前第 %d 处", y, s.ScrollY, s.HunkNav().cur)
			}
			y = s.ScrollY
			s.HunkNav().Show()
			s.frame()
			if s.ScrollY != y {
				t.Errorf("露着的还滚：%v → %v", y, s.ScrollY)
			}
		})
		t.Run(name+"/暂存别的块", func(t *testing.T) {
			s := open(t, 2)
			y := s.shown()["改了 100"]
			s.stage(0)
			check(t, s, "改了 100", y)
			s.stage(2) // 原来的第 4 处（140）
			check(t, s, "改了 100", y)
			if s.HunkNav().cur != 1 {
				t.Errorf("当前那处是 %d", s.HunkNav().cur)
			}
		})
		t.Run(name+"/文件在别处改了", func(t *testing.T) {
			s := open(t, 2)
			y := s.shown()["改了 100"]
			ls := text.Lines(s.now)
			s.now.Reset(strings.Join(slices.Concat([]string{"新一", "新二", "新三"}, ls[:150], []string{"改了 150"}, ls[151:]), "\n"))
			s.frame()
			check(t, s, "改了 100", y)
			if s.HunkNav().cur != 3 {
				t.Errorf("当前那处是 %d", s.HunkNav().cur)
			}
		})
		t.Run(name+"/打字", func(t *testing.T) {
			s := open(t, 3)
			s.PlaceCaret(137, 0) // 折起来的那条下面第一行
			s.frame()
			y := s.shown()["第 137 行"]
			g := s.geomNow(&s.st)
			s.keyed = true
			s.editInput(InputEvent{Kind: InputText, Text: "x"}, g, &s.st)
			s.frame()
			check(t, s, "x第 137 行", y)
			s.keyed = true
			s.exec(editor.Undo, s.sel.b, g, &s.st)
			s.frame()
			check(t, s, "第 137 行", y)
			s.PlaceCaret(140, 0) // 把改动改回去：没有改动了也不折起来
			s.frame()
			y = s.shown()["改了 140"]
			s.now.Edit(text.Edit{Start: s.now.Offset(text.Pos{Line: 140}), End: s.now.Offset(text.Pos{Line: 141}) - 1, Text: "第 140 行"})
			s.catchUp(s.now, true, true)
			s.frame()
			check(t, s, "第 140 行", y)
		})
	}
}

// 随便暂存、取消、打字、在别处改几处：原来看得见、现在还露着的行里至少有一行还在原来的高度（到头了滚不动的不算）；整段展开过的
// 折叠里的行都还露着。
func TestSteadyRandom(t *testing.T) {
	for seed := range uint64(120) {
		r := rand.New(rand.NewPCG(seed, 24))
		old := numbered(160)
		now := slices.Clone(old)
		fresh := 0
		change := func(ls []string) []string { // 随便一处：换几行、插几行、删几行
			at := r.IntN(len(ls))
			del := min(r.IntN(4), len(ls)-at)
			var add []string
			for range r.IntN(4) {
				fresh++
				add = append(add, fmt.Sprint("新 ", fresh))
			}
			return slices.Concat(ls[:at], add, ls[at+del:])
		}
		for range 7 {
			now = change(now)
		}
		s := newSteady(old, now, seed&1 > 0, false)
		opened := map[string]bool{}
		for step := range 30 {
			if r.IntN(3) == 0 {
				if i := r.IntN(s.nrows()); s.row(i).Kind == Fold {
					f := s.row(i)
					s.Collapse().Expand(i)
					for l := f.New; l < f.New+f.N; l++ {
						opened[s.lines[1][l]] = true
					}
				}
			}
			switch n := len(s.Hunks()); {
			case n > 0 && r.IntN(3) == 0:
				s.HunkNav().GoTo(r.IntN(n))
			case r.IntN(3) == 0:
				s.vp.wantTop = 1 + r.IntN(s.nrows())
			}
			s.frame()
			before, top := s.shown(), s.ScrollY
			did := ""
			switch k := r.IntN(4); {
			case k == 0 && len(s.Hunks()) > 0:
				i := r.IntN(len(s.Hunks()))
				did = fmt.Sprint("暂存第 ", i)
				s.stage(i)
			case k == 1:
				did = "别处改了右边"
				s.now.Reset(strings.Join(change(change(text.Lines(s.now))), "\n"))
			case k == 2:
				did = "旧的一边换了"
				s.old.Reset(strings.Join(change(text.Lines(s.old)), "\n"))
			default:
				did = "两边都换了"
				s.now.Reset(strings.Join(change(text.Lines(s.now)), "\n"))
				s.old.Reset(strings.Join(change(text.Lines(s.old)), "\n"))
			}
			s.frame()
			after := s.shown()
			same, common := 0, 0
			for l, y := range before {
				if y < 0 || y >= s.h {
					continue
				}
				if now, ok := after[l]; ok {
					common++
					if near(now, y) {
						same++
					}
				}
			}
			end := s.ScrollY == 0 || s.ScrollY >= s.geomNow(&s.st).content+s.tail(s.geomNow(&s.st))-s.h-1
			if common > 0 && same == 0 && !end {
				t.Fatalf("seed %d 第 %d 步 %s：看得见的 %d 行都挪了（%v → %v）", seed, step, did, common, top, s.ScrollY)
			}
			here := map[string]bool{}
			for _, l := range s.lines[1] {
				here[l] = true
			}
			for l := range opened {
				if _, ok := after[l]; here[l] && !ok {
					t.Fatalf("seed %d 第 %d 步 %s：展开过的 %q 折回去了", seed, step, did, l)
				}
			}
			if c := s.HunkNav().cur; c >= len(s.Hunks()) {
				t.Fatalf("当前那处 %d，一共 %d 处", c, len(s.Hunks()))
			}
		}
	}
}
