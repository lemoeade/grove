package git

import (
	"context"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
)

// agent trailer 的识别：键不分大小写、几个 trailer 取认出的那个、普通人的 Co-Authored-By 不算。
func TestAgentOf(t *testing.T) {
	t.Parallel()
	cases := []struct{ body, want string }{
		{"", ""},
		{"修了个 bug", ""},
		{"正文\n\nCo-Authored-By: Claude <noreply@anthropic.com>", "Claude"},
		{"co-authored-by: Claude Opus 5.5 <noreply@anthropic.com>", "Claude"},
		{"CO-AUTHORED-BY:   someone <bot@anthropic.com>", "Claude"},
		{"Co-authored-by: 张三 <z@example.com>", ""},
		{"Co-authored-by: Claudette Dupont <c@example.com>", ""}, // 名字里含 claude 但不是这个词
		{"Co-authored-by: 张三 <z@example.com>\nCo-authored-by: Codex <codex@openai.com>", "Codex"},
		{"Co-authored-by: Copilot <175728472+Copilot@users.noreply.github.com>", "Copilot"},
		{"Co-authored-by: gemini-code-assist[bot] <bot@users.noreply.github.com>", "Gemini"},
		{"Co-authored-by: Cursor Agent <cursoragent@cursor.com>", "Cursor"},
		{"Signed-off-by: Claude <noreply@anthropic.com>", ""}, // 别的 trailer 不算
		{"提到 Co-Authored-By: Claude 只是正文里的一句", ""},
	}
	loose := regexp.MustCompile("(?im)" + agentGrep())
	for _, c := range cases {
		if got := AgentOf(c.body); got != c.want {
			t.Errorf("AgentOf(%q) = %q，应为 %q", c.body, got, c.want)
		}
		if c.want != "" && !loose.MatchString(c.body) {
			t.Errorf("agentGrep 漏了 %q", c.body)
		}
	}
}

// 只看 agent 写的：git 在整个历史里先挑，和搜索词（字面、正则、哈希）、几个作者、时间、文件历史是"且"；
// 每个认得的 agent 的词和域名都挑得到。
func TestLogAgent(t *testing.T) {
	t.Parallel()
	r := testutil.NewRepo(t, "agent")
	at := time.Date(2026, 10, 1, 10, 0, 0, 0, time.Local)
	add := func(file, msg, who string) {
		t.Helper()
		at = at.Add(time.Hour)
		if file != "" {
			r.Write(file, msg)
		}
		r.CommitAs(msg, who+" <"+who+"@x.test>", at)
	}
	const claude = "\n\nCo-Authored-By: Claude <noreply@anthropic.com>"
	add("a.txt", "one (a.b)"+claude, "ada")
	add("a.txt", "two", "ada")
	add("b.txt", "three (axb)"+claude, "bob")
	add("b.txt", "four\n\nCo-authored-by: Claudette <c@x.test>", "bob") // git 挑得到，AgentOf 不认
	r.Git("mv", "a.txt", "c.txt")
	add("", "five\n\nco-authored-by: Codex <codex@openai.com>", "eve")
	one := Short(r.Git("rev-parse", "HEAD~4"))
	two := Short(r.Git("rev-parse", "HEAD~3"))
	for _, c := range []struct {
		q    LogQuery
		want []string
	}{
		{LogQuery{Agent: true}, []string{"five", "three (axb)", "one (a.b)"}},
		{LogQuery{Agent: true, Authors: []string{"ada", "bob"}}, []string{"three (axb)", "one (a.b)"}},
		{LogQuery{Agent: true, Search: "(a.b)"}, []string{"one (a.b)"}}, // 字面的词不当正则
		{LogQuery{Agent: true, Search: "a.b", Regex: true}, []string{"three (axb)", "one (a.b)"}},
		{LogQuery{Agent: true, Search: "ada"}, []string{"one (a.b)"}}, // 裸词也按作者找
		{LogQuery{Agent: true, Search: "o", Authors: []string{"ada"}}, []string{"one (a.b)"}},
		{LogQuery{Agent: true, Search: one}, []string{"one (a.b)"}},
		{LogQuery{Agent: true, Search: two}, nil},
		{LogQuery{Agent: true, After: at}, []string{"five"}},
		{LogQuery{Agent: true, Paths: []string{"b.txt"}}, []string{"three (axb)"}},
		{LogQuery{Agent: true, Path: "c.txt", Follow: true}, []string{"five", "one (a.b)"}},
	} {
		cs, err := Log(context.Background(), r.Root, 0, 10, c.q)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, x := range cs {
			if x.Agent != "" {
				got = append(got, x.Subject)
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%+v：%q，应为 %q", c.q, got, c.want)
		}
	}
	for _, p := range agentPats {
		for _, w := range p.words {
			add("w.txt", "词 "+w+"\n\nCo-Authored-By: "+w+" <x@x.test>", "ada")
		}
		for _, d := range p.domains {
			add("w.txt", "域名 "+d+"\n\nCo-Authored-By: x <x@sub."+d+">", "ada")
		}
	}
	all, err := Log(context.Background(), r.Root, 0, 100, LogQuery{Paths: []string{"w.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Log(context.Background(), r.Root, 0, 100, LogQuery{Agent: true, Paths: []string{"w.txt"}}); err != nil || len(got) != len(all) {
		t.Errorf("认得的 %d 种里 git 只挑到 %d 种（%v）", len(all), len(got), err)
	}
}
