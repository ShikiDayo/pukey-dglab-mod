package device

import (
	"strings"
	"testing"
	"time"
)

func TestV4ActiveDelayedLevels(t *testing.T) {
	for _, name := range []string{"renew", "alternating", "zero-A", "zero-B", "unknown", "cap", "mute", "cancelled"} {
		t.Run(name, func(t *testing.T) {
			p, x := newStreamPeer(t, pair{10, 100}, false)
			w := p.writer
			first := p.batch(x, pair{3, 26})
			last := p.batch(x, pair{3, 26})
			p.finish(first[0], "replaced")
			p.finish(first[1], "replaced")
			// Age a previous lease without changing the new writer deadline.
			start := time.Now().Add(-120 * time.Millisecond)
			for i := range w.stream.channels {
				w.stream.channels[i].sent = start
			}
			x.Current = 7
			p.c.Update(x)
			w.output(false)
			p.strength(4)
			b := p.rpc("device.op")
			p.finish(last[0], "replaced")
			const lag = `"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityA":3,"intensityB":26}}]`
			p.event(lag)
			p.accept()
			until := start.Add(tempDuration)
			if s := p.c.Status(); !s.Armed || s.SentA != 4 || s.SentB != 37 || len(w.pending) != 0 {
				t.Fatal("lagging stereo report changed permission or target", s.Diagnostic)
			}
			reason := ""
			switch name {
			case "renew", "alternating":
				patch := lag
				if name == "alternating" {
					x.Current = 5 // return to the first target; now 4/37 lags
					patch = `"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityA":4,"intensityB":37}}]`
				}
				p.c.Update(x)
				for i := range w.stream.channels {
					w.stream.channels[i].renew = time.Now()
				}
				p.finish(last[1], "replaced")
				w.output(false)
				p.rpc("device.op")
				b = p.rpc("device.op")
				for _, when := range []time.Time{until.Add(-time.Nanosecond), until} {
					p.event(patch)
					at := w.stamp()
					at.Time = when
					if !p.receiveAt(at) || !p.c.Status().Armed {
						t.Fatal("telemetry expiry changed permission", p.c.Status().Diagnostic)
					}
				}
			case "zero-A", "zero-B", "unknown", "cap", "mute":
				patch := map[string]string{
					"zero-A":  `"props":{"intensityA":0,"intensityB":26}`,
					"zero-B":  `"props":{"intensityA":3,"intensityB":0}`,
					"unknown": `"props":{"intensityA":3,"intensityB":25}`,
					"cap":     `"props":{"intensityA":4,"intensityB":26},"slotState":{"channelA":{"intensityMax":2}}`,
					"mute":    `"props":{"intensityA":3,"intensityB":26},"slotState":{"channelB":{"isMuted":true}}`,
				}[name]
				p.event(`"ev":"slots.patch","slots":[{"slotId":"slot",` + patch + `}]`)
				p.accept()
				if strings.HasPrefix(name, "zero-") {
					p.reply(p.rpc("devices.get"), devices(stereoSlot))
					p.accept()
					if !w.proving || !p.c.Status().Armed || p.c.Status().SentA != 0 || p.c.Status().SentB != 0 {
						t.Fatal("unexpected zero did not stop both channels")
					}
				} else if name == "cap" || name == "mute" {
					reason = "phone-limits"
				}
			case "cancelled":
				p.finish(last[1], "cancelled")
				reason = "V4 B t4 cancelled proof=false"
			}
			if reason == "" {
				if !p.c.Status().Armed {
					t.Fatal("report revoked permission")
				}
				p.c.Stop()
				w.output(false)
				reason = "stop"
			}
			if s := p.c.Status(); s.Armed || s.StopReason != reason || !w.proving {
				t.Fatal("delayed observation masked a stop", s.StopReason, s.Diagnostic)
			}
			p.confirmStop(x, b)
		})
	}
}

var outgoingWin = strings.Replace(stereoSlot, `"intensityA":0,"intensityB":0`, `"intensityA":3,"intensityB":29`, 1)

