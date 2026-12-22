package device

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type envelope struct {
	Type, ClientID, TargetID, Message string
}

func (p *phoneSession) legacy(kind, message string) {
	p.send(frame{"type": kind, "clientId": p.id, "targetId": p.app, "message": message})
}

// V3 reports changes, not periodic telemetry. Keep the last accepted pair
// until a report advances one or both channels to the outstanding target.
func (p *phoneSession) watchStrength(s *state) {
	if p.reported == (pair{s.SentA, s.SentB}) {
		p.awaitStrength = time.Time{}
		if !s.reset && !s.verified {
			s.Epoch++
			s.verified = true
			s.Message = "DG-LAB 3.0 подключён"
		}
	} else if p.awaitStrength.IsZero() {
		p.awaitStrength = time.Now().Add(replyTimeout)
	}
}

func (p *phoneSession) receiveV3(f envelope) bool {
	if f.ClientID != p.id || f.TargetID != p.app {
		return false
	}
	if !p.bound {
		if f.Type != "bind" || f.Message != "DGLAB" {
			return false
		}
		p.legacy("bind", "200")
		p.bound = true
		p.reported = unknown
		p.zero()
		p.awaitStrength = time.Now().Add(replyTimeout)
		p.c.link("Ожидание лимитов телефона", true, false, unknown)
		return true
	}
	if f.Type == "heartbeat" {
		return f.Message == "200"
	}
	if f.Type != "msg" {
		return false
	}
	if text, ok := strings.CutPrefix(f.Message, "feedback-"); ok {
		return len(text) == 1 && text[0] >= '0' && text[0] <= '9'
	}
	text, ok := strings.CutPrefix(f.Message, "strength-")
	parts := strings.Split(text, "+")
	if !ok || len(parts) != 4 {
		return false
	}
	var values [4]int
	for i, part := range parts {
		v, err := strconv.Atoi(part)
		if err != nil || v < 0 || v > 200 {
			return false
		}
		values[i] = v
	}
	next := pair{values[0], values[1]}
	caps := pair{values[2], values[3]}
	p.c.mu.Lock()
	defer p.c.mu.Unlock()
	s := &p.c.s
	sent := pair{s.SentA, s.SentB}
	for i, v := range next {
		// A two-channel write may be acknowledged in two reports. Only
		// channels that have not yet advanced can still show the old value.
		if v > caps[i] || v != sent[i] && (p.awaitStrength.IsZero() || v != p.reported[i]) {
			return false
		}
	}
	if next != sent && next == p.reported && s.verified {
		// An unchanged pair (notably 0+0 after a positive write) can be a
		// manual stop. Never replay a command to override the phone.
		return false
	}
	p.reported = next
	p.watchStrength(s)
	verified := s.verified
	message := "Проверка нулевого уровня"
	if verified {
		message = "DG-LAB 3.0 подключён"
	}
	p.c.linkLocked(message, true, verified, caps)
	return true
}

type request struct {
	method                         string
	channel, action, revision, seq int
	deadline                       time.Time
	order                          uint64
}

func (p *phoneSession) rpc(method string, args frame) {
	p.writeRPC(method, args, pair{})
}

func (p *phoneSession) writeRPC(method string, args frame, target pair) bool {
	p.seq++
	id := p.app + "-" + strconv.Itoa(p.seq) // unique even when reconnecting with the same QR
	req := request{method: method, revision: p.revision, seq: p.seq}
	data := frame{"t": "req", "reqId": id, "m": method}
	if args != nil {
		data["data"] = args
		req.channel, _ = args["c"].(int)
		req.action, _ = args["t"].(int)
	}
	// The reader can see a reply before WriteJSON returns. Use the start
	// of a successful write, never a future refresh chosen by select.
	stream := method == "device.op" && args["im"] == true
	sent := p.stamp()
	// The lock freezes the sample, not the current target. Even a wave
	// must still belong to this exact pair when its write starts.
	if stream && (p.c.s.checking || !sent.Before(p.batchDeadline) || target == (pair{}) || p.c.s.target(sent.Time) != target) {
		return false
	}
	p.send(frame{"type": "message", "clientId": p.app, "data": data})
	if p.err != nil {
		return false
	}
	if stream {
		p.sent(req, sent, args)
		return true
	}
	if method == "device.op.clear" {
		p.cleared[req.channel] = sent
	}
	req.order, req.deadline = sent.order, sent.Add(v4Timeout)
	if method == "devices.get" && p.bound && !p.proving {
		req.deadline = p.stream.leaseLimit(req.deadline)
	}
	p.pending[id] = req
	return true
}

