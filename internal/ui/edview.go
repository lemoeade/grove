package ui

import (
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/ged"
)

// edView 是编辑器和 Diff 按标签记的状态，挂在标签上（docs.Ext，标签关了一起丢）：切走再回来，滚动、折叠、查找还在。
type edView struct {
	diff     *ged.Diff    // Diff（并排、统一、就地编辑），gedDiff 建
	diffView *gedDiffView // 交给 DiffModel.Attach 的那一面

	// ed 是文件标签的单栏编辑器，gedFile 建。光标和选中的字和编辑模型两边对齐（edPull / push）：
	// placed、jumped 是上次对齐时模型的选择换过几次（Doc.Placed、Jumped），at 是哪一版文字，ranges 是那时 ged 的选择。
	ed     *ged.Diff
	placed int
	jumped int
	at     bufVer
	ranges []ged.Range
	out    bool // 指针离开了悬停的那个字：提示也没被指着就关

	// focusHunk 是 Diff 接下来滚到哪处改动：新文件第 focusHunk-1 行所在（或它后面）的那处；-1 是刚跳到的那处
	// （还没有就第一处）；0 不滚
	focusHunk int
	// showHunk 是 Diff 的当前那处没露在画面里就滚过去（docs.Doc.ShowHunkAfter）
	showHunk bool

	compl complMemo // 补全列表筛好的项

	// geom 是编辑器现在滚到哪、多大：挨着它按行摆东西的（blame 那一列）读它，变了就重摆
	geom *wui.Signal[edGeom]
}

// edGeom 是编辑器摆在那里的样子：一样的话 Viewport.LineTop 也一样（改了字另算）。
type edGeom struct {
	scroll, lh, w, h float32
	rows             float64 // 最后一行在第几个屏幕行：折叠、折行变了
}

func edViewKey() docs.ExtKey[edView] { return docs.ExtKey[edView]{Name: "ui.edView"} }

// edViewOf 是 d 的编辑器状态，没有就建一个。
func edViewOf(d *docs.Doc) *edView { return docs.Ext(d, edViewKey()) }

// editor 是文件标签的单栏编辑器，没有就建。
func (v *edView) editor() *ged.Diff {
	if v.ed == nil {
		v.ed, v.geom = ged.NewEditor(), wui.NewSignal(edGeom{})
	}
	return v.ed
}

// differ 是 Diff 标签的 ged，没有就建。
func (v *edView) differ() *ged.Diff {
	if v.diff == nil {
		v.diff = ged.NewDiff()
		v.diffView = &gedDiffView{gedFindView: gedFindView{Diff: v.diff}}
	}
	return v.diff
}

// shownEds 是各组里当前标签的编辑器和 Diff：从一个里拖选中的字，能放到另一个上（ged.Style.Others；没画着的 ged 自己跳过）。
func shownEds(ed app.EdMod) func() []*ged.Diff {
	return func() (out []*ged.Diff) {
		for _, g := range ed.Groups() {
			ds, sel := ed.GroupDocs(g)
			if sel < 0 || sel >= len(ds) || ds[sel] == nil {
				continue
			}
			if v := docs.ExtIf(ds[sel], edViewKey()); v != nil {
				out = append(out, v.ed, v.diff)
			}
		}
		return out
	}
}

// trimEditor 放掉 d 的编辑器、Diff 排好的字、小地图这些重新算得出来的（标签藏了很久）；滚动、选区、折叠、查找留着。
func trimEditor(d *docs.Doc) {
	v := docs.ExtIf(d, edViewKey())
	if v == nil {
		return
	}
	ged.TrimCaches(v.ed)
	ged.TrimCaches(v.diff)
	v.compl = complMemo{}
	if v.diffView != nil {
		v.diffView.of, v.diffView.hunks = nil, nil
	}
}
