package outline

import (
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
)

// TypeScript 的类、接口、类型、枚举、命名空间都在大纲里，方法挂在类下面；字段、调用、注释和字符串里的不算。
func TestParseTS(t *testing.T) {
	text := `import { x } from "y"

/** function fake() {} */
export interface Order { id: string }
export type Id = string | number
type Handler<T extends { a: string }> = {
  run(x: T): void
}
export enum State { Open, Done }
export const enum Flag { A = 1 }

@Injectable({ scope: { a: 1 } })
export abstract class ApiClient<T = { a: 1 }> extends Base<{ b: string }> implements Closer {
  private base = "class Fake {"
  static #count = 0
  static { setup() }

  constructor(private readonly url: string) {
    super()
    if (url) { this.go() }
  }

  async listOrders(): Promise<Order[]> {
    return this.get(` + "`/orders?${[1, 2].map((n) => { return `${n}` }).join('}')}`" + `)
  }
  @Get(':id')
  refund(id: string): { ok: boolean } {
    return { ok: /[/}]{2}/.test(id) }
  }
  get total(): number { return 1 }
  set total(v) {}
  handle = async (e: Event): Promise<void> => {
    const inner = () => 1
  }
  onDone: (e: Event) => void = function (e) {}
  ;[Symbol.iterator]() {}
  "quoted-name"() {}
  get<K>(k: K): K
  get(k) { return k }
  protected abstract close(): void
  delete(): void {}
  static async *stream() {}
}

function pick(a: string): void
function pick(a: number): void
function pick(a: any) {}

namespace A.B {
  export function inside() {}
}
declare module "vue" {
  interface Props {}
}
declare global { interface Window { a: 1 } }
export default function App({ a }: { a: string }): JSX.Element {
  const onClick = () => {
    go()
  }
  function local() {}
  return <p title="x">Don't {a} https://x.dev/{a}</p>
}
export const Row: React.FC<{ a: string }> = ({ a }) => (
  <div>{a}</div>
)
const typed = (a: string): a is "b" => a === "b"
const curry = (a: number): ((b: number) => number) => (b) => a + b
const one = x => x, two = 2
const n = (1 + 2) / 3 / 4
const obj = { type: "x", class: 1, function: 2, method() {} }
type.of = 3
`
	syms := check(t, "a.ts", text, `Order [interface] @3
Id [type] @4
Handler [type] @5
State [enum] @8
Flag [enum] @9
ApiClient [class] @12
  constructor @17
  listOrders @22
  refund @26
  total [get] @29
  total [set] @30
  handle @31
    inner @32
  onDone @34
  [Symbol.iterator] @35
  quoted-name @36
  get @38
  close @39
  delete @40
  stream @41
pick @46
A.B [namespace] @48
  inside @49
vue [module] @51
  Props [interface] @52
Window [interface] @54
App @55
  onClick @56
  local @59
Row @62
typed @65
curry @66
one @67
`)
	if len(syms) < 6 || syms[0].Kind != Class || syms[1].Kind != Type || syms[3].Kind != Type || syms[5].Children[0].Kind != Method {
		t.Errorf("种类不对：%+v", syms)
	}
}

// 每个符号到自己那一段的最后一行为止：粘性滚动和面包屑照它。
func TestJSEnd(t *testing.T) {
	text := "type A =\n  | 'a'\n  | 'b'\nconst f = (x) =>\n  x\n    .then()\nclass C {\n  m() {\n    go(`\n}`)\n  }\n\n  n(): void\n}\nconst g = () => {\n  h()\n}\nlet z\n"
	if got, want := ends(t, "a.ts", text), "A 0-3\nf 3-6\nC 6-14\n  m 7-11\n  n 12-13\ng 14-17\n"; got != want {
		t.Errorf("End：\n%s应为：\n%s", got, want)
	}
}