type channelState struct {
	IntensityMax *float64
	IsMuted      *bool
	ComfortLimit *struct{ Overheat *bool }
}

func (ch *channelState) overheat() *bool {
	if ch == nil || ch.ComfortLimit == nil {
		return nil
	}
	return ch.ComfortLimit.Overheat
}

func (ch *channelState) cap() int {
	if ch == nil || ch.IsMuted == nil || ch.IntensityMax == nil || *ch.IntensityMax < 0 {
		return -1
	}
	if *ch.IsMuted {
		return 0
	}
	return int(min(200, *ch.IntensityMax))
}

// Pointers distinguish zero from missing fields, including null in a patch.
type coyote struct {
	ID           *int
	SlotID, Type string
	Props        *struct {
		ConnectState                   *string
		ChannelAStatus, ChannelBStatus *int
		IntensityA, IntensityB         *float64
	}
	SlotState *struct {
		HasDevice          *bool
		ChannelA, ChannelB *channelState
	}
}

// Only fields used for identity, health, limits or levels can invalidate a
// pending zero GET. Presence matters even for null or an unchanged reading:
// the older snapshot must not overwrite it.
type present bool

func (v *present) UnmarshalJSON([]byte) error {
	*v = true
	return nil
}

// null clears an entire branch and must invalidate a GET even while the
// slot is offline. A display-only update inside that branch need not.
type patchBlock[T comparable] struct {
	null   bool
	fields T
}

func (v *patchBlock[T]) UnmarshalJSON(b []byte) error {
	v.null = string(b) == "null"
	return json.Unmarshal(b, &v.fields)
}

type safetyPatch struct {
	ID, Type present
	Props    patchBlock[struct {
		ConnectState, ChannelAStatus, ChannelBStatus present
		IntensityA, IntensityB                       present
	}]
	SlotState patchBlock[struct {
		HasDevice          present
		ChannelA, ChannelB patchBlock[struct {
			IntensityMax, IsMuted present
			ComfortLimit          patchBlock[struct{ Overheat present }]
		}]
	}]
}

func (d coyote) sameSlot(known coyote) bool {
	return d.SlotID == known.SlotID && (known.ID == nil || d.ID != nil && *d.ID == *known.ID)
}

func (d coyote) connected() bool {
	s, p := d.SlotState, d.Props
	return s != nil && s.HasDevice != nil && *s.HasDevice && p != nil && p.ConnectState != nil && *p.ConnectState == "connected"
}

