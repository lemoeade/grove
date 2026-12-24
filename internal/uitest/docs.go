package uitest

import (
	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
)

// --- 标签（docs.Doc）：是什么、指着哪个文件、读到哪一步、缓冲区 ---
//
// 文字、光标和选区见 uitest.go 的 Text / Line / Cursor / Select；读好没有见 Ready。

// Buf 是标签的缓冲区；还没读出来是 nil。要改文字的测试经过它（Edit、Set、Undo）。
func Buf(d *docs.Doc) *text.Buffer { return d.Buf }

// Loading 是标签正在（重）读。
func Loading(d *docs.Doc) bool { return d.Loading }

// SlowLoad 是读得久、界面该显示"正在读"了。
func SlowLoad(d *docs.Doc) bool { return d.SlowLoad }

// Kind 是标签的种类（文件、Diff、历史版本……）。
func Kind(d *docs.Doc) docs.Kind { return d.Kind }

// Pinned 是固定的标签（不是会被顶掉的预览标签）。
func Pinned(d *docs.Doc) bool { return d.Pinned }

// Title 是标签上的名字。
func Title(d *docs.Doc) string { return d.Title }

// FullTitle 是标签的名字连同后面淡写的那一小段（未暂存、哪次提交、预览……）。
func FullTitle(d *docs.Doc) string { return d.FullTitle() }

// Rel 是标签的仓库内路径；仓库外的文件为空。
func Rel(d *docs.Doc) string { return d.Rel }

// Abs 是标签的磁盘路径；历史版本为空。
func Abs(d *docs.Doc) string { return d.Abs }

// DocRoot 是标签所属仓库的根；仓库外的文件为空。
func DocRoot(d *docs.Doc) string { return d.Root }

// DocCommit 是历史版本、提交里的 diff 的提交哈希。
func DocCommit(d *docs.Doc) string { return d.Commit }

// Info 是不能显示时的说明（二进制、过大、读失败），空为能显示。
func Info(d *docs.Doc) string { return d.Info }

// Base 是对比基准（HEAD 里的版本），编辑器槽里按它标改动。
func Base(d *docs.Doc) *text.Buffer { return d.Base }

// Enc 见 Lang。
func Enc(d *docs.Doc) textenc.Encoding { return d.Enc }

// ForcedEnc 是用户指定的编码（"以…编码重新打开"），零值为自动认。
func ForcedEnc(d *docs.Doc) textenc.Encoding { return d.ForcedEnc }

// Image 是图片标签的图，不是图片为 nil。
func Image(d *docs.Doc) *docs.Image { return d.Image }

// Previewing 是标签在显示 Markdown 预览（⇧⌘V）。
func Previewing(d *docs.Doc) bool { return d.Preview }

// GeneratedLines 是生成的文字（终端快照、设置的 JSON、搜索编辑器）有几行。
func GeneratedLines(d *docs.Doc) int { return d.Lines }

// Change 是 Diff 标签比的那个改动。
func Change(d *docs.Doc) git.Change { return d.Change }

// DiffModel 是 Diff 标签的模型；还没读出来是 nil。
func DiffModel(d *docs.Doc) *docs.DiffModel { return d.DiffModel }

// EditDoc 是 Diff 就地编辑时共用缓冲区的文件标签，nil 为只看。
func EditDoc(d *docs.Doc) *docs.Doc { return d.EditDoc }

// RebasePlan 是交互式变基向导标签的计划。
func RebasePlan(d *docs.Doc) *docs.RebasePlan { return d.Rebase }

// SetBuf 把标签的缓冲区直接换成 b（摆一个读好的标签，不经过读文件）。
func SetBuf(d *docs.Doc, b *text.Buffer) { d.Buf = b }

// --- 标签读到的几样标记 ---

// CopyNum 是同一个文件的第几份（0 为正本，拆分出来的是 1、2…）。
func CopyNum(d *docs.Doc) int { return d.Copy }

// BasePending 是比较基准（HEAD 里的旧文）还没读回来。
func BasePending(d *docs.Doc) bool { return d.BasePending }

// Conflict 是文件里有合并冲突的标记。
func Conflict(d *docs.Doc) bool { return d.Conflict }

// Locked 是标签锁成只读的（比如语言服务器给的、库里的文件）。
func Locked(d *docs.Doc) bool { return d.Locked }

// Hex 是标签按十六进制 dump 显示。
func Hex(d *docs.Doc) bool { return d.Hex }

// Lossy 是按选的编码编回去和原来的字节不一样（只读）。
func Lossy(d *docs.Doc) bool { return d.Lossy }

// Submodule 是标签指着一个子模块（显示子模块的提交）。
func Submodule(d *docs.Doc) bool { return d.Submodule }

// ImgDiff 是图片比较两边读到的（旧、新），nil 为还没读好。
func ImgDiff(d *docs.Doc) *[2]docs.ImgSide { return d.ImgDiff }

// DiffRaw 是比较的两边原样的字节（旧、新），CRLF 没换。
func DiffRaw(d *docs.Doc) [2][]byte { return d.Raw }

// --- 滚动位置：恢复时滚到的行、预览里要滚到的标题 ---

