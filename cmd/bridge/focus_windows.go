package main

import (
	"path/filepath"
	"syscall"
	"unsafe"
)

// Resolve user32 from the system directory, never the game's mod directory.
// In a headless or incompatible Wine environment V4 cannot confirm focus.
func foregroundReader() func() uint32 {
	var dir [syscall.MAX_PATH]uint16
	getDir := syscall.NewLazyDLL("kernel32.dll").NewProc("GetSystemDirectoryW")
	if getDir.Find() != nil {
		return nil
	}
	n, _, _ := getDir.Call(uintptr(unsafe.Pointer(&dir[0])), uintptr(len(dir)))
	if n == 0 || n >= uintptr(len(dir)) {
		return nil
	}
	user32 := syscall.NewLazyDLL(filepath.Join(syscall.UTF16ToString(dir[:n]), "user32.dll"))
	window := user32.NewProc("GetForegroundWindow")
	owner := user32.NewProc("GetWindowThreadProcessId")
	if window.Find() != nil || owner.Find() != nil {
		return nil
	}
	return func() uint32 {
		hwnd, _, _ := window.Call()
		if hwnd == 0 {
			return 0
		}
		var pid uint32
		thread, _, _ := owner.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		if thread == 0 {
			return 0
		}
		return pid
	}
}
