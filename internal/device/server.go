package device

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

type server struct {
	c              *Controller
	id             string
	v4, ignoreOpen bool
	// Custom wave output is suspended. No mod listener grants this
	// capability, even for an old IPC frame with Config.Wave set.
	customWaves  bool
	http         *http.Server
	listener     net.Listener
	done, served chan struct{}
	session      sync.Mutex // includes upgrade, final zero and reader shutdown
}

func socketID(v4 bool) string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return formatID(b, v4)
}

func formatID(b [16]byte, v4 bool) string {
	if v4 {
		return fmt.Sprintf("%x", b)
	}
	b[6], b[8] = b[6]&15|64, b[8]&63|128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func (c *Controller) Open(ip string, port int, protocol int) error {
	return c.open(ip, port, protocol, false, false)
}

// OpenV4 pins the optional code-1 policy for the lifetime of the normal socket.
func (c *Controller) OpenV4(ip string, port int, ignoreOpen bool) error {
	return c.open(ip, port, 4, false, ignoreOpen)
}

// OpenCheck pins a V4 listener to pairing and reset only, across reconnects.
// Changing to normal operation requires closing it and a new connection.
func (c *Controller) OpenCheck(ip string, port int) error {
	return c.open(ip, port, 4, true, false)
}

func (c *Controller) open(ip string, port, protocol int, checkOnly, ignoreOpen bool) error {
	c.lifecycle.Lock()
	defer c.lifecycle.Unlock()
	if c.server != nil {
		if c.Status().Server {
			return errors.New("сначала закройте текущий сервер")
		}
		c.closeLocked() // join the failed listener and any hijacked session
	}
	a, err := netip.ParseAddr(ip)
	if err != nil || !a.Is4() || !(a.IsLoopback() || a.IsGlobalUnicast() || a.IsLinkLocalUnicast()) {
		return errors.New("укажите локальный IPv4-адрес")
	}
	if port < 0 || port > 65535 || port == 0 && !a.IsLoopback() || protocol != 3 && protocol != 4 {
		return errors.New("недопустимый порт или версия протокола")
	}
	l, err := net.Listen("tcp4", net.JoinHostPort(ip, strconv.Itoa(port)))
	if err != nil {
		return err
	}
	id := formatID([16]byte(c.pairing[:16]), false)
	if protocol == 4 {
		id = formatID([16]byte(c.pairing[16:]), true)
	}
	s := &server{c: c, id: id, listener: l, v4: protocol == 4, ignoreOpen: ignoreOpen, done: make(chan struct{}), served: make(chan struct{})}
	c.server = s
	base := "ws://" + l.Addr().String()
	qr := "https://www.dungeon-lab.com/app-download.php#DGLAB-SOCKET#" + base + "/" + s.id
	if s.v4 {
		qr = "https://dungeon-lab.cn/s/?v=1&action=socket&url=" + url.QueryEscape(base+"/v4/?tid="+s.id)
	}
	s.http = &http.Server{Addr: l.Addr().String(), Handler: s, MaxHeaderBytes: 8192,
		ReadHeaderTimeout: 4 * time.Second, WriteTimeout: 4 * time.Second, IdleTimeout: 5 * time.Second}
	c.mu.Lock()
	c.resetStatus("Ожидание телефона")
	c.s.v4 = s.v4
	c.s.Server, c.s.CheckOnly, c.s.IgnoreOpen, c.s.QR = true, checkOnly, ignoreOpen, qr
	c.mu.Unlock()
	go func() {
		defer close(s.served)
		if err := s.http.Serve(s.listener); !errors.Is(err, http.ErrServerClosed) {
			c.mu.Lock()
			c.s.stop("listener-error")
			c.s.Epoch++
			c.s.Server, c.s.QR = false, ""
			c.s.Message = "Ошибка слушателя. Откройте сервер заново"
			c.mu.Unlock()
			close(s.done)
		}
	}()
	return nil
}

func (c *Controller) Close() {
	c.lifecycle.Lock()
	defer c.lifecycle.Unlock()
	c.closeLocked()
}

// Keep the first cause visible through transport changes, until Start succeeds.
func (c *Controller) resetStatus(message string) {
	c.s.Status = Status{Epoch: c.s.Epoch + 1, Message: message, PhoneA: -1, PhoneB: -1,
		StopReason: c.s.StopReason, Diagnostic: c.s.Diagnostic, Connections: c.s.Connections}
	c.s.reset, c.s.verified = false, false
}

func (c *Controller) closeLocked() {
	s := c.server
	if s == nil {
		return
	}
	c.mu.Lock()
	c.s.Server = false
	c.s.stop("close")
	c.mu.Unlock()
	s.http.Close()
	<-s.served
	select {
	case <-s.done:
	default:
		close(s.done)
	}
	// HTTP shutdown alone does not close hijacked WebSockets.
	s.session.Lock()
	defer s.session.Unlock()
	c.server = nil
	c.mu.Lock()
	c.resetStatus("Сервер выключен")
	c.mu.Unlock()
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	valid := path == "/" || path == "/"+s.id // V3 also authenticates both IDs during bind
	if s.v4 {
		valid = (path == "/v4/" || path == "/v4") && r.URL.RawQuery == "tid="+s.id
	}
	if !valid || r.Host != s.http.Addr {
		http.NotFound(w, r)
		return
	}
	if !s.session.TryLock() {
		http.Error(w, "busy", http.StatusConflict)
		return
	}
	defer s.session.Unlock()
	select {
	case <-s.done:
		return
	default:
	}
	up := websocket.Upgrader{HandshakeTimeout: 2 * time.Second} // default origin check
	ws, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	p := &phoneSession{server: s, ws: ws, app: socketID(s.v4), pending: make(map[string]request)}
	s.c.mu.Lock()
	s.c.s.Connections++
	s.c.mu.Unlock()
	p.run()
}

type frame map[string]any

type phoneSession struct {
	*server
	wireOrder     atomic.Uint64
	ws            *websocket.Conn
	app           string
	err           error // Gorilla writes cannot be retried after failure
	bound, active bool
	batchDeadline time.Time
	// V4
	device                   coyote
	stream                   streamState
	tags                     [256]streamTag
	cleared                  [2]wireStamp
	outgoing                 [2]uint64 // first t4 of the stream being cleared, for queued zeros
	seenZero                 [2]bool
	seq, ignored             int
	pending                  map[string]request // one GET or one stage of clear -> t7; never a stream
	proving                  bool
	revision                 int
	problem                  string
	proofDeadline, retryZero time.Time
	retries                  int
	proofReads               string // bounded trace of rejected GETs, no peer-provided text
	probes                   int    // passive discovery after a failure; negative = reconnect required
	nextProbe                time.Time
	rescued                  bool // one fresh proof after losing the binding, until manual Start
	// V3
	reported      pair
	awaitStrength time.Time
}

const (
	writeTimeout = 150 * time.Millisecond
	replyTimeout = 800 * time.Millisecond
	v4Timeout    = 2 * time.Second
	proofTimeout = 6 * time.Second // entire V4 zero proof, not an individual RPC
	maxPending   = 2               // two clears or two t7s; never a temporary operation
	tempDuration = 250 * time.Millisecond
	beatFrame    = "0a0a0a0a64646464"
)

// Completed reads and V4 RPC write starts share one order for the life of
// this connection, across pauses and proofs. A clock tick can span multiple
// frames (notably on Windows); only durations use the timestamp.
type wireStamp struct {
	time.Time
	order uint64
}

func (p *phoneSession) stamp() wireStamp {
	order := p.wireOrder.Add(1)
	return wireStamp{Time: time.Now(), order: order}
}

func (p *phoneSession) send(f frame) {
	if p.err == nil {
		deadline := p.batchDeadline
		if deadline.IsZero() {
			deadline = time.Now().Add(writeTimeout)
		}
		p.ws.SetWriteDeadline(deadline)
		p.err = p.ws.WriteJSON(f)
	}
}

func (p *phoneSession) run() {
	if p.v4 {
		p.c.waitForSlot("Подключение телефона…")
	} else {
		p.c.link("Подключение телефона…", false, false, unknown)
	}
	ws := p.ws
	ws.SetReadLimit(64 << 10)
	pingEvery := 500 * time.Millisecond // legacy strength has no expiry
	if p.v4 {
		pingEvery = 2 * time.Second
	}
	refresh := func(string) error { return ws.SetReadDeadline(time.Now().Add(3 * pingEvery)) }
	refresh("")
	ws.SetPongHandler(refresh)
	type incoming struct {
		data []byte
		at   wireStamp
	}
	in := make(chan incoming)
	quit := make(chan struct{})
	var readProblem string // published by closing in
	go func() {
		defer close(in)
		for {
			kind, b, err := ws.ReadMessage()
			at := p.stamp() // before waiting for a busy writer
			if err != nil || kind != websocket.TextMessage {
				var netErr net.Error
				switch {
				case errors.As(err, &netErr) && netErr.Timeout():
					readProblem = "Тайм-аут WebSocket: нет pong"
					if p.v4 {
						readProblem = "Тайм-аут WebSocket: нет pong или данных"
					}
				case websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway):
					readProblem = "Приложение закрыло соединение"
				case err == nil:
					readProblem = "Нетекстовое сообщение WebSocket"
				default:
					readProblem = "Обрыв соединения WebSocket"
				}
				return
			}
			// Only the reader owns the transport deadline. A V4 data frame
			// proves liveness, never a successful RPC or a fresh game sample.
			if p.v4 {
				refresh("")
			}
			select {
			case in <- incoming{b, at}:
			case <-quit:
				return
			}
		}
	}()
	status := "Телефон отключён"
	receive := func(b incoming, ok bool) bool {
		if !ok {
			status = readProblem
			return false
		}
		if p.receiveAt(b.data, b.at) {
			return p.err == nil
		}
		p.c.StopBecause("phone-protocol")
		status = "Ошибка протокола или блокировка DG-LAB"
		if p.problem != "" {
			status = p.problem
		}
		return false
	}
	// select has no priority. Consume a waiting reader before a scheduled
	// batch without allowing a flood of patches to starve stops and timers.
	output := func(tick bool) bool {
		select {
		case b, ok := <-in:
			if !receive(b, ok) {
				return false
			}
		default:
		}
		p.output(tick)
		return true
	}
	defer func() {
		close(quit)
		p.c.link(status, false, false, unknown)
		p.batchDeadline = time.Now().Add(writeTimeout)
		clear(p.pending) // reserve the last writes for cleanup even after an RPC timeout
		if p.bound {
			// No more replies can be processed. Send both commands immediately.
			p.reset(0)
			p.reset(1)
		}
		if p.v4 {
			p.send(frame{"type": "controller_disconnected", "clientId": p.id})
		} else if p.bound {
			p.legacy("break", "209")
		}
		ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(1000, ""), time.Now().Add(writeTimeout))
		ws.Close()
		for range in {
		} // join the reader before accepting another session
	}()
	if p.v4 {
		p.send(frame{"type": "hello", "clientId": p.app})
		p.send(frame{"type": "controller_attached", "clientId": p.id})
		p.rpc("devices.get", nil)
	} else {
		p.send(frame{"type": "bind", "clientId": p.app, "targetId": "", "message": "targetId"})
	}
	tick := time.NewTicker(100 * time.Millisecond)
	watch := time.NewTicker(25 * time.Millisecond)
	ping := time.NewTicker(pingEvery)
	heart := time.NewTicker(30 * time.Second)
	bind := time.NewTimer(8 * time.Second)
	defer tick.Stop()
	defer watch.Stop()
	defer ping.Stop()
	defer heart.Stop()
	defer bind.Stop()
	for p.err == nil {
		if !p.checkDeadlines(time.Now()) {
			status = p.problem
			return
		}
		select {
		case <-p.done:
			return
		case <-bind.C:
			// An actual V4 device list (even empty) completes the app handshake.
			// Keep monitoring patches and heartbeats while Bluetooth initializes.
			if !p.bound && (!p.v4 || p.revision == 0) {
				status = "Телефон не завершил сопряжение"
				return
			}
		case <-ping.C:
			p.err = ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(writeTimeout))
			if p.v4 && !p.bound && p.nextProbe.IsZero() && p.probes == 0 && len(p.pending) == 0 {
				p.rpc("devices.get", nil) // handshake or initial Bluetooth discovery
			}
		case <-heart.C:
			if p.v4 {
				p.send(frame{"type": "heartbeat"})
			} else if p.bound {
				p.legacy("heartbeat", "200")
			}
		case b, ok := <-in:
			if !receive(b, ok) {
				return
			}
		case <-tick.C:
			if !output(true) {
				return
			}
		case <-watch.C:
			p.probeSlot(time.Now())
			p.pollProof(time.Now())
			p.c.mu.Lock()
			p.c.s.expire(time.Now())
			reset := p.c.s.reset || p.c.s.boundary
			p.c.mu.Unlock()
			if (reset || p.stream.due(time.Now())) && !output(false) {
				return
			}
		case <-p.c.wake:
			if !output(false) {
				return
			}
		}
	}
	status = "Ошибка записи в сокет телефона"
}

