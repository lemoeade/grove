package ged

import (
	"strings"

	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/text"
)

// setLines 换上两边的行（单栏只看 new），像 ui 每一帧交来缓冲区那样；每次都是新的缓冲区。
func (d *Diff) setLines(old, new []string, lang *editor.Language) bool {
	b := text.NewBuffer(strings.Join(new, "\n"))
	if d.plain {
		return d.SetBuffer(b, lang)
	}
	return d.SetBuffers(text.NewBuffer(strings.Join(old, "\n")), b, lang)
}
