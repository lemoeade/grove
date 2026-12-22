package ui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 琥珀色只说停住了要处理的：它的几个颜色只在 tones.go 和横条的 barAlert 里拿得到，别处要画就用 alertBlock；
// 主题的 Warning（也是黄的）谁也不用，编辑器自己的诊断颜色（ct，ged.Theme）除外。
func TestAmberOnlyAlerts(t *testing.T) {
	may := map[string][]string{
		"alertFill": {"tones.go"}, "alertInk": {"tones.go"},
		"alertTint": {"tones.go", "bars.go"},
	}
	blocks := 0
	fset := token.NewFileSet()
	for _, path := range uiSources(t) {
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Base(path)
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.Ident:
				if n.Name == "alertBlock" {
					blocks++
				}
				if files, ok := may[n.Name]; ok && !slices.Contains(files, name) {
					t.Errorf("%s：%s 只给要处理的用，这里用 alertBlock 或 barAlert", fset.Position(n.Pos()), n.Name)
				}
			case *ast.SelectorExpr:
				if x, ok := n.X.(*ast.Ident); n.Sel.Name == "Warning" && !(ok && x.Name == "ct") {
					t.Errorf("%s：别用主题的 Warning（黄的）。要处理是 alertBlock，出错是 Danger，说明是灰的（tones.go）", fset.Position(n.Pos()))
				}
			case *ast.BasicLit:
				if v := strings.ToUpper(n.Value); name != "tones.go" && (strings.Contains(v, "#E8950C") || strings.Contains(v, "#F2A93B")) {
					t.Errorf("%s：琥珀色只写在 tones.go", fset.Position(n.Pos()))
				}
			}
			return true
		})
	}
	if blocks < 4 {
		t.Errorf("只扫到 %d 处 alertBlock，扫漏了？", blocks)
	}
}

// 当字用的颜色在它会落到的底上都有 4.5:1，选中行的灰底也算；两种风格、浅色深色都看。
func TestToneContrast(t *testing.T) {
	defer vsLook.Store(vsLook.Load())
	white := style.Hex("#ffffff")
	for _, vs := range []bool{true, false} {
		vsLook.Store(vs)
		for _, th := range []*wui.Theme{wui.LightTheme(), wui.DarkTheme()} {
			applyAccent(uitest.Settings(app.Blank()), th)
			f := softFills(th)
			side, card := windowBg(th), cardBg(th)
			inks := map[string]style.Color{"新增": th.Success, "删除": th.Danger, "改过": modifiedColor(th), "强调色": accentInk(th)}
			if vs { // Grove 风格的正文色、次级色是 mygo 的
				inks["正文"], inks["次级"] = th.Text, th.TextMuted
			}
			backs := map[string]style.Color{"侧栏": side, "编辑器": card, "悬停": f.hover.Over(side), "非活动选中": f.inactive.Over(side)}
			if vs {
				backs["活动选中"] = f.active.Over(side)
			}
			for ink, c := range inks {
				for back, bg := range backs {
					if r := contrast(c, bg); r < 4.5 {
						t.Errorf("VS Code 风格 %v 深色 %v：%s的字在%s的底上只有 %.2f:1", vs, th.Dark, ink, back, r)
					}
				}
			}
			for name, r := range map[string]float64{
				"要处理的实心块": contrast(alertInk, alertFill(th)), "要处理的横条": contrast(th.Text, alertTint(th)), "危险按钮": contrast(white, dangerFill(th)),
				"占位的": contrast(placeholderInk(th), style.Hex(map[bool]string{false: "#ffffff", true: "#1b1c1e"}[th.Dark])),
			} {
				if r < 4.5 {
					t.Errorf("VS Code 风格 %v 深色 %v：%s的字只有 %.2f:1", vs, th.Dark, name, r)
				}
			}
		}
	}
}

// 干净的仓库什么都不画：文件树、Git 栏里它那一行没有勾、没有圆点，一个带颜色的像素都没有；改动数是灰的。
func TestRepoRowsNoColor(t *testing.T) {
	_, _, _, ws := testutil.ThreeRepos(t) // alpha、beta 有改动，gamma 干净
	a, tt, wait := newUI(t, ws, "")
	const scale = 2
	tt.SetScale(scale)
	uitest.SetBottomBar(a, false)
	for _, r := range uitest.Repos(a) {
		a.Repos().RefreshRepo(r, app.WhyManual)
	}
	wait("三个仓库的状态", uitest.AllLoaded(a))
	for _, look := range []string{"", "grove"} {
		uitest.Settings(a).Look, uitest.Settings(a).Backdrop = look, "flat"
		for _, mode := range []string{workspace.ModeFiles, workspace.ModeGit} {
			a.Ed().ShowSidebar(mode)
			if mode == workspace.ModeGit { // 收起来，段头上才写改动数
				for _, r := range uitest.Repos(a) {
					if a.Git().GitOpen(r) {
						a.Git().ToggleGitRepo(r)
					}
				}
			}
			tt.Move(1000, 400)
			tt.Frame()
			tt.Frame()
			img := tt.Image()
			for _, name := range []string{"alpha", "beta", "gamma"} {
				row, ok := tt.Find(name + "（仓库）")
				if !ok {
					t.Fatalf("%s：找不到 %s：%q", mode, name, tt.Texts())
				}
				n := 0
				for y := int(row.Y * scale); y < int((row.Y+row.H)*scale); y++ {
					for x := int(row.X * scale); x < int((row.X+row.W)*scale); x++ {
						c := img.RGBAAt(x, y)
						if max(c.R, c.G, c.B)-min(c.R, c.G, c.B) > 24 {
							n++
						}
					}
				}
				if n > 0 {
					t.Errorf("风格 %q 的 %s：%s 那一行有 %d 个带颜色的像素", look, mode, name, n)
				}
			}
		}
	}
}
