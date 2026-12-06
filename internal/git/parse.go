package git

import (
	"bytes"
	"math"
	"time"
	"unsafe"
)

// 这个文件放 internal/git 各解析器共用的零分配字节扫描与整数/时间解析辅助函数。

// nextNul 从 rem 切出下一条 NUL 结尾（或末尾最后一条）的记录。
func nextNul(rem []byte) (rec, rest []byte, ok bool) {
	if len(rem) == 0 {
		return nil, nil, false
	}
	if i := bytes.IndexByte(rem, 0); i >= 0 {
		return rem[:i], rem[i+1:], true
	}
	return rem, nil, true
}

// nextLine 从 rem 切出下一行（去掉末尾 \n 与可选 \r，语义与 bufio.ScanLines 一致）。
func nextLine(rem []byte) (line, rest []byte, ok bool) {
	if len(rem) == 0 {
		return nil, nil, false
	}
	if i := bytes.IndexByte(rem, '\n'); i >= 0 {
		line, rest = rem[:i], rem[i+1:]
	} else {
		line, rest = rem, nil
	}
	if len(line) > 0 && line[len(line)-1] == '\r' {
		line = line[:len(line)-1]
	}
	return line, rest, true
}

// cutByte 按单个字节 sep 切分 b（零分配版 bytes.Cut）。
func cutByte(b []byte, sep byte) (before, after []byte, ok bool) {
	if i := bytes.IndexByte(b, sep); i >= 0 {
		return b[:i], b[i+1:], true
	}
	return b, nil, false
}

// parseInt64Bytes 零分配解析十进制有符号整数。
func parseInt64Bytes(b []byte) (int64, bool) {
	if len(b) == 0 {
		return 0, false
	}
	neg := false
	i := 0
	switch b[0] {
	case '-':
		neg = true
		i = 1
	case '+':
		i = 1
	}
	if i >= len(b) {
		return 0, false
	}
	var n uint64
	for ; i < len(b); i++ {
		c := b[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		d := uint64(c - '0')
		if n > (uint64(math.MaxInt64)+1-d)/10 {
			return 0, false
		}
		n = n*10 + d
	}
	if neg {
		if n > uint64(math.MaxInt64)+1 {
			return 0, false
		}
		return -int64(n), true
	}
	if n > math.MaxInt64 {
		return 0, false
	}
	return int64(n), true
}

// parseIntBytes 零分配解析十进制整数。
func parseIntBytes(b []byte) (int, bool) {
	v, ok := parseInt64Bytes(b)
	return int(v), ok
}

// parseUnixOrRFC3339 优先按 Unix 秒数零分配解析时间，否则回退到 RFC3339（兼容旧格式或测试夹具）。
func parseUnixOrRFC3339(b []byte) time.Time {
	if len(b) == 0 {
		return time.Time{}
	}
	if sec, ok := parseInt64Bytes(b); ok {
		return time.Unix(sec, 0)
	}
	t, _ := time.Parse(time.RFC3339, string(b))
	return t
}

// strArena 按 4 KB 块拷贝字节并产出不可变 string：消除大批量解析时的成千上万次小字符串堆分配，
// 同时每块上限 4 KB，单个字符串被外部长期持有时最多牵连 4 KB，绝不钉住原始 git 输出缓冲。
type strArena struct {
	buf []byte
}

const strArenaChunk = 4096

func (a *strArena) copy(b []byte) string {
	n := len(b)
	if n == 0 {
		return ""
	}
	if n > strArenaChunk/2 {
		return string(b)
	}
	if cap(a.buf)-len(a.buf) < n {
		a.buf = make([]byte, 0, strArenaChunk)
	}
	start := len(a.buf)
	a.buf = append(a.buf, b...)
	return unsafe.String(&a.buf[start], n)
}

func (a *strArena) intern(m map[string]string, b []byte) string {
	if len(b) == 0 {
		return ""
	}
	if s, ok := m[string(b)]; ok {
		return s
	}
	s := a.copy(b)
	m[s] = s
	return s
}
