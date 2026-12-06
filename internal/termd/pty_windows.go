//go:build windows

package termd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32                              = syscall.NewLazyDLL("kernel32.dll")
	procCreatePseudoConsole               = kernel32.NewProc("CreatePseudoConsole")
	procResizePseudoConsole               = kernel32.NewProc("ResizePseudoConsole")
	procClosePseudoConsole                = kernel32.NewProc("ClosePseudoConsole")
	procInitializeProcThreadAttributeList = kernel32.NewProc("InitializeProcThreadAttributeList")
	procUpdateProcThreadAttribute         = kernel32.NewProc("UpdateProcThreadAttribute")
	procDeleteProcThreadAttributeList     = kernel32.NewProc("DeleteProcThreadAttributeList")
)

const (
	procThreadAttributePseudoConsole = 0x00020016
	extendedStartupInfoPresent       = 0x00080000
	createUnicodeEnvironment         = 0x00000400
)

type startupInfoEx struct {
	syscall.StartupInfo
	attributes uintptr
}

// proc 是跑在 Windows ConPTY 里的 shell 进程。
type proc struct {
	mu      sync.Mutex
	console uintptr // HPCON，关闭后清零
	in      *os.File
	out     *os.File
	process syscall.Handle // 进程退出并回收后清零
	procID  int
	done    chan struct{} // shell 退出时关上，之后 code 可读
	code    int
}

func startProc(o procSpec) (*proc, error) {
	if err := procCreatePseudoConsole.Find(); err != nil {
		return nil, errors.New("pty: ConPTY 需要 Windows 10 1809 及以上版本")
	}
	// ConPTY 从 inR 读输入、向 outW 写输出；本侧向 inW 写输入、从 outR 读输出。
	var inR, inW, outR, outW syscall.Handle
	if err := syscall.CreatePipe(&inR, &inW, nil, 0); err != nil {
		return nil, fmt.Errorf("pty: %w", err)
	}
	if err := syscall.CreatePipe(&outR, &outW, nil, 0); err != nil {
		syscall.CloseHandle(inR)
		syscall.CloseHandle(inW)
		return nil, fmt.Errorf("pty: %w", err)
	}
	var console uintptr
	r, _, _ := procCreatePseudoConsole.Call(
		conptyCoord(o.Cols, o.Rows),
		uintptr(inR),
		uintptr(outW),
		0,
		uintptr(unsafe.Pointer(&console)),
	)
	// ConPTY 内部已持有自己的管道副本，及时关闭本侧对端句柄。
	syscall.CloseHandle(inR)
	syscall.CloseHandle(outW)
	if r != 0 {
		syscall.CloseHandle(inW)
		syscall.CloseHandle(outR)
		return nil, fmt.Errorf("pty: CreatePseudoConsole: %w", syscall.Errno(r&0xFFFF))
	}
	p := &proc{
		console: console,
		in:      os.NewFile(uintptr(inW), "conpty-in"),
		out:     os.NewFile(uintptr(outR), "conpty-out"),
		done:    make(chan struct{}),
	}
	if err := p.spawn(o); err != nil {
		p.in.Close()
		p.out.Close()
		procClosePseudoConsole.Call(console)
		p.console = 0
		return nil, err
	}
	procHandle := p.process
	go func() {
		var code uint32
		if _, err := syscall.WaitForSingleObject(procHandle, syscall.INFINITE); err == nil {
			_ = syscall.GetExitCodeProcess(procHandle, &code)
		}
		p.mu.Lock()
		p.process = 0
		p.mu.Unlock()
		_ = syscall.CloseHandle(procHandle)
		p.code = int(code)
		close(p.done)
	}()
	return p, nil
}

func (p *proc) spawn(o procSpec) error {
	var size uintptr
	procInitializeProcThreadAttributeList.Call(0, 1, 0, uintptr(unsafe.Pointer(&size)))
	list := make([]byte, size)
	if r, _, err := procInitializeProcThreadAttributeList.Call(
		uintptr(unsafe.Pointer(&list[0])), 1, 0, uintptr(unsafe.Pointer(&size)),
	); r == 0 {
		return fmt.Errorf("pty: InitializeProcThreadAttributeList: %w", err)
	}
	defer procDeleteProcThreadAttributeList.Call(uintptr(unsafe.Pointer(&list[0])))
	if r, _, err := procUpdateProcThreadAttribute.Call(
		uintptr(unsafe.Pointer(&list[0])), 0,
		procThreadAttributePseudoConsole, p.console, unsafe.Sizeof(p.console), 0, 0,
	); r == 0 {
		return fmt.Errorf("pty: UpdateProcThreadAttribute: %w", err)
	}
	si := startupInfoEx{attributes: uintptr(unsafe.Pointer(&list[0]))}
	si.Cb = uint32(unsafe.Sizeof(si))
	// 显式置为无效标准句柄，让子进程走伪控制台本身而不是继承父进程重定向的管道。
	si.Flags = syscall.STARTF_USESTDHANDLES
	si.StdInput = syscall.InvalidHandle
	si.StdOutput = syscall.InvalidHandle
	si.StdErr = syscall.InvalidHandle

	cmdline, err := syscall.UTF16PtrFromString(conptyCommandLine(o.Path, o.Args))
	if err != nil {
		return err
	}
	var dir *uint16
	if o.Dir != "" {
		if dir, err = syscall.UTF16PtrFromString(o.Dir); err != nil {
			return err
		}
	}
	var env *uint16
	if o.Env != nil {
		block := conptyEnvBlock(o.Env)
		env = &block[0]
	}
	var pi syscall.ProcessInformation
	err = syscall.CreateProcess(
		nil, cmdline, nil, nil, false,
		extendedStartupInfoPresent|createUnicodeEnvironment,
		env, dir, &si.StartupInfo, &pi,
	)
	if err != nil {
		return fmt.Errorf("pty: 启动 %s：%w", o.Path, err)
	}
	_ = syscall.CloseHandle(pi.Thread)
	p.process = pi.Process
	p.procID = int(pi.ProcessId)
	return nil
}

