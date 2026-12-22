package device

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type testPhone struct {
	*websocket.Conn
	t             *testing.T
	c             *Controller
	addr, app, id string
}

func socket(t *testing.T, protocol int) *testPhone {
	t.Helper()
	c := New()
	if err := c.Open("127.0.0.1", 0, protocol); err != nil {
		t.Fatal(err)
	}
	return phoneFor(t, c, protocol)
}

// Test the dormant waveform protocol on loopback only. Public Open methods
// never enable it. Call before attaching the synthetic client.
func (p *testPhone) enableWaves() {
	p.c.mu.Lock()
	defer p.c.mu.Unlock()
	p.c.server.customWaves = true
}

func phoneFor(t *testing.T, c *Controller, protocol int) *testPhone {
	t.Helper()
	t.Cleanup(c.Close)
	qr := c.Status().QR
	p := &testPhone{t: t, c: c}
	if protocol == 3 {
		if !regexp.MustCompile(`^https://www\.dungeon-lab\.com/app-download\.php#DGLAB-SOCKET#ws://127\.0\.0\.1:\d+/[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$`).MatchString(qr) {
			t.Fatal("bad V3 QR")
		}
		_, p.addr, _ = strings.Cut(qr, "#DGLAB-SOCKET#")
		p.id = p.addr[strings.LastIndex(p.addr, "/")+1:]
	} else {
		u, err := url.Parse(qr)
		if err != nil {
			t.Fatal(err)
		}
		p.addr = u.Query().Get("url")
		if !regexp.MustCompile(`^ws://127\.0\.0\.1:\d+/v4/\?tid=[a-f0-9]{32}$`).MatchString(p.addr) || qr != "https://dungeon-lab.cn/s/?v=1&action=socket&url="+url.QueryEscape(p.addr) {
			t.Fatal("bad V4 QR")
		}
		_, p.id, _ = strings.Cut(p.addr, "tid=")
	}
	return p
}

func (p *testPhone) dial(address string) {
	p.t.Helper()
	ws, _, err := websocket.DefaultDialer.Dial(address, nil)
	if err != nil {
		p.t.Fatal(err)
	}
	p.t.Cleanup(func() { ws.Close() })
	p.Conn = ws
	ws.SetReadDeadline(time.Now().Add(3 * time.Second))
}

func (p *testPhone) reject(address string, h http.Header) {
	p.t.Helper()
	ws, resp, err := websocket.DefaultDialer.Dial(address, h)
	if err == nil {
		ws.Close()
		p.t.Fatal("unauthorized socket accepted")
	}
	if resp == nil || resp.StatusCode < 400 {
		p.t.Fatal(err)
	}
	resp.Body.Close()
}

func (p *testPhone) write(v any) {
	p.t.Helper()
	if err := p.WriteJSON(v); err != nil {
		p.t.Fatal(err)
	}
}

type wireFrame struct {
	Type, ClientID, TargetID, Message string
	Data                              struct {
		M, T, ReqID string
		Data        struct {
			S       string
			C, T, D int
			Im      bool
			V       any
		}
	}
}

func (p *testPhone) read(kind string) wireFrame {
	p.t.Helper()
	var f wireFrame
	if err := p.ReadJSON(&f); err != nil {
		p.t.Fatal(err)
	}
	if f.Type != kind {
		p.t.Fatalf("want %s, got %s", kind, f.Type)
	}
	return f
}

func (p *testPhone) wait(cond func(Status) bool) Status {
	p.t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		s := p.c.Status()
		if cond(s) {
			return s
		}
		if time.Now().After(deadline) {
			s.QR = ""
			p.t.Fatalf("unexpected state: %+v", s)
		}
		time.Sleep(time.Millisecond)
	}
}

func (p *testPhone) start(x Sample) {
	p.t.Helper()
	p.c.Update(x)
	s := p.wait(func(s Status) bool { return s.Ready && !s.Armed })
	if err := p.c.StartAt(s.Epoch); err != nil {
		p.t.Fatal(err)
	}
}

func TestSocketRejectAndReopen(t *testing.T) {
	c := New()
	if c.Open("0.0.0.0", 0, 4) == nil || c.Open("127.0.0.1", 0, 2) == nil {
		c.Close()
		t.Fatal("invalid bind")
	}
	p := socket(t, 4)
	port := p.c.server.listener.Addr().(*net.TCPAddr).Port
	p.reject(p.addr+"bad", nil)
	p.reject(p.addr, http.Header{"Origin": {"https://unrelated.example"}})
	get := p.attach()
	client := p.app
	p.reject(p.addr, nil)
	before := p.c.Status()
	if p.c.Open("127.0.0.1", 0, 4) == nil {
		t.Fatal("second server")
	}
	p.c.Close()
	p.c.Close()
	if conn, err := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", port), time.Second); err == nil {
		conn.Close()
		t.Fatal("listener survived close")
	}
	if err := p.c.Open("127.0.0.1", port, 4); err != nil {
		t.Fatal(err)
	}
	after := p.c.Status()
	if !after.Server || after.Armed || after.Ready || after.Connected || after.Epoch == before.Epoch || after.QR != before.QR || p.c.server.id != p.id {
		t.Fatal("stale session")
	}
	fresh := p.attach() // dial the original URL
	if client == p.app || get.Data.ReqID == fresh.Data.ReqID {
		t.Fatal("reused transport identity")
	}
	p.reply(get, devices(slot))
	p.write(frame{"type": "ping"})
	p.read("pong")
	p.reply(fresh, devices(slot))
	p.prove(slot)
	p.c.Update(sample())
	p.wait(func(s Status) bool { return s.Ready && s.Connections == 2 })
	if p.c.StartAt(before.Epoch) == nil {
		t.Fatal("stale click")
	}
	p = socket(t, 3)
	p.dial(p.addr)
	p.write(frame{"type": "bind", "clientId": "bad", "targetId": p.read("bind").ClientID, "message": "DGLAB"})
	if _, _, err := p.ReadMessage(); !websocket.IsCloseError(err, websocket.CloseNormalClosure) {
		t.Fatalf("wrong bind: %v", err)
	}
}

