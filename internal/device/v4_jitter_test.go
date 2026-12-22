package device

import (
	"strings"
	"testing"
	"time"
)

func (p *testPhone) expectWatch() {
	p.t.Helper()
	p.write(frame{"type": "ping"})
	p.read("pong") // also checks for unexpected resets and positive output
	p.c.Update(sample())
	if s := p.c.Status(); !s.Waiting || s.Armed || s.Connected || s.Ready || s.ZeroConfirmed ||
		s.SentA != 0 || s.SentB != 0 || s.PhoneA != -1 || s.PhoneB != -1 || p.c.Start() == nil {
		p.t.Fatal("lost observation-only state", s.Message)
	}
}

func TestV4TransportAndAppDeadlines(t *testing.T) {
	t.Parallel()
	p := socket(t, 4)
	p.reply(p.attach(), devices(slot))
	p.prove(slot)
	p.wait(func(s Status) bool { return s.ZeroConfirmed })
	p.SetReadDeadline(time.Now().Add(16 * time.Second))
	p.SetPingHandler(func(string) error { return nil }) // no control pongs
	for range 7 {
		time.Sleep(time.Second)
		p.write(frame{"type": "ping"})
		p.read("pong")
	}
	if s := p.c.Status(); !s.Connected || !s.ZeroConfirmed || s.Connections != 1 {
		t.Fatal("V4 data did not keep transport alive")
	}
	// No new data or pongs: a dead transport must still time out.
	p.zero(false)
	p.read("controller_disconnected")
	if s := p.c.Status(); s.Connected || s.Waiting || !strings.Contains(s.Message, "Тайм-аут WebSocket") {
		t.Fatal("dead transport retained", s.Message)
	}
}

func TestV4MissingHandshakeBounded(t *testing.T) {
	t.Parallel()
	p := socket(t, 4)
	get := p.attach()
	p.SetReadDeadline(time.Now().Add(11 * time.Second))
	// Pongs and successful responses for foreign IDs are not a device list.
	p.write(frame{"type": "message", "clientId": "other", "data": frame{"t": "resp", "reqId": get.Data.ReqID, "result": devices(slot)}})
	for range 5 {
		var f wireFrame
		if err := p.ReadJSON(&f); err != nil {
			t.Fatal(err)
		}
		if f.Type == "controller_disconnected" {
			if s := p.c.Status(); s.Connected || s.Waiting || !strings.Contains(s.Message, "сопряжение") {
				t.Fatal("foreign response completed handshake", s.Message)
			}
			return
		}
		if f.Type != "message" || f.Data.M != "devices.get" || get.Data.ReqID == f.Data.ReqID {
			t.Fatal("unexpected command before handshake")
		}
		get = f
	}
	t.Fatal("unbounded pre-handshake GETs")
}

const (
	disconnect = `"ev":"slots.patch","slots":[{"slotId":"slot","slotState":{"hasDevice":false}}]`
	reconnect  = `"ev":"slots.patch","slots":[{"slotId":"slot","slotState":{"hasDevice":true}}]`
)

func (p *streamPeer) silentWatch() {
	p.t.Helper()
	p.writer.output(true)
	p.write(frame{"type": "ping"})
	p.accept()
	p.read("pong")
	w, s := p.writer, p.c.Status()
	if !s.Waiting || s.Connected || s.Armed || s.ZeroConfirmed || s.Ready || s.SentA != 0 || s.SentB != 0 ||
		w.bound || w.active || w.proving || w.nextProbe.IsZero() && w.probes == 0 || len(w.pending) > 1 || p.c.Start() == nil {
		p.t.Fatal("not a passive app watch", s.Message)
	}
}

func (p *streamPeer) nextProbe() wireFrame {
	p.t.Helper()
	w := p.writer
	deadline := w.nextProbe
	if deadline.IsZero() || w.probes <= 0 {
		p.t.Fatal("expected one scheduled probe")
	}
	w.probeSlot(deadline.Add(-time.Nanosecond))
	p.silentWatch()
	w.probeSlot(deadline)
	w.probeSlot(deadline.Add(2 * v4Timeout)) // no overlapping GETs
	if len(w.pending) != 1 {
		p.t.Fatal("missing or overlapping GET")
	}
	return p.rpc("devices.get")
}