// Only fixed descriptions may reach the UI/log. Never include a phone-supplied
// name, slot ID, error string or a raw frame. The bool allows passive waiting
// during discovery, never an exception to the device checks.
func (d coyote) block(ignoreOpen bool) (string, bool, string) {
	ss, pr := d.SlotState, d.Props
	switch {
	case d.SlotID == "":
		return "Нет идентификатора слота", false, "missing-slot"
	case d.Type != "COYOTE_030":
		return "Нужен Coyote 3.0", false, "device-type"
	}
	// An explicit fault or overheat takes precedence even if the same
	// report says Bluetooth went away or omits the other container.
	var status [2]*int
	var channels [2]*channelState
	if pr != nil {
		status = [2]*int{pr.ChannelAStatus, pr.ChannelBStatus}
	}
	if ss != nil {
		channels = [2]*channelState{ss.ChannelA, ss.ChannelB}
	}
	var wait, codes []string
	for i, ch := range channels {
		label := []string{"Канал A: ", "Канал B: "}[i]
		code := string("AB"[i]) + "-"
		v := status[i]
		heat := ch.overheat()
		switch {
		case heat != nil && *heat:
			return label + "перегрев", false, code + "overheat"
		case v == nil:
			wait = append(wait, label+"нет статуса выхода")
			codes = append(codes, code+"missing-status")
		case *v == 3:
			return label + "неисправность (3)", false, code + "fault"
		case *v == 4:
			return label + "выход заблокирован (4)", false, code + "blocked"
		case *v == 1 && !ignoreOpen:
			wait = append(wait, label+"разомкнутая цепь (1)")
			codes = append(codes, code+"open")
		case *v != 0 && *v != 1 && *v != 2:
			return label + "неизвестный статус выхода", false, code + "bad-status"
		case heat == nil:
			wait = append(wait, label+"нет данных о перегреве")
			codes = append(codes, code+"missing-heat")
		}
	}
	switch {
	case ss == nil || ss.HasDevice == nil:
		return "Нет данных Bluetooth (hasDevice)", true, "missing-device"
	case !*ss.HasDevice:
		return "Нет связи с Coyote по Bluetooth", true, "bluetooth-down"
	case pr == nil || pr.ConnectState == nil:
		return "Нет состояния Coyote (connectState)", true, "missing-state"
	case *pr.ConnectState != "connected":
		return "Coyote не подключён в приложении", true, "device-offline"
	}
	return strings.Join(wait, "; "), len(wait) != 0, strings.Join(codes, " ")
}

func (d coyote) zero() bool {
	p := d.Props
	return p != nil && p.IntensityA != nil && p.IntensityB != nil && *p.IntensityA == 0 && *p.IntensityB == 0
}

// With no output pending, only known nonzero levels can be manual input.
func (d coyote) manual() bool {
	p := d.Props
	return p != nil && p.IntensityA != nil && p.IntensityB != nil && !d.zero() &&
		validLevel(*p.IntensityA) && validLevel(*p.IntensityB)
}

func validLevel(v float64) bool { return v >= 0 && v <= 200 && v == float64(int(v)) }

const manualMessage = "Ненулевой уровень. Верните A и B к нулю в приложении"

func (d coyote) openMask() int {
	if d.Props == nil {
		return 0
	}
	mask := 0
	for i, v := range []*int{d.Props.ChannelAStatus, d.Props.ChannelBStatus} {
		if v != nil && *v == 1 {
			mask |= 1 << i
		}
	}
	return mask
}

// Build diagnostics only at transitions, never from untrusted free text.
func (p *phoneSession) diagnostic(code, source string, s *state, d coyote) string {
	var a, b, sa, sb = -1, -1, -1, -1
	if pr := d.Props; pr != nil {
		if pr.IntensityA != nil && validLevel(*pr.IntensityA) {
			a = int(*pr.IntensityA)
		}
		if pr.IntensityB != nil && validLevel(*pr.IntensityB) {
			b = int(*pr.IntensityB)
		}
		if pr.ChannelAStatus != nil {
			sa = min(9, max(-1, *pr.ChannelAStatus))
		}
		if pr.ChannelBStatus != nil {
			sb = min(9, max(-1, *pr.ChannelBStatus))
		}
	}
	caps := s.caps()
	msg := fmt.Sprintf("V4 %s source=%s phase=%s targetA=%d targetB=%d obsA=%d obsB=%d limitA=%d limitB=%d statusA=%d statusB=%d bluetooth=%t proof=%t ignored=%d",
		code, source, s.phase(pair{s.SentA, s.SentB}), s.SentA, s.SentB, a, b, caps[0], caps[1], sa, sb, d.connected(), p.proving, p.ignored)
	if p.proving {
		msg += p.proofReads
	}
	return msg
}

