package device

import (
	"testing"
	"time"
)

func unavailable(x Sample) Sample {
	x.Phase, x.Current, x.Max = "unknown", 0, 0
	return x
}

func TestGameWaitEligibility(t *testing.T) {
	for _, event := range []string{"V3", "check", "wrong-round", "session", "reduction", "current", "max", "old-marker"} {
		t.Run(event, func(t *testing.T) {
			c, x := focusedSession(t)
			s := &c.s
			marker := unavailable(x)
			switch event {
			case "V3":
				s.v4 = false
			case "check":
				s.CheckOnly = true
			case "wrong-round":
				s.current.Round++
			case "session":
				marker.Session = "another"
			case "reduction":
				marker.Config.LimitA--
			case "current":
				marker.Current = 1
			case "max":
				marker.Max = 1
			case "old-marker":
				marker.Phase = "unavailable"
			}
			c.Update(marker)
			if s.Armed || s.GameWait || !s.reset || s.target(time.Now()) != (pair{}) {
				t.Fatal("ineligible marker retained permission", s.StopReason)
			}
		})
	}
	c, x := focusedSession(t)
	c.s.Armed = false
	c.Update(unavailable(x))
	if s := c.Status(); s.GameWait || s.Armed || !s.Ready || c.StartAt(s.Epoch) != nil {
		t.Fatal("marker should permit an explicit V4 start only")
	}
	if s := c.Status(); !s.Armed || !s.GameWait || !s.Holding || s.ZeroConfirmed || s.State != "await-zero" {
		t.Fatal("marker bypassed the zero proof or game wait")
	}
}

func TestV4StartAtAnyPhase(t *testing.T) {
	for _, phase := range []string{"unknown", "idle", "playing", "paused", "postloss", "settling", "finished", "loss", "gameover", "win", "draw"} {
		t.Run(phase, func(t *testing.T) {
			c, x := limitPreview(pair{60, 30})
			e := c.Status().Epoch
			c.Update(unavailable(x))
			x.Phase, x.Round, x.Max = phase, 2, 17
			switch phase {
			case "unknown", "idle", "paused", "postloss", "settling", "finished":
				x.Current, x.Max = 0, 0
			}
			c.Update(x)
			if s := c.Status(); !s.Ready || s.Epoch != e || s.Armed {
				t.Fatal("fresh update retired the preview")
			}
			// Simulate a further phase change on the actual click.
			if phase == "unknown" {
				c.Update(sample())
			} else {
				c.Update(unavailable(sample()))
			}
			if fresh, started := c.ApplyBefore(x, time.Now().Add(time.Second), e, true, false); !fresh || !started {
				t.Fatal("game change retired the click")
			}
			if s := c.Status(); !s.Armed || s.ZeroConfirmed || s.Seconds != 0 || s.State != "await-zero" || s.Holding != (phase != "playing") {
				t.Fatal("wrong initial permission state", s)
			}
			if phase != "playing" {
				c.s.boundary = false // completed proof
				x.Phase, x.Max = "gameover", 17
				c.ApplyBefore(x, time.Now().Add(time.Second), c.s.Epoch, false, true)
				if s := c.Status(); !s.Armed || !s.Holding || s.Seconds != 0 || c.s.target(time.Now()) != (pair{}) {
					t.Fatal("a pre-start result was played")
				}
			}
		})
	}
}

func TestNoDataClickGuards(t *testing.T) {
	for _, event := range []string{"V3", "check", "focus", "stop", "disconnect", "session", "settings", "limit", "reset", "stale", "invalid"} {
		t.Run(event, func(t *testing.T) {
			c, x := limitPreview(pair{70, 50})
			x = unavailable(x)
			x.Round = 0
			c.Update(x)
			e := c.Status().Epoch
			switch event {
			case "V3":
				c.s.v4 = false
			case "check":
				c.s.CheckOnly = true
			case "focus":
				c.ObserveFocus()
			case "stop":
				c.StopBecause("lua-stop")
			case "disconnect":
				c.link("closed", false, false, unknown)
				c.link("back", true, true, pair{70, 50})
			case "session":
				x.Session = "new"
			case "settings":
				x.Config.ScaleMax++
			case "limit":
				c.link("new", true, true, pair{71, 50})
			case "reset":
				c.s.reset = true
			case "stale":
				c.s.updated = time.Now().Add(-freshness)
			case "invalid":
				x.Max = 1
			}
			if _, started := c.ApplyBefore(x, time.Now().Add(time.Second), e, true, false); started || c.Status().Armed {
				t.Fatal("unsafe click accepted")
			}
		})
	}
}

