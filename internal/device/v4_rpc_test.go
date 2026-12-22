package device

import (
	"strings"
	"testing"
	"time"
)

func readPhoneFrame(p *testPhone) wireFrame {
	p.t.Helper()
	var f wireFrame
	if err := p.ReadJSON(&f); err != nil {
		s := p.c.Status()
		p.t.Fatalf("read phone: %v; armed=%t reason=%q diagnostic=%q", err, s.Armed, s.StopReason, s.Diagnostic)
	}
	return f
}

func isStreamFrame(f wireFrame) bool {
	return f.Type == "message" && f.Data.M == "device.op" && (f.Data.Data.T == 0 || f.Data.Data.T == 4)
}

// Drain already written stream frames until the first clear. From that clear
// onward, neither channel can send anything positive during recovery.
func expectZeroSequence(p *testPhone) wireFrame {
	p.t.Helper()
	p.SetReadDeadline(time.Now().Add(time.Second))
	var a wireFrame
	for {
		a = readPhoneFrame(p)
		if !isStreamFrame(a) {
			break
		}
	}
	if d := a.Data.Data; a.Type != "message" || a.Data.M != "device.op.clear" || d.S != "slot" || d.C != 0 {
		p.t.Fatalf("expected cleanup, got %s %s t%d", a.Type, a.Data.M, d.T)
	}
	b := p.rpc("device.op.clear")
	if d := b.Data.Data; d.S != "slot" || d.C != 1 {
		p.t.Fatal("missing cleanup on channel B")
	}
	p.reply(b, frame{})
	p.reply(a, frame{})
	for i := range 2 {
		z := p.rpc("device.op")
		if d := z.Data.Data; d.S != "slot" || d.C != i || d.T != 7 || d.V != float64(0) {
			p.t.Fatalf("expected t7 zero on channel %d", i)
		}
		p.ack(z)
	}
	get := p.rpc("devices.get")
	p.SetReadDeadline(time.Now().Add(4 * time.Second))
	return get
}

func TestV4StreamWithoutACK(t *testing.T) {
	t.Parallel()
	p, x := startStereo(t, true)
	begin := time.Now()
	x.Current = 5 // ordinary scale 5/17 -> A=3, B=29
	p.c.Update(x)
	want := [2]float64{3, 29}
	var strength, waves [2]int
	seen := make(map[string]bool)
	var lastWave wireFrame
	for n := 0; n < 104 || time.Since(begin) <= 2*time.Second; n++ {
		f := readPhoneFrame(p)
		d := f.Data.Data
		if !isStreamFrame(f) || f.ClientID != p.app || f.Data.T != "req" || f.Data.ReqID == "" ||
			seen[f.Data.ReqID] || d.S != "slot" || d.C < 0 || d.C > 1 || !d.Im {
			s := p.c.Status()
			t.Fatalf("stream without ACK stopped at %d: %s %s t%d armed=%t reason=%q diagnostic=%q",
				n, f.Type, f.Data.M, d.T, s.Armed, s.StopReason, s.Diagnostic)
		}
		seen[f.Data.ReqID] = true
		if d.T == 4 {
			if d.D != 250 || d.V != want[d.C] {
				t.Fatalf("incorrect ordinary output t4: %+v", d)
			}
			strength[d.C]++
		} else {
			wave, ok := d.V.([]any)
			if d.D != 100 || !ok || len(wave) != 1 {
				t.Fatalf("incorrect wave t0: %+v", d)
			}
			waves[d.C]++
			lastWave = f
		}
		p.c.Update(x) // fresh identical game frame, not an ACK
	}
	if s := p.c.Status(); !s.Armed || !s.Connected || s.Connections != 1 || s.StopReason != "" ||
		strength[0] == 0 || strength[1] == 0 || waves[0] == 0 || waves[1] == 0 {
		t.Fatalf("steady stereo stream not live: strengths=%v waves=%v reason=%q diagnostic=%q", strength, waves, s.StopReason, s.Diagnostic)
	}
	// An unrelated cancel can't be addressed to this stream, but the latest
	// current wave cancellation must still be processed despite no ACK queue.
	result := frame{"type": 0, "channel": lastWave.Data.Data.C, "slotId": "slot", "reason": "cancelled"}
	p.write(frame{"type": "message", "data": frame{"t": "resp", "reqId": "not-issued", "result": result}})
	awaitPong(p, func(f wireFrame) {
		if !isStreamFrame(f) {
			t.Fatal("foreign request ID stopped the stream")
		}
	})
	p.reply(lastWave, result)
	p.reply(expectZeroSequence(p), devices(stereoSlot))
	awaitPong(p, nil)
	if s := p.c.Status(); s.Armed || !s.Connected || s.Connections != 1 || s.StopReason == "" {
		t.Fatalf("addressed t0 cancellation was lost: armed=%t reason=%q diagnostic=%q", s.Armed, s.StopReason, s.Diagnostic)
	}
}

