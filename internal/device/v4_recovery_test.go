package device

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestV4LossStepLag(t *testing.T) {
	for _, source := range []string{"patch", "snapshot"} {
		t.Run(source, func(t *testing.T) {
			p, x := newStreamPeer(t, pair{10, 100}, false)
			x.Current, x.Max, x.Phase = 17, 16, "loss"
			x.Config.Low, x.Config.High, x.Config.Interval = 80, 100, 400
			p.c.s.current.Config = x.Config
			first := p.batch(x, pair{8, 80})
			p.c.s.pattern = time.Now().Add(-400 * time.Millisecond)
			q := p.batch(x, pair{10, 100})
			p.finish(first[0], "replaced") // not an intensity report
			epoch := p.c.Status().Epoch
			w := p.writer
			delayed := func() {
				t.Helper()
				at := w.stamp()
				at.Time = w.stream.channels[0].sent.Add(28 * time.Millisecond)
				if source == "patch" {
					p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityA":8}}]`)
				} else {
					raw := strings.Replace(stereoSlot, `"intensityA":0,"intensityB":0`, `"intensityA":8,"intensityB":100`, 1)
					p.event(`"ev":"devices.snapshot","devices":[` + raw + `]`)
				}
				if !p.receiveAt(at) {
					t.Fatal("an in-range mismatch broke the socket")
				}
			}
			delayed()
			if s := p.c.Status(); !s.Armed || s.Epoch != epoch || s.Seconds <= 0 || w.proving || s.Diagnostic != "" {
				t.Fatal("lagging A stopped the loss or confirmed the new target", s.Diagnostic)
			}
			// Even a reversal after matching the newer target is telemetry.
			p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityA":10}}]`)
			p.accept()
			delayed()
			if s := p.c.Status(); !s.Armed || s.SentA != 10 || s.SentB != 100 || s.StopReason != "" || w.proving || s.Epoch != epoch {
				t.Fatal("reordered telemetry interrupted pattern", s.Diagnostic)
			}
			p.c.Stop()
			w.output(false)
			x.Phase, x.Round = "playing", x.Round+1
			p.confirmStop(x, q[0])
			if p.c.StartAt(epoch) == nil {
				t.Fatal("stale click restarted the loss pattern")
			}
		})
	}
}

func TestV4PlateauRenewalAndStop(t *testing.T) {
	p, x := newStreamPeer(t, pair{10, 100}, false)
	x.Current = 11
	q := p.batch(x, pair{6, 58})
	w := p.writer
	a, b := &w.stream.channels[0], &w.stream.channels[1]
	for _, ch := range []*channelStream{a, b} {
		if ch.due(ch.sent.Add(50 * time.Millisecond)) {
			t.Fatal("early paired renewal")
		}
	}
	if !a.due(a.sent.Add(100*time.Millisecond)) || b.due(b.sent.Add(100*time.Millisecond)) || !b.due(b.sent.Add(150*time.Millisecond)) {
		t.Fatal("expected first renewal of A at ~100 ms and B at ~150 ms")
	}
	// Step A and B independently; model the actual read 94/44 ms later.
	w.batchDeadline = time.Now().Add(writeTimeout)
	w.writeStream(a.renew, pair{6, 58}, false)
	a2 := p.strength(6)
	p.finish(q[0], "replaced")
	a.sent, a.renew = b.renew.Add(-stagger), b.renew.Add(renewAfter-stagger)
	w.writeStream(b.renew, pair{6, 58}, false)
	if d := p.rpc("device.op").Data.Data; d.C != 1 || d.T != 4 || d.V != float64(58) || d.D != 250 || !d.Im {
		t.Fatal("incorrect B renewal")
	}
	p.finish(q[1], "replaced")
	if !a.due(a.sent.Add(100*time.Millisecond)) || !b.due(b.sent.Add(100*time.Millisecond)) {
		t.Fatal("steady channel no longer renewable near 100 ms")
	}
	at := w.stamp()
	a.sent, b.sent = at.Add(-94*time.Millisecond), at.Add(-44*time.Millisecond)
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityA":0,"intensityB":58}}]`)
	if !p.receiveAt(at) || !p.c.Status().Armed || !p.c.s.checking || p.writer.proving {
		t.Fatal("A zero must gate both channels, not force a disconnect")
	}
	if d := p.c.Status().Diagnostic; !strings.Contains(d, "A-unexpected-zero source=patch phase=active targetA=6 targetB=58 obsA=0 obsB=58") {
		t.Fatal("missing plateau readings", d)
	}
	get := p.rpc("devices.get")
	p.c.Stop()
	w.output(false)
	p.reply(get, devices(stereoSlot)) // stop retired the unresolved GET
	p.accept()
	p.confirmStop(x, a2)
}

