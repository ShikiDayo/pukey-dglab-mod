// Package device owns one local DG-LAB socket and its volatile output permission.
package device

import (
	"crypto/rand"
	"errors"
	"math"
	"sync"
	"time"
)

type Config struct {
	LimitA, LimitB, ScaleMax int
	Manual, Wave             bool
	Loss                     string
	Duration, Interval       int // seconds, milliseconds
	Low, High                int // percent
}

type Sample struct {
	Session      string
	Round        int
	Phase        string
	Current, Max int
	Config       Config
}

type Status struct {
	Server, Connected, Armed, Ready   bool
	CheckOnly, ZeroConfirmed, Waiting bool
	IgnoreOpen, Holding, FocusWait    bool
	IPCWait, GameWait, WaitWarning    bool      // reasons under FocusWait / wait longer than two seconds
	WaitNotice                        time.Time // local bridge wake-up; never a sample timestamp
	Message, QR, StopReason           string
	State                             string // V4 output phase, separate from the click and transport
	PhoneA, PhoneB, SentA, SentB      int
	CapA, CapB                        int // effective preview caps; PhoneA/B remain live readings
	Seconds                           float64
	Epoch                             uint64
	Connections                       uint64 // transport sessions since bridge launch
	Diagnostic                        string
}

type pair [2]int

var unknown = pair{-1, -1}

const freshness = 450 * time.Millisecond

func (s Sample) valid() bool {
	return s.Phase != "unknown" && s.validFrame()
}

// An explicit no-data marker is a valid IPC frame, never a measurement.
func (s Sample) validFrame() bool {
	c := s.Config
	var scale bool
	switch s.Phase {
	case "playing", "loss", "gameover", "win", "draw":
		scale = s.Round > 0 && s.Current >= 0 && s.Max > 0
	case "idle", "paused", "unknown":
		scale = s.Round >= 0 && s.Current == 0 && s.Max == 0
	case "postloss", "settling", "finished":
		scale = s.Round > 0 && s.Current == 0 && s.Max == 0 // continuation only, no intensity input
	}
	return s.Session != "" && scale &&
		c.LimitA >= 0 && c.LimitA <= 200 && c.LimitB >= 0 && c.LimitB <= 200 &&
		c.ScaleMax >= 1 && c.ScaleMax <= 9999 &&
		(c.Loss == "off" || c.Loss == "each" || c.Loss == "gameover") &&
		c.Duration >= 1 && c.Duration <= 30 && c.Interval >= 200 && c.Interval <= 2000 &&
		c.Low >= 0 && c.Low <= c.High && c.High <= 100
}

func (s Sample) terminal() bool {
	switch s.Phase {
	case "loss", "gameover", "postloss", "win", "draw", "idle", "settling", "finished":
		return true
	}
	return false
}

type state struct {
	Status
	current          Sample
	ceiling          pair // V4 permission, non-increasing from Start until Stop
	updated, pattern time.Time
	waitSince        time.Time // informational only; never a source of freshness
	finished         int       // highest terminal round observed in this session
	verified, reset  bool      // zero confirmed; stop still to be processed by the writer
	v4               bool      // listener policy, mirrored under the same lock as sample updates
	boundary         bool      // mandatory zero, even if a new round follows immediately
	nextTick         bool      // a proof cannot replay the sample it interrupted
	verifyPlay       bool      // an unexpected zero also requires a foreground playing tick
	checking         bool      // no stream writes until a disputed reading is resolved
	gameOver         bool      // remember the terminal stage across postloss samples
}

func (s *state) caps() pair {
	c := s.current.Config
	levels := pair{max(0, min(c.LimitA, s.PhoneA)), max(0, min(c.LimitB, s.PhoneB))}
	if s.v4 && s.Armed {
		for i := range levels {
			levels[i] = min(levels[i], s.ceiling[i])
		}
	}
	return levels
}

func (s *state) ready(now time.Time) bool {
	x := s.current
	return s.Server && !s.CheckOnly && s.Connected && s.verified && !s.reset && !s.Armed && !s.FocusWait &&
		x.validFrame() && (s.v4 || s.resumable(x)) &&
		now.Sub(s.updated) < freshness && s.caps() != (pair{})
}

func (s *state) stop(reason string) {
	if s.Armed {
		s.StopReason = reason
		s.Epoch++
		s.Armed, s.verified, s.reset = false, false, true
		s.IPCWait, s.GameWait = false, false // FocusWait still blocks clicks until a foreground tick
		s.ceiling = pair{}
		s.boundary, s.gameOver, s.Holding = false, false, false
		s.nextTick, s.verifyPlay, s.checking = false, false, false
		s.pattern = time.Time{}
	}
}

