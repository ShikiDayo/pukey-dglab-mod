package device

import (
	"sync"
	"testing"
	"time"
)

func TestGapClockAndFreshReturn(t *testing.T) {
	c, x := focusedSession(t)
	s := &c.s
	last := s.updated
	if !c.ObserveGap() || !s.boundary || !s.FocusWait || !s.IPCWait || !s.Holding {
		t.Fatal("missing mandatory zero")
	}
	s.boundary = false // model a completed full proof
	preview := c.Status()
	if preview.WaitWarning || preview.WaitNotice != last.Add(2*time.Second+1) || preview.Ready {
		t.Fatal("wrong warning threshold or Start available")
	}
	for _, age := range []time.Duration{400 * time.Millisecond, freshness, 2 * time.Second, 5 * time.Second, time.Hour} {
		if !c.ObserveGap() || s.boundary || s.updated != last || s.waitSince != last ||
			s.target(last.Add(age)) != (pair{}) || !s.Armed || s.Epoch != preview.Epoch {
			t.Fatalf("age %v: repeated turn changed the budget, proof or output", age)
		}
	}
	// Simulate a 2.03 s interval, without sleeping or freshening a sample.
	s.updated = time.Now().Add(-2030 * time.Millisecond)
	s.waitSince = s.updated
	last = s.updated
	if st := c.Status(); !st.WaitWarning || !st.WaitNotice.IsZero() || !st.Armed {
		t.Fatal("missing warning while parked at zero")
	}
	x.Current = 2
	if fresh, _ := c.ApplyBefore(x, time.Now(), preview.Epoch, false, true); fresh || s.updated != last || !s.FocusWait {
		t.Fatal("expired challenge released hold or refreshed sample")
	}
	if fresh, started := c.ApplyBefore(x, time.Now().Add(time.Second), preview.Epoch, false, true); !fresh || started ||
		s.FocusWait || s.IPCWait || s.Holding || s.target(time.Now()) != (pair{20, 12}) {
		t.Fatal("fresh data after completed proof failed to replace the old target")
	}
}

func TestGapSharesFocusProof(t *testing.T) {
	for _, first := range []string{"gap", "focus"} {
		t.Run(first, func(t *testing.T) {
			c, x := focusedSession(t)
			s := &c.s
			if first == "focus" {
				c.ObserveFocus()
				s.boundary = false // focus proof complete before first lease expiry
			}
			if !c.ObserveGap() || s.boundary != (first == "gap") {
				t.Fatal("missing or repeated IPC proof")
			}
			since := s.waitSince
			s.boundary = false
			for range 3 {
				c.ObserveFocus()
				c.ApplyBefore(x, time.Now().Add(time.Second), s.Epoch, false, false)
				if !c.ObserveGap() || s.waitSince != since || s.boundary || !s.Holding {
					t.Fatal("background samples extended the deadline or repeated the proof")
				}
			}
			c.Stop()
			for range 3 {
				c.ApplyBefore(x, time.Now().Add(time.Second), s.Epoch, false, true)
			}
			if s.Armed || s.IPCWait || c.Status().WaitWarning || s.StopReason != "stop" {
				t.Fatal("auto restart after explicit stop")
			}
		})
	}
}

func TestGapStrictFallback(t *testing.T) {
	for _, event := range []string{"legacy", "check", "stalled-poller", "unverified", "pending-zero", "paused", "settling", "pattern", "unexpected-zero"} {
		t.Run(event, func(t *testing.T) {
			c, x := focusedSession(t)
			s := &c.s
			switch event {
			case "legacy":
				s.v4 = false
			case "check":
				s.CheckOnly = true
			case "unexpected-zero":
				s.verifyPlay = true
			case "stalled-poller":
				s.updated = time.Now().Add(-freshness)
			case "unverified":
				s.verified = false
			case "pending-zero":
				s.boundary = true
			case "paused", "settling":
				x.Phase, x.Current, x.Max = event, 0, 0
				c.Update(x)
				s.boundary = false
			case "pattern":
				x.Phase = "loss"
				c.Update(x)
			}
			supported := event != "legacy" && event != "check"
			if c.ObserveGap() != supported {
				t.Fatal("wrong wait eligibility")
			}
			if supported {
				if !s.Armed || !s.IPCWait || !s.Holding || s.boundary != s.verified ||
					!s.pattern.IsZero() || s.target(time.Now()) != (pair{}) || s.verifyPlay != (event == "unexpected-zero") {
					t.Fatal("gap skipped zero, forgot a device interruption or kept a pattern")
				}
				return
			}
			c.StopBecause("ipc-expired") // bridge fallback
			if s.Armed || !s.pattern.IsZero() || s.target(time.Now()) != (pair{}) {
				t.Fatal("unsafe fallback", s.StopReason)
			}
		})
	}
}

func TestGapStopRace(t *testing.T) {
	for range 50 {
		c, x := focusedSession(t)
		c.ObserveGap()
		c.s.boundary = false
		e := c.Status().Epoch
		var wg sync.WaitGroup
		wg.Add(3)
		go func() { defer wg.Done(); c.ApplyBefore(x, time.Now().Add(time.Second), e, false, true) }()
		go func() { defer wg.Done(); c.ObserveGap() }()
		go func() { defer wg.Done(); c.StopBecause("lua-stop") }()
		wg.Wait()
		if s := c.Status(); s.Armed || s.IPCWait || s.StopReason != "lua-stop" || c.s.target(time.Now()) != (pair{}) {
			t.Fatal("concurrent gap or fresh tick masked F8")
		}
	}
}

func TestGapRequiresFullProofEvenInLobby(t *testing.T) {
	p := socket(t, 4) // loopback only
	p.reply(p.attach(), devices(slot))
	p.prove(slot)
	x := sample()
	x.Phase, x.Current, x.Max = "idle", 0, 0
	p.start(x)
	p.zero(true)
	get := p.rpc("devices.get")
	before := p.c.Status().Epoch
	p.reply(get, devices(slot))
	p.wait(func(s Status) bool { return s.Holding && s.Epoch != before })
	if !p.c.ObserveGap() {
		t.Fatal("verified idle session rejected")
	}
	p.zero(true)
	get = p.rpc("devices.get")
	before = p.c.Status().Epoch
	p.c.ApplyBefore(x, time.Now().Add(time.Second), before, false, true)
	p.reply(get, devices(slot))
	verified := p.wait(func(s Status) bool { return s.Epoch != before })
	p.c.ApplyBefore(x, time.Now().Add(time.Second), before, false, true)
	if s := p.c.Status(); !s.Armed || !s.IPCWait || !s.Holding || s.Connections != 1 {
		t.Fatal("pre-proof challenge released the hold or socket dropped")
	}
	p.c.ApplyBefore(x, time.Now().Add(time.Second), verified.Epoch, false, true)
	if s := p.c.Status(); s.FocusWait || !s.Armed || !s.Holding || s.SentA != 0 || s.SentB != 0 {
		t.Fatal("fresh idle tick must keep zero")
	}
	x.Round++
	x.Phase, x.Current, x.Max = "playing", 2, 10
	p.c.Update(x)
	p.ack(p.strength(18))
}
