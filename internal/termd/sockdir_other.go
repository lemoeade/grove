//go:build !unix && !windows

package termd

import "os"

// sockFallbackDir 在非 Unix 平台上直接返回系统临时目录。
func sockFallbackDir() string { return os.TempDir() }