func (p *phoneSession) timedOut(now time.Time) bool {
	if p.proving && !now.Before(p.proofDeadline) {
		return true
	}
	if len(p.pending) > maxPending {
		return true
	}
	for _, req := range p.pending {
		if !now.Before(req.deadline) {
			return true
		}
	}
	return !p.awaitStrength.IsZero() && !now.Before(p.awaitStrength)
}

// Both the select loop and the receive path enforce the same deadline. A
// frame which lost that race may still carry a fault, never an old ACK.
func (p *phoneSession) checkDeadlines(now time.Time) bool {
	if !p.timedOut(now) {
		return true
	}
	if !p.v4 || len(p.pending) > maxPending {
		p.c.StopBecause("phone-timeout")
		p.problem = "Телефон не подтвердил команду"
		return false
	}
	if !p.bound {
		clear(p.pending) // one missing GET; do not renew any retry budget
		return true
	}
	if p.proving && !now.Before(p.proofDeadline) {
		return p.block("proof-exhausted", "Не удалось подтвердить нулевой уровень DG-LAB", true)
	}
	return p.block("rpc-timeout", "Телефон не подтвердил команду. Ожидание слота", true)
}

func (p *phoneSession) reset(i int) {
	if p.v4 {
		p.rpc("device.op.clear", frame{"s": p.device.SlotID, "c": i})
		p.rpc("device.op", frame{"s": p.device.SlotID, "c": i, "t": 7, "v": 0})
	} else {
		p.legacy("msg", fmt.Sprintf("strength-%d+2+0", i+1))
		p.legacy("msg", fmt.Sprintf("clear-%d", i+1))
	}
}