func TestPairingAcrossBridgeAndModRestarts(t *testing.T) {
	p := socket(t, 4)
	c := p.c
	port := c.server.listener.Addr().(*net.TCPAddr).Port
	qr := c.Status().QR
	p.reply(p.attach(), devices(slot))
	p.prove(slot)
	p.start(sample())
	p.prove(slot)
	p.ack(p.strength(45))
	c.Close()
	p.zero(false)
	p.read("controller_disconnected")
	if err := c.OpenV4("127.0.0.1", port, true); err != nil {
		t.Fatal(err)
	}
	if s := c.Status(); !s.IgnoreOpen || s.QR != qr || s.StopReason != "close" || s.Armed {
		t.Fatal("mode change lost pairing or inherited permission")
	}
	p.reply(p.attach(), devices(slot))
	p.prove(slot)
	p.wait(func(s Status) bool { return s.ZeroConfirmed && !s.Armed })
	c.Close()
	if err := c.Open("127.0.0.1", port, 3); err != nil {
		t.Fatal(err)
	}
	v3 := phoneFor(t, c, 3)
	v3.bind()
	v3.wait(func(s Status) bool { return s.ZeroConfirmed })
	c.Close()
	// Simulate the bridge reaper, retaining only the DLL's URL material.
	next := NewWithPairing(c.pairing)
	t.Cleanup(next.Close)
	if err := next.Open("127.0.0.1", port, 3); err != nil {
		t.Fatal(err)
	}
	if next.server.id != v3.id {
		t.Fatal("lost V3 ID")
	}
	old := v3.app
	v3.c = next
	v3.bind()
	v3.wait(func(s Status) bool { return s.ZeroConfirmed })
	if v3.app == old {
		t.Fatal("V3 client reused")
	}
	next.Close()
	if err := next.Open("127.0.0.1", port, 4); err != nil {
		t.Fatal(err)
	}
	if s := next.Status(); s.QR != qr || s.IgnoreOpen || s.Armed || s.Connected || s.ZeroConfirmed {
		t.Fatal("bridge restart did not separate URL from permissions")
	}
	p.c = next
	p.reply(p.attach(), devices(slot))
	p.prove(slot)
	p.wait(func(s Status) bool { return s.ZeroConfirmed && !s.Armed })
	next.Close()
	other := New()
	t.Cleanup(other.Close)
	if err := other.Open("127.0.0.1", port, 4); err != nil {
		t.Fatal(err)
	}
	p.reject(p.addr, nil)
	other.Close()
	if err := other.Open("127.0.0.1", port, 3); err != nil {
		t.Fatal(err)
	}
	v3.reject(v3.addr, nil)
}

func TestListenerFailureAndEarlyReconnect(t *testing.T) {
	p := socket(t, 4)
	c := p.c
	s := c.server
	port := s.listener.Addr().(*net.TCPAddr).Port
	// Model final cleanup: no new connection until the old reader is joined.
	s.session.Lock()
	ws, resp, err := websocket.DefaultDialer.Dial(p.addr, nil)
	s.session.Unlock()
	if err == nil {
		ws.Close()
		t.Fatal("overlapping sessions")
	}
	if resp == nil || resp.StatusCode != http.StatusConflict {
		t.Fatal("expected busy")
	}
	resp.Body.Close()
	p.reply(p.attach(), devices(slot))
	p.prove(slot)
	p.start(sample())
	p.prove(slot)
	p.ack(p.strength(45))
	if err := s.listener.Close(); err != nil {
		t.Fatal(err)
	}
	<-s.served
	p.zero(false)
	p.read("controller_disconnected")
	if st := c.Status(); st.Armed || st.Server || st.StopReason != "listener-error" || st.QR != "" {
		t.Fatal("listener error did not revoke output")
	}
	if err := c.Open("127.0.0.1", port, 4); err != nil {
		t.Fatal(err)
	}
	p.reply(p.attach(), devices(slot))
	p.prove(slot)
	p.wait(func(s Status) bool { return s.ZeroConfirmed && !s.Armed && s.StopReason == "listener-error" })
}

func (p *testPhone) legacy(text string) {
	p.write(frame{"type": "msg", "message": text, "clientId": p.id, "targetId": p.app})
}

func (p *testPhone) expect(msg string) {
	p.t.Helper()
	f := p.read("msg")
	if f.Message != msg || f.ClientID != p.id || f.TargetID != p.app {
		p.t.Fatalf("want %s, got %s", msg, f.Message)
	}
}

func (p *testPhone) legacyZero() {
	p.t.Helper()
	p.expect("strength-1+2+0")
	p.expect("clear-1")
	p.expect("strength-2+2+0")
	p.expect("clear-2")
}

func (p *testPhone) bind() {
	p.t.Helper()
	p.dial(strings.TrimSuffix(p.addr, p.id))
	init := p.read("bind")
	if init.ClientID == "" || init.ClientID == p.id || init.Message != "targetId" || init.TargetID != "" {
		p.t.Fatal("bad V3 init")
	}
	p.app = init.ClientID
	p.write(frame{"type": "bind", "message": "DGLAB", "clientId": p.id, "targetId": p.app})
	if f := p.read("bind"); f.Message != "200" || f.ClientID != p.id || f.TargetID != p.app {
		p.t.Fatal("bad V3 pairing")
	}
	p.legacyZero()
	p.legacy("strength-0+0+30+0")
}

func TestV3Session(t *testing.T) {
	p := socket(t, 3)
	p.bind()
	x := sample()
	x.Phase, x.Round, x.Current, x.Max = "idle", 0, 0, 0
	p.start(x)
	for i := 1; i <= 2; i++ {
		x.Phase, x.Round, x.Current, x.Max = "playing", i, 5, 10
		p.c.Update(x)
		p.expect("strength-1+2+15")
		p.legacy("strength-15+0+30+0")
		x.Phase = "draw"
		p.c.Update(x)
		p.legacyZero()
		p.legacy("strength-0+0+30+0")
		p.wait(func(s Status) bool { return s.Armed && s.Holding && s.SentA == 0 })
	}
}

func TestV3GameOverAndWatchdog(t *testing.T) {
	p := socket(t, 3)
	p.bind()
	x := sample()
	x.Current = 7
	x.Config.Loss = "gameover"
	p.start(x)
	p.expect("strength-1+2+21")
	p.legacy("strength-21+0+30+0")
	x.Phase = "loss"
	p.c.Update(x)
	p.legacyZero()
	p.legacy("strength-0+0+30+0")
	if s := p.c.Status(); !s.Armed || s.Seconds != 0 {
		t.Fatal("ordinary loss started gameover")
	}
	x.Phase = "gameover"
	p.c.Update(x)
	p.expect("strength-1+2+15")
	p.legacy("strength-15+0+30+0")
	if p.c.Status().Seconds <= 0 {
		t.Fatal("missing timer")
	}
	// Leave the sample stale, without polling Status or calling Stop.
	for {
		f := p.read("msg")
		if f.Message == "strength-1+2+0" {
			break
		}
		if f.Message != "strength-1+2+15" {
			t.Fatal(f.Message)
		}
	}
	p.expect("clear-1")
	p.expect("strength-2+2+0")
	p.expect("clear-2")
	p.legacy("strength-0+0+30+0")
	x.Phase = "playing"
	x.Round++
	p.c.Update(x)
	p.wait(func(s Status) bool { return !s.Armed && s.Ready && s.SentA == 0 })
}

func TestV3WaveAndBadLimit(t *testing.T) {
	p := socket(t, 3)
	p.enableWaves()
	p.bind()
	x := sample()
	x.Config.Wave = true
	p.start(x)
	p.expect("strength-1+2+15")
	p.legacy("strength-15+0+30+0")
	for {
		f := p.read("msg")
		if f.Message == "clear-1" {
			break
		}
		if f.Message != "strength-1+2+15" {
			t.Fatal(f.Message)
		}
	}
	p.expect(`pulse-A:["0a0a0a0a64646464"]`)
	p.legacy("strength-0+0+201+0")
	p.legacyZero()
	p.read("break")
	if s := p.c.Status(); s.Connected || s.Armed {
		t.Fatal("accepted bad limit")
	}
}

func (p *testPhone) startBoth() {
	p.t.Helper()
	p.bind()
	p.legacy("strength-0+0+30+20")
	p.wait(func(s Status) bool { return s.PhoneB == 20 })
	x := sample()
	x.Config.Wave = true
	p.start(x)
	p.expect("strength-1+2+15")
	p.expect("strength-2+2+10")
}

