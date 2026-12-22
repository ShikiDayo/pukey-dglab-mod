package main

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
)

// In a separate disposable directory only, act as a short-lived DLL child.
// Compare fingerprints of test material, never persist a usable pairing ID.
func TestMain(m *testing.M) {
	if len(os.Args) != 5 || os.Args[1] != "--parent" || os.Args[3] != "--pipe" {
		os.Exit(m.Run())
	}
	ids, _, err := readPairing(os.Args[4])
	if err != nil || ids == ([32]byte{}) || [16]byte(ids[:16]) == [16]byte(ids[16:]) {
		os.Exit(1)
	}
	exe, err := os.Executable()
	if err != nil {
		os.Exit(1)
	}
	a, b := sha256.Sum256(ids[:16]), sha256.Sum256(ids[16:])
	if os.WriteFile(filepath.Join(filepath.Dir(exe), "probe.bin"), append(a[:], b[:]...), 0600) != nil {
		os.Exit(1)
	}
}
