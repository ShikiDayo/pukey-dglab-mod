package device

import (
	"testing"
	"time"
)

// Reproduce a normal loss pattern on a live loopback socket. In particular,
// let the last 10/100 command expire before reporting it during the next 8/80
// step. The lifetime of a t4 command is not a deadline for its telemetry.
func TestV4LossLateTelemetry(t *testing.T) {
	p := socket(t, 4)
	p.reply(p.attach(), devices(stereoSlot))
	p.prove(stereoSlot)
	x := Sample{
		Session: "loss-replay", Round: 2, Phase: "playing", Max: 17,
		Config: Config{LimitA: 10, LimitB: 100, ScaleMax: 17,
			Loss: "each", Duration: 20, Interval: 400, Low: 80, High: 100},
	}
	p.start(x)
	p.prove(stereoSlot)
	p.write(frame{"type": "ping"})
	p.read("pong") // the start proof GET has been processed
	p.c.Update(x)
	p.SetReadDeadline(time.Now().Add(4 * time.Second))
	x.Phase, x.Current = "loss", 26
	p.c.Update(x)

	low, high := [2]int{8, 80}, [2]int{10, 100}
	readLevel := func(f wireFrame) (int, int) {
		t.Helper()
		d := f.Data.Data
		v, ok := d.V.(float64)
		if f.ClientID != p.app || f.Data.M != "device.op" || f.Data.T != "req" ||
			f.Data.ReqID == "" || d.S != "slot" || d.C < 0 || d.C > 1 ||
			d.T != 4 || !d.Im || d.D != 250 || !ok ||
			v != float64(low[d.C]) && v != float64(high[d.C]) {
			s := p.c.Status()
			t.Fatalf("expected continued loss output, got %s t%d A/B=%d/%d armed=%t reason=%q diagnostic=%q",
				f.Data.M, d.T, s.SentA, s.SentB, s.Armed, s.StopReason, s.Diagnostic)
		}
		p.ack(f)
		p.c.Update(x)
		return d.C, int(v)
	}
	awaitStep := func(want [2]int) {
		t.Helper()
		var got [2]bool
		for !got[0] || !got[1] {
			ch, level := readLevel(p.read("message"))
			got[ch] = level == want[ch]
		}
	}
	awaitStep(low)
	awaitStep(high)
	awaitStep(low)
	time.Sleep(270 * time.Millisecond)
	p.c.Update(x)

	// Pong fences the patch on this socket. A premature clear must fail even
	// if the implementation eventually gets back to Ready on the same socket.
	for _, props := range []string{
		`"intensityA":10,"intensityB":100`, // both delayed past d=250
		`"intensityA":8,"intensityB":100`,  // A caught up before B
		`"intensityA":10,"intensityB":80`,  // inversion
		`"intensityB":100`, `"intensityA":8`, `"intensityB":100`, `"intensityA":10`,
	} {
		patchSlot(p, props)
		awaitPong(p, func(f wireFrame) { readLevel(f) })
	}
	awaitStep(high)
	if s := p.c.Status(); !s.Armed || !s.Connected || s.Connections != 1 || s.Seconds <= 0 ||
		s.StopReason != "" || s.CapA != 10 || s.CapB != 100 {
		t.Fatalf("late telemetry interrupted or changed loss: armed=%t connected=%t sessions=%d caps=%d/%d reason=%q diagnostic=%q",
			s.Armed, s.Connected, s.Connections, s.CapA, s.CapB, s.StopReason, s.Diagnostic)
	}
}