func TestSharedWaitAfterResult(t *testing.T) {
	for _, first := range []string{"game", "focus", "ipc", "watchdog"} {
		t.Run(first, func(t *testing.T) {
			c, x := focusedSession(t)
			s := &c.s
			x.Phase = "loss"
			c.Update(x)
			last := s.updated
			marker := unavailable(x)
			switch first {
			case "focus":
				c.ObserveFocus()
			case "ipc":
				c.ObserveGap()
			case "watchdog":
				s.expire(last.Add(freshness))
			case "game":
				c.Update(marker)
			}
			if st := c.Status(); !st.FocusWait || !st.Armed || !st.Holding || !s.boundary || st.Seconds != 0 ||
				st.WaitWarning || st.WaitNotice != s.waitSince.Add(2*time.Second+1) || st.Ready || st.ZeroConfirmed {
				t.Fatal("missing warning threshold, pattern cancellation or zero boundary")
			}
			s.boundary = false // completed proof
			e, since := s.Epoch, s.waitSince
			for i := 1; i < 1000; i++ {
				at := last.Add(time.Duration(i) * 100 * time.Millisecond)
				if i%2 == 0 {
					marker.Round = 0 // identity temporarily unreadable, not a rollback
				} else {
					marker.Round = x.Round
				}
				s.update(marker, at)
				s.returnToGame(marker, at, e)
				c.ObserveFocus()
				if !c.ObserveGap() || s.updated != last || s.boundary || !s.GameWait || !s.Armed || s.Epoch != e ||
					s.waitSince != since || s.target(at) != (pair{}) || !s.pattern.IsZero() {
					t.Fatal("marker extended, repeated or released a wait")
				}
			}
			s.waitSince = time.Now().Add(-time.Hour)
			if st := c.Status(); !st.WaitWarning || !st.WaitNotice.IsZero() || !st.Armed {
				t.Fatal("warning must be informational")
			}
			apply := func(epoch uint64, foreground bool) {
				c.ApplyBefore(x, time.Now().Add(time.Second), epoch, false, foreground)
			}
			apply(e, true) // same result
			x.Phase = "playing"
			apply(e, true) // already finished
			x.Round++
			apply(e-1, true)
			apply(e, false)
			if !s.FocusWait || !s.Holding || !s.pattern.IsZero() || s.target(time.Now()) != (pair{}) {
				t.Fatal("old challenge, result or background game unlocked output")
			}
			x.Round++ // first verified measurement can also be the first tick of a new round
			apply(e, true)
			if !s.Armed || s.FocusWait || s.Holding || s.target(time.Now()) != (pair{50, 30}) {
				t.Fatal("fresh foreground play did not unlock the verified session")
			}
		})
	}
}

func TestGameWaitRevoked(t *testing.T) {
	for _, event := range []string{"stop", "ipc-invalid", "disconnect", "limit", "ipc-expired", "round-reversal", "session", "config", "invalid", "unknown"} {
		t.Run(event, func(t *testing.T) {
			c, x := focusedSession(t)
			c.Update(unavailable(x))
			c.s.boundary = false
			if !c.Status().GameWait {
				t.Fatal("not waiting")
			}
			switch event {
			case "stop":
				c.StopBecause("lua-stop")
			case "ipc-invalid", "ipc-expired":
				c.StopBecause(event)
			case "disconnect":
				c.link("closed", false, false, unknown)
			case "limit":
				c.link("reduction", true, true, pair{99, 60})
			case "round-reversal":
				c.s.current.Round++
			case "session":
				x.Session = "another"
			case "config":
				x.Config.LimitB--
			case "invalid":
				x.Max = 0
			case "unknown":
				x.Phase = "unknown" // even with a plausible scale
			}
			for range 3 {
				c.ApplyBefore(x, time.Now().Add(time.Second), c.Status().Epoch, false, true)
			}
			s := c.Status()
			if s.Armed || s.GameWait || s.WaitWarning || s.StopReason == "" ||
				event == "ipc-expired" && s.StopReason != "ipc-expired" || event == "stop" && s.StopReason != "lua-stop" {
				t.Fatal("unsafe return", s.StopReason)
			}
		})
	}
}

func TestGameWaitMissingReply(t *testing.T) {
	p, x := newStreamPeer(t, pair{10, 100}, true)
	p.batch(x, pair{3, 26}) // includes waves on both channels
	w := p.writer
	p.c.Update(unavailable(x))
	w.output(false)
	clears := p.clears()
	deadline := w.pending[clears[0].Data.ReqID].deadline
	proofEnd := w.proofDeadline
	for range 3 {
		p.c.Update(unavailable(x))
		w.output(true)
		if !p.c.Status().GameWait || w.proofDeadline != proofEnd || w.pending[clears[0].Data.ReqID].deadline != deadline {
			t.Fatal("repeated marker changed proof or RPC budget")
		}
	}
	if !w.checkDeadlines(deadline) {
		t.Fatal("timeout dropped recoverable transport")
	}
	p.zero(false)
	p.reply(clears[0], frame{})
	p.accept()
	p.c.ApplyBefore(x, time.Now().Add(time.Second), p.c.Status().Epoch, false, true)
	p.silentWatch()
	if s := p.c.Status(); s.GameWait || s.StopReason != "phone-zero-timeout" {
		t.Fatal("missing proof reply masked by game wait", s.StopReason)
	}
}