// closeMaster 幂等关闭伪控制台：先关输入管道，再在后台 goroutine 调 ClosePseudoConsole 和关输出管道，
// 避免在 Windows 11 24H2 之前因输出管道未排空而与 Read 死锁。
func (p *proc) closeMaster() {
	p.mu.Lock()
	console := p.console
	p.console = 0
	p.mu.Unlock()
	if console == 0 {
		return
	}
	_ = p.in.Close()
	go func() {
		procClosePseudoConsole.Call(console)
		_ = p.out.Close()
	}()
}

// Read 读 shell 的输出；管道断开或关闭时返回 io.EOF。
func (p *proc) Read(b []byte) (int, error) {
	n, err := p.out.Read(b)
	if err != nil && n == 0 && (errors.Is(err, os.ErrClosed) || errors.Is(err, windows.ERROR_BROKEN_PIPE)) {
		err = io.EOF
	}
	return n, err
}

func (p *proc) Write(b []byte) (int, error) { return p.in.Write(b) }

func (p *proc) pid() int { return p.procID }

func (p *proc) resize(cols, rows, cellW, cellH int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.console == 0 {
		return os.ErrClosed
	}
	if r, _, _ := procResizePseudoConsole.Call(p.console, conptyCoord(cols, rows)); r != 0 {
		return fmt.Errorf("pty: ResizePseudoConsole: %w", syscall.Errno(r&0xFFFF))
	}
	return nil
}

// busy 遍历进程快照检查 shell 是否存在仍在运行的子进程（忽略 conhost.exe / OpenConsole.exe）。
func (p *proc) busy() bool {
	pid := p.pid()
	if pid <= 0 {
		return false
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(snap)
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := windows.Process32First(snap, &pe); err != nil {
		return false
	}
	target := uint32(pid)
	for {
		if pe.ParentProcessID == target && pe.ProcessID != target {
			exe := windows.UTF16ToString(pe.ExeFile[:])
			if !strings.EqualFold(exe, "conhost.exe") && !strings.EqualFold(exe, "OpenConsole.exe") {
				return true
			}
		}
		if err := windows.Process32Next(snap, &pe); err != nil {
			break
		}
	}
	return false
}

// hangup 关闭伪控制台，最多等 2 秒让 shell 退出，仍存活时强制结束进程。
func (p *proc) hangup() {
	select {
	case <-p.done:
		p.closeMaster()
		return
	default:
	}
	p.closeMaster()
	go func() {
		t := time.NewTimer(2 * time.Second)
		defer t.Stop()
		select {
		case <-p.done:
		case <-t.C:
			p.mu.Lock()
			if p.process != 0 {
				_ = syscall.TerminateProcess(p.process, 1)
			}
			p.mu.Unlock()
		}
	}()
}

// conptyCoord 把行列数打包成 ConPTY 按值接收的 COORD。
func conptyCoord(cols, rows int) uintptr {
	return uintptr(uint16(max(1, min(cols, 0x7FFF)))) | uintptr(uint16(max(1, min(rows, 0x7FFF))))<<16
}

// conptyCommandLine 按 Windows C 运行时规则拼接命令行；args[0] 是程序名。
func conptyCommandLine(path string, args []string) string {
	parts := []string{syscall.EscapeArg(path)}
	if len(args) > 1 {
		for _, a := range args[1:] {
			parts = append(parts, syscall.EscapeArg(a))
		}
	}
	return strings.Join(parts, " ")
}

// conptyEnvBlock 把环境变量编码为 CreateProcess 所需的双 NUL 结尾 UTF-16 块。
func conptyEnvBlock(env []string) []uint16 {
	var b []uint16
	for _, kv := range env {
		b = append(b, utf16.Encode([]rune(kv))...)
		b = append(b, 0)
	}
	if len(b) == 0 {
		b = append(b, 0)
	}
	return append(b, 0)
}
