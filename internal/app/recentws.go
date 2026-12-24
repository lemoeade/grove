package app

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是最近的工作区：菜单、空工作区的主区、快速打开里列的是同一份（RecentWorkspaces）。
//
// 磁盘上找不到的也在里面，标着 Gone：多半是硬盘没接上，接回来就又能点。每一拍都有人问，所以在不在记着，
// 过 recentLook 才在后台再看一眼：没接上的网络盘 stat 一次能等很久。

const recentLook = 2 * time.Second

// SpaceState 是工作区模块自己记的。
type SpaceState struct {
	saved *workspace.Session // 打开时 state.json 里这个工作区的会话（restoreTabs 照它重开标签）；没有为 nil

	gone   map[string]bool // 最近的工作区里磁盘上找不到的；没看过的不在里面
	looked time.Time       // 上一次看是什么时候
	look   core.Latest

	around aroundRepo // 空工作区里开着的文件在哪个仓库里（emptyws.go）

	order []string // 打开的是文件夹时，用户给它下面的仓库排的先后（keepOrder）；没排过为 nil
}

func (sp SpaceMod) st() *SpaceState { return &sp.a.Ws.Space }

// RecentWorkspace 是最近打开过的一个工作区；Gone 是现在磁盘上找不到它。
type RecentWorkspace struct {
	Path string
	Gone bool
}

// RecentWorkspaces 是最近打开过的别的工作区，最近的在前。
func (sp SpaceMod) RecentWorkspaces() []RecentWorkspace {
	st := sp.st()
	var ps []string
	for _, p := range sp.a.W.Shared.RecentWs {
		if p != sp.a.Ws.WsPath {
			ps = append(ps, p)
		}
	}
	if len(ps) == 0 {
		return nil
	}
	now := sp.a.Win().now()
	if fresh := slices.DeleteFunc(slices.Clone(ps), func(p string) bool { _, ok := st.gone[p]; return ok }); len(fresh) > 0 { // 第一次看见的当场看
		if st.gone == nil {
			st.gone, st.looked = map[string]bool{}, now
		}
		maps.Copy(st.gone, goneOf(fresh))
	}
	if now.Sub(st.looked) > recentLook && !st.look.Waiting() {
		core.GoLatest(&st.look, wsScope(sp.a), func(context.Context) (map[string]bool, error) { return goneOf(ps), nil },
			func(gone map[string]bool, _ error) {
				st.gone, st.looked = gone, sp.a.Win().now()
			})
	}
	out := make([]RecentWorkspace, len(ps))
	for i, p := range ps {
		out[i] = RecentWorkspace{Path: p, Gone: st.gone[p]}
	}
	return out
}

// WsGone 是最近的工作区灰着时说的为什么（菜单里悬停看得到）。
func WsGone() string { return i18n.T("找不到，硬盘可能没有接上") }

// openable 是 RecentWorkspaces 里现在能打开的路径（快速打开、克隆时"放到"先填的）。
func (sp SpaceMod) openable() (ps []string) {
	for _, w := range sp.RecentWorkspaces() {
		if !w.Gone {
			ps = append(ps, w.Path)
		}
	}
	return ps
}

func goneOf(ps []string) map[string]bool {
	gone := make(map[string]bool, len(ps))
	for _, p := range ps {
		_, err := os.Stat(p)
		gone[p] = err != nil
	}
	return gone
}

// WsName 是工作区 p 的名字，WsDir 是它所在的目录（~ 开头）。
func WsName(p string) string { return wsName(p) }
func WsDir(p string) string  { return files.Tilde(filepath.Dir(p)) }