func TestV4MismatchWhileClearing(t *testing.T) {
	for _, tc := range []struct {
		name string
		b    int
		zero bool
		age  time.Duration
	}{
		{"unknown-level", 27, false, 0},
		{"old-after-zero", 26, true, 0},
		{"old-after-zero-expired", 26, true, tempDuration},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, x := newStreamPeer(t, pair{10, 100}, false)
			q := p.batch(x, pair{3, 26})
			paused := x
			paused.Phase, paused.Current, paused.Max = "paused", 0, 0
			p.c.Update(paused)
			w := p.writer
			w.output(false)
			deadline := w.proofDeadline
			if tc.zero {
				p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityB":0}}]`)
				p.accept()
			}
			at := w.stamp()
			at.Time = w.cleared[1].Add(tc.age)
			p.event(fmt.Sprintf(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityB":%d}}]`, tc.b))
			if !p.receiveAt(at) || p.c.Status().Armed == tc.zero || w.proofDeadline != deadline || !w.proving {
				t.Fatal("unsafe level extended or restarted the existing proof", p.c.Status().Diagnostic)
			}
			if !tc.zero {
				p.c.Stop()
				w.output(false)
			}
			p.confirmStop(x, q[1])
		})
	}
}

func TestV4HoldingLagAfterConfirmedZero(t *testing.T) {
	p, x := newStreamPeer(t, pair{10, 100}, false)
	q := p.batch(x, pair{3, 26})
	paused := x
	paused.Phase, paused.Current, paused.Max = "paused", 0, 0
	p.c.Update(paused)
	w := p.writer
	w.output(false)
	clearA := w.cleared[0]
	for _, f := range p.clears() {
		p.reply(f, frame{})
		p.accept()
	}
	for range 2 {
		p.finish(p.rpc("device.op"), "completed")
	}
	p.reply(p.pauseGET(), devices(stereoSlot))
	p.accept()
	// Coalesced return and pause, with no positive write since GET. An
	// additional boundary must not send a second clear and proof.
	p.c.Update(x)
	p.c.Update(paused)
	w.output(false)
	if !p.c.Status().Holding || !p.c.s.verified || p.c.s.boundary || w.proving {
		t.Fatal("lost already verified hold")
	}
	p.write(frame{"type": "ping"})
	p.accept()
	p.read("pong")
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityA":3}}]`)
	at := w.stamp()
	at.Time = clearA.Add(400 * time.Millisecond)
	if !p.receiveAt(at) || p.c.Status().Armed || !strings.Contains(p.c.Status().Diagnostic, "targetA=0 targetB=0 obsA=3") {
		t.Fatal("post-proof level not revoked or misattributed", p.c.Status().Diagnostic)
	}
	p.confirmStop(x, q[0])
	// A further nonzero reading after recovery is idle manual input. It
	// must not start another clear loop or restore the original click.
	for range 3 {
		p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityA":3}}]`)
		p.accept()
		w.output(true)
	}
	p.write(frame{"type": "ping"})
	p.accept()
	p.read("pong")
	if !p.c.Status().Waiting || p.c.Start() == nil || w.proving {
		t.Fatal("repeated idle discrepancy authorized output or forced another reset")
	}
}

func TestV4MismatchProofBudget(t *testing.T) {
	p := socket(t, 4)
	p.reply(p.attach(), devices(slot))
	p.prove(slot)
	p.start(sample())
	p.prove(slot)
	p.ack(p.strength(45))
	const patch = `"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityA":0}}]`
	p.event(patch)
	p.reply(p.rpc("devices.get"), devices(slot))
	p.zero(true)
	p.SetReadDeadline(time.Now().Add(8 * time.Second))
	for i := range 8 { // three fast reads, then five slower ones; no extra clear/t7
		get := p.rpc("devices.get")
		s := p.c.Status()
		if !s.Armed || s.ZeroConfirmed || s.Ready || !s.Connected || !strings.Contains(s.Diagnostic, "obsA=0") {
			t.Fatal("unexpected state in zero proof", s.Diagnostic)
		}
		if i >= 3 && !strings.Contains(s.Diagnostic, "proof-recheck") {
			t.Fatal("missing read-only recheck", s.Diagnostic)
		}
		p.event(patch)
		p.reply(get, devices(slot)) // stale before arrival
	}
	p.expectWatch()
	if s := p.c.Status(); s.StopReason != "phone-zero-timeout" || strings.Count(s.Diagnostic, "stale-zero") != 8 {
		t.Fatal("recheck must remain bounded", s.StopReason, s.Diagnostic)
	}
}

