//go:build !unix && !windows

package askpass

// processDead 在非 Unix 平台上保守返回 false，不误删仍在使用的临时文件。
func processDead(int) bool { return false }
