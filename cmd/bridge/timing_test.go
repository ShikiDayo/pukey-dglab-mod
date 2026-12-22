package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

func liveMailbox(t *testing.T, protocol string) (*bridge, *fake, time.Time) {
	t.Helper()
	b, d, now := mailbox(t)
	for _, action := range []string{"openServer", "tick", "start"} {
		post(t, b, now, strings.Replace(packet(b, action), " 4 playing", " "+protocol+" playing", 1))
		if action == "openServer" {
			finishScan(t, b, now)
			d.Connected, d.Ready = true, true
		}
	}
	if !d.Server || !d.Armed || b.ip == "" {
		t.Fatal("expected active test session")
	}
	return b, d, now
}

func statusField(t *testing.T, key string) string {
	t.Helper()
	data, err := os.ReadFile("status.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if value, ok := strings.CutPrefix(line, key+"="); ok {
			return value
		}
	}
	t.Fatal("missing field", key)
	return ""
}

func TestTurnDeadline(t *testing.T) {
	for _, tc := range []struct {
		name       string
		poll, lock time.Duration
		fresh      bool
	}{
		{"399ms", 399, 399, true},
		{"400ms", 400, 400, false},
		{"blocked-on-device", 399, 400, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, d, now := mailbox(t)
			d.Server, d.Connected, d.Ready = true, true, true
			post(t, b, now, packet(b, "tick"))
			d.lockedAt = now.Add(tc.lock * time.Millisecond)
			post(t, b, now.Add(tc.poll*time.Millisecond), packet(b, "start"))
			if d.Armed != tc.fresh || (d.updates == 2) != tc.fresh || b.canStart {
				t.Fatal("unexpected sample or start at deadline")
			}
		})
	}
}

func TestScanDoesNotBlockOrRenewAddress(t *testing.T) {
	for _, result := range []string{"lost", "hung"} {
		t.Run(result, func(t *testing.T) {
			b, d, now := liveMailbox(t, "4")
			b.scanned = now.Add(-scanEvery)
			gate := make(chan struct{})
			defer close(gate)
			b.list = func() []string {
				<-gate
				if result == "lost" {
					return nil
				}
				return []string{"192.168.10.11"}
			}
			b.poll(now)
			pending := b.scan
			if pending == nil {
				t.Fatal("periodic scan did not start")
			}
			for i, action := range []string{"tick", "refresh", "tick", "tick"} {
				updates := d.updates
				post(t, b, now.Add(time.Duration(i+1)*200*time.Millisecond), packet(b, action))
				if d.updates != updates+1 || !d.Armed || b.scan != pending {
					t.Fatal("slow NIC interfered with active exchange or started an overlapping scan")
				}
			}
			if result == "lost" {
				gate <- struct{}{}
				finishScan(t, b, now.Add(800*time.Millisecond))
			}
			post(t, b, now.Add(scanLimit-scanEvery), packet(b, "tick"))
			if d.Server || d.Armed || b.ip != "" || d.StopReason != "network-lost" {
				t.Fatal("lost or unconfirmed address retained a listener")
			}
			if result == "hung" {
				if !strings.Contains(statusField(t, "diagnostic"), "pending=1000") {
					t.Fatal("missing in-flight scan age")
				}
				post(t, b, now.Add(time.Second), packet(b, "openServer"))
				gate <- struct{}{}
				finishScan(t, b, now.Add(time.Second))
				if d.Server || d.Armed {
					t.Fatal("an open was deferred until IP recovery")
				}
			}
		})
	}
}

func TestExpiredOpenDoesNotLeaveListener(t *testing.T) {
	b, d, now := mailbox(t)
	d.lockedAt = now.Add(lease)
	post(t, b, now.Add(399*time.Millisecond), packet(b, "openServer"))
	if d.Server || b.ip != "" || b.qr != "" || d.updates != 0 || d.closes != 1 {
		t.Fatal("late bind survived the lifetime of the click")
	}
}

func TestSlowPublishRejectsDeadTurn(t *testing.T) {
	b, d, now := liveMailbox(t, "4")
	d.onStatus = func() { b.clock = func() time.Time { return now.Add(lease) } }
	post(t, b, now, packet(b, "tick"))
	d.onStatus = nil
	if !d.Armed || !d.IPCWait || !b.dirty || d.StopReason != "" {
		t.Fatal("publication extended a stale target")
	}
	updates := d.updates
	post(t, b, now.Add(lease), packet(b, "start"))
	b.poll(now.Add(lease + 1))
	if d.updates != updates || !d.Armed || !d.IPCWait || b.canStart {
		t.Fatal("dead turn accepted or omitted pause")
	}
}