func TestV4MismatchInHoldGET(t *testing.T) {
	p := socket(t, 4)
	p.reply(p.attach(), devices(slot))
	p.prove(slot)
	x := sample()
	p.start(x)
	p.prove(slot)
	p.ack(p.strength(45))
	paused := x
	paused.Phase, paused.Current, paused.Max = "paused", 0, 0
	p.c.Update(paused)
	p.prove(strings.Replace(slot, `"intensityA":0`, `"intensityA":44`, 1))
	get := p.rpc("devices.get") // continue the same proof with a read only
	p.c.Update(x)
	if s := p.c.Status(); !s.Armed || s.ZeroConfirmed || s.Ready || s.SentA != 0 || s.State != "await-zero" {
		t.Fatal("an unrelated level during hold could restart output", s.Diagnostic)
	}
	p.reply(get, devices(slot))
	p.wait(func(s Status) bool { return s.ZeroConfirmed && s.Armed && !s.Ready })
	p.write(frame{"type": "ping"})
	p.read("pong")
	p.c.Update(x)
	p.ack(p.strength(45))
}

func TestV4MismatchBeforeStartWake(t *testing.T) {
	p, _ := newStreamPeer(t, pair{10, 100}, false)
	p.writer.active = false // Start won the lock, not yet serviced by the writer
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityA":3}}]`)
	p.accept()
	if s := p.c.Status(); s.Armed || s.Ready || !p.writer.proving || !strings.Contains(s.Diagnostic, "nonzero-base") {
		t.Fatal("accepted manual base at Start", s.Diagnostic)
	}
	p.clears()
}

const (
	pauseA  = `"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityA":0}}]`
	pauseB  = `"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityB":0}}]`
	pauseAB = `"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityA":0,"intensityB":0}}]`
)

func TestV4DelayedZeroAfterLoss(t *testing.T) {
	p, x := newStreamPeer(t, pair{10, 100}, true)
	w, s := p.writer, &p.c.s
	p.batch(x, pair{3, 26})
	x.Phase, x.Current, x.Max = "settling", 0, 0
	p.c.Update(x)
	w.output(false)
	for _, clear := range p.clears() {
		p.reply(clear, frame{})
		p.accept()
	}
	for range 2 {
		p.finish(p.rpc("device.op"), "completed")
	}
	x.Phase, x.Current, x.Max = "loss", 22, 16
	p.c.Update(x)
	p.reply(p.rpc("devices.get"), devices(stereoSlot))
	p.accept()
	if s.pattern.IsZero() || !s.nextTick {
		t.Fatal("result lost during settling proof")
	}
	s.pattern = time.Now().Add(-550 * time.Millisecond) // high step
	started := s.pattern
	q := p.batch(x, pair{10, 100})
	p.finish(q[1], "replaced")
	for i := range w.stream.channels {
		ch := &w.stream.channels[i]
		ch.sent, ch.renew = time.Now().Add(-130*time.Millisecond), time.Now()
	}
	p.event(pauseAB)
	p.accept()
	get := p.rpc("devices.get")
	until := w.stream.channels[0].sent.Add(tempDuration)
	if !s.checking || w.proving || !s.Armed || p.c.Status().State != "await-zero" || w.pending[get.Data.ReqID].deadline != until {
		t.Fatal("did not freeze output for a bounded, read-only check")
	}
	active := strings.Replace(stereoSlot, `"intensityA":0,"intensityB":0`, `"intensityA":10,"intensityB":100`, 1)
	p.event(`"ev":"devices.snapshot","devices":[` + active + `]`)
	p.accept()
	p.reply(get, devices(active)) // superseded by snapshot, not sufficient
	p.accept()
	get = p.rpc("devices.get")
	if !s.checking || w.pending[get.Data.ReqID].deadline != until || len(w.pending) != 1 {
		t.Fatal("snapshot extended lease or granted permission")
	}
	x.Phase, x.Current, x.Max = "postloss", 0, 0
	p.c.Update(x)
	w.output(true)
	p.write(frame{"type": "ping"})
	p.accept()
	p.read("pong") // not even a wave or clear
	p.reply(get, devices(active))
	p.accept()
	if s.checking || w.proving || s.pattern != started || p.c.Status().State != "active" || s.Diagnostic != "" {
		t.Fatal("late zero cancelled, extended or restarted loss")
	}
	p.batch(x, pair{10, 100})
}