// Reproduce a 5/17 win, A=3 B=29. At GET+210 ms A's old t4 would
// still be alive but B's would have expired. Neither is active after clear.
func winProof(t *testing.T) (*streamPeer, Sample, wireFrame, wireFrame) {
	t.Helper()
	p, x := newStreamPeer(t, pair{10, 100}, true)
	x.Max = 17
	q := p.batch(x, pair{3, 29})
	w := p.writer
	w.stream.channels[1].sent = time.Now().Add(-100 * time.Millisecond)
	win := x
	win.Phase = "win"
	p.c.Update(win)
	w.output(false)
	for _, clear := range p.clears() {
		p.reply(clear, frame{})
		p.accept()
	}
	for i := range 2 {
		zero := p.rpc("device.op")
		if d := zero.Data.Data; d.T != 7 || d.C != i || d.V != float64(0) {
			t.Fatal("expected both t7s")
		}
		p.finish(zero, "completed")
	}
	x.Round++
	x.Current = 6
	return p, x, q[1], p.rpc("devices.get")
}

func (p *streamPeer) expectZeroWait(until time.Time) {
	p.t.Helper()
	w := p.writer
	w.output(true)
	p.write(frame{"type": "ping"})
	p.accept()
	p.read("pong") // no repeat clear/t7, positive t4 or wave
	s := p.c.Status()
	if !s.Armed || !s.Connected || s.Ready || s.ZeroConfirmed || s.SentA != 0 || s.SentB != 0 || s.StopReason != "" ||
		s.Message != "Ожидание нуля DG-LAB" || !w.proving || p.c.s.verified || w.proofDeadline != until {
		p.t.Fatal("lost permission or escaped the original proof", s.StopReason, s.Diagnostic)
	}
}

func TestV4WinDelayedGET(t *testing.T) {
	p, x, old, get := winProof(t)
	w := p.writer
	until := w.proofDeadline
	p.reply(get, devices(outgoingWin))
	at := w.stamp()
	at.Time = w.cleared[1].Add(210 * time.Millisecond)
	if !p.receiveAt(at) || w.retries != 1 || !p.c.Status().Holding {
		t.Fatal("missing bounded retry", p.c.Status().Diagnostic)
	}
	p.expectZeroWait(until)
	retry := w.retryZero
	p.c.Update(x) // next round already started; the proof still gates output
	p.event(pauseAB)
	at = w.stamp()
	at.Time = w.cleared[1].Add(400 * time.Millisecond)
	if !p.receiveAt(at) || w.retryZero != retry {
		t.Fatal("post-win patch changed the GET schedule")
	}
	p.reply(get, devices(stereoSlot)) // duplicate is not evidence
	p.accept()
	w.pollProof(retry.Add(-time.Nanosecond))
	p.expectZeroWait(until)
	w.pollProof(retry)
	p.reply(p.rpc("devices.get"), devices(stereoSlot))
	p.accept()
	if s := p.c.Status(); !s.Armed || s.Holding || !p.c.s.verified || w.proving || s.Diagnostic != "" {
		t.Fatal("fresh zero did not release next round", s.StopReason, s.Diagnostic)
	}
	current := p.batch(x, pair{4, 35}) // includes new waves, not the outgoing commands
	p.finish(old, "cancelled")
	p.confirmStop(x, current[1])
}

