package device

import "time"

type waitCause uint8

const (
	lostFocus waitCause = iota
	missingIPC
	missingGame
)

func (s *state) resumable(x Sample) bool {
	return x.Phase == "playing" && x.Round > s.finished || x.Phase == "idle"
}

// One uninterrupted wait needs one zero proof, regardless of how many
// symptoms the poller sees. Never refresh the sample or restart a proof.
func (s *state) waitForGame(since time.Time, cause waitCause) {
	if !s.FocusWait {
		s.FocusWait, s.waitSince = true, since
		s.Epoch++ // invalidate even a preview or a return tick already in flight
		if s.Armed {
			s.hold()
			s.boundary = s.verified // share a proof already in progress
		}
	}
	if s.Armed {
		s.IPCWait = s.IPCWait || cause == missingIPC
		s.GameWait = s.GameWait || cause == missingGame
	}
}

// ObserveGap latches zero even if a missed turn is noticed before the
// independent writer watchdog. Neither path grants permission.
func (c *Controller) ObserveGap() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := &c.s
	if !s.Armed || !s.Server || !s.v4 || s.CheckOnly {
		return false
	}
	s.waitForGame(s.updated, missingIPC)
	if s.boundary {
		c.notify()
	}
	return true
}

// ObserveFocus never releases a hold or updates the sample clock.
func (c *Controller) ObserveFocus() {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := &c.s
	if !s.Server || !s.v4 || s.CheckOnly || s.FocusWait {
		return
	}
	s.waitForGame(time.Now(), lostFocus)
	if s.reset || s.boundary {
		c.notify()
	}
}

// Called only for a tick answering a challenge issued after foreground was
// observed. Proof completion changes Epoch; an older tick cannot unlock it.
func (s *state) returnToGame(next Sample, now time.Time, epoch uint64) {
	// A foreground no-data tick can clear a disarmed focus latch (e.g.
	// after F8). It can never release an armed wait or authorize output.
	if epoch != s.Epoch || s.updated != now || s.current != next || !next.validFrame() || s.Armed && (!s.verified ||
		s.boundary || s.reset || s.SentA != 0 || s.SentB != 0 || !s.resumable(next) || s.verifyPlay && next.Phase != "playing") {
		return
	}
	s.FocusWait, s.IPCWait, s.GameWait = false, false, false
	s.nextTick, s.verifyPlay = false, false
	s.Holding = s.Armed && next.Phase == "idle"
	s.Epoch++
}
