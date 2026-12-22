package device

import (
	"strings"
	"testing"
	"time"
)

// Finish exactly one reset of both channels. All subsequent requests in this
// proof must be reads, even if game and phone updates arrive between them.
func (p *streamPeer) resetGET() wireFrame {
	p.t.Helper()
	p.writer.output(false)
	for _, clear := range p.clears() {
		p.reply(clear, frame{})
		p.accept()
	}
	for i := range 2 {
		zero := p.rpc("device.op")
		if d := zero.Data.Data; d.T != 7 || d.C != i || d.V != float64(0) {
			p.t.Fatal("missing channel reset")
		}
		p.finish(zero, "completed")
	}
	return p.rpc("devices.get")
}

func (p *streamPeer) displaceZero(get wireFrame, until time.Time) wireFrame {
	p.t.Helper()
	w := p.writer
	p.event(pauseAB)
	p.accept()
	before := time.Now()
	p.reply(get, devices(stereoSlot))
	p.accept()
	p.expectZeroWait(until)
	delays := [...]time.Duration{250, 250, 500, 1000, 1000, 1000, 1000}
	if w.retries < 1 || w.retries > len(delays) || w.retryZero.Sub(before) < delays[w.retries-1]*time.Millisecond {
		p.t.Fatal("missing or premature read", w.retries, w.retryZero.Sub(before))
	}
	w.pollProof(w.retryZero.Add(-time.Nanosecond))
	p.expectZeroWait(until)
	next := p.pauseGET()
	if len(w.pending) != 1 || next.Data.ReqID == get.Data.ReqID {
		p.t.Fatal("overlapping or reused GET")
	}
	return next
}

// A skipped Game Over scene, about five seconds before the end of the loss.
func TestV4SkipGameOverDuringLoss(t *testing.T) {
	for _, tc := range []struct {
		name      string
		displaced int
	}{
		{"fresh", 0}, {"two-displaced", 2}, {"three-displaced", 3}, {"five-displaced", 5}, {"seven-displaced", 7}, {"nonzero", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, x := newStreamPeer(t, pair{20, 75}, false)
			w := p.writer
			x.Config.Duration, x.Config.Low = 30, 70
			p.c.s.current.Config = x.Config
			x.Phase, x.Current, x.Max = "loss", 17, 17
			p.c.Update(x)
			if p.c.s.pattern.IsZero() {
				t.Fatal("loss did not start a pattern")
			}
			// Advance just the pattern clock, keeping the foreground sample fresh.
			start := time.Now().Add(-24600 * time.Millisecond)
			p.c.s.pattern = start
			x.Phase, x.Max = "gameover", 18
			p.batch(x, pair{20, 75})
			if p.c.s.pattern != start {
				t.Fatal("gameover restarted the loss pattern")
			}
			p.c.Update(unavailable(x))
			get := p.resetGET()
			if s := p.c.Status(); !s.Armed || !s.GameWait || s.Seconds != 0 || s.ZeroConfirmed {
				t.Fatal("skip must cancel the timer, not the permission", s.StopReason)
			}
			until := w.proofDeadline
			if tc.name == "nonzero" {
				reply := strings.Replace(stereoSlot, `"intensityB":0`, `"intensityB":75`, 1)
				for i := range 3 {
					p.reply(get, devices(reply))
					p.accept()
					if i < 2 {
						p.expectZeroWait(until)
						get = p.pauseGET()
					}
				}
				p.silentWatch()
				if s := p.c.Status(); s.StopReason != "phone-zero-timeout" || !strings.Contains(s.Diagnostic, "get1=nonzero get2=nonzero get3=nonzero") {
					t.Fatal("persistent positive readings must revoke permission", s.Diagnostic)
				}
				return
			}
			for range tc.displaced {
				p.c.Update(unavailable(x))
				get = p.displaceZero(get, until)
			}
			old := p.c.Status().Epoch
			p.reply(get, devices(stereoSlot))
			p.accept()
			s := p.c.Status()
			if !s.Armed || !s.GameWait || !s.ZeroConfirmed || s.StopReason != "" || s.Seconds != 0 || s.Epoch == old {
				t.Fatal("fresh proof should preserve the session without replaying the loss", s.Diagnostic)
			}
			if tc.displaced >= 3 && (!strings.Contains(s.Diagnostic, "proof-confirmed") || !strings.Contains(s.Diagnostic, "get1=stale-zero get2=stale-zero get3=stale-zero") || strings.Count(s.Diagnostic, "stale-zero") != tc.displaced) {
				t.Fatal("missing recovery diagnostic", s.Diagnostic)
			}
			applyGameFrame(p.testPhone, x, s.Epoch, true) // same result
			x.Phase, x.Current, x.Max = "playing", 4, 20
			applyGameFrame(p.testPhone, x, s.Epoch, true) // completed round
			x.Round++
			applyGameFrame(p.testPhone, x, old, true) // old challenge
			w.output(true)
			p.write(frame{"type": "ping"})
			p.accept()
			p.read("pong")
			if !p.c.Status().GameWait {
				t.Fatal("stale play or the old loss unlocked the writer")
			}
			applyGameFrame(p.testPhone, x, s.Epoch, true)
			p.batch(x, pair{4, 15})
		})
	}
}

