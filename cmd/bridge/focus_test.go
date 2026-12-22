package main

import (
	"strconv"
	"testing"
	"time"

	"github.com/ShikiDayo/pukey-dglab-mod/internal/device"
)

func watchWindow(b *bridge, now time.Time) *uint32 {
	pid := uint32(17)
	b.focus = focusMonitor{parent: pid, foregroundPID: func() uint32 { return pid }}
	b.poll(now)
	return &pid
}

func TestFocusKeepsTurnForStop(t *testing.T) {
	for _, transition := range []string{"leave", "return"} {
		t.Run(transition, func(t *testing.T) {
			b, d, now := liveMailbox(t, "4")
			pid := watchWindow(b, now)
			*pid = 42
			if transition == "return" {
				post(t, b, now, packet(b, "tick"))
				*pid = b.focus.parent
			}
			turn, updates := b.turn, d.updates
			stop := packet(b, "stop")
			b.poll(now.Add(20 * time.Millisecond))
			if b.turn != turn || d.updates != updates || !d.FocusWait || !d.Holding {
				t.Fatal("focus change refreshed the sample or discarded the outstanding turn")
			}
			post(t, b, now.Add(30*time.Millisecond), stop)
			*pid = b.focus.parent
			for range 3 {
				post(t, b, now.Add(100*time.Millisecond), packet(b, "tick"))
			}
			if d.Armed || d.FocusWait || d.StopReason != "lua-stop" || d.closes != 0 {
				t.Fatal("lost stop across focus transition")
			}
		})
	}
}

func TestFocusRequiresNewForegroundChallenge(t *testing.T) {
	b, d, now := liveMailbox(t, "4")
	pid := watchWindow(b, now)
	b.read = func() ([]byte, error) {
		*pid = 42 // lost during the read
		return readFrame()
	}
	post(t, b, now, packet(b, "tick"))
	b.read = readFrame
	if statusField(t, "focusWait") != "true" || statusField(t, "ready") != "false" || !d.Armed || !d.Holding {
		t.Fatal("did not publish focus wait")
	}
	*pid = b.focus.parent
	post(t, b, now, packet(b, "tick")) // issued in background
	if !d.FocusWait || !b.focus.resume {
		t.Fatal("a pre-return tick resumed output")
	}
	*pid = 42
	b.poll(now)
	*pid = b.focus.parent
	post(t, b, now, packet(b, "tick")) // second blur retired this challenge
	post(t, b, now, packet(b, "start"))
	if !d.FocusWait || d.starts != 1 {
		t.Fatal("old challenge or start released hold")
	}
	post(t, b, now, packet(b, "tick"))
	if d.FocusWait || d.Holding || !d.Armed || d.closes != 0 || statusField(t, "focusWait") != "false" {
		t.Fatal("healthy foreground tick did not release wait")
	}
}

func TestZeroProofChallengesRetainPublishedEpoch(t *testing.T) {
	b, d, now := liveMailbox(t, "4")
	pid := watchWindow(b, now)
	var epoch uint64
	var foreground bool
	d.onApply = func(_ device.Sample, e uint64, fg bool) { epoch, foreground = e, fg }
	d.Holding, d.State = true, "await-zero"
	post(t, b, now, packet(b, "tick"))
	beforeZero := packet(b, "tick")
	oldEpoch := d.Epoch
	d.Epoch++ // complete proof after publication, before the next Lua response
	d.State, d.ZeroConfirmed = "await-game", true
	post(t, b, now, beforeZero)
	if epoch != oldEpoch || !foreground || statusField(t, "epoch") != strconv.FormatUint(d.Epoch, 10) {
		t.Fatal("pre-proof tick was upgraded or next challenge lacked the new epoch")
	}
	updates := d.updates
	post(t, b, now, beforeZero)
	if d.updates != updates {
		t.Fatal("replay reached the controller")
	}
	post(t, b, now, packet(b, "refresh"))
	if foreground {
		t.Fatal("a user action was marked as a foreground tick")
	}
	post(t, b, now, packet(b, "tick"))
	if epoch != d.Epoch || !foreground || d.FocusWait {
		t.Fatal("post-proof foreground tick was not eligible outside FocusWait")
	}
	oldStop := packet(b, "stop")
	post(t, b, now, packet(b, "tick"))
	*pid = 42
	post(t, b, now, oldStop)
	if d.Armed || d.StopReason != "lua-stop" {
		t.Fatal("post-proof turn lost obsolete Stop")
	}
}

func TestZeroProofRequiresIdentifiedGameWindow(t *testing.T) {
	b, d, now := liveMailbox(t, "4")
	b.focus.foregroundPID = func() uint32 { return 0 } // zero parent and zero window aren't a match
	d.onApply = func(_ device.Sample, _ uint64, foreground bool) {
		if foreground {
			t.Fatal("missing window attested a foreground sample")
		}
	}
	post(t, b, now, packet(b, "tick"))
	post(t, b, now, packet(b, "tick"))
}

func TestChallengeResamplesFocusAfterApply(t *testing.T) {
	b, d, now := liveMailbox(t, "4")
	pid := watchWindow(b, now)
	d.onApply = func(_ device.Sample, _ uint64, _ bool) { *pid = 42 }
	post(t, b, now, packet(b, "tick"))
	if b.focus.resume || !d.FocusWait {
		t.Fatal("challenge was issued as foreground after losing focus while applying")
	}
}

func TestStartRequiresForegroundV4(t *testing.T) {
	for _, window := range []struct {
		name string
		read func() uint32
	}{
		{"no-api", nil}, {"no-owner", func() uint32 { return 0 }}, {"other", func() uint32 { return 42 }},
	} {
		t.Run(window.name, func(t *testing.T) {
			b, d, now := mailbox(t)
			b.focus = focusMonitor{parent: 17, foregroundPID: window.read}
			post(t, b, now, packet(b, "openServer"))
			d.Connected, d.Ready = true, true
			post(t, b, now, packet(b, "tick"))
			if b.canStart || statusField(t, "ready") != "false" || statusField(t, "message") != "Не удалось подтвердить активное окно игры" {
				t.Fatal("unconfirmed parent window did not block readiness")
			}
			post(t, b, now, packet(b, "start"))
			if d.Armed || d.starts != 0 || !d.Connected {
				t.Fatal("started without confirmed window")
			}
		})
	}
}

func TestV3GapStopsWithoutVerifiedZero(t *testing.T) {
	b, d, now := liveMailbox(t, "3")
	b.poll(now.Add(lease))
	if d.Armed || d.StopReason != "ipc-expired" || d.closes != 0 || !d.Connected {
		t.Fatal("legacy link retained permission without zero proof", d.StopReason)
	}
}