func TestV4RPCTimeoutRevokesClick(t *testing.T) {
	for _, stop := range []bool{false, true} {
		name := "timeout"
		if stop {
			name = "F8"
		}
		t.Run(name, func(t *testing.T) {
			p, x := newStreamPeer(t, pair{10, 100}, true)
			q := p.batch(x, pair{3, 26})
			w := p.writer
			old := p.c.Status().Epoch
			if stop {
				p.c.Stop()
			}
			if !stop {
				x.Phase, x.Current, x.Max = "paused", 0, 0
				p.c.Update(x)
			}
			w.output(false)
			clears := p.clears()
			id := clears[1].Data.ReqID
			r := w.pending[id]
			r.deadline = time.Now()
			w.pending[id] = r
			p.reply(clears[1], frame{})
			p.accept()
			p.zero(false)
			x.Phase, x.Current, x.Max = "playing", 5, 19
			p.silentWatch()
			if s := p.c.Status(); stop && s.StopReason != "stop" || !stop && s.StopReason != "phone-zero-timeout" ||
				!strings.Contains(s.Diagnostic, "rpc-timeout") || s.Epoch == old {
				t.Fatal("lost stop reason/epoch", s.StopReason, s.Diagnostic)
			}
			probe := p.nextProbe()
			p.event(`"ev":"devices.snapshot","devices":[` + stereoSlot + `]`)
			p.accept()
			p.reply(probe, devices(stereoSlot)) // displaced by that snapshot
			p.accept()
			p.silentWatch()
			p.write(frame{"type": "message", "data": frame{"t": "resp", "reqId": id, "error": "late-private"}})
			p.accept()
			p.reply(p.nextProbe(), devices(stereoSlot))
			p.accept()
			p.confirmStop(x, q[0])
			if p.c.StartAt(old) == nil || p.c.Start() != nil {
				t.Fatal("post-timeout Start not gated by fresh epoch")
			}
			w.output(false)
			p.clears() // a real click still requires the Start proof
		})
	}
}

func TestV4BluetoothBoundedWatch(t *testing.T) {
	p, x := newStreamPeer(t, pair{10, 100}, false)
	q := p.batch(x, pair{3, 26})
	w := p.writer
	p.event(disconnect)
	p.accept()
	p.zero(false)
	p.silentWatch()
	if s := p.c.Status(); s.StopReason != "phone-protocol" || !strings.Contains(s.Diagnostic, "bluetooth-down") {
		t.Fatal("missing Bluetooth diagnostic")
	}
	for range 3 {
		probe := p.nextProbe()
		if !w.checkDeadlines(w.pending[probe.Data.ReqID].deadline) {
			t.Fatal("expired observation GET was fatal")
		}
		p.reply(probe, devices(stereoSlot)) // too late, cannot prove anything
		p.accept()
		p.event(disconnect)
		p.accept()
	}
	w.probeSlot(w.nextProbe)
	for range 10 {
		w.probeSlot(time.Now().Add(time.Hour))
		p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"power":85}}]`)
		p.accept()
	}
	p.silentWatch()
	if s := p.c.Status(); s.Message != reconnectMessage {
		t.Fatal("missing manual reconnect hint")
	}
	p.event(reconnect)
	p.accept()
	probe := p.nextProbe()
	p.reply(probe, devices(stereoSlot))
	p.accept()
	p.confirmStop(x, q[1])
	p.c.ApplyBefore(x, time.Now().Add(time.Second), p.c.Status().Epoch, false, true)
	w.output(true)
	p.write(frame{"type": "ping"})
	p.accept()
	p.read("pong")
	if s := p.c.Status(); s.Armed || !s.Ready || !s.ZeroConfirmed {
		t.Fatal("fresh playing revived permission after Bluetooth loss")
	}
	// Even after a successful recovery, repeated flapping before manual
	// Start cannot create another round of clears on this socket.
	for range 5 {
		p.event(disconnect)
		p.accept()
		p.event(reconnect)
		p.accept()
		w.probeSlot(time.Now().Add(time.Hour))
	}
	p.silentWatch()
}

func TestV4BluetoothDuringStop(t *testing.T) {
	t.Parallel()
	p := socket(t, 4)
	p.reply(p.attach(), devices(slot))
	p.prove(slot)
	x := sample()
	p.start(x)
	p.prove(slot)
	p.ack(p.strength(45))
	epoch := p.c.Status().Epoch
	p.c.Stop()
	old := p.clears()
	p.reply(old[0], frame{}) // only B's clear is pending, A still needs t7
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"connectState":"disconnected"}}]`)
	p.zero(false)
	p.reply(old[1], frame{})
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"connectState":"connected"}}]`)
	p.expectWatch()
	p.SetReadDeadline(time.Now().Add(5 * time.Second))
	p.reply(p.rpc("devices.get"), devices(slot))
	p.prove(slot)
	p.c.Update(x)
	s := p.wait(func(s Status) bool { return s.Ready && s.ZeroConfirmed })
	if s.StopReason != "stop" || s.Connections != 1 || s.Armed || p.c.StartAt(epoch) == nil {
		t.Fatal("Bluetooth recovery lost F8 or accepted an old click")
	}
	p.write(frame{"type": "ping"})
	p.read("pong")
}

func TestV4WatchRejectsSlotSwitchOrFault(t *testing.T) {
	for name, raw := range map[string]string{
		"foreign": strings.Replace(stereoSlot, `"slot"`, `"other"`, 1),
		"fault":   strings.Replace(stereoSlot, `"channelBStatus":0`, `"channelBStatus":3`, 1),
		"heat":    strings.Replace(stereoSlot, `"overheat":false`, `"overheat":true`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			p, _ := newStreamPeer(t, pair{10, 100}, false)
			p.event(disconnect)
			p.accept()
			p.silentWatch()
			p.reply(p.nextProbe(), devices(raw))
			if !p.receiveAt(wireStamp{}) || p.c.Status().Armed || p.c.Status().State != "blocked" {
				t.Fatal("accepted unsafe recovery")
			}
		})
	}
}

func TestV4WatchPatchDuringProbe(t *testing.T) {
	for _, patch := range []string{
		`"props":{"intensityA":0}`,
		`"slotState":{"hasDevice":true}`,
		`"slotState":{"channelA":{"isMuted":true}}`,
		`"slotState":{"channelB":{"intensityMax":42}}`,
		`"props":null`,
		`"slotState":null`,
		`"slotState":{"channelB":null}`,
		`"slotState":{"channelA":{"comfortLimit":null}}`,
	} {
		t.Run(patch, func(t *testing.T) {
			p, x := newStreamPeer(t, pair{10, 100}, false)
			q := p.batch(x, pair{3, 26})
			p.event(disconnect)
			p.accept()
			p.zero(false)
			probe := p.nextProbe()
			p.event(`"ev":"slots.patch","slots":[{"slotId":"slot",` + patch + `}]`)
			p.accept()
			p.reply(probe, devices(stereoSlot))
			p.accept()
			p.silentWatch() // stale full state cannot undo a safety patch
			probe = p.nextProbe()
			for range 8 {
				p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"power":85},"slotState":{"channelA":{"display":1}}}]`)
				p.accept()
			}
			p.reply(probe, devices(stereoSlot))
			p.accept()
			p.confirmStop(x, q[0])
		})
	}
}

