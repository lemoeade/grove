package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/workspace"
)

// fakeCommands 在测试里换上几条命令，跑了哪条记在 ran 里。
func fakeCommands(t *testing.T, cs ...*Command) (ran *[]string) {
	ran = new([]string)
	for _, c := range cs {
		if c.Run == nil {
			c.Run = func(*App) { *ran = append(*ran, c.ID) }
		}
	}
	old := Commands
	Commands = append(slices.Clone(cs), Commands...)
	t.Cleanup(func() { Commands = old })
	return ran
}

// 最近用过的命令：在 ">" 里和不带前缀时跑的都记，最近的在最前，最多 5 个，去重；没敲字时列在最上面，下面隔一道线，
// 现在不能用的不占位置；敲了字就按对得好不好排。
func TestPaletteRecentCommands(t *testing.T) {
	_, _, ws := paletteRepos(t)
	off := map[string]bool{}
	var cs []*Command
	for i := range 6 {
		id := fmt.Sprintf("test.%d", i)
		cs = append(cs, &Command{ID: id, Title: fmt.Sprintf("试一试 %d", i), Group: "视图", Why: func(*App) string {
			if off[id] {
				return "现在不行"
			}
			return ""
		}})
	}
	ran := fakeCommands(t, cs...)
	a, _ := newTestApp(t, ws)
	p := &a.Ws.Palette
	open := func(q string) {
		a.Palette().ClosePalette()
		a.Palette().OpenPalette(q)
		a.Palette().UpdatePalette()
	}
	open(">")
	if it := p.Items[0]; it.Recent || it.Rule || it.Text != "试一试 0" {
		t.Fatalf("还没用过：%+v", it)
	}
	run := func(q string) {
		t.Helper()
		open(q)
		n := len(*ran)
		a.Palette().AcceptPalette(0)
		if len(*ran) != n+1 || p.Open {
			t.Fatalf("%s 没跑：%v %v", q, itemTexts(p.Items), *ran)
		}
	}
	for i := range 6 {
		run(fmt.Sprintf(">试一试 %d", i))
	}
	run("试一试 3") // 不带前缀的也记
	if got := a.W.Shared.RecentCommands; !slices.Equal(got, []string{"test.3", "test.5", "test.4", "test.2", "test.1"}) {
		t.Fatalf("记着的：%v", got)
	}
	off["test.5"] = true
	open(">")
	if got := itemTexts(p.Items)[:6]; !slices.Equal(got, []string{"试一试 3", "试一试 4", "试一试 2", "试一试 1", "试一试 0", "试一试 5"}) {
		t.Fatalf("没敲字时：%v", got)
	}
	for i, it := range p.Items {
		if it.Recent != (i == 0) || it.Rule != (i == 4) {
			t.Errorf("第 %d 行 %s：最近用过=%v 线=%v", i, it.Text, it.Recent, it.Rule)
		}
	}
	open(">试一试 1")
	if it := p.Items[0]; it.Text != "试一试 1" || it.Recent || it.Rule {
		t.Errorf("敲了字：%+v", it)
	}
	// 灰着的选了不跑，也不记
	open(">试一试 5")
	n := len(*ran)
	a.Palette().AcceptPalette(0)
	if len(*ran) != n || a.W.Shared.RecentCommands[0] != "test.3" {
		t.Errorf("灰着的：跑了 %v，记着 %v", *ran, a.W.Shared.RecentCommands)
	}
}

// 名字写出来的那个对不上、另一种语言的对上了：那个名字也写出来，标出对上的字。
func TestPaletteOtherName(t *testing.T) {
	_, _, ws := paletteRepos(t)
	a, ask := openMix(t, ws)
	p := &a.Ws.Palette
	push := func(q string) PaletteItem {
		t.Helper()
		ask(q)
		i := slices.IndexFunc(p.Items, func(it PaletteItem) bool { return it.cmd != nil && it.cmd.ID == "git.push" })
		if i < 0 {
			t.Fatalf("%s 没找到推送：%v", q, itemTexts(p.Items))
		}
		return p.Items[i]
	}
	for _, q := range []string{">push", "push"} {
		if it := push(q); it.Text != "推送" || it.Alt != "Push" || !slices.Equal(it.AltHits, []int{0, 1, 2, 3}) || len(it.Hits) != 0 {
			t.Errorf("%s：%q %v，另一个名字 %q %v", q, it.Text, it.Hits, it.Alt, it.AltHits)
		}
	}
	if it := push(">推送"); it.Alt != "" || len(it.AltHits) != 0 || len(it.Hits) == 0 {
		t.Errorf(">推送：%v，另一个名字 %q %v", it.Hits, it.Alt, it.AltHits)
	}
}