// A normal game boundary may retain the click, never the level or timer.
// Faults and explicit stops always use stop() instead.
func (s *state) hold() {
	if s.Armed && !s.Holding {
		s.Holding, s.boundary, s.gameOver = true, true, false
		s.pattern = time.Time{}
	}
}

// A confirmed or unresolved device interruption cancels the result. A
// subsequent zero proof alone is not permission to replay the old level.
func (s *state) interrupt(proving bool) {
	s.hold()
	s.checking, s.verifyPlay, s.boundary = false, true, !proving
	s.Epoch++
}

func (s *state) expire(now time.Time) {
	if !s.Armed || s.FocusWait {
		return
	}
	if now.Sub(s.updated) >= freshness {
		if s.v4 {
			s.waitForGame(s.updated, missingIPC)
		} else {
			s.stop("sample-timeout")
		}
	} else if !s.pattern.IsZero() && now.Sub(s.pattern) >= s.duration() {
		s.hold()
	}
}

func (s *state) duration() time.Duration {
	return time.Duration(s.current.Config.Duration) * time.Second
}

func (s *state) update(next Sample, now time.Time) {
	// Even if the ticker was delayed, a late sample may not bridge a data gap.
	s.expire(now)
	prev := s.current
	if s.Armed && s.v4 && !s.CheckOnly && next.Phase == "unknown" && next.Current == 0 && next.Max == 0 &&
		next.Session == prev.Session && next.Config == prev.Config && (next.Round == 0 || next.Round >= prev.Round) {
		s.waitForGame(now, missingGame)
		return // not a measurement: preserve the last round and sample clock
	}
	if s.FocusWait && (!next.valid() || next.Session != prev.Session || next.Config != prev.Config || next.Round < prev.Round) {
		s.stop("focus-lost")
	}
	// A timely V4 preview remains usable across game changes, including
	// missing data. A gap or a change to the actual permission still retires
	// the click. A post-proof foreground tick may itself start a new round.
	gameChanged := next.Round != prev.Round || next.Phase != prev.Phase
	if next.Session != prev.Session || next.Config != prev.Config || next.validFrame() != prev.validFrame() ||
		!s.FocusWait && (now.Sub(s.updated) >= freshness || gameChanged && (!s.v4 || s.Armed)) {
		s.Epoch++
	}
	s.current, s.updated = next, now
	if next.Session != prev.Session {
		s.finished = 0
		s.stop("session-change")
	}
	if next.terminal() {
		s.finished = max(s.finished, next.Round)
	}
	if !s.Armed || s.FocusWait {
		return
	}
	// Only reductions are live-editable. Compare all other fields exactly.
	c := next.Config
	allowed := prev.Config
	allowed.LimitA = min(allowed.LimitA, c.LimitA)
	allowed.LimitB = min(allowed.LimitB, c.LimitB)
	switch {
	case !next.valid():
		s.stop("invalid-sample")
	case next.Round < prev.Round:
		s.stop("round-reversal")
	case c != allowed || s.caps() == (pair{}):
		s.stop("settings-or-limits")
	}
	if !s.Armed {
		return
	}
	if next.Round != prev.Round {
		s.hold()
	}
	switch next.Phase {
	case "paused", "idle", "win", "draw", "finished":
		s.hold()
	case "settling":
		if prev.Phase == "playing" && !s.Holding {
			s.boundary = true
		} else if prev.Phase != "settling" {
			s.hold()
		}
	case "playing":
		if next.Round <= s.finished {
			s.hold()
		} else if !s.verifyPlay {
			s.Holding = false
		}
	case "postloss":
		// A cutscene can neither start output nor extend the original deadline.
		if s.pattern.IsZero() {
			s.hold()
		}
	case "loss", "gameover":
		if s.Holding {
			return // no observed play since the last reset; never replay a loss
		}
		s.gameOver = s.gameOver || next.Phase == "gameover"
		if s.gameOver && next.Phase == "loss" {
			s.stop("result-reversal")
		} else if c.Loss == "off" {
			s.hold()
		} else if c.Loss == "gameover" && next.Phase == "loss" && prev.Phase == "playing" {
			s.boundary = true // cannot be coalesced away by an immediate gameover
		} else if s.pattern.IsZero() && (c.Loss == "each" || next.Phase == "gameover") {
			s.pattern = now
		}
	default:
		s.stop("unknown-phase")
	}
}