func TestV4WatchRequiresFreshProof(t *testing.T) {
	p, x := newStreamPeer(t, pair{10, 100}, false)
	p.batch(x, pair{3, 26})
	p.c.Stop()
	w := p.writer
	w.output(false)
	old := p.clears()
	if !w.checkDeadlines(w.pending[old[0].Data.ReqID].deadline) {
		t.Fatal("lost socket on failed clear")
	}
	p.zero(false) // previously positive, so complete the failed cleanup once
	p.silentWatch()
	for _, raw := range []string{
		strings.Replace(stereoSlot, `"isMuted":false`, `"isMuted":null`, 1),
		strings.Replace(stereoSlot, `"intensityB":0`, `"intensityB":25`, 1),
	} {
		p.reply(p.nextProbe(), devices(raw))
		p.accept()
		p.silentWatch()
	}
	p.reply(p.nextProbe(), devices(stereoSlot))
	p.accept()
	p.clears()
	if !w.checkDeadlines(w.proofDeadline) {
		t.Fatal("second failed proof broke socket")
	}
	for range 10 {
		p.event(`"ev":"devices.snapshot","devices":[` + stereoSlot + `]`)
		p.accept()
		w.probeSlot(time.Now().Add(time.Hour))
	}
	p.silentWatch()
}

func TestV4ExtensionsNeverAcknowledge(t *testing.T) {
	p, x := newStreamPeer(t, pair{10, 100}, false)
	q := p.batch(x, pair{3, 26})
	p.finish(q[0], "completed")
	for _, msg := range []frame{
		{"type": "message", "data": frame{"t": "resp", "reqId": q[0].Data.ReqID, "error": "late"}},
		{"type": "message", "clientId": "other", "data": frame{"t": "resp", "reqId": q[1].Data.ReqID, "result": frame{"type": 4, "reason": "completed"}}},
		{"type": "message", "data": frame{"t": "notify", "ev": "ui.layout"}},
		{"type": "message", "data": frame{"t": "ev", "ev": "custom.button"}},
	} {
		p.write(msg)
		p.accept()
	}
	if w := p.writer; len(w.pending) != 0 || w.lookup(q[1].Data.ReqID) == nil || !p.c.Status().Armed {
		t.Fatal("duplicate granted an ACK or revoked Start")
	}
	p.finish(q[1], "completed")
	p.event(`"ev":"slots.unknown"`)
	if !p.receiveAt(wireStamp{}) || p.c.Status().Armed || p.c.Status().State != "blocked" {
		t.Fatal("unknown slot event bypassed safety checks")
	}
}

func TestV4WaitRequiresProofEvenAtZero(t *testing.T) {
	p, _ := newStreamPeer(t, pair{10, 100}, false)
	p.c.ObserveFocus()
	p.writer.output(false)
	if !p.writer.proving || p.c.s.verified || !p.c.Status().FocusWait {
		t.Fatal("an earlier zero proof was reused across a wait")
	}
	p.clears()
}

func TestV4ExplicitCloseWhileWaiting(t *testing.T) {
	for _, kind := range []string{"close", "idle_timeout", "client_disconnected", "controller_disconnected"} {
		t.Run(kind, func(t *testing.T) {
			p := socket(t, 4)
			p.reply(p.attach(), devices(slot))
			p.prove(slot)
			p.wait(func(s Status) bool { return s.ZeroConfirmed })
			p.event(disconnect)
			p.expectWatch()
			p.write(frame{"type": kind})
			p.read("controller_disconnected")
			if s := p.c.Status(); s.Armed || s.Waiting || s.Connected {
				t.Fatal("ignored explicit app close")
			}
		})
	}
}