const reconnectMessage = "Проверка не удалась. Переподключите приложение"

// A protocol failure is not a WebSocket failure. End the whole affected
// transaction, invalidate the preview and never substitute another device.
func (p *phoneSession) block(code, message string, recoverable bool) bool {
	return p.blockAt(code, message, recoverable, "control", p.device)
}

func (p *phoneSession) blockAt(code, message string, recoverable bool, source string, d coyote) bool {
	p.c.mu.Lock()
	s := &p.c.s
	s.expire(time.Now())
	reason := "phone-protocol"
	if code == "proof-exhausted" || p.proving && code == "rpc-timeout" {
		reason = "phone-zero-timeout"
	}
	if s.Armed || s.Diagnostic == "" {
		s.Diagnostic = p.diagnostic(code, source, s, d)
	}
	s.stop(reason)
	s.Epoch++
	p.c.linkLocked(message, false, false, unknown)
	s.Waiting, s.State = s.Server, "blocked"
	p.c.mu.Unlock()

	// Never clear an ambiguous binding. A failed reset before both t7s
	// completed still owes one best-effort cleanup, not another proof.
	clear(p.pending)
	if p.bound && (p.stream.channels[0].target > 0 || p.stream.channels[1].target > 0 || p.outgoing != [2]uint64{}) {
		p.batchDeadline = time.Now().Add(writeTimeout)
		p.reset(0)
		p.reset(1)
		p.batchDeadline = time.Time{}
		clear(p.pending)
	}
	p.stream, p.outgoing = streamState{}, [2]uint64{}
	clear(p.tags[:])
	p.bound, p.active, p.proving = false, false, false
	p.retryZero, p.nextProbe = time.Time{}, time.Time{}
	p.probes = -2
	if recoverable && !p.rescued {
		p.probes, p.nextProbe = 3, time.Now().Add(v4Timeout)
	}
	return p.err == nil
}

func (p *phoneSession) ambiguous(code, message string) bool {
	p.bound = false
	return p.block(code, message, false)
}

func (p *phoneSession) probeSlot(now time.Time) {
	if p.nextProbe.IsZero() || now.Before(p.nextProbe) || len(p.pending) != 0 {
		return
	}
	if p.probes == 0 {
		p.probes, p.nextProbe = -1, time.Time{}
		p.c.mu.Lock()
		p.c.s.Message = reconnectMessage
		p.c.mu.Unlock()
		return
	}
	p.probes--
	p.nextProbe = now.Add(v4Timeout)
	p.rpc("devices.get", nil)
}

func (p *phoneSession) pollProof(now time.Time) {
	if !p.retryZero.IsZero() && !now.Before(p.retryZero) && now.Before(p.proofDeadline) {
		p.retryZero = time.Time{}
		p.rpc("devices.get", nil)
	}
}

// After the normal three reads, only a displaced 0/0 consistent with the
// latest observation can justify waiting longer on an armed session. Never
// repeat clear/t7, refresh the proof deadline, or accept a displaced reply.
const (
	quickRetries  = 2
	proofRechecks = 5 // after 0.5 s, then every second within the original deadline
)

func (p *phoneSession) scheduleProofRead(s *state, d coyote, stale bool) bool {
	result := "nonzero"
	if stale {
		result = "stale-nonzero"
		if d.zero() {
			result = "stale-zero"
		}
	}
	// Space-separated fields pass the Lua log filter without relaxing it.
	p.proofReads += fmt.Sprintf(" get%d=%s", p.retries+1, result)

	delay := tempDuration
	if p.retries >= quickRetries {
		if p.retries >= quickRetries+proofRechecks || !s.Armed || !stale || !d.zero() || !p.device.zero() {
			return false
		}
		delay = time.Second
		if p.retries == quickRetries {
			delay = 500 * time.Millisecond
			// Game/focus waits already require a new foreground challenge.
			// Other transitions must not replay a queued result on recovery.
			if !s.FocusWait {
				s.interrupt(true)
			}
			s.Diagnostic = p.diagnostic("proof-recheck", "get", s, d)
		}
	}
	p.retries++
	p.retryZero = time.Now().Add(delay)
	return true
}

