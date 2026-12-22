package device

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

var stereoSlot = strings.Replace(slot, `"isMuted":true,"intensityMax":32`, `"isMuted":false,"intensityMax":100`, 1)

// Real loopback frames with a manually stepped writer. No race against the
// 100 ms ticker when injecting a reply just before/after a particular write.
type streamPeer struct {
	*testPhone
	writer *phoneSession
}

// Let a test stall the return of a real, successful loopback write.
type streamListener struct{ net.Listener }

func (l streamListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &streamConn{Conn: c}, nil
}

type streamConn struct {
	net.Conn
	afterWrite func()
}

func (c *streamConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	if err == nil && c.afterWrite != nil {
		c.afterWrite()
	}
	return n, err
}

func newStreamPeer(t *testing.T, limits pair, wave bool) (*streamPeer, Sample) {
	t.Helper()
	accepted := make(chan *websocket.Conn, 1)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var up websocket.Upgrader
		ws, _ := up.Upgrade(w, r, nil)
		accepted <- ws
	}))
	srv.Listener = streamListener{srv.Listener}
	srv.Start()
	t.Cleanup(srv.Close)
	x := sample()
	x.Max = 19
	x.Config.LimitA, x.Config.LimitB, x.Config.Wave = limits[0], limits[1], wave
	c := New()
	c.s = armed(t, time.Now(), x)
	c.s.v4 = true
	c.s.PhoneA, c.s.PhoneB = 90, 100
	p := &testPhone{t: t, c: c, app: "private-client"}
	p.dial("ws" + strings.TrimPrefix(srv.URL, "http"))
	ws := <-accepted
	t.Cleanup(func() { ws.Close() })
	deadline := time.Now().Add(15 * time.Second)
	ws.SetReadDeadline(deadline)
	p.SetReadDeadline(deadline)
	w := &phoneSession{server: &server{c: c, v4: true, customWaves: wave}, app: p.app, ws: ws, pending: make(map[string]request), bound: true, active: true}
	if err := json.Unmarshal([]byte(stereoSlot), &w.device); err != nil {
		t.Fatal(err)
	}
	return &streamPeer{p, w}, x
}

func (p *streamPeer) receiveAt(at wireStamp) bool {
	p.t.Helper()
	_, b, err := p.writer.ws.ReadMessage()
	if err != nil {
		p.t.Fatal(err)
	}
	if at.order == 0 {
		at = p.writer.stamp()
	}
	return p.writer.receiveAt(b, at)
}

func (p *streamPeer) accept() {
	p.t.Helper()
	if !p.receiveAt(wireStamp{}) || p.writer.err != nil {
		p.t.Fatal("unexpected failure", p.writer.problem, p.writer.err)
	}
}

func (p *streamPeer) finish(f wireFrame, reason string) {
	p.t.Helper()
	d := f.Data.Data
	p.reply(f, frame{"type": d.T, "channel": d.C, "slotId": "slot", "reason": reason})
	p.accept()
}

// Advance the stepped writer only for a scheduled GET retry.
func (p *streamPeer) pauseGET() wireFrame {
	p.t.Helper()
	p.writer.pollProof(p.writer.retryZero)
	return p.rpc("devices.get")
}

func (p *streamPeer) batch(x Sample, want pair) []wireFrame {
	p.t.Helper()
	p.c.Update(x)
	// Step both leases to the last renewal window simultaneously. These
	// ordering tests intentionally exercise the coalesced, worst-case batch.
	for i := range p.writer.stream.channels {
		ch := &p.writer.stream.channels[i]
		ch.sent, ch.renew = time.Now().Add(-renewAfter), time.Now()
	}
	p.writer.output(true)
	var q []wireFrame
	for i, v := range want {
		if v == 0 {
			continue
		}
		f := p.rpc("device.op")
		if d := f.Data.Data; d.S != "slot" || d.C != i || d.T != 4 || !d.Im || d.D != 250 || d.V != float64(v) {
			p.t.Fatalf("bad intensity on %c, want %d", 'A'+i, v)
		}
		q = append(q, f)
	}
	for i, v := range want {
		if x.Config.Wave && v > 0 {
			f := p.rpc("device.op")
			if d := f.Data.Data; d.C != i || d.T != 0 || !d.Im || d.D != 100 || fmt.Sprint(d.V) != "["+beatFrame+"]" {
				p.t.Fatal("bad wave")
			}
			q = append(q, f)
		}
	}
	return q
}

func (p *streamPeer) confirmStop(x Sample, old wireFrame) {
	p.t.Helper()
	q := p.clears()
	p.finish(old, "cleared")
	p.reply(q[1], frame{})
	p.accept()
	p.writer.output(true)
	p.reply(q[0], frame{})
	p.accept()
	for i := range q {
		q[i] = p.rpc("device.op")
		if d := q[i].Data.Data; d.C != i || d.T != 7 || d.V != float64(0) {
			p.t.Fatal("missing zero")
		}
	}
	p.finish(q[1], "completed")
	p.writer.output(true)
	p.finish(q[0], "completed")
	p.finish(old, "cleared")
	get := p.rpc("devices.get")
	p.c.Update(x)
	if s := p.c.Status(); s.Armed || s.Ready || s.ZeroConfirmed || s.SentA != 0 || s.SentB != 0 || p.c.Start() == nil {
		p.t.Fatal("unsafe recovery before GET")
	}
	p.writer.output(true)
	p.reply(get, devices(stereoSlot))
	p.accept()
	p.writer.output(true)
	p.write(frame{"type": "ping"})
	p.accept()
	p.read("pong") // no hidden positive writes at any stage
	if s := p.c.Status(); !s.Connected || !s.Ready || s.Armed || !s.ZeroConfirmed {
		p.t.Fatal("expected idle verified socket after cancellation")
	}
}

