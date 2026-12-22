package device

import (
	"sync"
	"testing"
	"time"
)

func limitPreview(phone pair) (*Controller, Sample) {
	c, x := New(), sample()
	c.s.Server, c.s.v4 = true, true
	c.Update(x)
	c.link("ok", true, true, phone)
	return c, x
}

func TestV4LimitClickEpoch(t *testing.T) {
	c, x := limitPreview(pair{120, 110})
	preview := c.Status()
	c.link("ok", true, true, pair{100, 200}) // 100/60 locally, unchanged
	if s := c.Status(); s.Epoch != preview.Epoch || s.PhoneB != 200 || s.CapA != 100 || s.CapB != 60 || c.StartAt(preview.Epoch) != nil {
		t.Fatal("over-cap change invalidated a valid click", s)
	}
	for _, change := range []string{"increase", "decrease", "reversal", "unmute", "config", "session", "reconnect", "unverified", "gap"} {
		t.Run(change, func(t *testing.T) {
			c, x := limitPreview(pair{45, 0})
			e := c.Status().Epoch
			switch change {
			case "increase":
				c.link("ok", true, true, pair{46, 0}) // still below the local cap
			case "decrease":
				c.link("ok", true, true, pair{44, 0})
			case "reversal":
				c.link("ok", true, true, pair{46, 0})
				c.link("ok", true, true, pair{45, 0})
			case "unmute":
				c.link("ok", true, true, pair{45, 1})
			case "config":
				x.Config.LimitA-- // still above phone
			case "session":
				x.Session = "new"
			case "reconnect":
				c.link("gone", false, false, unknown)
				c.link("ok", true, true, pair{45, 0})
			case "unverified":
				c.link("proof", true, false, pair{45, 0})
				c.link("ok", true, true, pair{45, 0})
			case "gap":
				c.s.updated = time.Now().Add(-freshness)
			}
			if fresh, started := c.ApplyBefore(x, time.Now().Add(time.Second), e, true, false); !fresh || started || c.Status().Epoch == e {
				t.Fatal("accepted an obsolete preview")
			}
		})
	}
	x.Config.LimitA++
	c.Update(x)
	if s := c.Status(); s.Armed || s.StopReason != "settings-or-limits" {
		t.Fatal("local setting increase bypassed Stop")
	}
}

func TestV4LimitStream(t *testing.T) {
	p, x := newStreamPeer(t, pair{80, 60}, false)
	p.batch(x, pair{21, 16})
	e := p.c.Status().Epoch
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityA":21,"intensityB":16},"slotState":{"channelA":{"intensityMax":180}}}]`)
	p.accept()
	if s := p.c.Status(); !s.Armed || !s.Connected || s.Epoch != e || s.PhoneA != 180 || s.CapA != 80 {
		t.Fatal("matching intensity plus over-cap growth interrupted the stream", s)
	}
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","slotState":{"channelA":{"intensityMax":20}}}]`)
	p.accept()
	select {
	case <-p.c.wake:
	default:
		t.Fatal("writer not notified of reduction")
	}
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","slotState":{"channelA":{"intensityMax":55}}}]`)
	p.accept() // growth below the local cap, before the writer ran
	p.writer.output(false)
	p.strength(5)
	if s := p.c.Status(); !s.Armed || s.PhoneA != 55 || s.CapA != 20 || s.SentA != 5 || s.SentB != 16 {
		t.Fatal("lost the reduction or reset the other channel", s)
	}
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","slotState":{"channelA":{"isMuted":true}}}]`)
	p.accept()
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","slotState":{"channelA":{"isMuted":false}}}]`)
	p.accept()
	if s := p.c.Status(); !s.Armed || s.CapA != 0 || s.PhoneA != 55 || s.State != "await-zero" {
		t.Fatal("mute did not latch zero before the next write", s)
	}
	p.writer.output(false)
	p.clears()
	if s := p.c.Status(); !s.Armed || s.SentA != 0 || s.SentB != 0 || s.CapA != 0 || s.CapB != 60 {
		t.Fatal("missing proof or premature restart", s)
	}
}

