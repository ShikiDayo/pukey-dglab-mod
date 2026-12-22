package main

import (
	"strings"
	"testing"
	"time"

	"github.com/ShikiDayo/pukey-dglab-mod/internal/device"
)

func unknownPacket(b *bridge, action string) string {
	return strings.Replace(packet(b, action), "playing 2 7 10", "unknown 2 0 0", 1)
}

func TestStartGameTransitions(t *testing.T) {
	for _, tc := range []struct {
		preview, click string
		ready, start   bool
	}{
		{"4 unknown 0 0 0", "4 unknown 0 0 0", true, true},
		{"4 unknown 0 0 0", "4 playing 2 7 10", true, true},
		{"4 playing 2 7 10", "4 unknown 0 0 0", true, true},
		{"4 playing 2 7 10", "4 playing 3 2 17", true, true},
		{"4 paused 2 0 0", "4 gameover 2 10 10", true, true},
		{"4 loss 2 10 10", "4 postloss 2 0 0", true, true},
		{"3 unknown 0 0 0", "3 playing 2 7 10", false, false},
		{"3 paused 2 0 0", "3 paused 2 0 0", false, false},
		{"3 playing 2 7 10", "3 playing 3 2 17", true, false},
		{"3 playing 2 7 10", "3 playing 2 7 10", true, true},
	} {
		t.Run(tc.preview+" to "+tc.click, func(t *testing.T) {
			b, d, now := mailbox(t)
			d.Server, d.Connected, d.Ready, d.ZeroConfirmed = true, true, true, true
			post(t, b, now, strings.Replace(packet(b, "tick"), "4 playing 2 7 10", tc.preview, 1))
			if b.canStart != tc.ready {
				t.Fatal("wrong preview eligibility")
			}
			post(t, b, now, strings.Replace(packet(b, "start"), "4 playing 2 7 10", tc.click, 1))
			if d.Armed != tc.start || d.updates != 2 {
				t.Fatal("wrong click eligibility")
			}
		})
	}
}

func TestSessionFrameShape(t *testing.T) {
	b, _, _ := mailbox(t)
	for _, tc := range []struct {
		field, replace string
		ok             bool
	}{
		{"playing 2 7 10", "unknown 2 0 0", true},
		{"playing 2 7 10", "unknown 0 0 0", true},
		{"playing 2 7 10", "unknown 2 1 0", false},
		{"playing 2 7 10", "unknown 2 0 1", false},
		{"playing 2 7 10", "unavailable 2 0 0", false},
		{"100 end", "100 0 end", false},
		{"100 end", "100 0 1 end", false},
		{"100 end", "100  end", false},
	} {
		data := strings.Replace(packet(b, "tick"), tc.field, tc.replace, 1)
		if f, ok := parseFrame([]byte(data), b.session, b.turn); ok != tc.ok || ok && f.Phase != "unknown" {
			t.Errorf("unexpected parse of %q: %+v, %t", tc.replace, f, ok)
		}
	}
}

func gameWaitMailbox(t *testing.T) (*bridge, *fake, time.Time, *uint32) {
	t.Helper()
	b, d, now := liveMailbox(t, "4")
	pid := watchWindow(b, now)
	d.onApply = func(s device.Sample, _ uint64, _ bool) {
		if s.Phase != "unknown" || s.Current != 0 || s.Max != 0 || !d.Armed {
			t.Fatal("bridge did not deliver an eligible game-data event")
		}
		// Controller tests exercise the actual hold and confirmation.
		d.FocusWait, d.Holding, d.GameWait, d.State = true, true, true, "await-zero"
		d.Epoch++
	}
	post(t, b, now, unknownPacket(b, "tick"))
	d.onApply = nil
	if statusField(t, "gameWait") != "true" || statusField(t, "focusWait") != "true" ||
		statusField(t, "holding") != "true" || statusField(t, "ready") != "false" {
		t.Fatal("bridge did not publish the game-data wait")
	}
	return b, d, now, pid
}

func TestGameWaitRequiresPostProofForegroundTick(t *testing.T) {
	b, d, now, pid := gameWaitMailbox(t)
	var epoch uint64
	var foreground bool
	d.onApply = func(_ device.Sample, e uint64, fg bool) { epoch, foreground = e, fg }
	beforeProof := d.Epoch
	oldResponse := packet(b, "tick")
	d.Epoch++ // controller proves zero after this challenge was published
	d.ZeroConfirmed, d.State = true, "await-game"
	post(t, b, now, oldResponse)
	if epoch != beforeProof || !foreground || !d.GameWait {
		t.Fatal("a tick on the pre-proof turn was upgraded")
	}
	post(t, b, now, unknownPacket(b, "tick"))
	if !d.GameWait {
		t.Fatal("an unknown sample released the wait")
	}
	for _, action := range []string{"start", "refresh"} {
		post(t, b, now, packet(b, action))
		if foreground || !d.GameWait || d.starts != 1 {
			t.Fatal("a user action was treated as a recovery tick", action)
		}
	}
	b.read = func() ([]byte, error) {
		*pid = 0 // leave to a non-Wine window during a read
		return readFrame()
	}
	post(t, b, now, packet(b, "tick"))
	b.read = readFrame
	if foreground || !d.GameWait || b.focus.resume {
		t.Fatal("focus loss during read did not retire the challenge")
	}
	*pid = b.focus.parent
	post(t, b, now, packet(b, "tick"))
	if foreground || !d.GameWait || !b.focus.resume {
		t.Fatal("a background-issued tick released the wait on window return")
	}
	post(t, b, now, packet(b, "tick"))
	if !foreground || d.GameWait || d.FocusWait || !d.Armed || d.starts != 1 || statusField(t, "gameWait") != "false" {
		t.Fatal("a fresh confirmed foreground tick did not retain the old click")
	}
}

func TestStaleGameWaitFramesCannotExtendOrCancelStop(t *testing.T) {
	for _, action := range []string{"tick", "other-round", "playing", "stop", "closeServer"} {
		t.Run(action, func(t *testing.T) {
			b, d, now, _ := gameWaitMailbox(t)
			old := unknownPacket(b, action)
			switch action {
			case "other-round":
				old = strings.Replace(unknownPacket(b, "tick"), "unknown 2", "unknown 3", 1)
			case "playing":
				old = packet(b, "tick")
			}
			d.WaitNotice = now.Add(2 * time.Second)
			updates := d.updates
			post(t, b, now.Add(lease), old)
			if b.last != now || d.updates != updates {
				t.Fatal("obsolete response refreshed the sample")
			}
			if action != "stop" && action != "closeServer" {
				if !d.GameWait || !d.IPCWait || !d.Armed || b.waitNotice != now.Add(2*time.Second) {
					t.Fatal("obsolete tick changed the wait or renewed its deadline")
				}
				return
			}
			if d.GameWait || d.Armed || d.Server != (action != "closeServer") {
				t.Fatal("urgent old command preserved permission", d.StopReason)
			}
		})
	}
}

func TestLateFirstUnknownCannotRefresh(t *testing.T) {
	for _, poll := range []time.Duration{lease, lease - time.Millisecond} {
		b, d, now := liveMailbox(t, "4")
		d.lockedAt = now.Add(lease)
		updates := d.updates
		post(t, b, now.Add(poll), unknownPacket(b, "tick"))
		if !d.Armed || !d.IPCWait || d.GameWait || d.updates != updates || b.last != now {
			t.Fatal("late unknown was applied or lost the session", d.StopReason)
		}
	}
}
