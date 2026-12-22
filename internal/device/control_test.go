package device

import (
	"testing"
	"time"
)

func sample() Sample {
	return Sample{Session: "session", Round: 1, Phase: "playing", Current: 5, Max: 10,
		Config: Config{LimitA: 100, LimitB: 60, ScaleMax: 20, Loss: "each", Duration: 1, Interval: 500, Low: 50, High: 100}}
}

func armed(t *testing.T, now time.Time, x Sample) state {
	t.Helper()
	s := state{Status: Status{Server: true, Connected: true, PhoneA: 120, PhoneB: 120}, verified: true}
	s.update(x, now)
	if !s.ready(now) {
		t.Fatal("not ready")
	}
	s.ceiling = s.caps()
	s.Armed = true
	return s
}

func TestScale(t *testing.T) {
	for _, tc := range []struct {
		current, manual int
		phone, want     pair
	}{
		{5, 0, pair{100, 60}, pair{50, 30}},
		{7, 0, pair{100, 60}, pair{70, 42}},
		{5, 20, pair{100, 60}, pair{25, 15}},
		{7, 5, pair{100, 0}, pair{100, 0}},
		{5, 0, pair{40, 60}, pair{20, 30}},
		{5, 0, pair{-1, 9}, pair{0, 5}},
		{29, 100, pair{50, 0}, pair{15, 0}},
	} {
		x := sample()
		x.Current = tc.current
		if tc.manual > 0 {
			x.Config.Manual, x.Config.ScaleMax = true, tc.manual
		}
		now := time.Now()
		s := armed(t, now, x)
		s.PhoneA, s.PhoneB = tc.phone[0], tc.phone[1]
		if got := s.target(now); got != tc.want {
			t.Errorf("%+v: %v", tc, got)
		}
	}
}

func TestLossTransitions(t *testing.T) {
	for _, mode := range []string{"each", "gameover", "off"} {
		t.Run(mode, func(t *testing.T) {
			now := time.Now()
			x := sample()
			x.Config.Loss = mode
			s := armed(t, now, x)
			x.Phase = "loss"
			s.update(x, now)
			if mode == "off" {
				if !s.Armed || !s.Holding || !s.boundary || s.target(now) != (pair{}) {
					t.Fatal("loss did not stop")
				}
				return
			}
			if mode == "gameover" {
				if !s.Armed || !s.boundary || s.target(now) != (pair{}) || !s.pattern.IsZero() {
					t.Fatal("ordinary loss triggered gameover")
				}
				now = now.Add(200 * time.Millisecond)
				x.Phase = "gameover"
				s.update(x, now)
				s.boundary = false // writer performed mandatory zero
			}
			for _, ms := range []int{0, 200, 499, 500, 700, 999, 1000} {
				at := now.Add(time.Duration(ms) * time.Millisecond)
				if ms >= 200 {
					x.Phase = "gameover"
				}
				if ms >= 700 {
					x.Config.LimitA = 20
				}
				s.update(x, at)
				want := pair{50, 30}
				if ms >= 500 {
					want = pair{x.Config.LimitA, 60}
				}
				if ms >= 1000 {
					want = pair{}
				}
				if got := s.target(at); got != want {
					t.Fatalf("at %dms: %v want %v", ms, got, want)
				}
			}
			if !s.Armed || !s.Holding || !s.boundary {
				t.Fatal("pattern did not stop")
			}
			s.stop("stop")
			s.reset, s.verified = false, true
			x.Phase = "playing"
			now = now.Add(1100 * time.Millisecond)
			s.update(x, now)
			if s.ready(now) {
				t.Fatal("consumed round accepted")
			}
			x.Round++
			s.update(x, now)
			if !s.ready(now) || s.Armed {
				t.Fatal("new round must be manual")
			}
		})
	}
}