// 名字写出来一样的只列一条，留能用的；有对得齐的就不列零散凑的；现在不能用的往后排，除非敲的就是它的名字。
func TestPaletteCommandOrder(t *testing.T) {
	_, _, ws := paletteRepos(t)
	no := func(*App) string { return "现在不行" }
	fakeCommands(t,
		&Command{ID: "test.off", Title: "量一量", Group: "视图", Why: no},
		&Command{ID: "test.on", Title: "量一量", Group: "视图"},
		&Command{ID: "test.greyLong", Title: "量一量高矮", Group: "视图", Why: no},
		&Command{ID: "test.long", Title: "量一量长短", Group: "视图"},
		&Command{ID: "test.loose", Title: "量完了再等一会儿数量", Group: "视图"},
		&Command{ID: "test.exact", Title: "称一称", Group: "视图", Why: no},
		&Command{ID: "test.more", Title: "称一称重量", Group: "视图"})
	a, ask := openMix(t, ws)
	p := &a.Ws.Palette
	ids := func(q string) (out []string) {
		ask(q)
		for _, it := range p.Items {
			if it.cmd != nil {
				out = append(out, it.cmd.ID)
			}
		}
		return out
	}
	if got := ids(">量一量"); !slices.Equal(got, []string{"test.on", "test.long", "test.greyLong"}) {
		t.Errorf(">量一量：%v", got)
	}
	if got := ids(">称一称"); !slices.Equal(got, []string{"test.exact", "test.more"}) {
		t.Errorf(">称一称：%v", got)
	}
	if got := ids(">量等数"); !slices.Equal(got, []string{"test.loose"}) { // 没有对得齐的，才列零散凑的
		t.Errorf(">量等数：%v", got)
	}
}

// 设置也找得到：写着在哪一页、现在的值，排在命令后面；不带前缀时最多两项；回车翻到设置窗口的那一项，不改它。
func TestPaletteSettings(t *testing.T) {
	_, _, ws := paletteRepos(t)
	a, ask := openMix(t, ws)
	p := &a.Ws.Palette
	ref := func(page, label, name, value string) SettingRef {
		r := SettingRef{SettingAt: SettingAt{Page: page, Label: label}, Name: name}
		if value != "" {
			r.Value = func() string { return value }
		}
		return r
	}
	settings := func() (out []PaletteItem) {
		for _, it := range p.Items {
			if it.Kind == ItemSetting {
				out = append(out, it)
			}
		}
		return out
	}
	if ask(">主题"); len(settings()) != 0 {
		t.Fatalf("没有设置窗口的清单时不该有设置：%v", itemTexts(p.Items))
	}
	a.W.OnListSettings(func() []SettingRef {
		return []SettingRef{
			ref("外观", "主题", "主题", "跟随系统"),
			ref("编辑器", "字号", "编辑器字号", "13"),
			ref("终端", "字号", "终端字号", "12"),
			ref("终端", "终端配置", "终端配置", ""),
			ref("Git", "提交说明字号", "提交说明字号", "13"),
		}
	})
	opened := 0
	a.W.Main.OpenSettings = func() { opened++ }
	ask("") // 字没变时列表不重算

	ask(">主题")
	if got := settings(); len(got) != 1 || got[0].Text != "主题" || got[0].Detail != "设置 › 外观" || got[0].Value != "跟随系统" || len(got[0].Hits) == 0 {
		t.Fatalf(">主题：%+v", got)
	}
	// 在那一页里写短了的，这里写全名；英文名也认，词里可以有一个是哪一页
	ask(">编辑器 字号")
	if got := settings(); len(got) == 0 || got[0].Text != "编辑器字号" {
		t.Errorf(">编辑器 字号：%+v", got)
	}
	ask(">终端配置")
	if got := settings(); len(got) != 1 || got[0].Value != "" {
		t.Errorf("没有一个值的：%+v", got)
	}
	ask(">字号")
	if got := settings(); len(got) != 3 {
		t.Errorf(">字号：%d 项", len(got))
	}
	ask("字号")
	if got := settings(); len(got) != 2 {
		t.Errorf("不带前缀时最多两项：%d", len(got))
	}

	ask(">主题")
	i := slices.IndexFunc(p.Items, func(it PaletteItem) bool { return it.Kind == ItemSetting })
	a.Palette().AcceptPalette(i)
	if at := a.W.Proc.TakeSetting(); p.Open || opened != 1 || at != (SettingAt{Page: "外观", Label: "主题"}) {
		t.Errorf("回车：open=%v 开了 %d 次 %+v", p.Open, opened, at)
	}
	if at := a.W.Proc.TakeSetting(); at != (SettingAt{}) {
		t.Errorf("取走了就没有了：%+v", at)
	}
	if got := a.W.Shared.RecentCommands; len(got) != 0 {
		t.Errorf("设置不算用过的命令：%v", got)
	}
}

// 粘进来的一大段字、只有空格的都不出错。
func TestPaletteOddCommandQueries(t *testing.T) {
	web := mixRepo(t, "web", "a.ts")
	a, ask := openMix(t, testutil.Workspace(t, web.Root))
	p := &a.Ws.Palette
	for _, q := range []string{">" + strings.Repeat("push ", 200), ">   ", ">\t", strings.Repeat("字", 500)} {
		if ask(q); len(p.Items) == 0 {
			t.Errorf("%.20q…：一行都没有", q)
		}
	}
	if len(a.W.Shared.RecentCommands) > workspace.MaxRecentCommands {
		t.Error("记多了")
	}
}
