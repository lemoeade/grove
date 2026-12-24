package procs

import (
	"bytes"
	"encoding/binary"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// proc_info 的调用号和种类（<sys/proc_info.h>；libproc 是对它的包装，用 libproc 要 cgo）。
const (
	callList = 1 // PROC_INFO_CALL_LISTPIDS
	callInfo = 2 // PROC_INFO_CALL_PIDINFO

	listGroup  = 2 // PROC_PGRP_ONLY
	listParent = 6 // PROC_PPID_ONLY

	infoTask     = 4    // PROC_PIDTASKINFO
	infoTaskSize = 96   // struct proc_taskinfo，常驻内存（pti_resident_size）在第 8 个字节
	infoDirs     = 9    // PROC_PIDVNODEPATHINFO
	infoDirsSize = 2352 // struct proc_vnodepathinfo：当前目录、根目录各一个 vnode_info（152 字节）加路径（1024 字节）
	dirPathAt    = 152
	dirPathLen   = 1024

	statZombie = 5 // SZOMB
)

// procInfo 是一次 proc_info，返回写进 buf 的字节数；出错为 0。
func procInfo(call, id, kind int, buf []byte) int {
	n, _, errno := syscall.Syscall6(syscall.SYS_PROC_INFO, uintptr(call), uintptr(id), uintptr(kind), 0,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if errno != 0 {
		return 0
	}
	return min(int(n), len(buf))
}

// list 是 kind 这样查 id（父进程、进程组）得到的进程号；刚好读满时可能没读完，加大再读。
func list(kind, id int) []int {
	for size := 1 << 10; ; size *= 4 {
		buf := make([]byte, size)
		n := procInfo(callList, kind, id, buf)
		if n == size && size < 1<<20 {
			continue
		}
		var pids []int
		for i := 0; i+4 <= n; i += 4 {
			if pid := int(binary.NativeEndian.Uint32(buf[i:])); pid > 0 {
				pids = append(pids, pid)
			}
		}
		return pids
	}
}

func get(pid int) (Proc, bool) {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(k.Proc.P_pid) != pid || k.Proc.P_stat == statZombie {
		return Proc{}, false
	}
	p := Proc{PID: pid, Parent: int(k.Eproc.Ppid), Group: int(k.Eproc.Pgid), Front: max(0, int(k.Eproc.Tpgid)),
		Name:  unix.ByteSliceToString(k.Proc.P_comm[:]),
		Start: k.Proc.P_starttime.Sec*1e6 + int64(k.Proc.P_starttime.Usec)}
	if k.Eproc.Tdev != -1 { // NODEV
		p.TTY = int(k.Eproc.Tdev)
	}
	return p, true
}

func children(parent int) []Proc {
	var kids []Proc
	for _, pid := range list(listParent, parent) {
		if p, ok := Get(pid); ok && p.Parent == parent {
			kids = append(kids, p)
		}
	}
	return kids
}

// args 读 kern.procargs2：参数个数（int32）、可执行文件的路径、补齐的 0，再是一个个以 0 结尾的参数，后面的环境变量不看。
func args(pid int) []string {
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(b) < 4 {
		return nil
	}
	n := int(binary.NativeEndian.Uint32(b))
	_, b, _ = bytes.Cut(b[4:], []byte{0})
	b = bytes.TrimLeft(b, "\x00")
	var out []string
	for len(out) < n && len(b) > 0 {
		var a []byte
		a, b, _ = bytes.Cut(b, []byte{0})
		out = append(out, string(a))
	}
	return out
}

func cwd(pid int) string {
	buf := make([]byte, infoDirsSize)
	if procInfo(callInfo, pid, infoDirs, buf) != infoDirsSize {
		return ""
	}
	return unix.ByteSliceToString(buf[dirPathAt : dirPathAt+dirPathLen])
}

func memory(group int) (n int, rss int64) {
	buf := make([]byte, infoTaskSize)
	for _, pid := range list(listGroup, group) {
		if procInfo(callInfo, pid, infoTask, buf) == infoTaskSize {
			n, rss = n+1, rss+int64(binary.NativeEndian.Uint64(buf[8:]))
		}
	}
	return n, rss
}
