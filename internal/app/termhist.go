package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是不开 termd 时终端的回滚：关窗口 / 退出 / 换工作区前（SaveTermHist）把每个在应用进程里的格的回滚
// （Terminal.History：回滚和屏幕到光标那行的 VT 序列）写到 <StateDir>/termhist/<工作区哈希>/ 下一个文件，
// 文件名记进会话那一格（workspace.TermSplit.Hist）；下次这一格启动时读回来、喂给新终端（前面一行淡色的分隔），
// 读完就删。后台（termd）的格不写：会话本来就在。不定时写，全屏程序开着时（History 是空的）留着上一次写的。

// termHistRoot 是 <StateDir>/termhist；没有状态目录为空。
func (tm TermMod) termHistRoot() string {
	if tm.a.W.StateDir == "" {
		return ""
	}
	return filepath.Join(tm.a.W.StateDir, "termhist")
}

// termHistDir 是这个工作区的回滚目录；空工作区（终端不记进会话）为空。
func (tm TermMod) termHistDir() string {
	root, key := tm.termHistRoot(), tm.a.Space().sessionKey()
	if root == "" || key == "" {
		return ""
	}
	return filepath.Join(root, termHistKey(key))
}

// termHistKey 是工作区（会话的键）在 termhist 下的目录名。
func termHistKey(ws string) string {
	h := sha256.Sum256([]byte(ws))
	return hex.EncodeToString(h[:8])
}

// trimHist 是 h 的最后 limit 字节以内、从一行的开头起的那段（不截在一行、一个转义序列中间）。
func trimHist(h []byte, limit int) []byte {
	if len(h) <= limit {
		return h
	}
	cut := len(h) - limit
	i := bytes.IndexByte(h[cut:], '\n')
	if i < 0 {
		return nil
	}
	return h[cut+i+1:]
}

