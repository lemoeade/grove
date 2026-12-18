package render

import (
	"encoding/base64"
	"slices"
	"strconv"
	"strings"
)

// DecodeDataURL 解 data:[类型][;base64],数据，写错了的 ok 为 false。照浏览器的：先解 %xx（% 后面不是两位十六进制的照写），
// base64 里的空白、少写的 = 都不要紧。
func DecodeDataURL(u string) (data []byte, ok bool) {
	meta, payload, ok := strings.Cut(u, ",")
	meta = strings.ToLower(meta)
	if !ok || !strings.HasPrefix(meta, "data:") {
		return nil, false
	}
	data = make([]byte, 0, len(payload))
	for i := 0; i < len(payload); i++ {
		c := payload[i]
		if c == '%' && i+2 < len(payload) {
			if n, err := strconv.ParseUint(payload[i+1:i+3], 16, 8); err == nil {
				c = byte(n)
				i += 2
			}
		}
		data = append(data, c)
	}
	if !strings.HasSuffix(meta, ";base64") {
		return data, true
	}
	data = slices.DeleteFunc(data, func(c byte) bool { return strings.IndexByte(" \t\r\n\f=", c) >= 0 })
	if data, err := base64.RawStdEncoding.AppendDecode(nil, data); err == nil {
		return data, true
	}
	return nil, false
}
