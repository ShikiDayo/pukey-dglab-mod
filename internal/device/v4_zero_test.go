package device

import (
	"strings"
	"testing"
	"time"
)

func patchSlot(p *testPhone, props string) {
	p.t.Helper()
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{` + props + `}}]`)
}

// An application pong follows all earlier frames sent by this peer. Failing on
// unexpected frames before it checks the actual wire, not just SentA/SentB.
func awaitPong(p *testPhone, onMessage func(wireFrame)) {
	p.t.Helper()
	p.write(frame{"type": "ping"})
	for {
		var f wireFrame
		if err := p.ReadJSON(&f); err != nil {
			p.t.Fatal(err)
		}
		if f.Type == "pong" {
			return
		}
		if f.Type == "message" && onMessage != nil {
			onMessage(f)
			continue
		}
		s := p.c.Status()
		p.t.Fatalf("unexpected frame before pong: %s %s t%d, reason=%q diagnostic=%q",
			f.Type, f.Data.M, f.Data.Data.T, s.StopReason, s.Diagnostic)
	}
}

func startStereo(t *testing.T, wave bool) (*testPhone, Sample) {
	t.Helper()
	p := socket(t, 4)
	if wave {
		p.enableWaves()
	}
	p.reply(p.attach(), devices(stereoSlot))
	p.prove(stereoSlot)
	x := Sample{
		Session: "stereo-test", Round: 2, Phase: "playing", Max: 17,
		Config: Config{LimitA: 10, LimitB: 100, ScaleMax: 17, Wave: wave,
			Loss: "each", Duration: 20, Interval: 400, Low: 80, High: 100},
	}
	p.start(x)
	p.prove(stereoSlot)
	awaitPong(p, nil)
	applyGameFrame(p, x, p.c.Status().Epoch, true)
	p.SetReadDeadline(time.Now().Add(8 * time.Second))
	return p, x
}

func applyGameFrame(p *testPhone, x Sample, epoch uint64, foreground bool) {
	p.t.Helper()
	fresh, started := p.c.ApplyBefore(x, time.Now().Add(time.Second), epoch, false, foreground)
	if !fresh || started {
		p.t.Fatal("synthetic game frame did not reach controller")
	}
}

func expectLevels(p *testPhone, want [2]int) [2]wireFrame {
	p.t.Helper()
	var q [2]wireFrame
	for i := range q {
		q[i] = p.rpc("device.op")
		d := q[i].Data.Data
		if d.S != "slot" || d.C != i || d.T != 4 || !d.Im || d.D != 250 || d.V != float64(want[i]) {
			p.t.Fatalf("wrong positive intensity, channel=%d t%d value=%v, want channel=%d t4 value=%d",
				d.C, d.T, d.V, i, want[i])
		}
	}
	return q
}

func TestV4ZeroAfterLoss(t *testing.T) {
	for _, tc := range []struct {
		name, zeros string
	}{
		{"fresh-playing", `"intensityA":0`},
		{"F8-before-GET", `"intensityA":0,"intensityB":0`},
		{"exhausted", `"intensityB":0`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p, loss := startStereo(t, false)
			loss.Phase, loss.Current = "loss", 26
			p.c.Update(loss)
			stream := expectLevels(p, [2]int{8, 80})
			p.ack(stream[0])
			patchSlot(p, tc.zeros)
			p.reply(p.rpc("devices.get"), devices(stereoSlot)) // confirm the interruption before cleanup
			p.zero(true)                                       // one clear per channel, then two t7 acknowledgements
			get := p.rpc("devices.get")
			if s := p.c.Status(); !s.Armed || !s.Connected || s.ZeroConfirmed || s.Ready || s.Seconds != 0 || s.StopReason != "" {
				t.Fatalf("unexpected zero did not pause both channels with permission held: armed=%t zero=%t remaining=%.2f reason=%q diagnostic=%q",
					s.Armed, s.ZeroConfirmed, s.Seconds, s.StopReason, s.Diagnostic)
			}
			p.ack(stream[1]) // a late stream ACK cannot prove the zero
			awaitPong(p, nil)

			// These late nonzero reports cannot prove the new base. Repeat the
			// zero only after the nonzero GETs, so this is not a return to a
			// positive level on a channel already confirmed zero during cleanup.
			nonzero := strings.Replace(stereoSlot, `"intensityA":0,"intensityB":0`, `"intensityA":8,"intensityB":80`, 1)
			ids := map[string]bool{get.Data.ReqID: true}
			first := get
			for range 2 {
				p.c.Update(loss)
				p.reply(get, devices(nonzero))
				get = p.rpc("devices.get")
				if ids[get.Data.ReqID] {
					t.Fatal("reused a GET request ID")
				}
				ids[get.Data.ReqID] = true
			}
			p.c.Update(loss)
			beforeZero := p.c.Status().Epoch
			p.reply(first, devices(stereoSlot)) // even a zero duplicate is not proof
			awaitPong(p, nil)
			if p.c.Status().ZeroConfirmed {
				t.Fatal("duplicate GET completed current proof")
			}
			playing := loss
			playing.Round, playing.Phase, playing.Current = loss.Round+1, "playing", 7
			if tc.name == "exhausted" {
				p.reply(get, devices(nonzero))
				s := p.wait(func(s Status) bool { return !s.Armed })
				if s.Ready || s.ZeroConfirmed || !s.Waiting && !s.Connected || s.Connections != 1 || s.StopReason == "sample-timeout" {
					t.Fatalf("GET exhaustion did not block: armed=%t ready=%t zero=%t reason=%q diagnostic=%q",
						s.Armed, s.Ready, s.ZeroConfirmed, s.StopReason, s.Diagnostic)
				}
				applyGameFrame(p, playing, s.Epoch, true)
				time.Sleep(320 * time.Millisecond) // passes the normal retry interval, not later device rediscovery
				awaitPong(p, nil)
				return
			}
			if tc.name == "F8-before-GET" {
				p.c.Stop()
			}
			p.reply(get, devices(stereoSlot))
			for range 3 {
				patchSlot(p, `"intensityA":0,"intensityB":0`)
			}
			awaitPong(p, nil)
			s := p.c.Status()
			if tc.name == "F8-before-GET" {
				applyGameFrame(p, playing, s.Epoch, true)
				time.Sleep(125 * time.Millisecond)
				awaitPong(p, nil)
				if s = p.c.Status(); s.Armed || !s.Connected || s.Connections != 1 || s.StopReason != "stop" {
					t.Fatalf("late zero/playing defeated F8: armed=%t reason=%q diagnostic=%q", s.Armed, s.StopReason, s.Diagnostic)
				}
				return
			}
			if !s.Armed || !s.ZeroConfirmed || s.Ready || s.Epoch == beforeZero || s.Seconds != 0 {
				t.Fatalf("fresh zero did not move to awaiting a new game frame: armed=%t zero=%t reason=%q diagnostic=%q",
					s.Armed, s.ZeroConfirmed, s.StopReason, s.Diagnostic)
			}
			// No queued goal can leak on an ACK, tick or repeated loss. A
			// new round with a stale challenge or background frame can't resume either.
			applyGameFrame(p, loss, s.Epoch, true)
			time.Sleep(125 * time.Millisecond)
			awaitPong(p, nil)
			applyGameFrame(p, playing, beforeZero, true)
			applyGameFrame(p, playing, p.c.Status().Epoch, false)
			p.c.Update(playing)
			time.Sleep(125 * time.Millisecond)
			awaitPong(p, nil)
			applyGameFrame(p, playing, p.c.Status().Epoch, true)
			expectLevels(p, [2]int{4, 41})
			if s := p.c.Status(); !s.Armed || s.Connections != 1 || s.StopReason != "" || s.Seconds != 0 {
				t.Fatalf("fresh playing failed to continue on the same socket: armed=%t reason=%q diagnostic=%q",
					s.Armed, s.StopReason, s.Diagnostic)
			}
		})
	}
}