func TestPublishErrorInvalidatesClick(t *testing.T) {
	b, d, now := liveMailbox(t, "4")
	if err := os.Mkdir("status.tmp", 0700); err != nil {
		t.Fatal(err)
	}
	post(t, b, now, packet(b, "tick"))
	if !b.dirty || d.Armed || d.StopReason != "ipc-publish" {
		t.Fatal("publication failure did not revoke output")
	}
	if err := os.Remove("status.tmp"); err != nil {
		t.Fatal(err)
	}
	updates := d.updates
	post(t, b, now, packet(b, "start"))
	b.poll(now)
	if b.dirty || d.updates != updates || d.Armed || b.canStart || statusField(t, "stopReason") != "ipc-publish" {
		t.Fatal("failed turn consumed or stop reason lost")
	}
}

func TestCloseDuringScan(t *testing.T) {
	b, d, now := liveMailbox(t, "4")
	gate := make(chan struct{})
	defer close(gate)
	b.list = func() []string {
		<-gate
		return []string{"192.168.10.11"}
	}
	post(t, b, now, packet(b, "refresh"))
	post(t, b, now, packet(b, "stop"))
	if d.Armed || !d.Server || d.StopReason != "lua-stop" {
		t.Fatal("pending scan suppressed stop")
	}
	post(t, b, now, packet(b, "closeServer"))
	gate <- struct{}{}
	finishScan(t, b, now)
	post(t, b, now, packet(b, "tick"))
	if d.Server || d.Armed || b.ip != "" || d.StopReason != "lua-stop" {
		t.Fatal("close lost or stop reason overwritten")
	}
}

func TestReadDelayDiagnostics(t *testing.T) {
	for _, op := range []string{"rename", "read"} {
		t.Run(op, func(t *testing.T) {
			b, d, now := liveMailbox(t, "4")
			b.poll(now.Add(100 * time.Millisecond))
			b.read = func() ([]byte, error) {
				b.clock = func() time.Time { return now.Add(lease) }
				if op == "rename" {
					return nil, &os.LinkError{Op: op, Old: "private", Err: os.ErrPermission}
				}
				return nil, &os.PathError{Op: op, Path: "private", Err: os.ErrPermission}
			}
			d.Diagnostic, d.Connections = "v4 seq=6", 7
			updates := d.updates
			post(t, b, now.Add(300*time.Millisecond), packet(b, "tick"))
			if d.Armed || d.StopReason != "ipc-invalid" || d.updates != updates || statusField(t, "connections") != "7" {
				t.Fatal("late sample or missing connection count")
			}
			diag := statusField(t, "diagnostic")
			for _, want := range []string{"turnAge=400", "lastAcceptedAge=400", "pollGap=200", "scan=", "read=100", "errors=1", "io=" + op, "v4 seq=6"} {
				if !strings.Contains(diag, want) {
					t.Fatal("missing diagnostic field", want)
				}
			}
			for _, secret := range []string{"private", b.ip, b.session, "example.invalid"} {
				if strings.Contains(diag, secret) {
					t.Fatal("private data in diagnostic")
				}
			}
			b.read = readFrame
			post(t, b, now.Add(lease+1), packet(b, "tick"))
			if statusField(t, "diagnostic") != diag || d.Armed {
				t.Fatal("stop details overwritten by recovery")
			}
			post(t, b, now.Add(lease+2), packet(b, "start"))
			if !d.Armed || statusField(t, "diagnostic") != "" {
				t.Fatal("diagnostic survived manual start")
			}
		})
	}
}

func TestFailedListenerRequiresManualOpen(t *testing.T) {
	b, d, now := liveMailbox(t, "4")
	const failure = "Ошибка слушателя"
	d.Server, d.Message = false, failure
	stub{d}.StopBecause("listener-error")
	post(t, b, now, packet(b, "tick"))
	post(t, b, now, packet(b, "tick"))
	if d.closes != 1 || b.ip != "" || d.Armed || d.Server || b.canStart || statusField(t, "message") != failure || statusField(t, "stopReason") != "listener-error" {
		t.Fatal("failed listener not released, or reason was lost")
	}
	post(t, b, now, packet(b, "openServer"))
	if !d.Server || b.ip == "" || d.Armed || b.message != "" {
		t.Fatal("manual reopen failed or granted permission")
	}
}

func TestSettingsChangeKeepsSocketNotClick(t *testing.T) {
	for _, protocol := range []string{"3", "4"} {
		t.Run(protocol, func(t *testing.T) {
			b, d, now := liveMailbox(t, protocol)
			ip := b.ip
			for _, action := range []string{"tick", "start"} {
				data := strings.Replace(packet(b, action), " 4 playing", " "+protocol+" playing", 1)
				data = strings.Replace(data, "100 60 0 10 0 each 10 500 50 100", "10 100 0 10 0 each 20 400 80 100", 1)
				if action == "start" {
					data = strings.Replace(data, " 10 100 0", " 9 100 0", 1)
				}
				post(t, b, now, data)
				if d.Armed || d.starts != 1 || d.StopReason != "settings-change" || d.closes != 0 || !d.Server || !d.Connected || b.ip != ip {
					t.Fatal("config change dropped listener or retained stale permission")
				}
			}
		})
	}
}