func TestV3ManualOverrideDuringAck(t *testing.T) {
	for name, reports := range map[string][]string{
		"manual zero":          {"0+0"},
		"zero A after partial": {"15+0", "0+10"},
		"zero B after partial": {"0+10", "15+0"},
		"unexpected A":         {"14+10"},
		"unexpected B":         {"15+9"},
	} {
		t.Run(name, func(t *testing.T) {
			p := socket(t, 3)
			p.startBoth()
			for _, v := range reports {
				p.legacy("strength-" + v + "+30+20")
			}
			p.legacyZero()
			p.read("break")
			if s := p.c.Status(); s.Armed || s.Connected || s.Ready {
				t.Fatal("manual change ignored")
			}
		})
	}
}

func TestV3PartialAckAndNoReplay(t *testing.T) {
	p := socket(t, 3)
	p.startBoth()
	p.legacy("strength-15+0+30+20")
	// No further acknowledgement: the next writes have to be watchdog
	// cleanup, not a repeat of either strength or a pulse on either channel.
	p.legacyZero()
	if s := p.c.Status(); s.Armed || !s.Connected || s.Ready {
		t.Fatal("missing acknowledgement did not expire")
	}
}

func TestV3SequentialAck(t *testing.T) {
	p := socket(t, 3)
	p.enableWaves()
	p.startBoth()
	p.legacy("strength-15+0+30+20")
	p.legacy("strength-15+10+30+20")
	p.expect("clear-1")
	p.expect(`pulse-A:["0a0a0a0a64646464"]`)
	p.expect("clear-2")
	p.expect(`pulse-B:["0a0a0a0a64646464"]`)
	p.legacy("strength-0+10+30+20")
	p.legacyZero()
	p.read("break")
}

func (p *testPhone) rpc(method string) wireFrame {
	p.t.Helper()
	f := p.read("message")
	if f.ClientID != p.app || f.Data.M != method || f.Data.T != "req" || f.Data.ReqID == "" {
		p.t.Fatalf("want %s, got %s", method, f.Data.M)
	}
	return f
}

func (p *testPhone) attach() wireFrame {
	p.dial(p.addr)
	p.app = p.read("hello").ClientID
	if p.app == "" || p.app == p.id || p.read("controller_attached").ClientID != p.id {
		p.t.Fatal("bad V4 handshake")
	}
	return p.rpc("devices.get")
}

func (p *testPhone) event(data string) {
	p.t.Helper()
	p.write(frame{"type": "message", "data": json.RawMessage(`{"t":"ev",` + data + `}`)})
}

func (p *testPhone) reply(f wireFrame, result any) {
	p.t.Helper()
	p.write(frame{"type": "message", "data": frame{"t": "resp", "reqId": f.Data.ReqID, "result": result}})
}

func (p *testPhone) ack(f wireFrame) {
	d := f.Data.Data
	p.reply(f, frame{"type": d.T, "channel": d.C, "slotId": "slot", "reason": "completed"})
}

func (p *testPhone) clears() [2]wireFrame {
	p.t.Helper()
	var q [2]wireFrame
	for i := range q {
		q[i] = p.rpc("device.op.clear")
		if d := q[i].Data.Data; d.S != "slot" || d.C != i {
			p.t.Fatal("bad clear")
		}
	}
	return q
}

func (p *testPhone) zerosAfterClear() [2]wireFrame {
	p.t.Helper()
	q := p.clears()
	p.reply(q[1], frame{})
	p.write(frame{"type": "ping"})
	p.read("pong") // no t:7 before both clears
	p.reply(q[0], frame{})
	for i := range q {
		q[i] = p.rpc("device.op")
		if d := q[i].Data.Data; d.S != "slot" || d.C != i || d.T != 7 || d.V != float64(0) {
			p.t.Fatal("bad zero")
		}
	}
	return q
}

func (p *testPhone) zero(ack bool) {
	p.t.Helper()
	if ack {
		q := p.zerosAfterClear()
		p.ack(q[1])
		p.write(frame{"type": "ping"})
		p.read("pong") // no GET before both zero acknowledgements
		p.ack(q[0])
		return
	}
	// Final best effort teardown cannot wait for any responses.
	for i := 0; i < 2; i++ {
		clear, op := p.rpc("device.op.clear"), p.rpc("device.op")
		c, d := clear.Data.Data, op.Data.Data
		if c.S != "slot" || c.C != i || d.S != "slot" || d.C != i || d.T != 7 || d.V != float64(0) {
			p.t.Fatal("bad V4 reset")
		}
	}
}

const slot = `{"type":"COYOTE_030","slotId":"slot","props":{"connectState":"connected","intensityA":0,"intensityB":0,"channelAStatus":0,"channelBStatus":0},"slotState":{"hasDevice":true,"channelA":{"isMuted":false,"intensityMax":90,"comfortLimit":{"overheat":false}},"channelB":{"isMuted":true,"intensityMax":32,"comfortLimit":{"overheat":false}}}}`

func devices(raw string) json.RawMessage { return json.RawMessage(`{"devices":[` + raw + `]}`) }

func (p *testPhone) prove(raw string) {
	p.t.Helper()
	p.zero(true)
	armed := p.c.Status().Armed
	p.reply(p.rpc("devices.get"), devices(raw))
	var d coyote
	if armed && json.Unmarshal([]byte(raw), &d) == nil && d.zero() {
		// Simulate the next ordinary poll, never an old queued action.
		if s := p.wait(func(s Status) bool { return s.ZeroConfirmed || !s.Armed }); s.Armed && !s.FocusWait {
			p.c.mu.Lock()
			x := p.c.s.current
			p.c.mu.Unlock()
			p.c.Update(x)
		}
	}
}

func (p *testPhone) blocked() {
	p.t.Helper()
	p.expectWatch()
	if s := p.c.Status(); s.State != "blocked" || s.Connections == 0 || s.Diagnostic == "" {
		p.t.Fatal("missing blocked state", s.Message)
	}
}

func (p *testPhone) strength(v int) wireFrame {
	p.t.Helper()
	f := p.rpc("device.op")
	d := f.Data.Data
	if d.S != "slot" || d.C != 0 || d.T != 4 || !d.Im || d.D != 250 || d.V != float64(v) {
		p.t.Fatalf("bad temporary intensity %+v", d)
	}
	return f
}

