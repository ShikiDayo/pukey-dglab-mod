package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestGapAtLeaseAndAfterTwoSeconds(t *testing.T) {
	for _, away := range []bool{false, true} {
		b, d, now := liveMailbox(t, "4")
		pid := watchWindow(b, now)
		if away {
			*pid = 42
		}
		old := packet(b, "tick")
		updates, turn := d.updates, b.turn
		b.poll(now.Add(lease - 1))
		if d.IPCWait || b.turn != turn || d.FocusWait != away {
			t.Fatal("premature expiry or missed focus transition")
		}
		d.WaitNotice = now.Add(2*time.Second + 1)
		for i := 1; i <= 5; i++ {
			b.poll(now.Add(time.Duration(i) * lease))
			if !d.FocusWait || !d.IPCWait || !d.Armed || !d.Holding || b.canStart || b.last != now ||
				d.updates != updates || b.turn != turn+i || statusField(t, "ipcWait") != "true" || statusField(t, "waitWarning") != "false" {
				t.Fatal("missing wait, false warning or synthetic refresh", i)
			}
		}
		d.WaitWarning, d.WaitNotice = true, time.Time{}
		b.poll(now.Add(2*time.Second + 1))
		if statusField(t, "waitWarning") != "true" || b.last != now || d.updates != updates {
			t.Fatal("warning did not publish independently of game samples")
		}
		post(t, b, now.Add(2010*time.Millisecond), old)
		if !d.FocusWait || !d.Armed || d.updates != updates || b.last != now {
			t.Fatal("old tick refreshed the watchdog or released hold")
		}
		*pid = b.focus.parent
		post(t, b, now.Add(2030*time.Millisecond), packet(b, "tick"))
		if away {
			if !d.FocusWait || !d.Armed {
				t.Fatal("background challenge released wait")
			}
			post(t, b, now.Add(2130*time.Millisecond), packet(b, "tick"))
		}
		if d.FocusWait || d.IPCWait || !d.Armed || d.starts != 1 || d.closes != 0 {
			t.Fatal("fresh foreground return did not preserve original permission")
		}
	}
}

func TestGapUrgentAcrossTurns(t *testing.T) {
	for _, action := range []string{"stop", "closeServer"} {
		for _, when := range []string{"before", "at", "during-read", "after", "after-resume"} {
			t.Run(action+"/"+when, func(t *testing.T) {
				b, d, now := liveMailbox(t, "4")
				watchWindow(b, now)
				data := packet(b, action)
				at := now.Add(lease)
				switch when {
				case "before":
					at = at.Add(-time.Millisecond)
				case "during-read":
					at = at.Add(-time.Millisecond)
					b.read = func() ([]byte, error) {
						b.clock = func() time.Time { return now.Add(lease) }
						return readFrame()
					}
				case "after", "after-resume":
					b.poll(at)
					b.poll(at.Add(lease))
					at = at.Add(lease + time.Millisecond)
					if when == "after-resume" {
						post(t, b, at, packet(b, "tick"))
					}
				}
				updates, last := d.updates, b.last
				post(t, b, at, data)
				if d.Armed || action == "stop" && (d.StopReason != "lua-stop" || !d.Server) || action == "closeServer" && d.Server {
					t.Fatal("lost urgent action", d.StopReason)
				}
				if when != "before" && (d.updates != updates || b.last != last) {
					t.Fatal("obsolete urgent action also refreshed a sample")
				}
				b.read = readFrame
				for range 3 {
					post(t, b, at.Add(20*time.Millisecond), packet(b, "tick"))
				}
				if d.Armed || d.starts != 1 || action == "closeServer" && d.Server {
					t.Fatal("tick undid urgent action")
				}
			})
		}
	}
}