func TestV4ZeroRecheckRequiresConsistentZeros(t *testing.T) {
	for _, source := range []string{"get", "patch"} {
		t.Run(source, func(t *testing.T) {
			p, x := newStreamPeer(t, pair{10, 100}, false)
			p.batch(x, pair{3, 26})
			p.c.ObserveFocus()
			get := p.resetGET()
			patch, reply := `"intensityA":3`, stereoSlot
			if source == "get" {
				// A status-only update displaces the reply without affirming a
				// new zero on A. The cached 0/0 cannot override a nonzero GET.
				patch = `"channelAStatus":0`
				reply = strings.Replace(reply, `"intensityA":0`, `"intensityA":3`, 1)
			}
			for i := range 3 {
				patchSlot(p.testPhone, patch)
				p.accept()
				p.reply(get, devices(reply))
				p.accept()
				if i < 2 {
					get = p.pauseGET()
				}
			}
			p.silentWatch()
			if s := p.c.Status(); s.StopReason != "phone-zero-timeout" || strings.Count(s.Diagnostic, "stale-") != 3 {
				t.Fatal("conflicting observations granted extra retries", s.Diagnostic)
			}
		})
	}
}

// Exercise the real socket writer and watchdog too: keep displacing reads
// past the old four-second limit, then let the last response through.
func TestV4SkipSceneSocketRecovery(t *testing.T) {
	t.Parallel()
	p, x := startStereo(t, false)
	x.Phase, x.Current = "loss", 17
	p.c.Update(x)
	expectLevels(p, [2]int{8, 80})
	x.Phase = "gameover"
	p.c.Update(x)
	p.c.Update(unavailable(x))
	p.zero(true)
	start := time.Now()
	for range 7 {
		get := p.rpc("devices.get")
		p.event(pauseAB)
		p.reply(get, devices(stereoSlot))
	}
	get := p.rpc("devices.get")
	s := p.c.Status()
	if time.Since(start) < 5*time.Second || !s.Armed || !s.GameWait || s.ZeroConfirmed || s.State != "await-zero" || s.Seconds != 0 {
		t.Fatal("expected read-only wait on the original connection", s.Diagnostic)
	}
	p.reply(get, devices(stereoSlot))
	awaitPong(p, nil)
	s = p.c.Status()
	if !s.Armed || !s.GameWait || !s.ZeroConfirmed || s.Connections != 1 || s.StopReason != "" {
		t.Fatal("socket recovery failed", s.Diagnostic)
	}
	x.Phase, x.Round, x.Current = "playing", x.Round+1, 7
	applyGameFrame(p, x, s.Epoch, true)
	expectLevels(p, [2]int{4, 41})
}

func TestV4FocusReturnDuringZeroRecheck(t *testing.T) {
	for _, event := range []string{"return", "F8", "bluetooth", "manual", "deadline", "missing-reply"} {
		t.Run(event, func(t *testing.T) {
			p, x := newStreamPeer(t, pair{10, 100}, false)
			w := p.writer
			p.batch(x, pair{3, 26})
			p.c.ObserveFocus()
			before := time.Now()
			get := p.resetGET()
			until := w.proofDeadline
			if until.Before(before.Add(6*time.Second)) || until.After(time.Now().Add(6*time.Second)) {
				t.Fatal("zero proof must have a fixed six-second budget")
			}
			for range 7 {
				get = p.displaceZero(get, until)
			}
			old := p.c.Status().Epoch
			x.Current = 7
			applyGameFrame(p.testPhone, x, old, true)
			p.expectZeroWait(until)
			if s := p.c.Status(); !s.FocusWait || !strings.Contains(s.Diagnostic, "proof-recheck") {
				t.Fatal("early foreground return escaped recheck", s.Diagnostic)
			}
			switch event {
			case "F8":
				p.c.Stop()
				w.output(false)
			case "bluetooth":
				p.event(disconnect)
				p.accept()
				p.silentWatch()
			case "manual":
				patchSlot(p.testPhone, `"intensityA":1`)
				p.accept()
				if p.c.Status().StopReason != "phone-level" {
					t.Fatal("nonzero after a reported zero must stop")
				}
			case "deadline", "missing-reply":
				if event == "missing-reply" {
					until = w.pending[get.Data.ReqID].deadline
				}
				if !w.checkDeadlines(until) || p.c.Status().StopReason != "phone-zero-timeout" {
					t.Fatal("timeout did not revoke the click")
				}
				p.silentWatch()
			}
			p.reply(get, devices(stereoSlot))
			p.accept()
			applyGameFrame(p.testPhone, x, old, true)
			applyGameFrame(p.testPhone, x, p.c.Status().Epoch, false)
			w.output(true)
			p.write(frame{"type": "ping"})
			p.accept()
			p.read("pong")
			s := p.c.Status()
			applyGameFrame(p.testPhone, x, s.Epoch, true)
			if event == "return" {
				if !s.Armed || !s.ZeroConfirmed || !s.FocusWait || s.Epoch == old {
					t.Fatal("old or background sample escaped hold", s.Diagnostic)
				}
				p.batch(x, pair{4, 37})
			} else if s.Armed || p.c.Status().Armed || event == "F8" && s.StopReason != "stop" {
				t.Fatal("late zero or foreground tick undid stop", event, s.StopReason)
			}
		})
	}
}