func TestV4DisputedZeroFailsClosed(t *testing.T) {
	for _, event := range []string{"timeout", "error", "bluetooth", "fault", "one-zero", "stale", "expiry"} {
		t.Run(event, func(t *testing.T) {
			p, x := newStreamPeer(t, pair{10, 100}, true)
			w, s := p.writer, &p.c.s
			x.Phase = "loss"
			p.batch(x, pair{5, 50})
			p.event(pauseA)
			p.accept()
			get := p.rpc("devices.get")
			active := strings.Replace(stereoSlot, `"intensityA":0,"intensityB":0`, `"intensityA":5,"intensityB":50`, 1)
			switch event {
			case "timeout":
				if !w.checkDeadlines(w.pending[get.Data.ReqID].deadline) {
					t.Fatal("failed to retain transport")
				}
				p.reply(get, devices(active)) // late reply
				p.accept()
			case "error":
				p.write(frame{"type": "message", "data": frame{"t": "resp", "reqId": get.Data.ReqID, "error": "failed"}})
				p.accept()
			case "bluetooth":
				p.event(disconnect)
				p.accept()
			case "fault":
				p.reply(get, devices(strings.Replace(active, `"channelBStatus":0`, `"channelBStatus":3`, 1)))
				p.accept()
			case "one-zero":
				p.reply(get, devices(strings.Replace(active, `"intensityB":50`, `"intensityB":0`, 1)))
				p.accept()
			case "stale":
				for i := range 3 {
					if i > 0 {
						get = p.rpc("devices.get")
					}
					p.event(pauseB)
					p.accept()
					p.reply(get, devices(active))
					p.accept()
				}
			case "expiry":
				s.pattern = time.Now().Add(-s.duration())
				p.reply(get, devices(active))
				p.accept()
			}
			if s.checking || !s.pattern.IsZero() || p.c.Status().ZeroConfirmed {
				t.Fatal("verification failed to cancel result")
			}
			if event == "one-zero" || event == "stale" || event == "expiry" {
				if !w.proving || !s.Armed || !s.Holding || event != "expiry" && !s.verifyPlay {
					t.Fatal("missing proof or foreground gate")
				}
				p.clears()
			} else if s.Armed || !s.Waiting || s.StopReason == "" {
				t.Fatal("failed device check retained Start")
			}
		})
	}
}

// Stop just before the second completed t7. Old tasks deliberately remain
// outstanding, as on a real link with delayed out-of-order task endings.
func pauseAtLastZero(t *testing.T) (*streamPeer, Sample, wireFrame, wireFrame) {
	t.Helper()
	p, x := newStreamPeer(t, pair{10, 100}, false)
	old := p.batch(x, pair{3, 26})[1]
	paused := x
	paused.Phase, paused.Current, paused.Max = "paused", 0, 0
	p.c.Update(paused)
	p.writer.output(false)
	for _, clear := range p.clears() {
		p.reply(clear, frame{})
		p.accept()
	}
	last := p.rpc("device.op")
	p.finish(p.rpc("device.op"), "completed")
	if last.Data.Data.T != 7 || !p.writer.proving || p.c.s.verified {
		t.Fatal("an incomplete pair of t7s confirmed the pause")
	}
	return p, x, old, last
}