func TestV4WinLatePatch(t *testing.T) {
	for _, name := range []string{"first-A", "first-B", "unknown", "mute", "fault", "foreign", "contact", "cancelled", "F8", "expired"} {
		t.Run(name, func(t *testing.T) {
			p, x, old, get := winProof(t)
			w := p.writer
			until := w.proofDeadline
			at := w.stamp()
			at.Time = w.cleared[1].Add(400 * time.Millisecond)
			mixed := `"intensityA":0,"intensityB":29`
			if name == "first-B" {
				mixed = `"intensityA":3,"intensityB":0`
			}
			p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{` + mixed + `}}]`)
			if !p.receiveAt(at) {
				t.Fatal("late patch broke socket")
			}
			p.reply(get, devices(stereoSlot)) // newer event displaced even this zero
			p.accept()
			p.expectZeroWait(until)
			reason := "phone-level"
			switch name {
			case "first-A", "first-B":
				// A return to nonzero on the channel already at zero is unsafe.
				p.event(`"ev":"devices.snapshot","devices":[` + outgoingWin + `]`)
				p.accept()
			case "unknown":
				p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityB":28}}]`)
				p.accept()
				p.expectZeroWait(until)
				return
			case "mute":
				p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","slotState":{"channelB":{"isMuted":true}},"props":{"intensityB":29}}]`)
				p.accept()
				reason = "phone-limits"
			case "fault", "foreign":
				patch := map[string]string{
					"fault":   `"slotId":"slot","slotState":{"channelA":{"comfortLimit":{"overheat":true}}}`,
					"foreign": `"slotId":"other"`,
				}[name]
				p.event(`"ev":"slots.patch","slots":[{` + patch + `,"props":{"intensityB":29}}]`)
				if !p.receiveAt(wireStamp{}) || p.c.Status().Armed != (name == "foreign") {
					t.Fatal("failed to distinguish foreign slot from fault")
				}
				return
			case "contact":
				w.ignoreOpen = true
				*w.device.Props.ChannelAStatus = 1
				p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityB":29,"channelAStatus":0}}]`)
				p.accept()
				reason = "contact-change"
			case "cancelled":
				p.finish(old, "cancelled")
				reason = "V4 B t4 cancelled proof=true"
			case "F8":
				p.c.Stop()
				reason = "stop"
			case "expired":
				p.c.s.updated = time.Now().Add(-freshness)
				w.output(true)
				if st := p.c.Status(); !st.Armed || !st.IPCWait || !st.Holding || w.proofDeadline != until || w.retries != 1 {
					t.Fatal("watchdog skipped or restarted proof")
				}
				p.reply(p.pauseGET(), devices(stereoSlot))
				p.accept()
				p.c.Update(x)
				if st := p.c.Status(); !st.ZeroConfirmed || !st.Armed || !st.IPCWait || !st.Holding {
					t.Fatal("background tick resumed output")
				}
				return
			}
			w.output(true)
			if s := p.c.Status(); s.Armed || s.StopReason != reason || w.proofDeadline != until || w.retries != 1 {
				t.Fatal("late echo masked a stop or reset its budget", s.StopReason, s.Diagnostic)
			}
			p.c.Update(x)
			p.reply(p.pauseGET(), devices(stereoSlot))
			p.accept()
			if s := p.c.Status(); !s.Ready || s.Armed || !s.ZeroConfirmed || s.StopReason != reason {
				t.Fatal("proof revived Start or lost reason", s.StopReason)
			}
		})
	}
}

func TestV4WinSupersededGET(t *testing.T) {
	for name, raw := range map[string]string{
		"foreign": strings.Replace(stereoSlot, `"slot"`, `"other"`, 1),
		"fault":   strings.Replace(stereoSlot, `"channelBStatus":0`, `"channelBStatus":3`, 1),
		"heat":    strings.Replace(stereoSlot, `"overheat":false`, `"overheat":true`, 1),
		"limit":   strings.Replace(stereoSlot, `"intensityMax":100`, `"intensityMax":20`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			p, x, _, get := winProof(t)
			p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityB":29}}]`)
			p.accept()
			p.reply(get, devices(raw))
			ok := p.receiveAt(wireStamp{})
			s := p.c.Status()
			if name != "limit" {
				if !ok || s.Armed || s.State != "blocked" {
					t.Fatal("late telemetry hid a fault in GET")
				}
				return
			}
			if !ok || !s.Armed || s.PhoneB != 100 || s.CapB != 20 || *p.writer.device.Props.IntensityB != 29 || p.c.s.verified ||
				p.writer.seenZero[0] || p.writer.seenZero[1] {
				t.Fatal("stale GET replaced the patch, proved zero or lost a lower limit")
			}
			p.reply(p.pauseGET(), devices(stereoSlot))
			p.accept()
			p.batch(x, pair{4, 7}) // the fresh proof cannot raise B back to 100
		})
	}
}

