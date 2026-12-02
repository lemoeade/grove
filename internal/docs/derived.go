package docs

import (
	"time"

	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/text"
)

// Derived 是从文档的文字算出来的东西，按缓冲区（指针）和版本缓存：换了缓冲区（镜像读完、重新读盘）或改了字就重新算，
// 不用谁去清。几份镜像共用一个（在 Document 里）。只有 docs 自己读写，外面用 PreviewSource、ConflictBlocks、Outline。
type Derived struct {
	// Markdown / SVG 预览的源码（PreviewSource）
	mdText string
	mdVer  uint64
	mdBuf  *text.Buffer // mdText 是哪个缓冲区的（和 mdVer 一起认）
	// 冲突标记块（ConflictBlocks）：缓冲区变了才重新扫
	cfBlocks []ConflictBlock
	cfVer    uint64
	cfBuf    *text.Buffer
	// 大纲（Outline）：只在侧栏的大纲看得见、@ 面板开着、或粘性滚动画着时才算，缓冲区变了才重新解析
	olTree *outline.Tree
	olVer  uint64
	olBuf  *text.Buffer  // olTree 是哪个缓冲区的；nil 是要重新解析（换了语言、改了名）
	olSeen uint64        // 粘性滚动（StickyOutline）见过的最新版本
	olEdit time.Time     // 和它第一次见到的时间
	olCost time.Duration // 上一次解析花了多久：超过 StickySlow 的，粘性滚动停手了再重新解析
	// 语言服务器给的大纲（app 填，SetServerOutline）：有就用它代替解析的；srvVer 是它对应的缓冲区版本（改着的时候先用旧的，
	// 新的回来再换，免得在两种大纲之间来回跳），服务器停了、出错了 app 清掉，回到解析的
	srvTree *outline.Tree
	srvVer  uint64
}

// diffOutline 是 Diff 一边的大纲（DiffOutlineOf）：折叠条上写“所在函数”、ged 的粘性滚动用，那一边换了缓冲区或版本才重新解析。
type diffOutline struct {
	tree *outline.Tree
	buf  *text.Buffer
	ver  uint64
	seen uint64        // 粘性滚动（DiffStickyOutline）见过的最新版本
	edit time.Time     // 和它第一次见到的时间
	cost time.Duration // 上一次解析花了多久
}