func TestV4PauseFreshZerosRequireGET(t *testing.T) {
	for name, reports := range map[string][]string{
		"together": {pauseAB},
		"split":    {pauseB, `"ev":"slots.patch","slots":[{"slotId":"slot","props":{"power":85}}]`, pauseA},
		"snapshot": {`"ev":"devices.snapshot","devices":[` + stereoSlot + `]`},
	} {
		t.Run(name, func(t *testing.T) {
			p, x, old, last := pauseAtLastZero(t)
			w := p.writer
			p.finish(last, "completed")
			get := p.rpc("devices.get")
			until := w.proofDeadline
			for _, ev := range reports {
				p.event(ev)
				p.accept()
				if !w.proving || p.c.s.verified || w.proofDeadline != until || len(w.pending) != 1 {
					t.Fatal("partial evidence accepted or deadline extended")
				}
			}
			p.reply(get, devices(stereoSlot))
			p.accept()
			if !w.proving || p.c.s.verified || w.retryZero.IsZero() {
				t.Fatal("superseded GET accepted")
			}
			p.reply(p.pauseGET(), devices(stereoSlot))
			p.accept()
			w.output(true)
			p.write(frame{"type": "ping"})
			p.accept()
			p.read("pong")
			if s := p.c.Status(); !s.Armed || !s.Holding || !s.ZeroConfirmed || w.proving {
				t.Fatal("fresh A/B zeros did not confirm the paused state")
			}
			current := p.batch(x, pair{3, 26})
			p.finish(old, "cancelled") // never discard outstanding cancellation evidence
			p.confirmStop(x, current[1])
		})
	}
}

func TestV4PauseNeedsFullGET(t *testing.T) {
	for _, name := range []string{"cached-B", "safety", "resume", "reentered", "F8", "focus", "cancelled", "old-echo"} {
		t.Run(name, func(t *testing.T) {
			p, x, old, last := pauseAtLastZero(t)
			w := p.writer
			p.event(pauseAB) // too early; both values are now cached zeros
			p.accept()
			p.finish(last, "completed")
			get := p.rpc("devices.get")
			if !w.proving || w.retryZero != (time.Time{}) || len(w.pending) != 1 {
				t.Fatal("missing immediate GET")
			}
			p.event(pauseA)
			p.accept()
			switch name {
			case "safety":
				p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","slotState":{"channelA":{"intensityMax":90}}}]`)
				p.accept()
			case "resume", "reentered":
				p.c.Update(x)
				if name == "reentered" {
					paused := x
					paused.Phase, paused.Current, paused.Max = "paused", 0, 0
					p.c.Update(paused)
				}
			case "F8":
				p.c.Stop()
			case "focus":
				p.c.ObserveFocus()
			case "cancelled":
				p.finish(old, "cancelled")
			case "old-echo":
				p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityA":3}}]`)
				p.accept() // a nonzero after a known zero is not a harmless echo
			}
			if name != "cached-B" {
				p.event(pauseB)
				if !p.receiveAt(wireStamp{}) {
					t.Fatal("failed to retain socket for full proof")
				}
			}
			w.output(true)
			p.reply(get, devices(stereoSlot))
			p.accept()
			get = p.pauseGET()
			if !w.proving || p.c.s.verified || len(w.pending) != 1 || !w.retryZero.IsZero() {
				t.Fatal("fallback did not require a fresh GET")
			}
			p.reply(get, devices(stereoSlot))
			p.accept()
			if name == "focus" && (!p.c.Status().Armed || !p.c.Status().FocusWait || !p.c.Status().ZeroConfirmed) {
				t.Fatal("focus loss failed to share an in-flight proof")
			}
			if name == "F8" || name == "cancelled" || name == "old-echo" {
				if p.c.Status().Armed {
					t.Fatal("full proof restored revoked permission")
				}
			}
		})
	}
}

func TestV4NonPauseHoldAlwaysRequestsGET(t *testing.T) {
	for _, phase := range []string{"idle", "win", "draw", "settling"} {
		t.Run(phase, func(t *testing.T) {
			p, x := newStreamPeer(t, pair{10, 100}, false)
			p.batch(x, pair{3, 26})
			x.Phase, x.Current, x.Max = phase, 0, 0
			p.c.Update(x)
			p.writer.output(false)
			for _, clear := range p.clears() {
				p.reply(clear, frame{})
				p.accept()
			}
			for range 2 {
				p.finish(p.rpc("device.op"), "completed")
			}
			if w := p.writer; !w.proving || len(w.pending) != 1 || !w.retryZero.IsZero() {
				t.Fatal("an unrelated boundary used the pause shortcut")
			}
			p.rpc("devices.get")
		})
	}
}