// 写到一半的：括号、引号、模板没收尾，前后的声明照样认得出。
func TestJSUnfinished(t *testing.T) {
	check(t, "a.ts", "class A {\n  go() {\n    call(\n  }\n  end() {}\n}\nfunction after() {}\n", "A [class] @0\n  go @1\n  end @4\nafter @6\n")
	check(t, "a.ts", "const s = 'it\nfunction after() {}\nconst t = `\nfunction last() {}\n", "after @1\nlast @3\n")
	check(t, "a.ts", "const s = `${a.replace(/[\"`]/g, '')}`\nfunction last() {}\n", "last @1\n")
	check(t, "a.ts", "class A {\n  go() {\n", "A [class] @0\n  go @1\n")
	// 没写完的 => 和 : 不把下一条声明吞进去
	check(t, "a.ts", "const f = (a) =>\n\nconst g = () => 1\nexport const h = () => 2\n", "f @0\ng @2\nh @3\n")
	check(t, "a.ts", "const f = (a) =>\n\ninterface I {\n}\n", "f @0\nI [interface] @2\n")
	check(t, "a.ts", "const x:\nconst g = () => 1\n", "g @1\n")
	check(t, "a.ts", "type A =\ntype B = string\n", "A [type] @0\nB [type] @1\n")
	check(t, "a.ts", "const f = () =>\n  type === 1 ? 2 : 3\nfunction g() {}\n", "f @0\ng @2\n") // type 是变量
	check(t, "a.ts", "class\ninterface X\nfunction\nenum\ntype T\nconst\nfunction ok() {}\n", "ok @6\n")
	for _, s := range []string{"", "@", "class A {@", "class A { get", "const x", "const x =", "const x: ", "export default", "type T =", "namespace", "(", "`${", "/", "'"} {
		Parse("a.ts", s)
	}
}

// 随手截断、打乱的源码不崩，行号和嵌套总说得通；一种写法接连写满 1 MB 也不会慢下来。
func TestJSBroken(t *testing.T) {
	parts := []string{"class A ", "{", "}", "(", ")", "<", ">", "=>", "=", ":", ";", "\n", "`", "${", "'", "\"", "/", "//", "/*", "*/", "[", "]", "@d", "x", "get ",
		"function f", "const g", "async ", "type T", "interface I", "enum E", "namespace N", "export default ", "static ", ",", ".", "?", "é", "\\", "#p", " "}
	r := rand.New(rand.NewPCG(1, 2))
	for range 20000 {
		var b strings.Builder
		for range r.IntN(40) {
			b.WriteString(parts[r.IntN(len(parts))])
		}
		text := b.String()
		lines := lineCount(text)
		var see func(syms []Symbol, lo, hi int)
		see = func(syms []Symbol, lo, hi int) {
			for _, s := range syms {
				if s.Line < lo || s.End <= s.Line || s.End > hi {
					t.Fatalf("%q：%s %d-%d 不在 %d-%d 里", text, s.Name, s.Line, s.End, lo, hi)
				}
				see(s.Children, s.Line, s.End)
				lo = s.Line
			}
		}
		see(Parse("a.ts", text), 0, lines)
	}
	slow := func(what, text string) {
		start := testutil.CPUTime(t)
		Parse("a.ts", text)
		if d := testutil.CPUTime(t) - start; d > testutil.Budget(2*time.Second) {
			t.Errorf("1 MB 的 %q 用了 %v", what, d)
		}
	}
	for _, part := range []string{"`", "`${", "{", "(", "<", "class A {", "const f = (", "const x: ", "f<", "a = b => ", "/", "@a", "type T = <", "\nx\n", "\nx: a\n", "\ntype T = <", "\nconst x: a<",
		"/[", "'\\", "`${/[", "f(): (a) => ", "\n@a", "[)", "(}"} {
		text := "class A {" + strings.Repeat(part, MaxBytes/len(part)-10)
		slow(part, text)
	}
	for _, part := range []string{"\nconst f = (a) =>", "\nconst x: ", "\nexport "} { // 在类外面才是声明
		slow(part, strings.Repeat(part, MaxBytes/len(part)))
	}
	for _, two := range [][2]string{{"[", ")"}, {"(", "}"}, {"<", ">"}} { // 先一串开头，再一串收尾
		n := MaxBytes / 2
		slow(two[0]+"…"+two[1]+"…", strings.Repeat(two[0], n)+strings.Repeat(two[1], n))
	}
}

func BenchmarkParseTS(b *testing.B) {
	text := strings.Repeat("export class Foo<T> extends Bar {\n  private a = 1\n  async get(id: string): Promise<T> {\n    if (id) { return this.x(`/${id}`) }\n    return null // 没有\n  }\n}\nconst f = (a: number) => a + 1\n", 600)
	b.SetBytes(int64(len(text)))
	for b.Loop() {
		Parse("a.ts", text)
	}
}