func (d coyote) limits() pair {
	if d.SlotState == nil {
		return unknown
	}
	return pair{d.SlotState.ChannelA.cap(), d.SlotState.ChannelB.cap()}
}

// A new binding always starts at an explicitly readable zero. A slot lost
// during operation must return in a fresh GET, never just a patch.
func (p *phoneSession) discover(d coyote, fromGET bool) bool {
	reason, wait, code := d.block(p.ignoreOpen)
	if reason != "" && !wait {
		return p.block(code, reason, false)
	}
	if reason == "" {
		switch caps := d.limits(); {
		case caps[0] < 0 || caps[1] < 0:
			reason = "Нет достоверных лимитов A и B"
		case d.manual():
			reason = manualMessage
		case !d.zero():
			reason = "Нет достоверных уровней A и B"
		}
	}
	// Once the scheduled probes are spent, allow one final read on a
	// real Bluetooth return. Neither repeats nor later flaps refill it.
	if p.probes == -1 {
		if !p.rescued && !p.device.connected() && d.connected() {
			p.rescued, p.probes, p.nextProbe = true, 1, time.Now()
		}
		p.device = d
		return true
	}
	p.device = d
	if !p.nextProbe.IsZero() {
		if !fromGET || reason != "" {
			return true
		}
		p.rescued, p.nextProbe, p.probes = true, time.Time{}, 0
	}
	if reason != "" {
		return p.c.waitForSlot(reason)
	}
	p.bound = true
	p.zero()
	p.c.link("Проверка нулевого уровня", true, false, d.limits())
	return true
}

func (p *phoneSession) list(list []coyote, source string, stale bool, at wireStamp) bool {
	if source == "snapshot" && !p.bound && p.nextProbe.IsZero() {
		clear(p.pending)
	}
	if len(list) == 0 && list != nil && p.device.SlotID == "" {
		p.revision++
		return p.c.waitForSlot("Приложение не передало ни одного устройства")
	}
	if len(list) != 1 || p.device.SlotID != "" && !list[0].sameSlot(p.device) {
		code := "snapshot-topology"
		if source == "get" {
			code = "proof-slot"
		}
		return p.ambiguous(code, "Состав устройств изменился. Подключите один Coyote заново")
	}
	if !p.bound && stale {
		if reason, wait, code := list[0].block(p.ignoreOpen); reason != "" && !wait {
			return p.block(code, reason, false)
		}
		return true
	}
	p.revision++
	return p.observe(list[0], [2]bool{true, true}, at, source, stale)
}