func (s *state) target(now time.Time) pair {
	s.expire(now)
	if !s.Armed || !s.verified || s.Holding || s.boundary || s.FocusWait || s.nextTick {
		return pair{}
	}
	c := s.current.Config
	value, scale := s.current.Current, s.current.Max
	if c.Manual {
		scale = c.ScaleMax
	}
	if !s.pattern.IsZero() {
		value, scale = c.Low, 100
		if now.Sub(s.pattern)/(time.Duration(c.Interval)*time.Millisecond)%2 == 1 {
			value = c.High
		}
	} else if s.current.Phase != "playing" {
		return pair{} // waiting for an explicit gameover in this round
	}
	levels := s.caps()
	for i, cap := range levels {
		levels[i] = int(math.Round(float64(min(value, scale)) * float64(cap) / float64(scale)))
	}
	return levels
}

// Controller may be used concurrently. The writer gets a wake-up, never a queue
// of historical output commands. Only the socket owner can confirm a reset.
type Controller struct {
	pairing   [32]byte // two independent IDs, owned by this mod instance
	lifecycle sync.Mutex
	server    *server
	mu        sync.Mutex
	s         state
	wake      chan struct{}
}

func New() *Controller {
	var ids [32]byte
	if _, err := rand.Read(ids[:]); err != nil {
		panic("no pairing entropy")
	}
	return NewWithPairing(ids)
}

// NewWithPairing restores only the URL identities, never a socket or permission.
func NewWithPairing(ids [32]byte) *Controller {
	c := &Controller{pairing: ids, wake: make(chan struct{}, 1)}
	c.s.Status = Status{Message: "Сервер выключен", PhoneA: -1, PhoneB: -1}
	return c
}

func (c *Controller) notify() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// Update must only be called for newly received samples, never for a replay.
func (c *Controller) Update(next Sample) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.update(next, time.Now(), c.s.Epoch, false)
}

// ApplyBefore rechecks the IPC lease after waiting for any socket write. A
// blocked writer cannot turn a late frame into a fresh sample or a valid click.
func (c *Controller) ApplyBefore(next Sample, deadline time.Time, epoch uint64, start, foregroundTick bool) (fresh, started bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if !now.Before(deadline) {
		return false, false
	}
	if c.s.FocusWait {
		start = false // returning to the game and starting require separate turns
	}
	c.update(next, now, epoch, foregroundTick)
	if foregroundTick && c.s.FocusWait {
		// Install and validate the fresh sample under the hold *before*
		// releasing it. The pre-gap value is never eligible for output.
		c.s.returnToGame(next, now, epoch)
		c.notify()
	}
	return true, start && c.start(epoch, now) == nil
}

func (c *Controller) update(next Sample, now time.Time, epoch uint64, foreground bool) {
	s := &c.s
	prev := s.current
	// Compare the challenge *before* installing the sample: a legitimate
	// playing tick can itself change the phase, round and epoch.
	resume := s.nextTick && s.verified && epoch == s.Epoch && !s.boundary && !s.FocusWait && now.Sub(s.updated) < freshness &&
		(!s.verifyPlay || foreground && next.Phase == "playing" && next.Round > s.finished && next.Config == prev.Config)
	if resume {
		s.nextTick, s.verifyPlay = false, false
	}
	s.update(next, now)
	c.notifyChange(now, resume || prev.Phase != next.Phase || prev.Config != next.Config)
}

func (c *Controller) notifyChange(now time.Time, changed bool) {
	if c.s.v4 && c.s.Armed && c.s.verified {
		// A reduction needn't wait for the next renewal. Latch a crossing
		// through zero even if a rapid reversal coalesces the wake-ups.
		values := c.s.target(now)
		if c.s.Armed && (values[0] < c.s.SentA || values[1] < c.s.SentB) {
			if values[0] == 0 && c.s.SentA > 0 || values[1] == 0 && c.s.SentB > 0 {
				c.s.boundary = true
			}
			changed = true
		}
	}
	if c.s.reset || c.s.boundary || c.s.Armed && changed {
		c.notify()
	}
}

func (c *Controller) Start() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.start(c.s.Epoch, time.Now())
}

// StartAt consumes a click for a particular preview. Validation and arming
// share the lock with phone events, preventing a check/use race in the UI.
func (c *Controller) StartAt(epoch uint64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.start(epoch, time.Now())
}

func (c *Controller) start(epoch uint64, now time.Time) error {
	c.s.expire(now)
	if c.s.Epoch != epoch {
		return errors.New("данные изменились, проверьте лимиты и повторите старт")
	}
	if !c.s.ready(now) {
		return errors.New("проверьте подключение и лимиты")
	}
	if c.s.v4 {
		c.s.ceiling = c.s.caps() // capture even a muted channel as zero
		c.s.boundary = true      // no use of the preview proof for an armed transmission
	}
	c.s.Armed = true
	c.s.StopReason, c.s.Diagnostic = "", ""
	// A click on a result, or even a stale playing phase from a finished
	// round, is not observed play. Only a new eligible playing sample may
	// subsequently start output or authorize a loss pattern.
	x := c.s.current
	c.s.Holding = x.Phase != "playing" || x.Round <= c.s.finished
	if x.Phase == "unknown" {
		c.s.waitForGame(now, missingGame)
	}
	c.s.Epoch++
	c.notify()
	return nil
}

