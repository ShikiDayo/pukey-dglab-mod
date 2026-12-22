package device

import (
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestV4WinThenQuickPause(t *testing.T) {
	t.Parallel()
	p, x := startStereo(t, false)
	x.Current = 5
	p.c.Update(x)
	q := expectLevels(p, [2]int{3, 29})
	p.ack(q[0])
	p.ack(q[1])
	win := x
	win.Phase = "win"
	p.c.Update(win)
	first := expectZeroSequence(p)
	time.Sleep(210 * time.Millisecond)
	winningReport := strings.Replace(stereoSlot, `"intensityA":0,"intensityB":0`, `"intensityA":3,"intensityB":29`, 1)
	p.reply(first, devices(winningReport))
	p.c.Update(win)
	second := p.rpc("devices.get") // still no positive output or repeat clear
	if s := p.c.Status(); !s.Armed || !s.Connected || s.ZeroConfirmed || s.StopReason != "" || second.Data.ReqID == first.Data.ReqID {
		t.Fatalf("late 3/29 proved zero or stopped Start: armed=%t zero=%t reason=%q diagnostic=%q",
			s.Armed, s.ZeroConfirmed, s.StopReason, s.Diagnostic)
	}
	p.c.Update(win)
	p.reply(second, devices(stereoSlot))
	awaitPong(p, nil)
	x.Round++
	p.c.Update(x)
	q = expectLevels(p, [2]int{3, 29})
	p.ack(q[0])
	p.ack(q[1])

	paused := x
	paused.Phase, paused.Current, paused.Max = "paused", 0, 0
	p.c.Update(paused)
	get := expectZeroSequence(p)
	p.c.Update(x) // already out of pause, but the both-channel proof still gates output
	awaitPong(p, nil)
	if s := p.c.Status(); !s.Armed || s.ZeroConfirmed || s.StopReason != "" {
		t.Fatalf("quick exit from pause bypassed proof: armed=%t zero=%t reason=%q diagnostic=%q",
			s.Armed, s.ZeroConfirmed, s.StopReason, s.Diagnostic)
	}
	p.reply(get, devices(stereoSlot))
	awaitPong(p, nil)
	p.c.Update(x)
	expectLevels(p, [2]int{3, 29})
	if s := p.c.Status(); !s.Armed || !s.Connected || s.Connections != 1 || s.StopReason != "" {
		t.Fatalf("quick exit after proof lost permission: armed=%t reason=%q diagnostic=%q", s.Armed, s.StopReason, s.Diagnostic)
	}
}

func TestV4StaleZeroAfterNewSafetyData(t *testing.T) {
	for _, kind := range []string{"reduction", "overheat", "malformed"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			p, playing := startStereo(t, false)
			playing.Current = 7
			p.c.Update(playing)
			q := expectLevels(p, [2]int{4, 41})
			p.ack(q[0])
			p.ack(q[1])
			paused := playing
			paused.Phase, paused.Current, paused.Max = "paused", 0, 0
			p.c.Update(paused)
			get := expectZeroSequence(p)
			var diagnostic string
			switch kind {
			case "reduction":
				p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","slotState":{"channelA":{"intensityMax":2}}}]`)
			case "overheat":
				p.event(`"ev":"slots.patch","slots":[{"slotId":"slot","slotState":{"channelA":{"comfortLimit":{"overheat":true}}}}]`)
				diagnostic = "overheat"
			case "malformed":
				if err := p.WriteMessage(websocket.TextMessage, []byte(`{"type":"message","data":`)); err != nil {
					t.Fatal(err)
				}
				diagnostic = "invalid-json"
			}
			p.reply(get, devices(stereoSlot)) // valid format, but older than the safety data
			awaitPong(p, nil)
			s := p.c.Status()
			if s.Connections != 1 || s.ZeroConfirmed || s.Ready {
				t.Fatalf("stale GET proved zero or lost the socket: zero=%t ready=%t reason=%q diagnostic=%q",
					s.ZeroConfirmed, s.Ready, s.StopReason, s.Diagnostic)
			}
			if diagnostic != "" {
				applyGameFrame(p, playing, s.Epoch, true)
				time.Sleep(125 * time.Millisecond)
				awaitPong(p, nil)
				if s = p.c.Status(); s.Armed || !strings.Contains(s.Diagnostic, diagnostic) {
					t.Fatalf("stale zero displaced %s: armed=%t reason=%q diagnostic=%q", kind, s.Armed, s.StopReason, s.Diagnostic)
				}
				return
			}
			if !s.Armed || s.CapA != 2 || s.CapB != 100 {
				t.Fatalf("late GET raised or discarded reduced caps: A/B=%d/%d armed=%t reason=%q",
					s.CapA, s.CapB, s.Armed, s.StopReason)
			}
			newGet := p.rpc("devices.get")
			if newGet.Data.ReqID == get.Data.ReqID {
				t.Fatal("displaced GET reused its original ID")
			}
			reduced := strings.Replace(stereoSlot, `"intensityMax":90`, `"intensityMax":2`, 1)
			p.reply(newGet, devices(reduced))
			awaitPong(p, nil)
			p.c.Update(playing)
			expectLevels(p, [2]int{1, 41})
		})
	}
}