func TestV4IgnoreOpenOneListener(t *testing.T) {
	c := New()
	if err := c.OpenV4("127.0.0.1", 0, true); err != nil {
		t.Fatal(err)
	}
	p := phoneFor(t, c, 4)
	raw := strings.ReplaceAll(slot, `Status":0`, `Status":1`)
	p.reply(p.attach(), devices(raw))
	p.prove(raw)
	p.start(sample())
	p.prove(raw)
	p.ack(p.strength(45))
	if s := c.Status(); !s.IgnoreOpen || !s.Armed || s.PhoneB != 0 {
		t.Fatal("limits or mute changed")
	}
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"channelAStatus":2}}]`)
	p.prove(strings.Replace(raw, `"channelAStatus":1`, `"channelAStatus":2`, 1))
	p.wait(func(s Status) bool { return !s.Armed && s.ZeroConfirmed && s.SentA == 0 })
	c.Close()
	if err := c.Open("127.0.0.1", 0, 4); err != nil || c.Status().IgnoreOpen {
		t.Fatal("flag survived close")
	}
	p = phoneFor(t, c, 4)
	p.reply(p.attach(), devices(raw))
	p.wait(func(s Status) bool { return s.Waiting && !s.Ready })
}

func TestIgnoreOpenStillChecksChannelHealth(t *testing.T) {
	raw := strings.Replace(slot, `"channelAStatus":0`, `"channelAStatus":1`, 1)
	for _, bad := range []string{
		strings.Replace(raw, `"overheat":false`, `"overheat":null`, 1),
		strings.Replace(raw, `"overheat":false`, `"overheat":true`, 1),
		strings.Replace(raw, `"channelBStatus":0`, `"channelBStatus":3`, 1),
		strings.Replace(raw, `"channelBStatus":0`, `"channelBStatus":4`, 1),
		strings.Replace(raw, `"channelBStatus":0`, `"channelBStatus":null`, 1),
	} {
		var d coyote
		if json.Unmarshal([]byte(bad), &d) != nil {
			t.Fatal("fixture")
		}
		if reason, _, _ := d.block(true); reason == "" {
			t.Fatal("ignored more than code 1")
		}
	}
}

func TestV4ManualBeforeStart(t *testing.T) {
	p := socket(t, 4)
	p.reply(p.attach(), devices(strings.Replace(slot, `"intensityB":0`, `"intensityB":6`, 1)))
	p.wait(func(s Status) bool { return s.Waiting && s.Message == manualMessage })
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityB":0}}]`)
	p.prove(slot)
	p.c.Update(sample())
	old := p.wait(func(s Status) bool { return s.Ready })
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityA":1,"intensityB":3}}]`)
	p.wait(func(s Status) bool { return s.Waiting && s.Message == manualMessage && !s.Ready && !s.ZeroConfirmed })
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityA":0}}]`)
	p.write(frame{"type": "ping"})
	p.read("pong") // no reset and no disconnect
	if p.c.Start() == nil {
		t.Fatal("started over manual level")
	}
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityB":0}}]`)
	p.prove(slot)
	p.c.Update(sample())
	p.wait(func(s Status) bool { return s.Ready && !s.Armed })
	if p.c.StartAt(old.Epoch) == nil {
		t.Fatal("reused pre-manual click")
	}
}

func TestV4CurrentIntensityEcho(t *testing.T) {
	c := New()
	if err := c.OpenV4("127.0.0.1", 0, true); err != nil {
		t.Fatal(err)
	}
	p := phoneFor(t, c, 4)
	raw := strings.ReplaceAll(slot, `Status":0`, `Status":1`)
	raw = strings.Replace(raw, `"isMuted":true,"intensityMax":32`, `"isMuted":false,"intensityMax":100`, 1)
	p.reply(p.attach(), devices(raw))
	p.prove(raw)
	x := sample()
	x.Current, x.Max, x.Config.LimitA, x.Config.LimitB = 1, 19, 10, 100
	p.start(x)
	p.prove(raw)
	readB := func(b int, aMayBeDue bool) {
		t.Helper()
		f := p.rpc("device.op")
		// With a ~100 ms renewal cadence the next A may already be due
		// when the ticker first services B's increase. Accept one, not a
		// queue of repeats. The stepped writer tests check exact ordering.
		if d := f.Data.Data; aMayBeDue && d.C == 0 && d.T == 4 && d.Im && d.D == 250 && d.V == float64(1) {
			p.ack(f)
			f = p.rpc("device.op")
		}
		if d := f.Data.Data; d.C != 1 || d.T != 4 || !d.Im || d.D != 250 || d.V != float64(b) {
			t.Fatalf("bad temporary intensity on B: %+v", d)
		}
		p.ack(f)
	}
	p.ack(p.strength(1))
	readB(5, false)
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityA":1}}]`)
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityB":5}}]`)
	c.Update(x)
	p.ack(p.strength(1))
	readB(5, false)
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityA":1,"intensityB":5}}]`)
	x.Current = 2
	c.Update(x)
	readB(11, true)
	// An unrelated update must not revalidate the cached old B as fresh input.
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"power":85}}]`)
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityB":11}}]`)
	c.Update(x)
	p.ack(p.strength(1))
	readB(11, false)
	c.Stop()
	p.prove(raw)
	p.wait(func(s Status) bool { return s.ZeroConfirmed && !s.Armed && s.SentA == 0 && s.SentB == 0 })
	// The same value after Stop is manual input, not a lingering permission.
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityB":11}}]`)
	p.wait(func(s Status) bool { return s.Waiting && s.Message == manualMessage && !s.Ready })
}

func TestV4CurrentIntensityMismatch(t *testing.T) {
	for _, patch := range []string{`"intensityA":44`, `"intensityA":46`, `"intensityA":0,"intensityB":1`,
		`"intensityA":44.5`, `"intensityA":null`, `"intensityA":45,"intensityB":45`, `"intensityA":91`,
		`"intensityA":-1`, `"intensityA":201`, `"intensityA":44,"intensityB":null`} {
		t.Run(patch, func(t *testing.T) {
			p := socket(t, 4)
			p.reply(p.attach(), devices(slot))
			p.prove(slot)
			p.start(sample())
			p.prove(slot)
			p.ack(p.strength(45))
			p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityA":45}}]`)
			p.write(frame{"type": "ping"})
			p.read("pong")
			p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{` + patch + `}}]`)
			if patch == `"intensityA":44` || patch == `"intensityA":46` {
				p.ack(p.strength(45))
				if s := p.c.Status(); !s.Armed || !s.Connected || s.SentA != 45 || s.StopReason != "" || s.Connections != 1 {
					t.Fatal("in-range report changed Start", s.Diagnostic)
				}
				return
			}
			if strings.Contains(patch, `"intensityB":1`) || strings.Contains(patch, `"intensityB":45`) || patch == `"intensityA":91` {
				p.prove(slot)
				if s := p.wait(func(s Status) bool { return s.ZeroConfirmed }); s.Armed || s.StopReason != "phone-limits" {
					t.Fatal("limit violation retained permission")
				}
				return
			}
			p.zero(false)
			p.blocked()
		})
	}
}

func TestV4UnexpectedZeroRequiresFreshPlay(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("failProof=%t", fail), func(t *testing.T) {
			p := socket(t, 4)
			p.reply(p.attach(), devices(slot))
			p.prove(slot)
			x := sample()
			p.start(x)
			p.prove(slot)
			p.ack(p.strength(45))
			epoch := p.c.Status().Epoch
			p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityA":0}}]`)
			p.reply(p.rpc("devices.get"), devices(slot))
			q := p.zerosAfterClear()
			if s := p.c.Status(); !s.Connected || !s.Armed || !s.Holding || s.Ready || s.ZeroConfirmed || s.SentA != 0 || !strings.Contains(s.Diagnostic, "A-unexpected-zero") {
				t.Fatal("zero ignored or connection unnecessarily dropped", s.StopReason, s.Diagnostic)
			}
			if fail {
				p.reply(q[0], frame{"type": 7, "reason": "cancelled"})
				p.zero(false)
				p.blocked()
				return
			}
			p.ack(q[1])
			p.ack(q[0])
			get := p.rpc("devices.get")
			p.c.Update(x)
			if p.c.Start() == nil {
				t.Fatal("started before proof")
			}
			p.reply(get, devices(slot))
			verified := p.wait(func(s Status) bool { return !s.Ready && s.Connected && s.Armed && s.ZeroConfirmed })
			if p.c.StartAt(epoch) == nil || verified.Epoch == epoch {
				t.Fatal("stale start after a zero")
			}
			p.c.Update(x)
			p.write(frame{"type": "ping"})
			p.read("pong")
			p.c.ApplyBefore(x, time.Now().Add(time.Second), verified.Epoch, false, true)
			p.ack(p.strength(45))
		})
	}
}