func (p *phoneSession) receiveAt(b []byte, at wireStamp) bool {
	if !p.checkDeadlines(time.Now()) {
		return false
	}
	if !p.v4 {
		var legacy envelope
		return json.Unmarshal(b, &legacy) == nil && p.receiveV3(legacy)
	}
	// Route responses by session and ID before interpreting any payload.
	var f struct {
		Type, ClientID string
		Data           struct {
			T, ReqID      string
			Error, Result json.RawMessage
		}
	}
	if json.Unmarshal(b, &f) != nil {
		return p.ambiguous("invalid-json", "Неверный формат сообщения телефона")
	}
	d := f.Data
	switch f.Type {
	case "ping":
		p.send(frame{"type": "pong", "ts": time.Now().UnixMilli()})
		return true
	case "error", "break", "close", "idle_timeout", "client_disconnected", "controller_disconnected":
		p.problem = "Приложение завершило сеанс V4"
		return false
	case "message":
		if f.ClientID != "" && f.ClientID != p.app {
			if d.T == "resp" && d.ReqID != "" {
				p.ignored++
				return true
			}
			return p.ambiguous("client-mismatch", "Другой клиент V4")
		}
	case "":
		return p.block("missing-type", "Нет типа сообщения V4", false)
	default:
		return true
	}
	if p.probes == -2 {
		p.ignored++
		return true
	}
	r, known := p.pending[d.ReqID]
	tag := p.lookup(d.ReqID)
	failed := d.Error != nil && string(d.Error) != "null" && string(d.Error) != `""`
	if known || tag != nil {
		if tag != nil {
			r = request{method: "device.op", channel: tag.channel, action: tag.action, order: tag.order}
			tag.seq = 0 // consume even an unsuccessful reply
		} else {
			delete(p.pending, d.ReqID)
		}
		switch {
		case at.order <= r.order:
			return p.block("early-reply", "Ответ V4 получен до отправки запроса", false)
		case d.T != "resp":
			return p.block("bad-reply", "Некорректный ответ V4", false)
		case failed:
			return p.block("rpc-error", "Приложение вернуло ошибку RPC", false)
		default:
			return p.response(r, tag, d.Result, at)
		}
	}
	if d.T == "resp" && d.ReqID != "" {
		p.ignored++
		return true
	}
	var event struct {
		Data struct {
			Ev             string
			Devices, Added []coyote
			Removed        []string
			Slots          []json.RawMessage
		}
	}
	if json.Unmarshal(b, &event) != nil {
		// A type error in one field can mask a change of slot or device ID.
		return p.ambiguous("invalid-json", "Неверный формат события телефона")
	}
	e := event.Data
	if d.T == "ev" && !failed {
		switch e.Ev {
		case "devices.snapshot":
			return p.list(e.Devices, "snapshot", false, at)
		case "devices.patch":
			if e.Added != nil && e.Removed != nil && len(e.Removed) == 0 && len(e.Added) == 0 {
				return true
			}
			if p.device.SlotID == "" && p.revision > 0 && len(e.Removed) == 0 && len(e.Added) == 1 {
				return p.list(e.Added, "snapshot", false, at)
			}
			return p.ambiguous("topology-change", "Список устройств изменился. Подключите один слот заново")
		case "slots.patch":
			return p.patch(e.Slots, at)
		}
	}
	if e.Devices != nil || e.Slots != nil || e.Added != nil || e.Removed != nil {
		return p.ambiguous("unknown-rpc", "Неизвестный формат обновления устройств")
	}
	if failed || d.T == "" || d.T == "resp" || d.T == "error" || d.T == "ev" && e.Ev == "" ||
		strings.HasPrefix(e.Ev, "devices.") || strings.HasPrefix(e.Ev, "slots.") {
		return p.block("unknown-rpc", "Неизвестный тип сообщения V4", false)
	}
	p.ignored++
	return true
}

func (p *phoneSession) lookup(id string) *streamTag {
	n, ok := strings.CutPrefix(id, p.app+"-")
	if !ok {
		return nil
	}
	seq, err := strconv.Atoi(n)
	if err != nil || seq <= 0 || strconv.Itoa(seq) != n {
		return nil
	}
	tag := p.tag(seq)
	if tag.seq != seq {
		return nil
	}
	return tag
}

