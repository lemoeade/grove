package lsp

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// 进度：服务器用 window/workDoneProgress/create 建一个 token，再用 $/progress 发 begin / report / end。
// 本端按 token 记着，把最近更新的那个进行中的进度写成一行短文本放进 Status.Progress，并触发 Sub.Changed；
// Changed 最多每 progressEvery 一次（gopls 载入大仓库时一秒能发几十条 report）。

// ProgressParams 是 $/progress 的参数；Token 是 string | integer，按原文当键。
type ProgressParams struct {
	Token json.RawMessage `json:"token"`
	Value json.RawMessage `json:"value"`
}

// WorkDoneProgress 是 $/progress 里 workDone 进度的值（begin / report / end 共用；Percentage 为 nil 是没给）。
type WorkDoneProgress struct {
	Kind        string `json:"kind"` // "begin"、"report"、"end"
	Title       string `json:"title,omitempty"`
	Message     string `json:"message,omitempty"`
	Percentage  *int   `json:"percentage,omitempty"`
	Cancellable bool   `json:"cancellable,omitempty"`
}

// progressEvery 是进度变化触发 Changed 的最小间隔。
const progressEvery = 250 * time.Millisecond

// progressRunes 是 Status.Progress 最长几个字符。
const progressRunes = 80

type progressItem struct {
	title, message string
	pct            *int
	seq            int // 最后一次更新的序号：最大的是“当前”
}

// text 是一行进度：title: message (n%)。
func (p *progressItem) text() string {
	t := p.title
	if p.message != "" {
		if t != "" {
			t += ": "
		}
		t += p.message
	}
	if p.pct != nil {
		t += fmt.Sprintf(" (%d%%)", *p.pct)
	}
	t = strings.Join(strings.Fields(t), " ") // 消息里有换行时并成一行
	if r := []rune(t); len(r) > progressRunes {
		t = string(r[:progressRunes-1]) + "…"
	}
	return t
}

// onProgress 处理 $/progress（在连接的分派 goroutine 上）。
func (s *Server) onProgress(ss *session, p ProgressParams) {
	var v WorkDoneProgress
	if json.Unmarshal(p.Value, &v) != nil || v.Kind == "" {
		return // 不是 workDone 进度（partialResult 之类）
	}
	key := string(p.Token)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sess != ss {
		return
	}
	ss.progSeq++
	switch v.Kind {
	case "begin":
		ss.progress[key] = &progressItem{title: v.Title, message: v.Message, pct: v.Percentage, seq: ss.progSeq}
	case "report":
		it := ss.progress[key]
		if it == nil {
			it = &progressItem{} // 没见过 begin：照样显示
			ss.progress[key] = it
		}
		if v.Message != "" {
			it.message = v.Message
		}
		if v.Percentage != nil {
			it.pct = v.Percentage
		}
		it.seq = ss.progSeq
	case "end":
		delete(ss.progress, key)
	default:
		return
	}
	var cur *progressItem
	for _, it := range ss.progress {
		if cur == nil || it.seq > cur.seq {
			cur = it
		}
	}
	text := ""
	if cur != nil {
		text = cur.text()
	}
	if text == s.progText {
		return
	}
	s.progText = text
	s.progressChangedLocked()
}

// progressChangedLocked 触发一次 Changed，离上次不到 progressEvery 时排到那时再发（那时发的是当时的状态）。
func (s *Server) progressChangedLocked() {
	if s.progTimer != nil {
		return // 已经排着一次
	}
	now := s.m.o.Clock.Now()
	if wait := progressEvery - now.Sub(s.progLast); wait > 0 && !s.progLast.IsZero() {
		var t Timer
		t = s.m.o.Clock.AfterFunc(wait, func() {
			s.mu.Lock() // AfterFunc 返回、t 赋好值之后才拿得到锁
			defer s.mu.Unlock()
			if s.progTimer != t {
				return // 进程停了，已经取消
			}
			s.progTimer = nil
			s.progLast = s.m.o.Clock.Now()
			s.emitChangedLocked()
		})
		s.progTimer = t
		return
	}
	s.progLast = now
	s.emitChangedLocked()
}
