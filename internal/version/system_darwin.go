package version

import (
	"cmp"
	"runtime"
	"syscall"
)

// System 是这台机器的系统版本和芯片，如 "macOS 27.2 · Apple M3 Max"；读不到的部分写架构。
func System() string {
	name := "macOS"
	if v, err := syscall.Sysctl("kern.osproductversion"); err == nil && v != "" {
		name += " " + v
	}
	chip, _ := syscall.Sysctl("machdep.cpu.brand_string")
	return name + " · " + cmp.Or(chip, runtime.GOARCH)
}