func TestCutsceneTimer(t *testing.T) {
	now := time.Now()
	x := sample()
	x.Config.Duration, x.Config.Interval = 20, 400
	x.Config.Low, x.Config.LimitA, x.Config.LimitB = 80, 10, 100
	s := armed(t, now, x)
	x.Phase = "loss"
	s.update(x, now)
	for i := 1; i <= 200; i++ {
		at := now.Add(time.Duration(i) * 100 * time.Millisecond)
		if i == 35 {
			x.Phase, x.Current, x.Max = "postloss", 0, 0
		}
		if i == 120 {
			x.Phase, x.Current, x.Max = "gameover", 20, 18
		}
		s.update(x, at)
		want := pair{8, 80}
		if i/4%2 == 1 {
			want = pair{10, 100}
		}
		if i == 200 {
			want = pair{}
		}
		if got := s.target(at); got != want || !s.Armed || s.Holding != (i == 200) {
			t.Fatalf("tick %d: %v, armed=%v", i, got, s.Armed)
		}
	}
}

func TestCutsceneCannotArmOrMaskStop(t *testing.T) {
	for _, event := range []string{"playing", "waiting", "wrong scale", "gap", "pause", "new round", "stop", "reversal"} {
		t.Run(event, func(t *testing.T) {
			now := time.Now()
			x := sample()
			if event == "waiting" {
				x.Config.Loss = "gameover"
			}
			s := armed(t, now, x)
			if event != "playing" {
				x.Phase = "loss"
				if event == "reversal" {
					x.Phase = "gameover"
				}
				s.update(x, now)
			}
			x.Phase, x.Current, x.Max = "postloss", 0, 0
			if event == "wrong scale" {
				x.Max = 10
			}
			s.update(x, now)
			switch event {
			case "gap":
				now = now.Add(freshness)
			case "pause":
				x.Phase = "paused"
			case "new round":
				x = sample()
				x.Round++
			case "stop":
				s.stop("stop")
			case "reversal":
				x.Phase, x.Max = "loss", 10
			}
			s.update(x, now)
			stop := event == "wrong scale" || event == "gap" || event == "stop" || event == "reversal"
			if s.Armed == stop || s.reset != stop || !stop && !s.boundary || !s.pattern.IsZero() || s.target(now) != (pair{}) {
				t.Fatal("cutscene allowed unwanted output")
			}
		})
	}
}

func TestStopConditions(t *testing.T) {
	for name, change := range map[string]func(*Sample){
		"session":                    func(x *Sample) { x.Session = "other" },
		"round reversal":             func(x *Sample) { x.Round-- },
		"missing round":              func(x *Sample) { x.Round = 0 },
		"pause":                      func(x *Sample) { x.Phase = "paused" },
		"idle":                       func(x *Sample) { x.Phase = "idle" },
		"win":                        func(x *Sample) { x.Phase, x.Max = "win", 0 },
		"draw":                       func(x *Sample) { x.Phase, x.Max = "draw", 0 },
		"unsupported phase":          func(x *Sample) { x.Phase = "busted" },
		"invalid max even in manual": func(x *Sample) { x.Max = 0 },
		"negative":                   func(x *Sample) { x.Current = -1 },
		"new scale":                  func(x *Sample) { x.Config.ScaleMax++ },
		"new wave":                   func(x *Sample) { x.Config.Wave = true },
		"higher limit":               func(x *Sample) { x.Config.LimitB++ },
		"zero limits":                func(x *Sample) { x.Config.LimitA, x.Config.LimitB = 0, 0 },
		"duration":                   func(x *Sample) { x.Config.Duration = 0 },
		"step":                       func(x *Sample) { x.Config.Interval = 199 },
		"low above high":             func(x *Sample) { x.Config.High = 49 },
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Now()
			x := sample()
			x.Config.Manual = true
			x.Round = 2
			s := armed(t, now, x)
			x.Phase = "loss"
			s.update(x, now)
			change(&x)
			s.update(x, now)
			if s.Armed || !s.pattern.IsZero() || s.target(now) != (pair{}) || !s.reset {
				t.Fatal("did not reset")
			}
		})
	}
}