func TestV4AddressedTaskError(t *testing.T) {
	t.Parallel()
	p, x := startStereo(t, false)
	x.Current = 5
	p.c.Update(x)
	q := expectLevels(p, [2]int{3, 29})
	p.write(frame{"type": "message", "clientId": p.app, "data": frame{"t": "resp", "reqId": q[0].Data.ReqID, "error": "test-error"}})
	var cleared, zeroed [2]bool
	awaitPong(p, func(f wireFrame) {
		d := f.Data.Data
		if d.S != "slot" || d.C < 0 || d.C > 1 {
			t.Fatal("task error sent output to the wrong slot or channel")
		}
		if f.Data.M == "device.op.clear" {
			cleared[d.C] = true
		} else if f.Data.M == "device.op" && d.T == 7 && d.V == float64(0) && cleared[d.C] {
			zeroed[d.C] = true
		} else if cleared[0] || cleared[1] || !isStreamFrame(f) {
			t.Fatalf("task error produced %s t%d instead of cleanup", f.Data.M, d.T)
		}
	})
	if s := p.c.Status(); s.Armed || !s.Connected && !s.Waiting || s.Connections != 1 ||
		s.StopReason == "" || !cleared[0] || !cleared[1] || !zeroed[0] || !zeroed[1] {
		t.Fatalf("addressed t4 error was lost: armed=%t reason=%q diagnostic=%q", s.Armed, s.StopReason, s.Diagnostic)
	}
}

func TestV4ControlReplyOutcomes(t *testing.T) {
	for _, name := range []string{"addressed-bad-reply", "missing-reply"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := socket(t, 4)
			p.reply(p.attach(), devices(stereoSlot))
			p.prove(stereoSlot)
			x := sample()
			p.start(x)
			q := p.zerosAfterClear()
			p.ack(q[1])
			if name == "addressed-bad-reply" {
				p.reply(q[0], frame{"type": 7, "reason": "completed"}) // missing identity fields
				p.ack(q[0])                                            // success for a terminal ID must be ignored
			}
			p.SetReadDeadline(time.Now().Add(4 * time.Second))
			until := time.Now().Add(2200 * time.Millisecond)
			for time.Now().Before(until) {
				// No game watchdog can mask a stuck RPC. A known-invalid response
				// cannot unlock from zero or create a later timeout of its own.
				p.c.Update(x)
				awaitPong(p, func(f wireFrame) {
					if f.Data.M != "devices.get" || p.c.Status().Armed {
						t.Fatalf("failed t7 proceeded to %s t%d", f.Data.M, f.Data.Data.T)
					}
					// Leave a later passive rediscovery probe unanswered; it is
					// distinct from the original t7 in both ID and deadline.
				})
				time.Sleep(90 * time.Millisecond)
			}
			s := p.c.Status()
			if s.Armed || s.Ready || s.ZeroConfirmed || s.Connections != 1 || s.SentA != 0 || s.SentB != 0 {
				t.Fatalf("failed control RPC did not stay blocked: armed=%t ready=%t zero=%t reason=%q diagnostic=%q",
					s.Armed, s.Ready, s.ZeroConfirmed, s.StopReason, s.Diagnostic)
			}
			timedOut := s.StopReason == "phone-timeout" || strings.Contains(s.Diagnostic, "rpc-timeout")
			if timedOut != (name == "missing-reply") {
				t.Fatalf("wrong outcome past original deadline: reason=%q diagnostic=%q", s.StopReason, s.Diagnostic)
			}
			awaitPong(p, nil)
		})
	}
}

func TestV4ForeignReplyCannotProveZero(t *testing.T) {
	t.Parallel()
	p := socket(t, 4)
	p.reply(p.attach(), devices(stereoSlot))
	p.zero(true)
	get := p.rpc("devices.get")
	p.c.Update(sample())
	p.write(frame{"type": "message", "clientId": "different-client",
		"data": frame{"t": "resp", "reqId": get.Data.ReqID, "result": devices(stereoSlot)}})
	awaitPong(p, nil)
	if s := p.c.Status(); s.Ready || s.ZeroConfirmed || s.Connections != 1 {
		t.Fatal("foreign reply proved zero")
	}
	p.reply(get, devices(stereoSlot))
	awaitPong(p, nil)
	if s := p.c.Status(); !s.Ready || !s.ZeroConfirmed || s.Connections != 1 {
		t.Fatalf("foreign reply consumed a valid GET: reason=%q diagnostic=%q", s.StopReason, s.Diagnostic)
	}
}
