package text

// Copied 是编辑器里复制、剪切的一段字。除了字还记着它是怎么拿来的：贴的时候才知道放在哪、原来缩进多少。
// 剪贴板里只有字，这些由应用另外记着（app 的 Process.CopyCode）；从别的应用来的只有 Text。
type Copied struct {
	Text   string
	Lines  bool   // 没选字时拿的整行（每行都带着换行）：贴在光标那一行上面，不插进行中间
	Own    bool   // 是编辑器里连着的一段，Indent 是准的
	Indent string // 头一行在原来的地方的缩进：从行中间开始选的，字里没有它
}