func TestSessionTransitions(t *testing.T) {
	now := time.Now()
	x := sample()
	s := armed(t, now, x)
	step := func(phase string, round int, want pair) {
		t.Helper()
		now = now.Add(100 * time.Millisecond)
		x.Phase, x.Round, x.Current, x.Max = phase, round, 5, 10
		if phase == "paused" || phase == "idle" || phase == "postloss" || phase == "settling" || phase == "finished" {
			x.Current, x.Max = 0, 0
		}
		s.update(x, now)
		if s.boundary {
			if s.target(now) != (pair{}) {
				t.Fatal("missing zero boundary")
			}
			s.boundary = false // socket completed the zero handshake
		}
		if got := s.target(now); got != want || !s.Armed || s.Holding != (want == (pair{})) {
			t.Fatalf("round %d %s: %v, armed=%v holding=%v", round, phase, got, s.Armed, s.Holding)
		}
	}
	play := pair{50, 30}
	step("paused", 1, pair{})
	step("playing", 1, play)
	step("win", 1, pair{})
	step("idle", 1, pair{})
	step("playing", 1, pair{})
	step("playing", 2, play)
	step("draw", 2, pair{})
	step("playing", 3, play)
	for i := 0; i < 2; i++ {
		x.Phase, x.Current, x.Max = "settling", 0, 0
		s.update(x, now)
		if s.target(now) != (pair{}) || !s.Armed || !s.pattern.IsZero() {
			t.Fatal("premature loss")
		}
		s.boundary = false
	}
	step("loss", 3, play)
	for i := 0; i < 9; i++ {
		want := play
		if i >= 4 {
			want = pair{100, 60}
		}
		step("postloss", 3, want)
	}
	step("gameover", 3, pair{})
	step("loss", 3, pair{})
	step("finished", 3, pair{})
	step("playing", 4, play)
	step("loss", 4, play)
	step("playing", 5, play)
	step("idle", 5, pair{})
	s.expire(now.Add(freshness))
	if s.Armed || s.Holding || !s.reset {
		t.Fatal("stale session survived")
	}
}

func TestWatchdogAndEpoch(t *testing.T) {
	now := time.Now()
	x := sample()
	s := armed(t, now, x)
	if s.target(now.Add(449*time.Millisecond)) == (pair{}) || s.target(now.Add(freshness-1)) == (pair{}) {
		t.Fatal("expired early")
	}
	s.update(x, now.Add(450*time.Millisecond))
	if s.Armed || !s.reset || s.StopReason != "sample-timeout" {
		t.Fatal("late update bridged gap")
	}
	c := New()
	c.s.Server = true
	c.Update(x)
	c.link("ok", true, true, pair{80, 60})
	e := c.Status().Epoch
	x.Current++
	if fresh, started := c.ApplyBefore(x, now, e, true, false); fresh || started || c.s.current == x || c.Status().Armed {
		t.Fatal("expired IPC click refreshed sample or started")
	}
	c.Update(x)
	if c.Status().Epoch != e {
		t.Fatal("changing power invalidated epoch")
	}
	c.link("ok", true, true, pair{81, 60})
	if c.StartAt(e) == nil {
		t.Fatal("stale click")
	}
	e = c.Status().Epoch
	if c.StartAt(e) != nil || c.Start() == nil || c.Status().Ready {
		t.Fatal("manual start state")
	}
	c.link("ok", true, true, pair{40, 60})
	if !c.Status().Armed {
		t.Fatal("lower cap must immediately apply")
	}
	c.link("ok", true, true, pair{80, 60})
	if c.Status().Armed || c.Start() == nil {
		t.Fatal("higher cap or unconfirmed zero")
	}
}
