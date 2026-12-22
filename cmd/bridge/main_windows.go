package main

import (
	"io"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/ShikiDayo/pukey-dglab-mod/internal/device"
)

// Only the numeric handle travels on the command line. The DLL keeps the
// other end open until mod reload/unload, independently of map changes.
func readPairing(handle string) ([32]byte, <-chan struct{}, error) {
	var ids [32]byte
	h, err := strconv.ParseUint(handle, 10, 64)
	if err != nil || h == 0 {
		return ids, nil, os.ErrInvalid
	}
	f := os.NewFile(uintptr(h), "pairing pipe")
	if f == nil {
		return ids, nil, os.ErrInvalid
	}
	if _, err := io.ReadFull(f, ids[:]); err != nil {
		f.Close()
		return ids, nil, err
	}
	done := make(chan struct{})
	go func() {
		var b [1]byte
		f.Read(b[:]) // EOF or any unexpected data revokes this launch
		close(done)
		f.Close()
	}()
	return ids, done, nil
}

func main() {
	if len(os.Args) != 5 || os.Args[1] != "--parent" || os.Args[3] != "--pipe" {
		return
	}
	pid, err := strconv.ParseUint(os.Args[2], 10, 32)
	if err != nil || pid == 0 || int(pid) != os.Getppid() {
		return
	}
	parent, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return
	}
	defer syscall.CloseHandle(parent)
	ids, done, err := readPairing(os.Args[4])
	if err != nil {
		return
	}
	exe, err := os.Executable()
	if err != nil || os.Chdir(filepath.Dir(exe)) != nil {
		return
	}
	name, _ := syscall.UTF16PtrFromString("bridge.lock")
	// Sharing=0. The OS releases the lock even after a crash.
	var lock syscall.Handle
	for i := 0; ; i++ {
		lock, err = syscall.CreateFile(name, syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
		if err == nil {
			break
		}
		if err != syscall.Errno(32) || i >= 50 { // sharing violation during reload
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	defer syscall.CloseHandle(lock)
	b := newBridge(device.NewWithPairing(ids))
	b.focus = focusMonitor{parent: uint32(pid), foregroundPID: foregroundReader()}
	defer b.shutdown()
	for {
		if state, err := syscall.WaitForSingleObject(parent, 20); err != nil || state != syscall.WAIT_TIMEOUT {
			return
		}
		select {
		case <-done:
			return
		default:
		}
		if !b.poll(time.Now()) {
			return
		}
	}
}