func (c *Controller) Stop() {
	c.StopBecause("stop")
}

// StopBecause records a local diagnostic code, never external packet text.
func (c *Controller) StopBecause(reason string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.s.Armed {
		c.s.Epoch++ // invalidate even a click still in flight
	}
	c.s.stop(reason)
	c.notify()
}

func (c *Controller) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	s := &c.s
	s.expire(now)
	if s.reset || s.boundary {
		c.notify()
	}
	out := s.Status
	if s.FocusWait && s.Armed {
		out.WaitNotice = s.waitSince.Add(2*time.Second + time.Nanosecond)
		out.WaitWarning = !now.Before(out.WaitNotice)
		if out.WaitWarning {
			out.WaitNotice = time.Time{}
		}
	}
	if s.Server && s.Connected {
		caps := s.caps()
		out.CapA, out.CapB = caps[0], caps[1]
	}
	out.Ready = s.ready(now)
	out.ZeroConfirmed = s.Server && s.Connected && s.verified && !s.reset && !s.Armed
	if s.v4 {
		out.State = s.phase(s.target(now))
		out.ZeroConfirmed = out.State == "ready" || out.State == "await-game" && s.SentA == 0 && s.SentB == 0
	}
	if !s.pattern.IsZero() {
		out.Seconds = (s.duration() - now.Sub(s.pattern)).Seconds()
	}
	return out
}

// Only active authorizes streaming. The writer also checks the command and
// sample deadlines for the entire batch while holding this same lock.
func (s *state) phase(target pair) string {
	switch {
	case !s.Server || !s.Connected && !s.Waiting:
		return "disconnected"
	case s.Waiting:
		return s.State // await-device or blocked
	case !s.verified || s.reset || s.boundary || s.checking:
		return "await-zero"
	case !s.Armed || s.CheckOnly:
		return "ready"
	case target == (pair{}):
		return "await-game"
	default:
		return "active"
	}
}

func (c *Controller) link(message string, connected, verified bool, phone pair) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.linkLocked(message, connected, verified, phone)
}

// Revoke readiness under the same lock as StartAt. If a click won the race
// or a stop still needs cleanup, the socket owner must reset and disconnect.
func (c *Controller) waitForSlot(message string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.s.Server || c.s.Armed || c.s.reset || c.s.SentA != 0 || c.s.SentB != 0 {
		return false
	}
	c.linkLocked(message, false, false, unknown)
	c.s.Waiting, c.s.State = true, "await-device"
	return true
}

func (c *Controller) linkLocked(message string, connected, verified bool, phone pair) {
	c.phoneLocked(message, connected, verified, phone, false)
}

func (c *Controller) phoneLocked(message string, connected, verified bool, phone pair, stale bool) {
	s := &c.s
	if !s.Server {
		// A draining WebSocket must not overwrite the listener failure.
		message, connected, verified, phone = s.Message, false, false, unknown
	}
	linkChanged := s.Connected != connected || s.verified != verified
	legacyChange := !s.v4 && (s.PhoneA != phone[0] || s.PhoneB != phone[1])
	before := s.caps()
	s.Message, s.Connected, s.verified, s.Waiting, s.State = message, connected, verified, false, ""
	if !stale {
		s.PhoneA, s.PhoneB = phone[0], phone[1]
	}
	after := s.caps()
	if stale {
		after = pair{min(after[0], phone[0]), min(after[1], phone[1])}
	}
	if linkChanged || legacyChange || before != after {
		s.Epoch++ // V4: a change above the preview cap cannot change a click
	}
	if s.v4 && s.Armed {
		// Remember reductions even across a pause, a zero proof, or a rapid
		// unmute before the writer next wakes. Only a new Start may raise it.
		s.ceiling = after
	}
	if !connected {
		s.stop("phone-disconnected")
	} else if s.FocusWait && before != after {
		s.stop("phone-limits")
	} else if after == (pair{}) || after[0] > before[0] || after[1] > before[1] {
		s.stop("phone-limits")
	}
	if !connected {
		s.reset = false
		s.SentA, s.SentB = 0, 0
	}
	if s.reset || s.Armed && before != after {
		c.notifyChange(time.Now(), true)
	}
}