func (p *phoneSession) patch(slots []json.RawMessage, at wireStamp) bool {
	var selected json.RawMessage
	if slots == nil {
		return p.ambiguous("patch-count", "Нет списка слотов")
	}
	for _, raw := range slots {
		var key struct{ SlotID string }
		if json.Unmarshal(raw, &key) != nil || key.SlotID == "" || key.SlotID == p.device.SlotID && selected != nil {
			return p.ambiguous("patch-slot", "Неоднозначное обновление слота")
		}
		if key.SlotID == p.device.SlotID {
			selected = raw
		}
	}
	if selected == nil {
		p.ignored++
		return true
	}
	// Unmarshal reuses nested pointers. Merge on a private copy so a type
	// error cannot partially change the last accepted snapshot or its ID.
	var key safetyPatch
	var next coyote
	raw, _ := json.Marshal(p.device)
	if json.Unmarshal(raw, &next) != nil || json.Unmarshal(selected, &key) != nil {
		return p.ambiguous("patch-identity", "Неверный формат слота")
	}
	if key.Type {
		next.Type = ""
	} // explicit null cannot preserve the old string
	if json.Unmarshal(selected, &next) != nil ||
		!next.sameSlot(p.device) || next.Type != p.device.Type {
		return p.ambiguous("patch-identity", "Изменился идентификатор или формат слота")
	}
	if key == (safetyPatch{}) {
		p.ignored++
		return true
	}
	p.revision++
	changed := [2]bool{bool(key.Props.fields.IntensityA), bool(key.Props.fields.IntensityB)}
	return p.observe(next, changed, at, "patch", false)
}

// A patch is an observation, never an acknowledgement. Even a displaced
// GET can report a fault or lower the ceiling, but cannot prove a zero.
func (p *phoneSession) observe(d coyote, changed [2]bool, at wireStamp, source string, stale bool) bool {
	get := source == "get"
	if !p.bound {
		return p.discover(d, get)
	}
	if d.Type != p.device.Type {
		return p.ambiguous("device-type", "Изменился тип устройства")
	}
	if reason, wait, code := d.block(p.ignoreOpen); reason != "" {
		offline := code == "bluetooth-down" || code == "device-offline"
		if !stale {
			p.device = d
		}
		if wait && !offline && !p.proving && d.connected() && p.c.waitForSlot(reason) {
			p.bound = false
			return true
		}
		return p.blockAt(code, reason, offline, source, d)
	}
	caps := d.limits()
	if caps[0] < 0 || caps[1] < 0 {
		return p.blockAt("missing-limits", "Нет достоверных лимитов A и B", false, source, d)
	}
	if !d.zero() && !d.manual() {
		return p.blockAt("invalid-levels", "Нет достоверных уровней A и B", false, source, d)
	}
	if !p.proving && !d.zero() && p.c.waitForSlot(manualMessage) {
		p.device, p.bound = d, false
		return true
	}
	p.c.mu.Lock()
	s := &p.c.s
	s.expire(time.Now())
	if p.ignoreOpen && (p.device.openMask()&^d.openMask() != 0 || stale && p.device.openMask() != d.openMask()) {
		s.stop("contact-change")
		s.Epoch++
	}
	var zeros string
	for i, v := range [2]*float64{d.Props.IntensityA, d.Props.IntensityB} {
		if !changed[i] || !s.Armed {
			continue
		}
		first := p.stream.channels[i].first
		clearing := p.proving && at.order > p.cleared[i].order
		if p.proving {
			first = p.outgoing[i]
		}
		streaming := first != 0 && at.order > first && !clearing
		switch {
		case int(*v) > min(caps[i], s.caps()[i]):
			s.Diagnostic = p.diagnostic("above-limit", source, s, d)
			s.stop("phone-limits")
		case *v > 0 && !streaming && (!clearing || p.seenZero[i]):
			s.Diagnostic = p.diagnostic("nonzero-base", source, s, d)
			s.stop("phone-level")
		case *v == 0 && streaming:
			zeros += string("AB"[i])
		case *v == 0 && clearing && !stale:
			p.seenZero[i] = true
		}
	}
	// An unsolicited zero may be a delayed report from the last clear.
	// Freeze *both* streams before asking, without changing either lease or
	// the game clock. Only a fresh GET can contradict the report. A GET
	// displaced by another safety update gets only the two quick retries,
	// never more time than the earliest live t4.
	check := get && !p.proving
	read := false
	if s.Armed && check {
		switch {
		case stale && p.retries < quickRetries:
			p.retries++
			read = true
		case stale || zeros != "":
			s.interrupt(false)
		default:
			s.checking, s.Diagnostic = false, ""
			p.c.notify()
		}
	} else if zeros != "" && s.Armed && !s.verifyPlay && !s.checking {
		s.Diagnostic = p.diagnostic(zeros+"-unexpected-zero", source, s, d)
		if p.proving || s.boundary {
			s.interrupt(p.proving)
		} else {
			s.checking, read, p.retries = true, true, 0
		}
	}
	if !stale {
		p.device = d
	}
	if get && p.proving && !stale && d.zero() {
		if s.Armed && p.retries > quickRetries {
			s.Diagnostic = p.diagnostic("proof-confirmed", source, s, d)
		}
		p.proving = false
		// A stop racing the GET still wins. The current proof already
		// cleared both channels; no need to start a second transaction.
		p.active, s.reset, s.boundary = s.Armed, false, false
		s.nextTick = s.Armed
	}
	message := "DG-LAB 3.0 подключён"
	if p.proving || s.checking {
		message = "Ожидание нуля DG-LAB"
	}
	if !stale || s.Armed {
		p.c.phoneLocked(message, true, !p.proving, caps, stale)
	}
	exhausted := get && p.proving && !p.scheduleProofRead(s, d, stale)
	reset := s.reset || s.boundary
	p.c.mu.Unlock()
	if reset {
		p.output(false)
	} else if read {
		p.rpc("devices.get", nil)
	}
	if exhausted {
		return p.block("proof-exhausted", "Не удалось подтвердить нулевой уровень DG-LAB", true)
	}
	return true
}