func TestV4DelayedCurrentIntensity(t *testing.T) {
	p := socket(t, 4)
	p.reply(p.attach(), devices(slot))
	p.prove(slot)
	x := sample()
	p.start(x)
	p.prove(slot)
	last := p.strength(45)
	// Each renewal replaces the previous 250ms task. The phone
	// batches the first intensity report much later than the initial write.
	for i := 1; i <= 12; i++ {
		p.c.Update(x)
		next := p.strength(45)
		p.reply(last, frame{"type": 4, "reason": "replaced"})
		last = next
		if i == 8 {
			p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityA":45}}]`)
		}
	}
	if s := p.c.Status(); !s.Armed || s.SentA != 45 || s.StopReason != "" {
		t.Fatal("late level interrupted the stream")
	}
	p.c.Stop()
	p.zero(true)
	p.reply(last, frame{"type": 4, "reason": "cleared"})
	p.reply(p.rpc("devices.get"), devices(slot))
	p.wait(func(s Status) bool { return s.ZeroConfirmed && !s.Armed })
}

func TestV4ExpiredCurrentIntensity(t *testing.T) {
	p, x := newStreamPeer(t, pair{10, 100}, false)
	p.batch(x, pair{3, 26})
	p.writer.stream.channels[0].sent = time.Now().Add(-tempDuration)
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"intensityA":3}}]`)
	p.accept()
	p.writer.output(true)
	p.clears()
	if s := p.c.Status(); s.Armed || s.StopReason != "phone-timeout" {
		t.Fatal("a report revived an expired writer lease")
	}
}

func TestV4CheckOnlyReconnect(t *testing.T) {
	c := New()
	if err := c.OpenCheck("127.0.0.1", 0); err != nil {
		t.Fatal(err)
	}
	p := phoneFor(t, c, 4)
	qr := c.Status().QR
	port := c.server.listener.Addr().(*net.TCPAddr).Port
	for i := 0; i < 5; i++ {
		previous := p.app
		p.reply(p.attach(), devices(slot))
		if previous == p.app || c.Status().QR != qr || c.Status().Connections != uint64(i+1) {
			t.Fatal("wrong pairing or transport lifetime")
		}
		p.zero(true)
		get := p.rpc("devices.get")
		if s := c.Status(); s.ZeroConfirmed || !s.CheckOnly || !s.Connected {
			t.Fatal("displayed success before confirming both channels")
		}
		p.reply(get, devices(slot))
		p.wait(func(s Status) bool { return s.ZeroConfirmed && s.PhoneA == 90 && s.PhoneB == 0 })
		x := sample()
		x.Round, x.Current, x.Config.Wave = i+1, x.Max, true
		c.Update(x)
		s := c.Status()
		if !s.CheckOnly || s.Ready || s.Armed || c.StartAt(s.Epoch) == nil || c.Start() == nil {
			t.Fatal("diagnostic listener accepted start")
		}
		// Even after several ticks, a transport probe must see no commands.
		time.Sleep(320 * time.Millisecond)
		p.write(frame{"type": "ping"})
		p.read("pong")
		p.event(`"ev":"devices.patch","removed":["slot"]`)
		p.blocked() // no cleanup on an absent slot
		p.write(frame{"type": "close"})
		p.read("controller_disconnected")
		c.server.session.Lock()
		c.server.session.Unlock()
		if s = c.Status(); !s.CheckOnly || s.ZeroConfirmed || s.Connected || s.SentA != 0 || s.SentB != 0 || !strings.Contains(s.Diagnostic, "topology-change") {
			t.Fatal("invalid status after disconnect")
		}
	}
	c.Close()
	if err := c.Open("127.0.0.1", port, 4); err != nil {
		t.Fatal(err)
	}
	if s := c.Status(); s.CheckOnly || s.QR != qr || s.Ready || s.ZeroConfirmed {
		t.Fatal("check session reused")
	}
	p.reply(p.attach(), devices(slot))
	p.prove(slot)
	p.wait(func(s Status) bool { return s.ZeroConfirmed && !s.Armed })
}

func TestV4SnapshotPatchesAndStop(t *testing.T) {
	p := socket(t, 4)
	initial := p.attach()
	p.event(`"ev":"devices.snapshot","devices":[` + slot + `]`)
	p.zero(true)
	confirm := p.rpc("devices.get")
	p.c.Update(sample())
	if p.c.Start() == nil {
		t.Fatal("armed before zero confirmation")
	}
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","slotState":{"channelA":{"intensityMax":40}}}]`)
	p.reply(initial, devices(slot))
	p.reply(confirm, devices(slot))
	updated := strings.Replace(slot, `"intensityMax":90`, `"intensityMax":40`, 1)
	p.reply(p.rpc("devices.get"), devices(updated))
	p.start(sample())
	p.prove(updated)
	p.ack(p.strength(20))
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","slotState":{"channelA":{"intensityMax":30}}}]`)
	p.ack(p.strength(15))
	p.wait(func(s Status) bool { return s.SentA == 15 && s.PhoneA == 30 && s.PhoneB == 0 })
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","slotState":{"channelA":{"isMuted":true}}}]`)
	p.prove(strings.Replace(updated, `"isMuted":false`, `"isMuted":true`, 1))
	p.wait(func(s Status) bool { return !s.Armed && s.SentA == 0 && !s.Ready })
	p.event(`"ev":"devices.patch","removed":["slot"]`)
	p.blocked()
}

func (p *testPhone) wave() wireFrame {
	p.t.Helper()
	f := p.rpc("device.op")
	if d := f.Data.Data; d.T == 4 && d.C == 0 && d.V == float64(45) && d.Im && d.D == 250 {
		// A renewal may precede the first independent wave beat.
		p.ack(f)
		f = p.rpc("device.op")
	}
	if f.Data.Data.T != 0 {
		p.t.Fatal("missing wave")
	}
	return f
}

func TestV4WaveAndError(t *testing.T) {
	p := socket(t, 4)
	p.enableWaves()
	p.reply(p.attach(), devices(slot))
	p.prove(slot)
	x := sample()
	x.Config.Wave = true
	p.start(x)
	p.prove(slot)
	p.ack(p.strength(45))
	f := p.wave()
	d := f.Data.Data
	if d.C != 0 || d.T != 0 || !d.Im || d.D != 100 || fmt.Sprint(d.V) != "[0a0a0a0a64646464]" {
		t.Fatal("bad V4 wave")
	}
	p.write(frame{"type": "message", "data": frame{"t": "resp", "reqId": f.Data.ReqID, "error": "invalid_operate"}})
	p.zero(false)
	p.blocked()
	if s := p.c.Status(); s.Armed || s.Connected || s.Ready {
		t.Fatal("RPC error did not stop")
	}
}