// Top 是恢复标签时要滚到最上面的行（滚过之后清零）；SetTop 直接设它（像恢复会话那样）。
func Top(d *docs.Doc) int { return d.Top }

// SetTop 见 Top。
func SetTop(d *docs.Doc, line int) { d.Top = line }

// Anchor 是预览里点了 #标题 的链接、下一帧要滚到的标题，滚过之后清空。
func Anchor(d *docs.Doc) string { return d.Anchor }

// AnchorLine 是预览要滚到的源文件行（大纲里点的）；SetAnchorLine 直接设它（像在大纲里点了那一节）。
func AnchorLine(d *docs.Doc) float64 { return d.AnchorLine }

// SetAnchorLine 见 AnchorLine。
func SetAnchorLine(d *docs.Doc, line float64) { d.AnchorLine = line }

// Size 是文件的字节数；Big 是它大到只读、不比较。
func Size(d *docs.Doc) int64 { return d.Size }

// Big 见 Size。
func Big(d *docs.Doc) bool { return d.Big }

// --- 测试摆场面：直接改标签的状态 ---

// SetPreviewing 直接切 Markdown 标签的预览（不走命令）。
func SetPreviewing(d *docs.Doc, on bool) { d.Preview = on }

// SetPinned 直接把标签设成固定的 / 预览的（不走命令）。
func SetPinned(d *docs.Doc, on bool) { d.Pinned = on }

// MarkSlowLoad 让标签看起来读了很久（"正在读"的提示该出来了）。
func MarkSlowLoad(d *docs.Doc) { d.SlowLoad = true }

// --- 编辑器上的补全列表和悬停提示（Completions / Tip 拿；没开为 nil） ---

// ComplItems 是补全列表给的候选；没开为 nil。
func ComplItems(d *docs.Doc) []text.Completion {
	if c := Completions(d); c != nil {
		return c.Items
	}
	return nil
}

// ComplStart 是补全正在打的词从缓冲区第几个字节起；没开为 -1。
func ComplStart(d *docs.Doc) int {
	if c := Completions(d); c != nil {
		return c.Start
	}
	return -1
}

// ComplSel 是补全列表选中的是第几项；没开为 -1。
func ComplSel(d *docs.Doc) int {
	if c := Completions(d); c != nil {
		return c.Sel
	}
	return -1
}

// SetComplSel 选中补全列表的第 i 项（筛过的里面；界面上是 ↑↓ 或指针挪上去）。
func SetComplSel(d *docs.Doc, i int) { Completions(d).Sel = i }

// ShowHover 在 d 的编辑器上开一张悬停提示，对着 h 的那几个字；diags 是那里的问题。
func ShowHover(d *docs.Doc, h *langclient.Hover, diags ...text.Diagnostic) {
	langclient.PopupsOf(d).ShowTip(&docs.Tip{Start: h.Start, End: h.End, Code: h.Code, Body: langclient.HoverTip{Hover: h, Diags: diags}})
}

// TipCode 是悬停提示的声明；没有提示为空。
func TipCode(d *docs.Doc) string {
	if t := Tip(d); t != nil {
		return t.Code
	}
	return ""
}

// TipKeyboard 是提示是跟着打字出来的（签名帮助）。
func TipKeyboard(d *docs.Doc) bool { t := Tip(d); return t != nil && t.Keyboard }

// HitMarks 是搜索编辑器这一行上的匹配数（上下文行、文件名那行为 0）。
func HitMarks(h docs.SearchHit) int { return len(h.Marks) }

// BlockStart 是冲突块 `<<<<<<< ` 那一行（从 0 起）。
func BlockStart(b docs.ConflictBlock) int { return b.Start }

// BlockEnd 是冲突块 `>>>>>>> ` 那一行。
func BlockEnd(b docs.ConflictBlock) int { return b.End }

// --- 交互式变基的计划（RebasePlan 拿） ---

// RebaseSel 是变基向导的列表选中第几行。
func RebaseSel(p *docs.RebasePlan) int { return p.Sel }

// RebaseRunning 是点了开始变基、还在跑。
func RebaseRunning(p *docs.RebasePlan) bool { return p.Running }

// RebaseStopped 是 git 停下了，等着继续、跳过或中止。
func RebaseStopped(p *docs.RebasePlan) bool { return p.Stopped }

// StepCommit 是变基计划第 i 行的提交。
func StepCommit(p *docs.RebasePlan, i int) git.Commit { return p.Steps[i].Commit }

// StepAction 是变基计划第 i 行做什么（pick / squash / reword……）。
func StepAction(p *docs.RebasePlan, i int) docs.RebaseAction { return p.Steps[i].Action }

// StepPushed 是变基计划第 i 行的提交推送过（做完要强制推送）。
func StepPushed(p *docs.RebasePlan, i int) bool { return p.Steps[i].Pushed }

// StepMsg 是变基计划第 i 行 reword / squash 的信息。
func StepMsg(p *docs.RebasePlan, i int) string { return p.Steps[i].Msg }

// StepEdited 是变基计划第 i 行的信息用户改过（不再跟着默认的走）。
func StepEdited(p *docs.RebasePlan, i int) bool { return p.Steps[i].Edited }
