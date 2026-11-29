package app

// 列表请求：应用要让界面上的一个列表滚到某一行（跳到文件、选中一个提交、打开命令面板…），或者从 ⇧ 的起点扩选到某一行时，
// 用 ListDo 说一声，界面画那个列表时用 TakeListReq 拿走照做。列表的滚动、焦点句柄是界面的视图状态，应用不碰。
// 每个列表一个槽，后说的盖掉先说的；列表没画出来时请求一直等着，画出来那一帧才做。

// ListID 是界面上的一个列表。
type ListID int

const (
	ListFiles    ListID = iota + 1 // 文件树
	ListChanges                    // Git 栏
	ListHistory                    // 右栏当前仓库的历史
	ListPalette                    // 命令面板
	ListSearch                     // 侧栏搜索结果
	ListAllHist                    // 右栏"所有仓库"的历史
	ListLocal                      // 右栏的本地历史
	ListProblems                   // 底栏的问题列表
)

// ListOp 是对列表要做的事。
type ListOp int

const (
	ScrollIntoView ListOp = iota + 1 // 滚到这一行刚好看得见
	ScrollStart                      // 滚到这一行在顶上
	ScrollCenter                     // 滚到这一行在中间
	ExtendTo                         // 从 ⇧ 的起点选到这一行（列表建好之后做）
)

// ListReq 是一个列表请求。
type ListReq struct {
	Op  ListOp
	Row int
}

// ListDo 请求列表 l 做 op（到第 row 行）。
func (wi WinMod) ListDo(l ListID, op ListOp, row int) {
	if wi.a.Ws.listReqs == nil {
		wi.a.Ws.listReqs = map[ListID]ListReq{}
	}
	wi.a.Ws.listReqs[l] = ListReq{Op: op, Row: row}
}

// TakeListReq 拿走列表 l 等着的请求：built 为假时只拿建列表之前做的（滚动），为真时只拿建好之后做的（扩选）。
func (wi WinMod) TakeListReq(l ListID, built bool) (ListReq, bool) {
	r, ok := wi.a.Ws.listReqs[l]
	if !ok || (r.Op == ExtendTo) != built {
		return ListReq{}, false
	}
	delete(wi.a.Ws.listReqs, l)
	return r, true
}