func TestGapWarningRotationRetiresClicksButKeepsStop(t *testing.T) {
	for _, action := range []string{"tick", "start", "stop", "closeServer"} {
		t.Run(action, func(t *testing.T) {
			b, d, now := liveMailbox(t, "4")
			watchWindow(b, now)
			notice := now.Add(2*time.Second + 1)
			d.WaitNotice = notice
			for i := 1; i <= 5; i++ {
				b.poll(now.Add(time.Duration(i) * lease))
			}
			turn, updates := b.turn, d.updates
			old := packet(b, action)
			d.WaitWarning, d.WaitNotice = true, time.Time{}
			b.poll(notice)
			if b.turn != turn+1 || b.canStart || !d.Armed || !d.FocusWait {
				t.Fatal("warning renewed permission or changed start eligibility")
			}
			post(t, b, notice.Add(time.Millisecond), old)
			paused := action == "tick" || action == "start"
			if b.last != now || d.updates != updates || d.starts != 1 || d.Armed != paused ||
				d.Server != (action != "closeServer") || paused && !d.FocusWait || action == "stop" && d.StopReason != "lua-stop" {
				t.Fatal("retired turn changed a sample, released hold or lost Stop")
			}
		})
	}
}

func TestGapDistinguishesRealFaults(t *testing.T) {
	for _, reason := range []string{"session", "round", "phase", "invalid", "bad-scale", "config", "address", "start", "unknown-window", "read", "write"} {
		t.Run(reason, func(t *testing.T) {
			b, d, now := liveMailbox(t, "4")
			pid := watchWindow(b, now)
			data := packet(b, "tick")
			updates := d.updates
			b.poll(now.Add(lease))
			switch reason {
			case "session":
				data = strings.Replace(data, b.session, "other", 1)
			case "round":
				data = strings.Replace(data, "playing 2", "playing 3", 1)
			case "phase":
				data = strings.Replace(data, "playing", "loss", 1)
			case "invalid":
				data = data[:len(data)-3]
			case "bad-scale":
				data = strings.Replace(data, "playing 2 7 10", "playing 2 7 0", 1)
			case "config":
				data = strings.Replace(data, "100 60", "90 60", 1)
			case "address":
				data = strings.Replace(data, "8877", "8878", 1)
			case "start":
				data = strings.Replace(data, "tick", "start", 1)
			case "unknown-window":
				*pid = 0
			case "read":
				b.read = func() ([]byte, error) { return nil, os.ErrPermission }
			case "write":
				if err := os.Mkdir("status.tmp", 0700); err != nil {
					t.Fatal(err)
				}
			}
			post(t, b, now.Add(2*lease), data)
			pause := reason == "round" || reason == "phase" || reason == "start" || reason == "unknown-window"
			if d.Armed != pause || d.starts != 1 || d.updates != updates || b.last != now || (d.StopReason == "") != pause {
				t.Fatal("IPC gap was mistaken for a fault or vice versa", d.StopReason)
			}
		})
	}
}

func TestRetiredUnknownSignalsPauseWithinLease(t *testing.T) {
	b, d, now := liveMailbox(t, "4")
	gap := unknownPacket(b, "tick")
	post(t, b, now, packet(b, "tick"))
	updates, turn := d.updates, b.turn
	post(t, b, now.Add(lease/2), gap)
	if !d.Armed || !d.IPCWait || !d.Holding || b.canStart || d.updates != updates || b.turn != turn+1 || b.last != now {
		t.Fatal("obsolete unknown was silently discarded or accepted as fresh data")
	}
}

func TestLiveParentWithServerSurvivesLongAltTab(t *testing.T) {
	b, d, now := liveMailbox(t, "4")
	pid := watchWindow(b, now)
	*pid = 0 // Proton does not see the native desktop's foreground PID.
	for _, elapsed := range []time.Duration{lease, reap, 2 * time.Minute} {
		at := now.Add(elapsed)
		b.scanned = at // the server's IP is still current, unlike the Lua snapshot
		if !b.poll(at) || !d.Server || !d.FocusWait || !d.IPCWait || !d.Armed || b.canStart || b.last != now {
			t.Fatal("sleeping Lua callback killed the server or refreshed permission", elapsed)
		}
	}
	post(t, b, now.Add(2*time.Minute), packet(b, "closeServer"))
	if d.Server || d.Armed || b.ip != "" {
		t.Fatal("the open server survived a close command")
	}
}