func TestV4LimitThroughPauseAndStop(t *testing.T) {
	c, x := limitPreview(pair{75, 0})
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	paused := x
	paused.Phase, paused.Current, paused.Max = "paused", 0, 0
	c.Update(paused)
	c.s.boundary = false // writer begins zero proof
	c.link("proof", true, false, pair{30, 55})
	c.link("ok", true, true, pair{90, 60})
	if s := c.Status(); !s.Armed || !s.Holding || s.CapA != 30 || s.CapB != 0 || c.s.target(time.Now()) != (pair{}) {
		t.Fatal("pause lost a reduction or revived a muted channel", s)
	}
	c.Update(x)
	if got := c.s.target(time.Now()); got != (pair{15, 0}) {
		t.Fatal("bad target after resume", got)
	}
	c.Stop()
	if c.Start() == nil {
		t.Fatal("started before proof")
	}
	c.s.reset = false // writer has handled Stop
	c.link("ok", true, true, pair{90, 60})
	if c.Start() != nil || c.s.target(time.Now()) != (pair{}) {
		t.Fatal("Start skipped proof")
	}
	c.s.boundary = false // verified zero
	if c.s.target(time.Now()) != (pair{45, 30}) {
		t.Fatal("fresh Start did not authorize new limits")
	}
	c.link("ok", true, true, pair{0, 60})
	c.link("ok", true, true, pair{90, 0})
	if s := c.Status(); s.Armed || s.StopReason != "phone-limits" || !c.s.reset {
		t.Fatal("staggered mute left both permitted channels at zero without Stop", s)
	}
}

func TestV4LimitCannotMaskPhoneStop(t *testing.T) {
	p, x := newStreamPeer(t, pair{80, 60}, false)
	p.batch(x, pair{21, 16})
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityA":0},"slotState":{"channelA":{"isMuted":true}}}]`)
	p.accept()
	if s := p.c.Status(); !s.Armed || !s.Connected || !s.Holding || s.CapA != 0 || !p.writer.proving || !p.c.s.verifyPlay {
		t.Fatal("mute masked an unexpected zero", s)
	}
}

func TestV4LimitThroughFocusWait(t *testing.T) {
	c, x := limitPreview(pair{40, 0})
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	c.s.boundary = false // verified Start
	c.ObserveFocus()
	c.s.boundary = false // verified zero
	e := c.Status().Epoch
	c.link("ok", true, true, pair{75, 50})
	if s := c.Status(); !s.Armed || !s.FocusWait || s.Epoch != e || s.CapA != 40 || s.CapB != 0 {
		t.Fatal("increased phone limits changed the hold", s)
	}
	c.ApplyBefore(x, time.Now().Add(time.Second), e, false, true)
	if got := c.s.target(time.Now()); got != (pair{20, 0}) {
		t.Fatal("focus return raised the permitted level", got)
	}
}

func TestV3LimitKeepsStrictEpoch(t *testing.T) {
	c, _ := limitPreview(pair{120, 110})
	c.s.v4 = false
	e := c.Status().Epoch
	c.link("ok", true, true, pair{130, 110})
	if c.StartAt(e) == nil || c.Start() != nil {
		t.Fatal("legacy preview unexpectedly survived a raw limit change")
	}
	c.link("ok", true, true, pair{30, 60})
	c.link("ok", true, true, pair{40, 60})
	if s := c.Status(); s.Armed || s.StopReason != "phone-limits" {
		t.Fatal("legacy output survived a raised effective limit", s)
	}
}

func TestV4LimitCannotRenewSample(t *testing.T) {
	c, _ := limitPreview(pair{45, 0})
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	at := c.s.updated
	c.link("ok", true, true, pair{20, 0})
	c.link("ok", true, true, pair{80, 0})
	if c.s.updated != at || c.s.target(at.Add(freshness)) != (pair{}) || !c.s.IPCWait || !c.s.boundary || !c.s.Armed {
		t.Fatal("phone changes refreshed a stale sample")
	}
}

func TestV4LimitRaceWithStart(t *testing.T) {
	for range 100 {
		c, _ := limitPreview(pair{40, 0})
		e := c.Status().Epoch
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); c.StartAt(e) }()
		go func() { defer wg.Done(); c.link("ok", true, true, pair{90, 50}) }()
		wg.Wait()
		if s := c.Status(); s.Armed && (s.CapA != 40 || s.CapB != 0) {
			t.Fatal("old click authorized new phone levels", s)
		}
	}
}