func TestV4StereoStream(t *testing.T) {
	for _, tc := range []struct {
		name               string
		limits, at19, at16 pair
		wave               bool
	}{
		{"AB", pair{10, 100}, pair{3, 26}, pair{3, 31}, false},
		{"AB-wave", pair{10, 100}, pair{3, 26}, pair{3, 31}, true},
		{"A-only", pair{10, 0}, pair{3, 0}, pair{3, 0}, true},
		{"B-only", pair{0, 100}, pair{0, 26}, pair{0, 31}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, x := newStreamPeer(t, tc.limits, tc.wave)
			var prev, delayed []wireFrame
			for n := 1; n <= 140; n++ {
				want := tc.at19
				if n > 70 {
					x.Max, want = 16, tc.at16
				}
				q := p.batch(x, want)
				if n == 70 || n == 71 {
					p.event(fmt.Sprintf(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityA":%d,"intensityB":%d}}]`, want[0], want[1]))
					p.accept()
				}
				// B before A, skipped replies, later ACK before earlier ACK, duplicates.
				switch n {
				case 5:
					delayed = prev
				case 10: // lose a whole pair
				default:
					for i := len(prev) - 1; i >= 0; i-- {
						p.finish(prev[i], "replaced")
					}
					if n == 6 {
						for _, old := range delayed {
							p.finish(old, "replaced")
							p.finish(old, "replaced")
						}
					}
				}
				prev = q
			}
			if s := p.c.Status(); !s.Armed || s.Diagnostic != "" {
				t.Fatal("normal stream lost permission", s.StopReason)
			}
			// Even the latest t4/t0, including B, can end with replaced.
			for _, f := range prev {
				p.finish(f, "replaced")
			}
			if s := p.c.Status(); !s.Armed || s.Diagnostic != "" || len(p.writer.pending) != 0 {
				t.Fatal("latest replacement revoked Start", s.StopReason)
			}
			last := p.batch(x, tc.at16)[0]
			p.finish(last, "cancelled")
			p.confirmStop(x, last)
			s := p.c.Status()
			want := fmt.Sprintf("V4 %c t4 cancelled proof=false", 'A'+last.Data.Data.C)
			if s.StopReason != want || len(s.Diagnostic) > 640 || strings.Contains(s.Diagnostic, p.app) || strings.Contains(s.Diagnostic, "slot") {
				t.Fatal("wrong cancellation or unsafe diagnostic")
			}
			for _, part := range []string{want, "targetA=", "targetB=", "phase=", "ignored=", "bluetooth=true"} {
				if !strings.Contains(s.Diagnostic, part) {
					t.Error("missing", part, s.Diagnostic)
				}
			}
			if p.c.Start() != nil || p.c.Status().Diagnostic != "" {
				t.Fatal("diagnostic did not reset on Start")
			}
		})
	}
}

func TestV4StreamInvertedOrder(t *testing.T) {
	// B first instead of the usual A first. A foreign completion must
	// not suppress an addressed cancellation of that very first B.
	p, x := newStreamPeer(t, pair{10, 100}, false)
	p.writer.batchDeadline = time.Now().Add(writeTimeout)
	for _, i := range []int{1, 0} {
		p.writer.writeRPC("device.op", frame{"s": "slot", "c": i, "t": 4, "im": true, "v": pair{3, 26}[i], "d": 250}, pair{3, 26})
	}
	b, a := p.rpc("device.op"), p.strength(3)
	foreign := b
	foreign.Data.ReqID = strings.Replace(b.Data.ReqID, p.app, "other-client", 1)
	p.finish(foreign, "completed")
	p.finish(a, "completed")
	p.finish(b, "cancelled")
	p.confirmStop(x, b)
	s := p.c.Status()
	for _, part := range []string{"V4 B t4 cancelled", "ignored=1", "source=rpc"} {
		if !strings.Contains(s.Diagnostic, part) {
			t.Error("missing", part, s.Diagnostic)
		}
	}
}

func TestV4StreamStopOrder(t *testing.T) {
	for _, tc := range []struct{ reason, first string }{
		{"cancelled", "stop"}, {"cleared", "ipc-expired"}, {"cancelled", ""}, {"cleared", ""}, {"replaced", ""},
	} {
		t.Run(tc.reason+"-"+tc.first, func(t *testing.T) {
			p, x := newStreamPeer(t, pair{10, 100}, false)
			old := p.batch(x, pair{3, 26})[1]
			at := p.writer.stamp()
			current := p.batch(x, pair{3, 26})[1]
			if tc.first != "" {
				p.c.StopBecause(tc.first)
			}
			if tc.reason == "replaced" {
				// No dependency on select order or the time of a successor.
				p.reply(old, frame{"type": 4, "reason": tc.reason})
				at.Time = p.writer.stream.channels[1].sent // same clock tick
				if !p.receiveAt(at) || !p.c.Status().Armed {
					t.Fatal("queued replacement revoked permission")
				}
				return
			} else {
				// A later ACK covers a lost reply, not an actual cancellation.
				p.finish(current, "completed")
				p.finish(old, tc.reason)
			}
			p.c.Stop()
			p.confirmStop(x, current)
			s := p.c.Status()
			code := fmt.Sprintf("V4 B t4 %s proof=false", tc.reason)
			want := tc.first
			if want == "" {
				want = code
			}
			if s.StopReason != want || !strings.Contains(s.Diagnostic, code) || !strings.Contains(s.Diagnostic, "targetB=26") {
				t.Fatal("wrong primary or secondary reason", s.StopReason, s.Diagnostic)
			}
		})
	}
}

func TestV4StreamSameTick(t *testing.T) {
	// An equal timestamp must not invalidate a response that was actually
	// read after its request, replacement or clear.
	p, x := newStreamPeer(t, pair{10, 100}, false)
	w := p.writer
	first := p.batch(x, pair{3, 26})
	acceptAfter := func(sent time.Time) {
		t.Helper()
		at := w.stamp()
		at.Time = sent
		if !p.receiveAt(at) || !p.c.Status().Armed {
			t.Fatal("same-tick response lost permission", p.c.Status().Diagnostic)
		}
	}
	p.reply(first[0], frame{"type": 4, "reason": "completed"})
	acceptAfter(w.stream.channels[0].sent)
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityB":26}}]`)
	acceptAfter(w.stream.channels[1].sent)
	if p.c.Status().SentB != 26 || len(w.pending) != 0 {
		t.Fatal("same-tick level changed the stream")
	}
	second := p.batch(x, pair{3, 26})
	p.reply(first[1], frame{"type": 4, "reason": "replaced"})
	acceptAfter(w.stream.channels[1].sent)
	x.Phase, x.Current, x.Max = "paused", 0, 0
	p.c.Update(x)
	w.output(false)
	p.reply(second[1], frame{"type": 4, "reason": "cleared"})
	acceptAfter(w.cleared[1].Time)
}

func TestV4StreamCancellationAtPause(t *testing.T) {
	for _, reason := range []string{"cancelled", "replaced", "cleared", "own-clear", "late-cancelled", "late-replaced"} {
		t.Run(reason, func(t *testing.T) {
			p, x := newStreamPeer(t, pair{10, 100}, false)
			b := p.batch(x, pair{3, 26})[1]
			at := p.writer.stamp()
			x.Phase, x.Current, x.Max = "paused", 0, 0
			p.c.Update(x)
			p.writer.output(false)
			if strings.HasPrefix(reason, "late-") {
				reason = strings.TrimPrefix(reason, "late-")
				at = p.writer.stamp()
			}
			at.Time = p.writer.cleared[1].Time
			if reason == "own-clear" {
				p.finish(b, "cleared")
				if !p.c.Status().Armed {
					t.Fatal("our own clear revoked permission")
				}
				return
			}
			p.reply(b, frame{"type": 4, "reason": reason})
			if reason == "replaced" {
				if !p.receiveAt(at) || !p.c.Status().Armed || !p.writer.proving {
					t.Fatal("stream replacement disrupted zero proof")
				}
				return
			}
			if !p.receiveAt(at) || p.c.Status().Armed || !strings.Contains(p.c.Status().StopReason, reason) {
				t.Fatal("pre-clear response lost at pause", p.c.Status().StopReason)
			}
			x.Phase, x.Current, x.Max = "playing", 5, 19
			p.confirmStop(x, b)
		})
	}
}

func TestV4RetiredStreamAfterProof(t *testing.T) {
	p, x := newStreamPeer(t, pair{10, 100}, false)
	first := p.batch(x, pair{3, 26})
	last := p.batch(x, pair{3, 26})
	x.Phase, x.Current, x.Max = "paused", 0, 0
	p.c.Update(x)
	p.writer.output(false)
	for _, q := range p.clears() {
		p.reply(q, frame{})
		p.accept()
	}
	for range 2 {
		p.finish(p.rpc("device.op"), "completed")
	}
	p.reply(p.pauseGET(), devices(stereoSlot))
	p.accept()
	x.Phase, x.Current, x.Max = "playing", 5, 19
	current := p.batch(x, pair{3, 26})
	p.finish(first[0], "replaced")
	p.finish(last[0], "cleared")
	if !p.c.Status().Armed || len(p.writer.pending) != 0 || p.c.Status().SentA != 3 {
		t.Fatal("late success affected new stream")
	}
	p.finish(last[1], "cancelled")
	p.confirmStop(x, current[1])
}

func TestV4StreamMissingB(t *testing.T) {
	p, x := newStreamPeer(t, pair{10, 100}, true)
	p.batch(x, pair{3, 26})
	second := p.batch(x, pair{3, 26})
	// Only B/t4 has no replies.
	for i, f := range second {
		if i != 1 {
			p.finish(f, "completed")
		}
	}
	if p.writer.timedOut(time.Now().Add(10*time.Second)) || len(p.writer.pending) != 0 {
		t.Fatal("a missing B/t4 became a timeout")
	}
}

func TestV4StreamDelayedApplication(t *testing.T) {
	// Constant A=1 B=6. Model a slow B renewal at the other end, not just
	// reordered replies. A 100 ms sender would let the next fast B overtake
	// it; then the older task starts 40 ms into the newer one's lifetime.
	p, x := newStreamPeer(t, pair{4, 23}, false)
	p.writer.output(true)
	a, b := p.strength(1), p.rpc("device.op")
	w := p.writer
	if b.Data.Data.V != float64(6) || b.Data.Data.C != 1 {
		t.Fatal("wrong B")
	}
	first := w.stream.channels
	if first[1].renew.Sub(first[0].renew) < stagger {
		t.Fatal("steady renewals were not staggered")
	}
	w.batchDeadline = time.Now().Add(writeTimeout)
	w.writeStream(first[0].renew, pair{1, 6}, false)
	p.strength(1)
	p.finish(a, "replaced")
	// Writes use the real clock, while this test steps the scheduler by
	// hand. Account for the simulated time of A2 when stepping to B2.
	w.stream.channels[0].renew = first[0].renew.Add(renewAfter)
	w.writeStream(first[1].renew, pair{1, 6}, false)
	b2 := p.rpc("device.op")
	ch := &w.stream.channels[1]
	if b2.Data.Data.C != 1 {
		t.Fatal("unnecessary cross-channel renewal")
	}
	// A deferred reply on B can neither delay a renewal nor block A.
	if !ch.due(ch.sent.Add(100*time.Millisecond)) || ch.due(ch.sent.Add(50*time.Millisecond)) {
		t.Fatal("reply-dependent renewal")
	}
	p.finish(b, "replaced")
	if !ch.due(ch.renew) || !p.c.Status().Armed {
		t.Fatal("stalled or disarmed after delayed B")
	}
	ch.renew = time.Now().Add(time.Hour)
	w.writeStream(w.stream.channels[0].renew, pair{1, 6}, false)
	p.finish(p.strength(1), "completed")
	p.finish(b2, "completed")
	if w.timedOut(time.Now().Add(v4Timeout)) || len(w.pending) != 0 {
		t.Fatal("a lost stream reply was treated as a control timeout")
	}
	// An explicit stop still terminates the stream.
	p.c.Update(x)
	p.c.Stop()
	w.output(false)
	p.confirmStop(x, b2)
}

func TestV4LatestBReplacement(t *testing.T) {
	p, x := newStreamPeer(t, pair{4, 23}, false)
	w := p.writer
	w.seq = 509
	q := p.batch(x, pair{1, 6}) // 510/511
	r := p.batch(x, pair{1, 6}) // 512/513
	p.finish(q[1], "replaced")
	p.finish(q[0], "replaced")
	last := p.batch(x, pair{1, 6}) // 514/515
	p.finish(r[0], "replaced")
	b := last[1]
	p.reply(b, frame{"type": 4, "channel": 1, "reason": "replaced"})
	at := w.stamp()
	at.Time = w.stream.channels[1].sent.Add(40 * time.Millisecond)
	if !p.receiveAt(at) || !p.c.Status().Armed || p.c.Status().Diagnostic != "" {
		t.Fatal("latest B replacement disrupted steady output")
	}
	next := p.batch(x, pair{1, 6})
	p.finish(next[1], "cancelled")
	p.confirmStop(x, next[0])
}

func TestV4DiagnosticBudget(t *testing.T) {
	// link.lua also needs room for the bridge snapshot. Exercise long
	// counters and the token restrictions, not just a typical short run.
	p, _ := newStreamPeer(t, pair{200, 200}, true)
	w := p.writer
	w.ignored = 2147483647
	p.c.s.SentA, p.c.s.SentB = 200, 200
	hex := regexp.MustCompile(`^[0-9a-fA-F]+$`)
	for _, code := range []string{"B t4 cancelled proof=false", "AB-unexpected-zero"} {
		d := w.diagnostic(code, "snapshot", &p.c.s, w.device)
		if len(d) > 640 || regexp.MustCompile(`[^a-zA-Z0-9 =-]`).MatchString(d) || strings.Contains(d, "private") {
			t.Fatal("diagnostic not safe for status", d)
		}
		for _, token := range regexp.MustCompile(`[a-zA-Z0-9]+`).FindAllString(d, -1) {
			if len(token) > 16 || len(token) > 10 && hex.MatchString(token) {
				t.Fatal("Lua will reject token", token)
			}
		}
	}
}

func TestV4PatternEndsDuringWrite(t *testing.T) {
	for i, name := range []string{"A", "B", "first-wave"} {
		t.Run(name, func(t *testing.T) {
			p, x := newStreamPeer(t, pair{10, 100}, true)
			w := p.writer
			x.Phase = "loss"
			p.c.Update(x)
			end := time.Now().Add(50 * time.Millisecond)
			p.c.s.pattern = end.Add(-p.c.s.duration())
			writes := 0
			conn := w.ws.UnderlyingConn().(*streamConn)
			conn.afterWrite = func() {
				writes++
				if w.batchDeadline != end {
					t.Fatal("pattern did not constrain write deadline")
				}
				if writes == i+1 {
					time.Sleep(time.Until(end) + 5*time.Millisecond)
				}
			}
			w.output(true)
			conn.afterWrite = nil
			if w.err != nil || writes != i+1 {
				t.Fatal("writer attempted a stale frame", writes, w.err)
			}
			for k := range writes {
				d := p.rpc("device.op").Data.Data
				if d.C != k%2 || d.T != []int{4, 4, 0}[k] {
					t.Fatal("wrong frame order")
				}
			}
			if s := p.c.Status(); s.SentA != 10 || s.SentB != []int{0, 100, 100}[i] || s.State != "await-zero" || !s.Armed || !s.Holding {
				t.Fatal("partial batch incorrectly accounted", s)
			}
			w.output(true)
			p.clears() // neither a late B nor an extra wave can precede cleanup
		})
	}
}

func TestV4TargetChangesDuringWrite(t *testing.T) {
	for _, low := range []int{0, 80} {
		for _, pauseAfter := range []int{1, 2, 3, 4} {
			t.Run(fmt.Sprintf("low%d/write%d", low, pauseAfter), func(t *testing.T) {
				p, x := newStreamPeer(t, pair{10, 100}, true)
				w := p.writer
				x.Phase, x.Config.Duration, x.Config.Low = "loss", 2, low
				p.c.s.current.Config = x.Config
				p.c.Update(x)
				<-p.c.wake
				p.c.s.pattern = time.Now().Add(-600 * time.Millisecond)
				w.output(false)
				p.strength(10)
				p.rpc("device.op")
				// Renew both channels just before the High -> Low switch.
				for i := range w.stream.channels {
					w.stream.channels[i].renew = time.Now()
				}
				end := time.Now().Add(50 * time.Millisecond)
				p.c.s.pattern = end.Add(-time.Second)
				conn := w.ws.UnderlyingConn().(*streamConn)
				writes := 0
				conn.afterWrite = func() {
					writes++
					if writes == pauseAfter {
						time.Sleep(time.Until(end) + 5*time.Millisecond)
					}
				}
				w.output(true)
				conn.afterWrite = nil
				if w.err != nil || writes != pauseAfter {
					t.Fatal("stale intensity or wave after step", writes, w.err)
				}
				for range writes {
					p.rpc("device.op")
				}
				select {
				case <-p.c.wake:
					w.output(false)
				default:
					t.Fatal("target change did not wake the writer")
				}
				if low == 0 {
					p.clears()
				} else {
					p.strength(8)
					if d := p.rpc("device.op").Data.Data; d.C != 1 || d.T != 4 || d.V != float64(80) {
						t.Fatal("lost new B target")
					}
				}
				if s := p.c.Status(); !s.Armed || s.StopReason != "" || s.SentA != low/10 || s.SentB != low || w.proving != (low == 0) {
					t.Fatal("incorrect step transition", s)
				}
			})
		}
	}
}

func TestV4LeaseDeadline(t *testing.T) {
	p, x := newStreamPeer(t, pair{10, 100}, true)
	q := p.batch(x, pair{3, 26})
	w := p.writer
	now := time.Now()
	limit := now.Add(writeTimeout)
	if got := w.stream.deadline(limit, now); got != limit {
		t.Fatal("lost normal write bound")
	}
	b := &w.stream.channels[1]
	b.sent = now.Add(30*time.Millisecond - tempDuration)
	if got := w.stream.deadline(limit, now); got != b.sent.Add(tempDuration) {
		t.Fatal("positive batch can outlive B")
	}
	stale := now.Add(10*time.Millisecond - freshness)
	if got := w.stream.deadline(limit, stale); got != stale.Add(freshness) {
		t.Fatal("positive batch can outlive sample")
	}
	b.sent = now.Add(-tempDuration)
	w.output(true)
	if s := p.c.Status(); s.Armed || !strings.Contains(s.Diagnostic, "lease-expired") {
		t.Fatal("restarted after B expired", s.StopReason)
	}
	p.confirmStop(x, q[1])
}

func TestV4LevelAtRead(t *testing.T) {
	for _, kind := range []string{"patch", "snapshot"} {
		for _, tc := range []struct {
			name       string
			before     bool // already streaming at read time
			b, nextMax int
			again      bool
			pause      bool
			reject     bool
		}{
			{name: "first-manual", b: 26, nextMax: 19, reject: true},
			{name: "first-zero", nextMax: 19},
			{name: "renew", before: true, b: 26, nextMax: 19},
			{name: "old-echo", before: true, b: 26, nextMax: 16},
			{name: "future-echo", before: true, b: 31, nextMax: 16},
			{name: "two-changes", before: true, b: 26, nextMax: 16, again: true},
			{name: "two-changes-manual", before: true, b: 25, nextMax: 16, again: true},
			{name: "pause-old-echo", before: true, b: 26, nextMax: 16, pause: true},
			{name: "pause-manual", before: true, b: 31, nextMax: 16, pause: true},
		} {
			t.Run(kind+"/"+tc.name, func(t *testing.T) {
				p, x := newStreamPeer(t, pair{10, 100}, false)
				w := p.writer
				a := 0
				if tc.before {
					for _, q := range p.batch(x, pair{3, 26}) {
						p.finish(q, "completed") // even with no previous task left in the RPC map
					}
					a = 3
				}
				if kind == "patch" {
					p.event(fmt.Sprintf(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityB":%d}}]`, tc.b))
				} else {
					raw := strings.Replace(stereoSlot, `"intensityA":0,"intensityB":0`, fmt.Sprintf(`"intensityA":%d,"intensityB":%d`, a, tc.b), 1)
					p.event(`"ev":"devices.snapshot","devices":[` + raw + `]`)
				}
				_, msg, err := w.ws.ReadMessage()
				if err != nil {
					t.Fatal(err)
				}
				at := w.stamp()
				x.Max = tc.nextMax
				p.c.Update(x)
				for i := range w.stream.channels {
					w.stream.channels[i].renew = at.Time
				}
				w.output(true)
				if tc.again {
					x.Max = 20
					p.c.Update(x)
					w.output(true)
				}
				at.Time = w.stream.channels[1].sent // force a tie even on high-resolution clocks
				if tc.pause {
					x.Phase, x.Current, x.Max = "paused", 0, 0
					p.c.Update(x)
					w.output(false)
				}
				ok := w.receiveAt(msg, at)
				s := p.c.Status()
				if !ok || s.Armed == tc.reject {
					t.Fatal("future write affected earlier observation", ok, s.Armed, s.Diagnostic)
				}
				if tc.reject && (!w.proving || !strings.Contains(s.Diagnostic, "nonzero-base")) {
					t.Fatal("missing mismatch", s.Diagnostic)
				}
			})
		}
	}
}

func TestV4LevelAtReadBetweenWrites(t *testing.T) {
	p, x := newStreamPeer(t, pair{10, 100}, false)
	w := p.writer
	p.c.Update(x)
	w.output(true)
	ch := &w.stream.channels[0]
	// B was read during batch #1; only A renewed in batch #2.
	at := w.stamp()
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityA":3,"intensityB":26}}]`)
	ch.renew = at.Time
	w.output(true)
	at.Time = ch.sent
	if !p.receiveAt(at) || !p.c.Status().Armed || p.c.Status().SentB != 26 || len(w.pending) != 0 {
		t.Fatal("unrelated write or telemetry changed stream")
	}
}

func TestV4ReplyBeforeRPC(t *testing.T) {
	for _, op := range []string{"t4", "t0", "clear", "t7", "get"} {
		t.Run(op, func(t *testing.T) {
			p, x := newStreamPeer(t, pair{10, 100}, true)
			at := p.writer.stamp()
			q := p.batch(x, pair{3, 26})
			switch op {
			case "t4", "t0":
				f := q[1]
				if op == "t0" {
					f = q[3]
				}
				at.Time = p.writer.stream.channels[1].sent
				p.reply(f, frame{"type": f.Data.Data.T, "reason": "completed"})
			default:
				x.Phase, x.Current, x.Max = "paused", 0, 0
				p.c.Update(x)
				at = p.writer.stamp()
				p.writer.output(false)
				clear := p.clears()
				if op == "clear" {
					at.Time = p.writer.cleared[1].Time
					p.reply(clear[1], frame{})
					break
				}
				for _, f := range clear {
					at = p.writer.stamp()
					p.reply(f, frame{})
					p.accept()
				}
				if op == "t7" {
					f := p.rpc("device.op")
					at.Time = p.writer.pending[f.Data.ReqID].deadline.Add(-v4Timeout)
					p.reply(f, frame{"type": 7, "reason": "completed"})
					break
				}
				for range 2 {
					at = p.writer.stamp()
					p.finish(p.rpc("device.op"), "completed")
				}
				get := p.pauseGET()
				at.Time = p.writer.pending[get.Data.ReqID].deadline.Add(-v4Timeout)
				p.reply(get, devices(stereoSlot))
			}
			if !p.receiveAt(at) || p.c.Status().Armed || p.c.Status().State != "blocked" || len(p.writer.pending) != 0 || p.writer.timedOut(time.Now().Add(3*time.Second)) || !strings.Contains(p.c.Status().Diagnostic, "early-reply") {
				t.Fatal("reply read before its request was credited", p.c.Status().Diagnostic)
			}
		})
	}
}

func TestV4ReductionAndZeroCrossing(t *testing.T) {
	p, x := newStreamPeer(t, pair{10, 100}, false)
	w := p.writer
	w.output(false)
	p.strength(3)
	p.rpc("device.op")
	x.Current--
	p.c.Update(x)
	select {
	case <-p.c.wake:
	default:
		t.Fatal("reduction did not wake the writer")
	}
	w.output(false)
	p.strength(2)
	if b := p.rpc("device.op"); b.Data.Data.V != float64(21) || b.Data.Data.C != 1 {
		t.Fatal("did not reduce B immediately")
	}
	x.Current = 0
	p.c.Update(x)
	x.Current = 5
	p.c.Update(x)
	w.output(false)
	p.clears() // a coalesced reversal cannot skip the proof
	if !w.proving || !p.c.Status().Armed {
		t.Fatal("normal game zero must retain only permission")
	}
}

// All early zeros keep at most a click. Finish the current proof and
// isolate the effect of IPC generation and foreground on re-entry.
func (p *streamPeer) confirmVerify(x Sample) {
	p.t.Helper()
	for _, q := range p.clears() {
		p.reply(q, frame{})
		p.accept()
	}
	for range 2 {
		p.finish(p.rpc("device.op"), "completed")
	}
	old := p.c.Status().Epoch
	p.reply(p.rpc("devices.get"), devices(stereoSlot))
	p.accept()
	s := p.c.Status()
	if !s.Armed || !s.ZeroConfirmed || s.State != "await-game" || old == s.Epoch {
		p.t.Fatal("missing new challenge boundary", s.Diagnostic)
	}
	p.c.Update(x)
	p.c.ApplyBefore(x, time.Now().Add(time.Second), old, false, true)
	p.c.ApplyBefore(x, time.Now().Add(time.Second), p.c.Status().Epoch, false, false)
	p.writer.output(true)
	p.write(frame{"type": "ping"})
	p.accept()
	p.read("pong")
	p.c.ApplyBefore(x, time.Now().Add(time.Second), p.c.Status().Epoch, false, true)
	p.batch(x, pair{3, 26})
}

func TestV4ZeroRacingPause(t *testing.T) {
	p, x := newStreamPeer(t, pair{10, 100}, false)
	p.batch(x, pair{3, 26})
	paused := x
	paused.Phase, paused.Current, paused.Max = "paused", 0, 0
	p.c.Update(paused)
	p.event(pauseB)
	p.accept()
	if s := p.c.Status(); !s.Armed || !p.writer.proving || !strings.Contains(s.Diagnostic, "B-unexpected-zero") {
		t.Fatal("queued zero lost before clear", s.Diagnostic)
	}
	p.confirmVerify(x)
}

func TestV4PauseQueuedObservation(t *testing.T) {
	for name, ev := range map[string]string{
		"zero":           pauseB,
		"zero-snapshot":  `"ev":"devices.snapshot","devices":[` + stereoSlot + `]`,
		"positive":       `"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityB":27}}]`,
		"mixed":          `"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityA":0,"intensityB":27}}]`,
		"mixed-snapshot": `"ev":"devices.snapshot","devices":[` + strings.Replace(stereoSlot, `"intensityB":0`, `"intensityB":27`, 1) + `]`,
	} {
		t.Run(name, func(t *testing.T) {
			p, x := newStreamPeer(t, pair{10, 100}, false)
			p.batch(x, pair{3, 26})
			at := p.writer.stamp()
			p.event(ev)
			paused := x
			paused.Phase, paused.Current, paused.Max = "paused", 0, 0
			p.c.Update(paused)
			p.writer.output(false)
			at.Time = p.writer.cleared[1].Time
			if !p.receiveAt(at) || !p.c.Status().Armed || p.c.s.verifyPlay != (name != "positive") {
				t.Fatal("misclassified pre-clear reading", p.c.Status().Diagnostic)
			}
			if name != "positive" {
				p.confirmVerify(x)
			}
		})
	}
}

func TestV4LeaseExpiredBeforePause(t *testing.T) {
	p, x := newStreamPeer(t, pair{10, 100}, false)
	b := p.batch(x, pair{3, 26})[1]
	old := p.c.Status().Epoch
	p.writer.stream.channels[1].sent = time.Now().Add(-tempDuration)
	x.Phase, x.Current, x.Max = "paused", 0, 0
	p.c.Update(x)
	p.writer.output(false)
	if s := p.c.Status(); s.Armed || s.StopReason != "phone-timeout" || !strings.Contains(s.Diagnostic, "lease-expired") {
		t.Fatal("pause revived expired B", s.Armed, s.StopReason)
	}
	x.Phase, x.Current, x.Max = "playing", 5, 19
	p.confirmStop(x, b)
	if p.c.StartAt(old) == nil {
		t.Fatal("old click revived after expired B")
	}
}

func TestV4PauseBetweenClears(t *testing.T) {
	for _, zeroB := range []bool{false, true} {
		t.Run(fmt.Sprintf("zeroB=%t", zeroB), func(t *testing.T) {
			p, x := newStreamPeer(t, pair{10, 100}, false)
			p.batch(x, pair{3, 26})
			x.Phase, x.Current, x.Max = "paused", 0, 0
			p.c.Update(x)
			p.writer.output(false)
			// Simulate a sample read after A's clear but before B's clear.
			// Only A=0 is explained; a matching B=26 is not a new echo.
			at := p.writer.stamp()
			at.Time = p.writer.cleared[0].Time
			p.writer.cleared[1] = p.writer.stamp()
			p.writer.cleared[1].Time = at.Time
			b := 26
			if zeroB {
				b = 0
			}
			p.event(fmt.Sprintf(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityA":0,"intensityB":%d}}]`, b))
			if !p.receiveAt(at) {
				t.Fatal("misclassified observation between clears")
			}
			if zeroB {
				if s := p.c.Status(); !s.Armed || !strings.Contains(s.Diagnostic, "V4 B-unexpected-zero") {
					t.Fatal("B zero could not be explained by clearing A", s.Diagnostic)
				}
				x.Phase, x.Current, x.Max = "playing", 5, 19
				p.confirmVerify(x)
				return
			}
			for _, f := range p.clears() {
				p.reply(f, frame{})
				p.accept()
			}
			for range 2 {
				p.finish(p.rpc("device.op"), "completed")
			}
			p.reply(p.pauseGET(), devices(stereoSlot))
			p.accept()
			if s := p.c.Status(); !s.Armed || !s.Holding {
				t.Fatal("ordinary clearing lost permission", s.Diagnostic)
			}
			x.Phase, x.Current, x.Max = "playing", 5, 19
			p.batch(x, pair{3, 26})
		})
	}
}

func TestV4StereoManualZero(t *testing.T) {
	p, x := newStreamPeer(t, pair{10, 100}, true)
	p.batch(x, pair{3, 26})
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityB":0}}]`)
	p.accept()
	p.reply(p.rpc("devices.get"), devices(stereoSlot))
	p.accept()
	if s := p.c.Status(); !s.Armed || !p.writer.proving || !strings.Contains(s.Diagnostic, "B-unexpected-zero") {
		t.Fatal("unexpected B zero did not gate output", s.StopReason)
	}
	p.confirmVerify(x)
}

func TestV4SnapshotSafety(t *testing.T) {
	for name, raw := range map[string]string{
		"changed ID":    strings.Replace(stereoSlot, `"slotId"`, `"id":99,"slotId"`, 1),
		"lost ID":       stereoSlot,
		"changed slot":  strings.Replace(stereoSlot, `"slot"`, `"private"`, 1),
		"missing level": strings.Replace(stereoSlot, `"intensityB":0`, `"intensityB":null`, 1),
		"blocked":       strings.Replace(stereoSlot, `"channelBStatus":0`, `"channelBStatus":4`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			p, x := newStreamPeer(t, pair{10, 100}, false)
			if strings.Contains(name, "ID") {
				id := 42
				p.writer.device.ID = &id
			}
			p.batch(x, pair{3, 26})
			p.event(`"ev":"devices.snapshot","devices":[` + raw + `]`)
			if !p.receiveAt(wireStamp{}) || p.c.Status().State != "blocked" || p.c.Status().Armed || strings.Contains(p.c.Status().Diagnostic, "private") {
				t.Fatal("invalid snapshot treated as a valid zero")
			}
		})
	}
}

func TestV4RepeatedSnapshotAndPause(t *testing.T) {
	p, x := newStreamPeer(t, pair{10, 100}, true)
	q := p.batch(x, pair{3, 26})
	active := strings.Replace(stereoSlot, `"intensityA":0,"intensityB":0`, `"intensityA":3,"intensityB":26`, 1)
	snapshot := func(slot string) {
		p.event(`"ev":"devices.snapshot","devices":[` + slot + `]`)
		p.accept()
	}
	snapshot(active)
	x.Phase, x.Current, x.Max = "paused", 0, 0
	p.c.Update(x)
	p.writer.output(false)
	clear := p.clears()
	snapshot(active) // late echo while clearing; cannot count as proof
	for i := len(q) - 1; i >= 0; i-- {
		p.finish(q[i], "cleared")
	}
	for _, f := range clear {
		p.reply(f, frame{})
		p.accept()
	}
	for range 2 {
		p.finish(p.rpc("device.op"), "completed")
	}
	get := p.pauseGET()
	for _, ev := range []string{`"ev":"slots.patch","slots":[]`, `"ev":"devices.patch","added":[],"removed":[]`} {
		p.event(ev)
		p.accept()
	}
	p.reply(get, devices(stereoSlot))
	p.accept()
	snapshot(stereoSlot)
	if s := p.c.Status(); !s.Armed || !s.Holding || !s.Connected || !p.c.s.verified {
		t.Fatal("ordinary pause traffic interrupted a verified session", s.StopReason)
	}
	x.Phase, x.Current, x.Max = "playing", 5, 19
	p.batch(x, pair{3, 26})
	p.event(`"ev":"devices.snapshot","devices":[` + stereoSlot + `]`)
	p.accept()
	if !p.c.Status().Armed || !strings.Contains(p.c.Status().Diagnostic, "AB-unexpected-zero") {
		t.Fatal("zero snapshot did not gate output")
	}
	p.reply(p.rpc("devices.get"), devices(stereoSlot))
	p.accept()
	p.confirmVerify(x)
}

func TestV4StreamRejectsErrors(t *testing.T) {
	for name, data := range map[string]frame{
		"wrong channel":  {"result": frame{"type": 4, "channel": 0, "reason": "completed"}},
		"wrong type":     {"result": frame{"type": 0, "reason": "completed"}},
		"wrong slot":     {"result": frame{"type": 4, "slotId": "private-slot", "reason": "completed"}},
		"missing reason": {"result": frame{"type": 4}},
		"unknown reason": {"result": frame{"type": 4, "reason": "private-reason"}},
		"rpc error":      {"error": "private-error"},
	} {
		t.Run(name, func(t *testing.T) {
			p, x := newStreamPeer(t, pair{10, 100}, false)
			b := p.batch(x, pair{3, 26})[1]
			data["t"], data["reqId"] = "resp", b.Data.ReqID
			p.write(frame{"type": "message", "data": data})
			if !p.receiveAt(wireStamp{}) || p.c.Status().State != "blocked" {
				t.Fatal("accepted invalid reply")
			}
			s := p.c.Status()
			if s.Armed || s.Diagnostic == "" || strings.Contains(p.writer.problem+s.StopReason+s.Diagnostic, "private") {
				t.Fatal("missing diagnostic or unsafe phone text")
			}
		})
	}
}

func TestV4StereoSafety(t *testing.T) {
	for name, patch := range map[string]string{
		"zero and fault": `"props":{"intensityB":0,"channelAStatus":3}`,
		"over limit":     `"props":{"intensityB":101}`,
		"fault":          `"props":{"channelBStatus":3}`,
		"blocked":        `"props":{"channelBStatus":4}`,
		"open":           `"props":{"channelBStatus":1}`,
		"overheat":       `"slotState":{"channelB":{"comfortLimit":{"overheat":true}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			p, x := newStreamPeer(t, pair{10, 100}, false)
			p.batch(x, pair{3, 26})
			p.event(`"ev":"slots.patch","slots":[{"slotId":"slot",` + patch + `}]`)
			if !p.receiveAt(wireStamp{}) || p.c.Status().Armed || p.c.Status().Ready {
				t.Fatal("unsafe B patch accepted")
			}
		})
	}
}

func TestV4ProofPatchBudget(t *testing.T) {
	for _, flood := range []bool{false, true} {
		t.Run(fmt.Sprintf("flood=%t", flood), func(t *testing.T) {
			p := socket(t, 4)
			p.reply(p.attach(), devices(stereoSlot))
			p.zero(true)
			get := p.rpc("devices.get")
			if flood {
				// A new critical patch on each GET cannot authorize an old
				// zero or generate an unbounded train of immediate retries.
				for i := 0; i < 3; i++ {
					p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","slotState":{"channelB":{"intensityMax":16}}}]`)
					p.reply(get, devices(stereoSlot))
					if i < 2 {
						get = p.rpc("devices.get")
						if s := p.c.Status(); s.PhoneB != 16 || s.ZeroConfirmed || s.Ready {
							t.Fatal("stale proof accepted")
						}
					}
				}
				p.expectWatch()
				return
			}
			for i := 0; i < 32; i++ {
				p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"power":85},"slotState":{"channelA":{"display":1}}}]`)
			}
			p.reply(get, devices(stereoSlot))
			p.write(frame{"type": "ping"})
			p.read("pong")
			if !p.c.Status().ZeroConfirmed {
				t.Fatal("unrelated patch invalidated proof")
			}
		})
	}
}
