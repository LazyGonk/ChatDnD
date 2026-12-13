//go:build windows

package main

import "syscall"

var (
	kernel32           = syscall.NewLazyDLL("kernel32.dll")
	procSetConsoleMode = kernel32.NewProc("SetConsoleMode")
)

// enableVirtualTerminal turns on ANSI escape processing for conhost. Windows
// Terminal already honours it; legacy conhost needs the mode bit set or the
// escape codes print as literal garbage. syscall has GetConsoleMode but no
// SetConsoleMode, so the proc is called directly.
func enableVirtualTerminal() bool {
	handle, err := syscall.GetStdHandle(-11) // STD_OUTPUT_HANDLE
	if err != nil {
		return false
	}
	var mode uint32
	if err := syscall.GetConsoleMode(handle, &mode); err != nil {
		return false
	}
	const enableVirtualTerminalProcessing = 0x0004
	ok, _, _ := procSetConsoleMode.Call(uintptr(handle), uintptr(mode|enableVirtualTerminalProcessing))
	return ok != 0
}