func TestV4WaitForDevice(t *testing.T) {
	for name, tc := range map[string]struct{ before, after, patch, message string }{
		"bluetooth": {`"hasDevice":true`, `"hasDevice":false`, `"slotState":{"hasDevice":true}`, "Bluetooth"},
		"starting":  {`"connected"`, `"connecting"`, `"props":{"connectState":"connected"}`, "не подключён"},
		"open":      {`"channelAStatus":0`, `"channelAStatus":1`, `"props":{"channelAStatus":0}`, "Канал A: разомкнутая"},
		"missing":   {`"overheat":false`, `"overheat":null`, `"slotState":{"channelA":{"comfortLimit":{"overheat":false}}}`, "нет данных о перегреве"},
	} {
		t.Run(name, func(t *testing.T) {
			p := socket(t, 4)
			get := p.attach()
			p.event(`"ev":"devices.snapshot","devices":[` + strings.Replace(slot, tc.before, tc.after, 1) + `]`)
			p.reply(get, devices(slot)) // not allowed to overwrite the event
			p.c.Update(sample())
			s := p.wait(func(s Status) bool { return s.Waiting && strings.Contains(s.Message, tc.message) })
			if s.Connected || s.ZeroConfirmed || s.Ready || s.Armed || p.c.Start() == nil || !strings.Contains(s.Message, tc.message) {
				t.Fatalf("unsafe waiting state: %s", s.Message)
			}
			p.write(frame{"type": "ping"})
			p.read("pong") // not even a reset while waiting
			p.event(`"ev":"slots.patch","slots":[{"slotId":"slot",` + tc.patch + `}]`)
			p.prove(slot)
			p.c.Update(sample())
			s = p.wait(func(s Status) bool { return s.Ready })
			if !s.ZeroConfirmed || s.Waiting || s.Armed {
				t.Fatal("invalid recovery")
			}
		})
	}
}

func TestV4CheckOnlyOpenCircuit(t *testing.T) {
	c := New()
	if err := c.OpenCheck("127.0.0.1", 0); err != nil {
		t.Fatal(err)
	}
	p := phoneFor(t, c, 4)
	p.reply(p.attach(), devices(""))
	p.wait(func(s Status) bool { return s.Waiting })
	p.event(`"ev":"devices.patch","added":[` + slot + `]`)
	p.prove(slot)
	p.wait(func(s Status) bool { return s.ZeroConfirmed })
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"channelBStatus":1}}]`)
	s := p.wait(func(s Status) bool { return s.Waiting })
	if !s.CheckOnly || s.ZeroConfirmed || s.Ready || s.Connected || !strings.Contains(s.Message, "Канал B") {
		t.Fatal("stale proof")
	}
	get := p.rpc("devices.get")
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"channelBStatus":0}}]`)
	p.reply(get, devices(strings.Replace(slot, `"channelBStatus":0`, `"channelBStatus":1`, 1)))
	p.prove(slot)
	p.wait(func(s Status) bool { return s.ZeroConfirmed })
	c.Update(sample())
	if c.Start() == nil {
		t.Fatal("started after diagnostic recovery")
	}
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":null}]`)
	p.blocked()
}