// Only a successful reply can advance a stage. Failed and retired IDs
// never share a timeout or count as one of the two completed operations.
func (p *phoneSession) response(r request, tag *streamTag, raw json.RawMessage, at wireStamp) bool {
	bad := func() bool { return p.block("bad-reply", "Некорректный ответ V4: "+r.method, false) }
	switch r.method {
	case "devices.get":
		var result struct{ Devices []coyote }
		if json.Unmarshal(raw, &result) != nil || result.Devices == nil {
			return p.ambiguous("bad-reply", "Некорректный ответ V4: devices.get")
		}
		return p.list(result.Devices, "get", r.revision != p.revision, at)
	case "device.op.clear":
		var result map[string]json.RawMessage
		if json.Unmarshal(raw, &result) != nil || result == nil || len(result) != 0 {
			return bad()
		}
		if len(p.pending) == 0 {
			for i := range 2 {
				p.rpc("device.op", frame{"s": p.device.SlotID, "c": i, "t": 7, "v": 0})
			}
		}
		return true
	}
	var op struct {
		Type, Channel *int
		SlotID        *string
		Reason        string
	}
	if json.Unmarshal(raw, &op) != nil || op.Type == nil || *op.Type != r.action ||
		op.Channel != nil && *op.Channel != r.channel || op.SlotID != nil && *op.SlotID != p.device.SlotID {
		return bad()
	}
	switch op.Reason {
	case "completed":
		if tag == nil {
			if op.Channel == nil || op.SlotID == nil {
				return bad()
			}
			if len(p.pending) == 0 {
				p.outgoing = [2]uint64{}
				p.rpc("devices.get", nil)
			}
		}
		return true
	case "replaced":
		if tag != nil { // stream task endings are not control acknowledgements
			return true
		}
	case "cleared":
		if tag != nil && tag.cleared != 0 && at.order > tag.cleared {
			return true
		}
	case "cancelled":
	default:
		return bad()
	}
	code := fmt.Sprintf("%c t%d %s proof=%t", 'A'+r.channel, r.action, op.Reason, p.proving)
	p.c.mu.Lock()
	s := &p.c.s
	s.expire(time.Now())
	if s.Armed || s.Diagnostic == "" {
		s.Diagnostic = p.diagnostic(code, "rpc", s, p.device)
	}
	s.stop("V4 " + code)
	p.c.mu.Unlock()
	if tag == nil {
		return p.block(code, "Отмена V4 · Переподключите приложение", false)
	}
	p.output(false)
	return true
}