func TestV4WinSupersededLevels(t *testing.T) {
	for _, tc := range []struct{ name, raw, stop string }{
		{"after-zero", outgoingWin, "phone-level"},
		{"unknown", strings.Replace(outgoingWin, `"intensityB":29`, `"intensityB":28`, 1), ""},
		{"invalid", strings.Replace(outgoingWin, `"intensityB":29`, `"intensityB":201`, 1), "phone-protocol"},
		{"limit-in-get", strings.Replace(outgoingWin, `"intensityMax":100`, `"intensityMax":20`, 1), "phone-limits"},
		{"limit-in-patch", outgoingWin, "phone-limits"},
		{"outgoing", outgoingWin, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, x, _, get := winProof(t)
			w := p.writer
			until := w.proofDeadline
			if tc.name == "after-zero" {
				p.reply(get, devices(strings.Replace(outgoingWin, `"intensityB":29`, `"intensityB":0`, 1)))
				p.accept()
				get = p.pauseGET()
			}
			limit := ""
			if tc.name == "limit-in-patch" {
				limit = `,"slotState":{"channelB":{"intensityMax":20}}`
			}
			p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityA":3}` + limit + `}]`)
			p.accept()
			retries, phoneB := w.retries, p.c.Status().PhoneB
			p.reply(get, devices(tc.raw))
			ok := p.receiveAt(wireStamp{})
			s := p.c.Status()
			if tc.stop == "phone-protocol" {
				if !ok || s.Armed || s.State != "blocked" || s.StopReason != tc.stop {
					t.Fatal("unsafe malformed GET")
				}
				return
			}
			if s.Armed != (tc.stop == "") || s.StopReason != tc.stop || s.PhoneB != phoneB || *w.device.Props.IntensityB != 0 ||
				p.c.s.verified || w.seenZero[1] != (tc.name == "after-zero") {
				t.Fatal("superseded level escaped validation or replaced the patch", s.StopReason, s.Diagnostic)
			}
			if !ok || !w.proving || w.proofDeadline != until || w.retries != retries+1 || w.retryZero.IsZero() {
				t.Fatal("superseded GET restarted or extended the proof")
			}
			p.c.Update(x)
			w.output(true)
			p.reply(p.pauseGET(), devices(stereoSlot))
			p.accept()
			if tc.stop == "" {
				p.batch(x, pair{4, 35})
				return
			}
			w.output(true)
			p.write(frame{"type": "ping"})
			p.accept()
			p.read("pong") // neither t4 nor wave after a contradictory GET
			if s := p.c.Status(); s.Armed || !s.Ready || !s.ZeroConfirmed || s.StopReason != tc.stop {
				t.Fatal("fresh proof revived a revoked click", s.StopReason)
			}
		})
	}
}

func TestV4WinLagBudget(t *testing.T) {
	for _, mode := range []string{"retries", "deadline", "rpc"} {
		t.Run(mode, func(t *testing.T) {
			p, _, _, get := winProof(t)
			w := p.writer
			until := w.proofDeadline
			for i := range 3 {
				p.reply(get, devices(outgoingWin))
				p.accept()
				if i == 2 {
					break
				}
				p.expectZeroWait(until)
				get = p.pauseGET()
				if mode != "retries" {
					if mode == "rpc" {
						until = w.pending[get.Data.ReqID].deadline
					}
					if !w.checkDeadlines(until) {
						t.Fatal("failed to enter passive watch")
					}
					break
				}
			}
			p.silentWatch()
			if s := p.c.Status(); s.StopReason != "phone-zero-timeout" {
				t.Fatal("proof expiry lost its own reason", s.StopReason)
			}
		})
	}
}
