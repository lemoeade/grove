package search

import "testing"

// 正则写错了的话只说错在哪：我们加在前面的 (?m)(?i) 不露出来，指得出是哪一小段时带上那一段。
func TestBadRegexp(t *testing.T) {
	for _, c := range []struct{ expr, want string }{
		{"foo(", "少了右括号 )"},
		{"foo)", "多了右括号 )"},
		{"[a", "少了右方括号 ]"},
		{"x[z-a]", "方括号里的范围写错了：z-a"},
		{`a\q`, `没有这种转义：\q`},
		{`a\`, "末尾多了一个反斜杠"},
		{"a**", "重复的符号叠在一起了：**"},
		{"*a", "前面没有要重复的字：*"},
		{"a{2,1}", "重复的次数写错了：{2,1}"},
	} {
		_, err := Compile(Query{Text: c.expr, Regexp: true})
		if err == nil || err.Error() != "正则写错了："+c.want {
			t.Errorf("%s：%v，要 %s", c.expr, err, c.want)
		}
	}
	// regexp2 报的（用了环视，RE2 编不了）也不带那一整条
	if _, err := Compile(Query{Text: `(?<=a(b`, Regexp: true}); err == nil || len(err.Error()) > 80 || err.Error() == "正则写错了：" {
		t.Errorf("高级正则：%v", err)
	} else {
		t.Log(err)
	}
}