func TestV4IdleMuteAndOpenCircuit(t *testing.T) {
	p := socket(t, 4)
	p.reply(p.attach(), devices(slot))
	p.prove(slot)
	p.c.Update(sample())
	p.wait(func(s Status) bool { return s.Ready })
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","slotState":{"channelA":{"isMuted":true}}}]`)
	s := p.wait(func(s Status) bool { return s.PhoneA == 0 })
	if s.Ready || !s.Connected || !s.ZeroConfirmed || s.Waiting || p.c.Start() == nil {
		t.Fatal("mute alone must block start without dropping the phone")
	}
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","slotState":{"channelA":{"isMuted":false}}}]`)
	before := p.wait(func(s Status) bool { return s.Ready })
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"channelAStatus":1,"channelBStatus":1}}]`)
	s = p.wait(func(s Status) bool { return s.Waiting })
	if s.Ready || s.Armed || s.Connected || s.ZeroConfirmed || p.c.Start() == nil || !strings.Contains(s.Message, "Канал A") || !strings.Contains(s.Message, "Канал B") {
		t.Fatal("invalid open circuit state")
	}
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"channelBStatus":0}}]`)
	p.write(frame{"type": "ping"})
	p.read("pong") // neither reset nor close while A remains open
	p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"channelAStatus":0}}]`)
	p.prove(slot)
	p.c.Update(sample())
	s = p.wait(func(s Status) bool { return s.Ready })
	if s.Armed || p.c.StartAt(before.Epoch) == nil {
		t.Fatal("reused a pre-fault click")
	}
}

func TestWaitingCannotCancelPendingCleanup(t *testing.T) {
	c := New()
	c.s.Server = true
	c.link("ok", true, true, pair{20, 20})
	c.Update(sample())
	if c.Start() != nil || c.waitForSlot("unexpected") {
		t.Fatal("waiting overrode start")
	}
	c.Stop()
	if c.waitForSlot("unexpected") || !c.s.reset {
		t.Fatal("waiting swallowed required reset")
	}
}

func TestV4WaitingCannotSwitchSlots(t *testing.T) {
	p := socket(t, 4)
	p.reply(p.attach(), devices(strings.Replace(slot, `"hasDevice":true`, `"hasDevice":false`, 1)))
	p.wait(func(s Status) bool { return s.Waiting })
	p.event(`"ev":"devices.snapshot","devices":[` + strings.Replace(slot, `"slot"`, `"private-id"`, 1) + `]`)
	p.blocked()
	if s := p.c.Status(); !s.Waiting || s.Connected || s.Ready || strings.Contains(s.Message, "private-id") {
		t.Fatal("slot switch")
	}
}

func TestV4DelayedBluetooth(t *testing.T) {
	t.Parallel()
	p := socket(t, 4)
	partial := devices(strings.Replace(slot, `"hasDevice":true`, `"hasDevice":false`, 1))
	p.reply(p.attach(), partial)
	// Cross the old 8s bind timeout. No patch arrives, only fresh GETs.
	start := time.Now()
	p.SetReadDeadline(start.Add(13 * time.Second))
	for {
		f := p.read("message")
		s := p.c.Status()
		if !s.Waiting || s.Ready || s.Connected || s.ZeroConfirmed {
			t.Fatal("premature binding")
		}
		switch f.Data.M {
		case "devices.get":
			if time.Since(start) > 8*time.Second {
				p.reply(f, devices(slot))
				p.prove(slot)
				p.wait(func(s Status) bool { return s.ZeroConfirmed && !s.Waiting && !s.Armed })
				return
			}
			p.reply(f, partial)
		default:
			t.Fatal("device command while Bluetooth offline")
		}
	}
}

func TestV4RejectsUnsafeDevice(t *testing.T) {
	for name, raw := range map[string]string{
		"two slots":      slot + "," + strings.Replace(slot, `"slot"`, `"other"`, 1),
		"fault":          strings.Replace(slot, `"channelAStatus":0`, `"channelAStatus":3`, 1),
		"overheat":       strings.Replace(slot, `"overheat":false`, `"overheat":true`, 1),
		"blocked":        strings.Replace(slot, `"channelBStatus":0`, `"channelBStatus":4`, 1),
		"wrong type":     strings.Replace(slot, `COYOTE_030`, `other`, 1),
		"unknown status": strings.Replace(slot, `"channelAStatus":0`, `"channelAStatus":5`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			p := socket(t, 4)
			p.reply(p.attach(), devices(raw))
			p.blocked()
		})
	}
	for _, v := range []string{"1", "null"} {
		t.Run("base "+v, func(t *testing.T) {
			p := socket(t, 4)
			p.reply(p.attach(), devices(slot))
			bad := strings.Replace(slot, `"intensityA":0`, `"intensityA":`+v, 1)
			p.prove(bad)
			if v == "1" {
				for i := 0; i < 3; i++ {
					p.reply(p.rpc("devices.get"), devices(bad))
				}
				p.expectWatch()
				return
			}
			p.blocked()
		})
	}
}

func TestV4MissingRepliesTimeout(t *testing.T) {
	t.Parallel()
	p := socket(t, 4)
	p.reply(p.attach(), devices(slot))
	p.prove(slot)
	p.start(sample())
	old := p.clears()
	// WebSocket pongs still work; the app itself stopped acknowledging RPCs.
	p.SetReadDeadline(time.Now().Add(6 * time.Second))
	probe := p.rpc("devices.get") // no positive command has ever been sent
	p.reply(old[0], frame{})
	p.reply(old[1], frame{})
	p.expectWatch()
	p.reply(probe, devices(slot))
	p.prove(slot)
	p.wait(func(s Status) bool { return s.ZeroConfirmed && !s.Armed })
}

func TestV4RejectsContradictoryClear(t *testing.T) {
	for name, bad := range map[string]frame{
		"channel": {"channel": 1}, "slot": {"slotId": "unrelated-slot"}, "reason": {"reason": "cancelled"},
	} {
		t.Run(name, func(t *testing.T) {
			p, x := newStreamPeer(t, pair{10, 100}, false)
			p.batch(x, pair{3, 26})
			p.event(pauseB)
			p.accept()
			p.reply(p.rpc("devices.get"), devices(stereoSlot))
			p.accept()
			q := p.clears()
			p.reply(q[1], frame{})
			p.accept()
			p.reply(q[0], bad)
			p.accept()
			p.zero(false) // one final cleanup, not a proof
			p.reply(q[0], frame{})
			p.accept()
			p.c.ApplyBefore(x, time.Now().Add(time.Second), p.c.Status().Epoch, false, true)
			p.silentWatch()
			if s := p.c.Status(); s.State != "blocked" || !strings.Contains(s.Diagnostic, "bad-reply") || p.writer.timedOut(time.Now().Add(2*v4Timeout)) {
				t.Fatal("bad clear advanced proof or left a pending RPC", s.Diagnostic)
			}
		})
	}
}

func TestV4IgnoresUnrelatedMalformedResponses(t *testing.T) {
	p := socket(t, 4)
	p.reply(p.attach(), devices(slot))
	p.zero(true)
	get := p.rpc("devices.get")
	for client, id := range map[string]string{"other": get.Data.ReqID, p.app: "unknown"} {
		p.write(frame{"type": "message", "clientId": client, "data": frame{"t": "resp", "reqId": id, "devices": "extension", "ev": 42, "result": devices(slot)}})
	}
	p.write(frame{"type": "ping"})
	p.read("pong")
	if s := p.c.Status(); s.State != "await-zero" || s.ZeroConfirmed {
		t.Fatal("foreign result affected active GET", s.Message)
	}
	p.reply(get, devices(slot))
	p.start(sample())
	p.prove(slot)
	f := p.strength(45)
	p.write(frame{"type": "message", "clientId": "foreign", "data": frame{"t": "resp", "reqId": f.Data.ReqID, "devices": "extension", "error": "ignored"}})
	p.ack(f)
	p.ack(p.strength(45))
	if s := p.c.Status(); !s.Armed || s.Connections != 1 {
		t.Fatal("foreign stream reply revoked Start")
	}
}

func TestV4MalformedSnapshotWithChangedID(t *testing.T) {
	p := socket(t, 4)
	item := strings.Replace(slot, `"slotId"`, `"id":1,"slotId"`, 1)
	p.reply(p.attach(), devices(item))
	p.prove(item)
	p.start(sample())
	p.prove(item)
	p.ack(p.strength(45))
	bad := strings.NewReplacer(`"id":1`, `"id":29`, `"channelAStatus":0`, `"channelAStatus":"bad"`).Replace(item)
	p.event(`"ev":"devices.snapshot","devices":[` + bad + `]`)
	p.blocked() // checks the wire: no command on a slot whose owner may have changed
}

func TestV4DelayedOperationAndDuplicate(t *testing.T) {
	p := socket(t, 4)
	p.reply(p.attach(), devices(slot))
	p.prove(slot)
	p.start(sample())
	p.prove(slot)
	old := p.strength(45)
	last := p.strength(45)
	p.reply(old, frame{"type": 4, "reason": "replaced"})
	p.c.Stop()
	p.zero(true)
	if p.c.Start() == nil {
		t.Fatal("rearmed during reset")
	}
	p.reply(last, frame{"type": 4, "reason": "cleared"})
	p.reply(p.rpc("devices.get"), devices(slot))
	p.wait(func(s Status) bool { return s.Ready && !s.Armed })
	p.ack(last) // unsolicited duplicate must not revive an old operation
	p.write(frame{"type": "ping"})
	p.read("pong")
	if s := p.c.Status(); s.Armed || !s.Connected || !s.ZeroConfirmed {
		t.Fatal("duplicate altered the session")
	}
}

func TestV4SessionFromLobby(t *testing.T) {
	p := socket(t, 4)
	p.reply(p.attach(), devices(slot))
	p.SetReadDeadline(time.Now().Add(8 * time.Second))
	p.prove(slot)
	x := sample()
	x.Phase, x.Round, x.Current, x.Max = "idle", 0, 0, 0
	p.start(x)
	p.prove(slot)
	held := func() {
		t.Helper()
		p.wait(func(s Status) bool { return s.Armed && s.Holding && s.Connected && s.SentA == 0 && !s.Ready })
		p.write(frame{"type": "heartbeat"})
		p.event(`"ev":"custom.action","action":42`)
		p.event(`"ev":"display.changed"`)
		p.write(frame{"type": "ping"})
		p.read("pong")
	}
	held()
	x.Phase, x.Round, x.Current, x.Max = "playing", 1, 5, 10
	p.c.Update(x)
	// Drop the first ACK, then deliver only the latest replacement ACKs.
	old := p.strength(45)
	for i := 0; i < 22; i++ {
		p.c.Update(x)
		p.ack(p.strength(45))
	}
	p.ack(old)
	x.Phase, x.Current, x.Max = "paused", 0, 0
	p.c.Update(x)
	p.prove(strings.Replace(slot, `"intensityA":0`, `"intensityA":45`, 1))
	get := p.rpc("devices.get")
	if s := p.c.Status(); !s.Holding || s.SentA != 0 || s.ZeroConfirmed {
		t.Fatal("stale zero accepted")
	}
	p.c.Update(x)
	p.reply(get, devices(slot))
	held()
	x.Phase, x.Current, x.Max = "playing", 5, 10
	p.c.Update(x)
	p.ack(p.strength(45))
	x.Phase = "win"
	p.c.Update(x)
	p.prove(slot)
	held()
	x.Phase, x.Round = "playing", 2
	p.c.Update(x)
	p.ack(p.strength(45))
	p.c.Stop()
	p.prove(slot)
	p.wait(func(s Status) bool { return s.ZeroConfirmed && !s.Armed && !s.Holding })
	x.Round++
	p.c.Update(x)
	p.write(frame{"type": "ping"})
	p.read("pong")
	if s := p.c.Status(); s.Armed || !s.Ready {
		t.Fatal("auto restart after Stop")
	}
}

func TestV4UnexpectedCancellation(t *testing.T) {
	for _, reason := range []string{"cleared", "replaced", "cancelled"} {
		for _, action := range []int{0, 4, 7} {
			t.Run(fmt.Sprintf("%s/t%d", reason, action), func(t *testing.T) {
				p := socket(t, 4)
				if action == 0 {
					p.enableWaves()
				}
				p.reply(p.attach(), devices(slot))
				p.prove(slot)
				x := sample()
				x.Config.Wave = action == 0
				p.start(x)
				var f wireFrame
				if action == 7 {
					q := p.zerosAfterClear()
					p.ack(q[0])
					f = q[1]
				} else {
					p.prove(slot)
					f = p.strength(45)
					if action == 0 {
						p.ack(f)
						f = p.wave()
					}
				}
				old := p.c.Status().Epoch
				p.reply(f, frame{"type": action, "reason": reason})
				p.ack(f) // late success cannot substitute for either new ACK
				if reason == "replaced" && action != 7 {
					awaitPong(p, func(f wireFrame) {
						if !isStreamFrame(f) {
							t.Fatal("stream replacement triggered cleanup")
						}
					})
					if s := p.c.Status(); !s.Armed || s.Epoch != old || s.StopReason != "" {
						t.Fatal("stream replacement revoked Start")
					}
					return
				}
				if action == 7 {
					p.blocked()
					if !strings.Contains(p.c.Status().StopReason, reason) || p.c.StartAt(old) == nil {
						t.Fatal("cancelled zero accepted")
					}
					return
				}
				p.zero(true)
				get := p.rpc("devices.get")
				if s := p.c.Status(); s.Armed || s.SentA != 0 || !s.Connected || s.ZeroConfirmed || s.Ready || !strings.Contains(s.StopReason, reason) || p.c.Start() == nil {
					t.Fatal("bad cancellation state", s.StopReason)
				}
				p.c.Update(x)
				p.reply(get, devices(slot))
				p.wait(func(s Status) bool { return s.Connected && !s.Armed && s.ZeroConfirmed && s.Ready })
				if p.c.StartAt(old) == nil {
					t.Fatal("stale start")
				}
				p.write(frame{"type": "ping"})
				p.read("pong")
				p.start(x)
				p.prove(slot)
				p.ack(p.strength(45))
			})
		}
	}
}

func TestV4CannotRecoverTwice(t *testing.T) {
	for _, reason := range []string{"cleared", "", "private-slot-name"} {
		t.Run(reason, func(t *testing.T) {
			p := socket(t, 4)
			p.reply(p.attach(), devices(slot))
			q := p.zerosAfterClear()
			p.reply(q[0], frame{"type": 7, "reason": "cancelled"})
			p.reply(q[1], frame{"type": 7, "reason": reason})
			p.blocked()
			if s := p.c.Status(); strings.Contains(s.Message+s.Diagnostic, "private-slot-name") || !strings.Contains(s.Diagnostic, "A t7 cancelled") {
				t.Fatal("first cancellation lost or untrusted text leaked")
			}
		})
	}
}

func TestV4ReversalWaitsForProof(t *testing.T) {
	p := socket(t, 4)
	raw := strings.Replace(slot, `"isMuted":true`, `"isMuted":false`, 1)
	p.reply(p.attach(), devices(raw))
	p.prove(raw)
	x := sample()
	x.Config.LimitA = 1
	x.Config.LimitB = 20
	p.start(x)
	p.prove(raw)
	p.ack(p.strength(1))
	p.ack(p.rpc("device.op"))
	x.Current = 1
	p.c.Update(x) // A rounds down to zero while B remains positive
	q := p.zerosAfterClear()
	x.Current = 5
	p.c.Update(x)
	p.ack(q[0])
	p.ack(q[1])
	get := p.rpc("devices.get")
	time.Sleep(120 * time.Millisecond)
	p.write(frame{"type": "ping"})
	p.read("pong")
	p.reply(get, devices(raw))
	p.wait(func(s Status) bool { return s.ZeroConfirmed && s.Armed })
	p.write(frame{"type": "ping"})
	p.read("pong")
	p.c.Update(x)
	p.ack(p.strength(1))
}

func TestV4RejectsLostIDInGet(t *testing.T) {
	for _, id := range []string{"null", "99", "missing"} {
		t.Run(id, func(t *testing.T) {
			p := socket(t, 4)
			item := strings.Replace(slot, `"slotId"`, `"id":1,"slotId"`, 1)
			p.reply(p.attach(), devices(item))
			p.prove(item)
			p.start(sample())
			answer := slot
			if id != "missing" {
				answer = strings.Replace(item, `"id":1`, `"id":`+id, 1)
			}
			p.prove(answer)
			p.blocked()
		})
	}
}

func TestV4SlotDisconnectOrMismatch(t *testing.T) {
	for _, patch := range []string{
		`"slotState":{"hasDevice":false},"props":{"channelAStatus":3}`,
		`"props":{"connectState":"disconnected"},"slotState":{"channelB":{"comfortLimit":{"overheat":true}}}`,
		`"props":{"intensityA":1.25}`,
		`"id":null`,
		`"id":99`,
		`"type":null`,
		`"props":{"channelBStatus":1}`,
		`"slotState":{"channelB":{"comfortLimit":{"overheat":true}}}`,
	} {
		t.Run(patch, func(t *testing.T) {
			p := socket(t, 4)
			p.attach()
			p.event(`"ev":"devices.snapshot","devices":[]`)
			item := strings.Replace(slot, `"slotId"`, `"id":1,"slotId"`, 1)
			p.event(`"ev":"devices.patch","added":[` + item + `]`)
			p.prove(item)
			p.start(sample())
			p.prove(item)
			p.ack(p.strength(45))
			p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","props":{"channelAStatus":2}}]`)
			p.event(`"ev":"slots.patch","slots":[{"slotId":"slot",` + patch + `}]`)
			if !strings.HasPrefix(patch, `"id"`) && !strings.HasPrefix(patch, `"type"`) {
				p.zero(false)
			}
			p.blocked()
			if s := p.c.Status(); s.Armed || s.Connected || s.Ready {
				t.Fatal("unsafe patch accepted")
			}
		})
	}
}

func TestCloseWhileActive(t *testing.T) {
	p := socket(t, 3)
	p.bind()
	p.start(sample())
	p.expect("strength-1+2+15")
	p.c.Close()
	p.legacyZero()
	p.read("break")
	if s := p.c.Status(); s.Armed || s.Connected || s.Ready || s.Server {
		t.Fatal("closed controller not reset")
	}
}
