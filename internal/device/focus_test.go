package device

import (
	"sync"
	"testing"
	"time"
)

func focusedSession(t *testing.T) (*Controller, Sample) {
	t.Helper()
	x := sample()
	c := New()
	c.s = armed(t, time.Now(), x)
	c.s.v4 = true
	return c, x
}

func TestFocusZeroProofAndReturn(t *testing.T) {
	p := socket(t, 4) // loopback only
	p.reply(p.attach(), devices(slot))
	p.prove(slot)
	x := sample()
	p.start(x)
	p.prove(slot)
	p.ack(p.strength(45))
	c := p.c
	c.ObserveFocus()
	p.zero(true)
	get := p.rpc("devices.get")
	beforeGET := c.Status()
	if !beforeGET.FocusWait || !beforeGET.Holding || !beforeGET.Armed || beforeGET.Ready || beforeGET.SentA != 0 {
		t.Fatal("focus did not park a live session at zero")
	}
	apply := func(epoch uint64, foreground bool) {
		t.Helper()
		fresh, started := c.ApplyBefore(x, time.Now().Add(time.Second), epoch, false, foreground)
		if !fresh || started {
			t.Fatal("unexpected tick result")
		}
	}
	apply(beforeGET.Epoch, true)
	p.reply(get, devices(slot))
	verified := p.wait(func(s Status) bool { return s.Epoch != beforeGET.Epoch })
	apply(beforeGET.Epoch, true) // fresh, but issued before the phone confirmed zero
	apply(verified.Epoch, false) // a background turn may not release the hold
	p.write(frame{"type": "ping"})
	p.read("pong")
	if s := c.Status(); !s.FocusWait || !s.Armed || !s.Holding || s.Connections != 1 {
		t.Fatal("premature resume or socket loss")
	}
	x.Current = 2
	apply(verified.Epoch, true)
	p.ack(p.strength(18)) // only the new foreground sample, never the old 45
	if s := c.Status(); s.FocusWait || s.Holding || !s.Armed || s.Connections != 1 {
		t.Fatal("fresh foreground return did not preserve the socket")
	}
}

func TestFocusNeverReopensOnBackgroundTicks(t *testing.T) {
	c, x := focusedSession(t)
	updated := c.s.updated
	c.ObserveFocus()
	since := c.s.waitSince
	c.ObserveFocus()
	if c.s.updated != updated || c.s.waitSince != since || !c.s.boundary || c.s.target(time.Now()) != (pair{}) {
		t.Fatal("observation reset the warning clock or did not latch zero")
	}
	s := &c.s
	s.boundary = false // completed proof
	deadline := updated.Add(10 * time.Minute)
	for at := updated; at.Before(deadline); at = at.Add(100 * time.Millisecond) {
		s.update(x, at)
		if !s.Armed || !s.Holding || s.target(at) != (pair{}) {
			t.Fatal("unexpected output or loss of permission during timely ticks")
		}
	}
	if !s.Armed || s.StopReason != "" || !s.FocusWait || s.boundary {
		t.Fatal("lost permission or repeated proof while waiting")
	}
}

func TestFocusRevokesOnUncertainty(t *testing.T) {
	for _, event := range []string{"unknown", "timeout", "disconnect", "phone-limit", "stop", "session", "reversal", "invalid", "config"} {
		t.Run(event, func(t *testing.T) {
			c, x := focusedSession(t)
			c.ObserveFocus()
			want := "focus-lost"
			switch event {
			case "unknown":
				c.StopBecause("focus-lost")
			case "timeout":
				c.StopBecause("ipc-expired")
				want = "ipc-expired"
			case "disconnect":
				c.link("closed", false, false, unknown)
				c.link("new", true, true, pair{120, 120})
				want = "phone-disconnected"
			case "phone-limit":
				c.link("reduced", true, true, pair{30, 60})
				want = "phone-limits"
			case "stop":
				c.StopBecause("lua-stop")
				want = "lua-stop"
			case "session":
				x.Session = "another"
			case "reversal":
				c.s.current.Round++
			case "invalid":
				x.Max = 0
			case "config":
				x.Config.LimitA--
			}
			for range 3 {
				c.ApplyBefore(x, time.Now().Add(time.Second), c.s.Epoch, false, true)
			}
			if event == "invalid" {
				if !c.s.FocusWait || c.s.Armed {
					t.Fatal("invalid sample unlocked wait or retained permission")
				}
				x.Max = 10
				c.ApplyBefore(x, time.Now().Add(time.Second), c.s.Epoch, false, true)
				c.ApplyBefore(x, time.Now().Add(time.Second), c.s.Epoch, false, true)
			}
			if s := c.Status(); s.Armed || s.FocusWait || s.StopReason != want || s.Seconds != 0 {
				t.Fatal("unexpected revival or reason", s.StopReason)
			}
		})
	}
}

func TestFocusRejectsInFlightClick(t *testing.T) {
	c, x := focusedSession(t)
	c.s.Armed = false
	preview := c.Status()
	c.ObserveFocus()
	if !preview.Ready || c.Status().Ready || c.StartAt(preview.Epoch) == nil || c.Start() == nil {
		t.Fatal("start permitted in background")
	}
	for _, epoch := range []uint64{preview.Epoch, c.Status().Epoch} {
		if _, started := c.ApplyBefore(x, time.Now().Add(time.Second), epoch, true, false); started {
			t.Fatal("in-flight start consumed")
		}
	}
	c.ApplyBefore(x, time.Now().Add(time.Second), c.Status().Epoch, false, true)
	if !c.Status().Ready || c.StartAt(preview.Epoch) == nil || c.StartAt(c.Status().Epoch) != nil {
		t.Fatal("only a fresh post-return preview may start")
	}
}

func TestFocusStopRace(t *testing.T) {
	for range 50 {
		c, x := focusedSession(t)
		c.ObserveFocus()
		c.s.boundary = false // model a completed zero proof
		epoch := c.Status().Epoch
		var wg sync.WaitGroup
		wg.Add(3)
		go func() { defer wg.Done(); c.ApplyBefore(x, time.Now().Add(time.Second), epoch, false, true) }()
		go func() { defer wg.Done(); c.ObserveFocus() }()
		go func() { defer wg.Done(); c.StopBecause("lua-stop") }()
		wg.Wait()
		if s := c.Status(); s.Armed || s.StopReason != "lua-stop" || c.s.target(time.Now()) != (pair{}) {
			t.Fatal("concurrent return masked stop")
		}
	}
}

func TestFocusDoesNotLeakAcrossListeners(t *testing.T) {
	c := New()
	defer c.Close()
	for _, open := range []func() error{
		func() error { return c.Open("127.0.0.1", 0, 3) },
		func() error { return c.OpenCheck("127.0.0.1", 0) },
	} {
		if err := c.OpenV4("127.0.0.1", 0, false); err != nil {
			t.Fatal(err)
		}
		c.ObserveFocus()
		if !c.Status().FocusWait {
			t.Fatal("missing V4 wait")
		}
		c.Close()
		if err := open(); err != nil {
			t.Fatal(err)
		}
		c.ObserveFocus()
		if c.Status().FocusWait {
			t.Fatal("V3 or check-only inherited focus policy")
		}
		c.Close()
	}
}
