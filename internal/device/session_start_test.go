package device

import (
	"testing"
	"time"
)

// Start with a real loopback socket but no round, measurement or scale.
// The click authorizes waiting, not a stream or the preview zero proof.
func startWithoutGame(t *testing.T) (*testPhone, Sample) {
	t.Helper()
	p := socket(t, 4)
	p.reply(p.attach(), devices(stereoSlot))
	p.prove(stereoSlot)
	x := unavailable(sample())
	x.Round = 0
	p.start(x)
	p.zero(true)
	get := p.rpc("devices.get")
	before := p.c.Status()
	if before.ZeroConfirmed || !before.Armed || !before.GameWait || !before.Holding || before.State != "await-zero" {
		t.Fatal("start reused preview proof")
	}
	applyGameFrame(p, x, before.Epoch, true)
	p.reply(get, devices(stereoSlot))
	awaitPong(p, nil)
	if s := p.c.Status(); !s.Armed || !s.GameWait || !s.ZeroConfirmed || s.State != "await-game" || s.Epoch == before.Epoch {
		t.Fatal("zero proof released the wait")
	}
	return p, x
}

func TestStartWithoutGameThenPlay(t *testing.T) {
	p, marker := startWithoutGame(t)
	// Simulate an hour without a measurement, not an hour-old challenge.
	p.c.mu.Lock()
	p.c.s.updated = time.Now().Add(-time.Hour)
	p.c.s.waitSince = p.c.s.updated
	p.c.mu.Unlock()
	e := p.c.Status().Epoch
	applyGameFrame(p, marker, e, true)
	x := sample()
	applyGameFrame(p, x, e-1, true) // pre-proof challenge
	applyGameFrame(p, x, e, false)  // background tick
	awaitPong(p, nil)
	if s := p.c.Status(); !s.Armed || !s.GameWait || !s.WaitWarning || !s.ZeroConfirmed || s.Seconds != 0 {
		t.Fatal("wait timed out or untrusted play resumed output")
	}
	x.Current = 2
	applyGameFrame(p, x, e, true)
	expectLevels(p, [2]int{18, 12})
	if s := p.c.Status(); !s.Armed || s.GameWait || s.Holding || s.Connections != 1 {
		t.Fatal("fresh play did not start the original session")
	}
}

func TestStopWhileWaitingForFirstGame(t *testing.T) {
	for _, event := range []string{"F8", "Bluetooth"} {
		t.Run(event, func(t *testing.T) {
			p, marker := startWithoutGame(t)
			e := p.c.Status().Epoch
			if event == "F8" {
				p.c.StopBecause("lua-stop")
				p.prove(stereoSlot)
				awaitPong(p, nil)
			} else {
				p.event(disconnect)
				awaitPong(p, func(f wireFrame) {
					if isStreamFrame(f) {
						t.Fatal("stream after device loss")
					}
				})
			}
			applyGameFrame(p, marker, p.c.Status().Epoch, true)
			if s := p.c.Status(); s.Armed || s.GameWait || s.StopReason == "" || s.Epoch == e || p.c.StartAt(e) == nil ||
				event == "F8" && (s.StopReason != "lua-stop" || !s.Ready) || event == "Bluetooth" && (s.Ready || s.Connected) {
				t.Fatal("stale permission after stop", s.StopReason)
			}
			applyGameFrame(p, sample(), p.c.Status().Epoch, true)
			if p.c.Status().Armed {
				t.Fatal("fresh round undid the stop")
			}
		})
	}
}

// No public listener enables custom waves, even with a legacy request.
// Loss intensity still alternates. Observe real writes over multiple beats.
func TestOldWaveSettingCannotSend(t *testing.T) {
	x := sample()
	x.Config.Wave = true
	x.Config.Interval = 200
	t.Run("V3", func(t *testing.T) {
		p := socket(t, 3)
		p.bind()
		p.start(x)
		p.expect("strength-1+2+15")
		p.legacy("strength-15+0+30+0")
		loss := x
		loss.Phase = "loss"
		p.c.Update(loss)
		p.expect("strength-1+2+30") // no clear/pulse in the unchanged low step
	})
	t.Run("V4", func(t *testing.T) {
		p := socket(t, 4)
		p.reply(p.attach(), devices(slot))
		p.prove(slot)
		p.start(x)
		p.prove(slot)
		p.ack(p.strength(45))
		loss := x
		loss.Phase = "loss"
		p.c.Update(loss)
		for {
			f := p.rpc("device.op")
			d := f.Data.Data
			if d.T != 4 || d.C != 0 || !d.Im || d.D != 250 || d.V != float64(45) && d.V != float64(90) {
				t.Fatalf("wave or wrong command during loss: %+v", d)
			}
			if d.V == float64(90) {
				break
			}
		}
	})
}