func (p *phoneSession) zero() {
	if p.v4 {
		clear(p.pending)
		p.proving = true
		p.proofDeadline = time.Now().Add(proofTimeout)
		p.retryZero, p.retries, p.seenZero = time.Time{}, 0, [2]bool{}
		p.proofReads = ""
		for i, ch := range p.stream.channels {
			p.outgoing[i] = ch.first
			p.rpc("device.op.clear", frame{"s": p.device.SlotID, "c": i})
		}
		for i := range p.tags {
			if tag := &p.tags[i]; tag.cleared == 0 {
				tag.cleared = p.cleared[tag.channel].order
			}
		}
		p.stream = streamState{}
		return
	}
	p.reset(0)
	p.reset(1)
}

// Serialize Stop/Update against a single bounded batch. No stale positive
// command can be written after Stop returns, even if the socket stalls.
func (p *phoneSession) output(tick bool) {
	if !p.bound {
		return
	}
	p.c.mu.Lock()
	defer p.c.mu.Unlock()
	now := time.Now()
	p.batchDeadline = now.Add(writeTimeout)
	defer func() { p.batchDeadline = time.Time{} }()
	s := &p.c.s
	s.expire(now)
	if p.timedOut(now) || !s.Server || s.CheckOnly {
		return
	}
	values := s.target(now)
	last := pair{s.SentA, s.SentB}
	if p.v4 && s.Armed && p.stream.expired(now) {
		// A stalled writer must not resume a lapsed task on fresh IPC.
		s.stop("phone-timeout")
		s.Diagnostic = p.diagnostic("lease-expired", "writer", s, p.device)
	}
	if !p.v4 && s.Armed && s.verified && !s.boundary && !p.awaitStrength.IsZero() {
		// One unconfirmed V3 change at a time, including partial reports.
		// Never leave a stale higher output while waiting for confirmation.
		if values[0] >= last[0] && values[1] >= last[1] {
			return
		}
		s.stop("legacy-unconfirmed")
	}
	// An individual channel falling to zero also needs a proof. Do not let
	// a rapid reversal start a new task while its reset is still in flight.
	if p.v4 && s.Armed && s.verified && (last[0] > 0 && values[0] == 0 || last[1] > 0 && values[1] == 0) {
		s.boundary = true
	}
	// Another game boundary at an already verified zero needs no new
	// commands. Never skip Start, Stop, a focus/IPC wait or a zero crossing.
	if p.v4 && p.active && s.Armed && s.boundary && s.verified && !s.reset && !s.FocusWait &&
		!p.proving && last == (pair{}) {
		s.boundary = false
		return
	}
	if s.reset || s.boundary || s.Armed && !p.active && p.v4 {
		if s.checking {
			s.interrupt(false) // a mandatory clear preempts an unresolved GET
		}
		if s.Armed && !p.active {
			p.rescued = false
			clear(p.tags[:])
		}
		p.active = s.Armed
		s.boundary = false
		if s.verified {
			s.Epoch++
		}
		s.reset, s.verified = false, false
		if !p.proving {
			old := p.stream
			p.zero()
			// Clearing A can itself delay B past the old lease.
			for i, ch := range old.channels {
				if s.Armed && ch.target > 0 && p.cleared[i].Sub(ch.sent) >= tempDuration {
					s.stop("phone-timeout")
					s.Diagnostic = p.diagnostic("lease-expired", "writer", s, p.device)
					s.reset, p.active = false, false
				}
			}
		}
		if !p.v4 && last != (pair{}) {
			p.reported = last // a confirmed old zero cannot confirm this reset
		}
		s.SentA, s.SentB = 0, 0
		s.Message = "Проверка нулевого уровня"
		if !p.v4 {
			p.watchStrength(s)
		}
		return
	}
	if !s.Armed || !s.verified || p.v4 && s.phase(values) != "active" {
		return
	}
	p.active = true
	wave := p.customWaves && tick && s.current.Config.Wave
	if p.v4 {
		p.batchDeadline = p.stream.deadline(p.batchDeadline, s.updated)
		if end := s.pattern.Add(s.duration()); !s.pattern.IsZero() && end.Before(p.batchDeadline) {
			p.batchDeadline = end
		}
		p.writeStream(now, values, wave)
		// On a partial batch, account only for completed writes. Revoke a
		// stalled batch unless the game has already requested its own zero.
		s.SentA, s.SentB = p.stream.channels[0].target, p.stream.channels[1].target
		if now := time.Now(); !now.Before(p.batchDeadline) {
			s.expire(now)
			if !s.boundary {
				s.stop("phone-timeout")
			}
			p.c.notify()
		} else if s.target(now) != values {
			// Use the same wake and zero-crossing latch as a new sample.
			p.c.notifyChange(now, true)
		}
	} else {
		for i, v := range values {
			if v == 0 && last[i] != 0 {
				p.reset(i)
			} else if v != last[i] {
				p.legacy("msg", fmt.Sprintf("strength-%d+2+%d", i+1, v))
			} else if v > 0 && values == last && wave {
				p.legacy("msg", fmt.Sprintf("clear-%d", i+1))
				p.legacy("msg", fmt.Sprintf(`pulse-%c:["%s"]`, 'A'+i, beatFrame))
			}
		}
	}
	if !p.v4 && p.err == nil {
		s.SentA, s.SentB = values[0], values[1]
		p.watchStrength(s)
	}
}