// validHistName 报告回滚文件名是不是单个安全的文件名（不含路径分隔符、不是 . 或 ..），防目录穿越。
func validHistName(name string) bool {
	return name != "" && name != "." && name != ".." &&
		filepath.Base(name) == name && !strings.ContainsAny(name, `/\`)
}

// SaveTermHist 把每个在应用进程里、启动过的格的回滚写进 termhist（关窗口 / 换工作区前，同步），再清掉用不着的文件。
// 读回来了还没喂给终端的（排着队等前一格的 shell、没起来）原样写回去：文件读的时候就删了。
func (tm TermMod) SaveTermHist() {
	dir := tm.termHistDir()
	if dir == "" {
		return
	}
	start, n, size := time.Now(), 0, 0
	for _, r := range tm.a.Ws.Repos {
		for _, t := range allTerms(r) {
			for _, p := range t.Panes() {
				h := p.feed
				if p.conn != nil {
					continue
				} else if p.Term != nil {
					h = p.Term.History()
				}
				h = trimHist(h, tm.a.W.Proc.TermHistCap)
				if len(bytes.TrimSpace(h)) == 0 {
					continue // 空的、全屏程序开着：留着上一次的（没有就不记）
				}
				if err := os.MkdirAll(dir, 0o700); err != nil {
					log.Printf("终端回滚：%v", err)
					return
				}
				name := fmt.Sprintf("%d-%d.vt", time.Now().UnixMilli(), p.ID)
				if err := files.WriteAtomicNoSync(filepath.Join(dir, name), h, 0o600); err != nil {
					log.Printf("终端回滚：%v", err)
					continue
				}
				if p.hist != "" && p.hist != name && validHistName(p.hist) {
					os.Remove(filepath.Join(dir, p.hist))
				}
				p.hist = name
				n, size = n+1, size+len(h)
			}
		}
	}
	tm.gcTermHist()
	if n > 0 {
		log.Printf("终端回滚：写了 %d 格、%d 字节，%v", n, size, time.Since(start).Round(time.Microsecond))
	}
}

// takeHist 读回这一格上次的回滚、删掉文件，返回要喂给新终端的（分隔行 + 回滚）；没有为 nil。
func (tm TermMod) takeHist(p *TermPane) []byte {
	name := p.hist
	p.hist = ""
	dir := tm.termHistDir()
	if !validHistName(name) || dir == "" {
		return nil
	}
	path := filepath.Join(dir, name)
	defer os.Remove(path)
	if lfi, err := os.Lstat(path); err != nil || !lfi.Mode().IsRegular() {
		return nil
	}
	f, fi, err := files.OpenRegular(path)
	if err != nil {
		return nil
	}
	limit := int64(tm.a.W.Proc.TermHistCap) + 4096
	if fi.Size() > limit {
		_ = f.Close()
		return nil
	}
	h, err := io.ReadAll(io.LimitReader(f, limit+1))
	_ = f.Close()
	if err != nil || len(h) == 0 || int64(len(h)) > limit {
		return nil
	}
	var b bytes.Buffer
	b.WriteString("\x1b[0;2m── ")
	b.WriteString(i18n.Tf("上次的输出（%s）", fi.ModTime().Format("2006-01-02 15:04")))
	b.WriteString(" ──\x1b[0m\r\n")
	b.Write(h)
	b.WriteString("\x1b[0m")
	return b.Bytes()
}

// dropHist 删掉这一格还没读回去的回滚（关格、关标签、移除仓库）。
func (tm TermMod) dropHist(name string) {
	if dir := tm.termHistDir(); validHistName(name) && dir != "" {
		os.Remove(filepath.Join(dir, name))
	}
}

// splitHists 是会话里一个仓库的终端记着的回滚文件名。
func splitHists(ts *workspace.Terms) []string {
	var out []string
	if ts == nil {
		return nil
	}
	for _, t := range ts.Tabs {
		for _, l := range t.Split.Leaves() {
			if l.Hist != "" {
				out = append(out, l.Hist)
			}
		}
	}
	return out
}

// gcTermHist 清 termhist：没有会话记着的文件和空了的目录删掉，剩下的超过 TermHistMax 先删最老的。
func (tm TermMod) gcTermHist() {
	if root := tm.termHistRoot(); root != "" {
		trimTermHist(sweepTermHist(root, tm.keptTermHist()), tm.a.W.Proc.TermHistMax)
	}
}

// keptTermHist 是还有人要的回滚文件（"<目录>/<文件>"）：这个工作区的格上记着的、还没开出来的格存着的，和别的工作区会话里的。
func (tm TermMod) keptTermHist() map[string]bool {
	keep := map[string]bool{}
	mine := tm.a.Space().sessionKey()
	if mine != "" {
		d := termHistKey(mine)
		for _, r := range tm.a.Ws.Repos {
			for _, t := range allTerms(r) {
				for _, p := range t.Panes() {
					if p.hist != "" {
						keep[d+"/"+p.hist] = true
					}
				}
			}
			for _, h := range splitHists(TermsOf(r).saved) {
				keep[d+"/"+h] = true
			}
		}
	}
	tm.a.Space().flushPeers() // 别的窗口排着没存的会话先存上，不然它刚开的终端的回滚文件会被当成没人要
	for key, s := range tm.a.store().State().Sessions {
		if key == mine || s == nil {
			continue
		}
		d := termHistKey(key)
		for _, ts := range s.Terms {
			for _, h := range splitHists(ts) {
				keep[d+"/"+h] = true
			}
		}
	}
	return keep
}

// histFile 是 termhist 里的一个回滚文件。
type histFile struct {
	path string
	size int64
	mod  time.Time
}

// sweepTermHist 删掉 root 下面不在 keep 里的文件和空了的工作区目录，返回留下的文件。
func sweepTermHist(root string, keep map[string]bool) (left []histFile) {
	dirs, _ := os.ReadDir(root)
	for _, d := range dirs {
		sub := filepath.Join(root, d.Name())
		if !d.IsDir() {
			os.Remove(sub)
			continue
		}
		before := len(left)
		ents, _ := os.ReadDir(sub)
		for _, e := range ents {
			path := filepath.Join(sub, e.Name())
			fi, err := e.Info()
			if err != nil || !fi.Mode().IsRegular() || !keep[d.Name()+"/"+e.Name()] {
				os.RemoveAll(path)
				continue
			}
			left = append(left, histFile{path, fi.Size(), fi.ModTime()})
		}
		if len(left) == before {
			os.Remove(sub)
		}
	}
	return left
}

// trimTermHist 从最老的删起，直到 files 合计不超过 limit 字节。
func trimTermHist(files []histFile, limit int64) {
	var total int64
	for _, f := range files {
		total += f.size
	}
	slices.SortFunc(files, func(x, y histFile) int { return x.mod.Compare(y.mod) })
	for _, f := range files {
		if total <= limit {
			return
		}
		if err := os.Remove(f.path); err == nil || errors.Is(err, fs.ErrNotExist) {
			total -= f.size
		}
	}
}
