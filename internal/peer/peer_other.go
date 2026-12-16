//go:build !darwin && !freebsd && !dragonfly && !linux && !windows

package peer

// 别的系统上问不了对面是谁，只靠套接字的权限。
func check(uintptr) error { return nil }
