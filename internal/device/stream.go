package device

import "time"

// V4 has no persistent positive setting here. Each channel has one desired
// level, a short lease and independent task endings, never a playback queue.
// The 25 ms watch services renewals; the 100 ms beat drives the optional wave.
const (
	renewAfter = 90 * time.Millisecond
	stagger    = 50 * time.Millisecond
)

type streamState struct {
	channels [2]channelStream
}

type channelStream struct {
	target      int
	sent, renew time.Time
	first       uint64 // a queued zero predating the first write isn't an interruption
}

// A fixed window for duplicate rejection and explicit interruptions only.
// No timer, level history, waiting or acknowledgement watermark. One entry
// survives an ordinary pause, never a new Start or transport.
type streamTag struct {
	seq, channel, action int
	order, cleared       uint64
}

func (p *phoneSession) tag(seq int) *streamTag {
	return &p.tags[seq%len(p.tags)]
}

func (p *phoneSession) sent(r request, sent wireStamp, args frame) {
	ch := &p.stream.channels[r.channel]
	*p.tag(r.seq) = streamTag{seq: r.seq, channel: r.channel, action: r.action, order: sent.order}
	if r.action == 4 {
		if ch.first == 0 {
			ch.first = sent.order
		}
		ch.target, ch.sent, ch.renew = args["v"].(int), sent.Time, sent.Add(renewAfter)
	}
}

// Freeze the deadline before the first positive write. Even if A is
// refreshed, a stalled write must not restart an expired B.
func (s *streamState) deadline(limit, sample time.Time) time.Time {
	if until := sample.Add(freshness); until.Before(limit) {
		limit = until
	}
	return s.leaseLimit(limit)
}

func (s *streamState) leaseLimit(limit time.Time) time.Time {
	for _, ch := range s.channels {
		if until := ch.sent.Add(tempDuration); ch.target != 0 && until.Before(limit) {
			limit = until
		}
	}
	return limit
}

func (s *streamState) expired(now time.Time) bool {
	for _, ch := range s.channels {
		if ch.target != 0 && now.Sub(ch.sent) >= tempDuration {
			return true
		}
	}
	return false
}

func (ch *channelStream) due(now time.Time) bool {
	return ch.target != 0 && !now.Before(ch.renew)
}

func (s *streamState) due(now time.Time) bool {
	return s.channels[0].due(now) || s.channels[1].due(now)
}

func (p *phoneSession) writeStream(now time.Time, values pair, wave bool) {
	s := &p.stream
	var send [2]bool
	for i, v := range values {
		ch := &s.channels[i]
		// A changed target never waits for a renewal or an old reply.
		send[i] = v > 0 && (v != ch.target || ch.due(now))
	}
	if values == (pair{}) || !send[0] && !send[1] && !wave {
		return
	}
	// Prioritize both levels over the optional wave. Keep simultaneous
	// changes adjacent, then separate unchanged renewals.
	write := func(i, action int, value any, duration int64) bool {
		return p.writeRPC("device.op", frame{"s": p.device.SlotID, "c": i, "t": action, "im": true, "v": value, "d": duration}, values)
	}
	for i, v := range values {
		if send[i] && !write(i, 4, v, tempDuration.Milliseconds()) {
			return
		}
	}
	if send[0] && send[1] {
		// Seed the offset only after a paired write. Keep the existing
		// ~150 ms first B interval rather than renewing A at ~50 ms.
		s.channels[1].renew = s.channels[1].renew.Add(stagger)
	}
	for i, v := range values {
		if wave && v > 0 && !write(i, 0, []string{beatFrame}, 100) {
			return
		}
	}
}
