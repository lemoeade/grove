//go:build !darwin

package files

import "os"

// copyXattrs 在非 macOS 平台上不做扩展属性复制。
func copyXattrs(from string, to *os.File) error { return nil }
