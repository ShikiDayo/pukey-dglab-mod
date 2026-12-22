package device

import (
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// Real listener and writer, public controller calls only. A pong fences the
// peer's previous replies and fails the test on either t4 or t0 while parked.
func startBeforeInterruption(t *testing.T) (*testPhone, Sample) {
	t.Helper()
	p := socket(t, 4)
	p.reply(p.attach(), devices(stereoSlot))
	p.prove(stereoSlot)
	x := sample()
	x.Config.Wave = true
	x.Config.Duration = 20
	x.Current = 0
	p.start(x)
	p.zero(true)
	p.reply(p.rpc("devices.get"), devices(stereoSlot))
	proof := p.wait(func(s Status) bool { return s.ZeroConfirmed })
	applyGameFrame(p, x, proof.Epoch, true)
	return p, x
}

func TestV4InterruptedGame(t *testing.T) {
	for _, phase := range []string{"playing", "loss", "postloss", "gameover", "win", "idle"} {
		t.Run(phase, func(t *testing.T) {
			t.Parallel()
			p, playing := startBeforeInterruption(t)
			x := playing
			x.Current = 5
			switch phase {
			case "postloss", "loss":
				x.Phase = "loss"
			case "gameover":
				x.Phase = phase
			}
			p.c.Update(x)
			expectLevels(p, [2]int{45, 30})
			if phase == "postloss" {
				x.Phase, x.Current, x.Max = "postloss", 0, 0
				p.c.Update(x)
			}
			if x.Phase != "playing" && p.c.Status().Seconds <= 0 {
				t.Fatal("result pattern was not active before the interruption")
			}
			marker := unavailable(x)
			var get wireFrame
			if phase == "win" || phase == "idle" {
				x.Phase = phase
				if phase == "idle" {
					x.Current, x.Max = 0, 0
				}
				p.c.Update(x)
				get = expectZeroSequence(p)
				if phase == "idle" {
					p.reply(get, devices(stereoSlot))
					awaitPong(p, nil)
				}
			}
			applyGameFrame(p, marker, p.c.Status().Epoch, true)
			if phase != "win" { // win already has a proof in progress
				get = expectZeroSequence(p)
			}
			before := p.c.Status()
			if !before.Armed || !before.GameWait || !before.FocusWait || !before.Holding || before.ZeroConfirmed ||
				before.SentA != 0 || before.SentB != 0 || before.Seconds != 0 || before.State != "await-zero" {
				t.Fatal("game interruption failed to park both channels", before.StopReason)
			}
			playing.Current = 2
			applyGameFrame(p, playing, before.Epoch, true)
			applyGameFrame(p, marker, before.Epoch, true)
			awaitPong(p, nil)
			p.reply(get, devices(stereoSlot))
			awaitPong(p, nil)
			proof := p.c.Status()
			if !proof.ZeroConfirmed || proof.Epoch == before.Epoch || !proof.GameWait || proof.State != "await-game" {
				t.Fatal("GET alone released the wait or failed to prove zero", proof.StopReason)
			}
			applyGameFrame(p, marker, proof.Epoch, true)
			applyGameFrame(p, playing, before.Epoch, true)
			applyGameFrame(p, playing, proof.Epoch, false)
			p.c.Update(playing)
			if fresh, _ := p.c.ApplyBefore(playing, time.Now(), proof.Epoch, false, true); fresh {
				t.Fatal("late IPC tick accepted")
			}
			if phase != "playing" {
				for _, other := range []string{"paused", "settling", "loss", "postloss", "gameover", "finished"} {
					next := marker
					next.Phase = other
					if other == "loss" || other == "gameover" {
						next.Max = 10
					}
					applyGameFrame(p, next, proof.Epoch, true)
				}
				applyGameFrame(p, playing, proof.Epoch, true) // already finished
			}
			time.Sleep(125 * time.Millisecond) // cross a real wave tick, in parallel
			awaitPong(p, nil)
			if s := p.c.Status(); !s.Armed || !s.GameWait || !s.Holding || s.Seconds != 0 || s.StopReason != "" {
				t.Fatal("untrusted tick released permission or restarted pattern", s.StopReason)
			}
			if phase != "playing" {
				idle := x
				idle.Phase, idle.Current, idle.Max = "idle", 0, 0
				applyGameFrame(p, idle, proof.Epoch, true)
				if s := p.c.Status(); s.GameWait || s.FocusWait || !s.Holding || !s.Armed {
					t.Fatal("idle did not return to a silent session")
				}
				old := playing
				old.Phase = "gameover"
				p.c.Update(old)
				awaitPong(p, nil)
				if s := p.c.Status(); s.Seconds != 0 || !s.Holding {
					t.Fatal("old result replayed")
				}
				playing.Round++
			}
			applyGameFrame(p, playing, p.c.Status().Epoch, true)
			expectLevels(p, [2]int{18, 12})
			if s := p.c.Status(); !s.Armed || s.FocusWait || s.Holding || s.Connections != 1 || s.Seconds != 0 {
				t.Fatal("failed to resume at fresh values on the same connection", s.StopReason)
			}
		})
	}
}

func TestV4FaultDuringGameWait(t *testing.T) {
	for _, fault := range []string{"lua-stop", "bluetooth-down", "device-offline", "invalid-json"} {
		t.Run(fault, func(t *testing.T) {
			t.Parallel()
			p, x := startBeforeInterruption(t)
			p.c.Update(unavailable(x))
			get := expectZeroSequence(p)
			if !p.c.Status().GameWait {
				t.Fatal("missing game wait")
			}
			switch fault {
			case "lua-stop":
				p.c.StopBecause(fault)
			case "bluetooth-down":
				p.event(disconnect)
			case "device-offline":
				patchSlot(p, `"connectState":"disconnected"`)
			case "invalid-json":
				if err := p.WriteMessage(websocket.TextMessage, []byte(`{"type":"message","data":`)); err != nil {
					t.Fatal(err)
				}
			}
			p.reply(get, devices(stereoSlot))
			awaitPong(p, func(f wireFrame) {
				if isStreamFrame(f) {
					t.Fatal("stream during fault")
				}
			})
			x.Current = 5
			applyGameFrame(p, x, p.c.Status().Epoch, true)
			if s := p.c.Status(); s.Armed || s.GameWait || s.StopReason == "" ||
				fault == "lua-stop" && s.StopReason != fault || fault != "lua-stop" && !strings.Contains(s.Diagnostic, fault) {
				t.Fatal("late GET or fresh tick masked the fault", s.StopReason, s.Diagnostic)
			}
		})
	}
}
