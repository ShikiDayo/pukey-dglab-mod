package main

import (
	"errors"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ShikiDayo/pukey-dglab-mod/internal/device"
)

type fake struct {
	device.Status
	updates, starts, closes int
	sample                  device.Sample
	lockedAt                time.Time
	onStatus                func()
	onApply                 func(device.Sample, uint64, bool)
}

type stub struct{ *fake }

func (d stub) Status() device.Status {
	if d.onStatus != nil {
		d.onStatus()
	}
	return d.fake.Status
}
func (d stub) StopBecause(reason string) {
	if d.Armed {
		d.Armed, d.Holding, d.IPCWait, d.GameWait, d.StopReason = false, false, false, false, reason
		d.WaitNotice, d.WaitWarning = time.Time{}, false
	}
	d.Epoch++
}
func (d stub) ObserveFocus() {
	if !d.FocusWait {
		d.FocusWait, d.Holding = true, d.Armed
		d.Epoch++
	}
}
func (d stub) ObserveGap() bool {
	if !d.Armed {
		return false
	}
	if !d.IPCWait {
		d.Epoch++
		d.FocusWait, d.Holding, d.IPCWait = true, true, true
	}
	return true
}
func (d stub) OpenCheck(ip string, port int) error {
	if err := d.Open(ip, port, 4); err != nil {
		return err
	}
	d.CheckOnly = true
	return nil
}
func (d stub) OpenV4(ip string, port int, ignoreOpen bool) error {
	if err := d.Open(ip, port, 4); err != nil {
		return err
	}
	d.IgnoreOpen = ignoreOpen
	return nil
}
func (d stub) Open(ip string, port, proto int) error {
	if port == 1 {
		return errors.New("busy")
	}
	d.Server = true
	d.QR = "https://example.invalid/test?ip=" + ip
	return nil
}
func (d stub) Close() {
	d.closes++
	d.StopBecause("close")
	d.fake.Status = device.Status{Epoch: d.Epoch, StopReason: d.StopReason, Connections: d.Connections, Diagnostic: d.Diagnostic}
}
func (d stub) ApplyBefore(s device.Sample, deadline time.Time, epoch uint64, start, foregroundTick bool) (bool, bool) {
	if !d.lockedAt.Before(deadline) {
		return false, false
	}
	d.updates++
	d.sample = s
	if d.onApply != nil {
		d.onApply(s, epoch, foregroundTick)
	}
	if d.FocusWait {
		if foregroundTick && epoch == d.Epoch && (!d.GameWait || s.Phase == "playing" && d.ZeroConfirmed) {
			d.FocusWait, d.Holding, d.IPCWait, d.GameWait = false, false, false, false
			d.WaitNotice, d.WaitWarning = time.Time{}, false
			d.Epoch++
		}
		return true, false
	}
	if !start || d.Epoch != epoch || !d.Ready {
		return true, false
	}
	d.Armed = true
	d.StopReason, d.Diagnostic = "", ""
	d.starts++
	return true, true
}

func mailbox(t *testing.T) (*bridge, *fake, time.Time) {
	t.Helper()
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(root); err != nil {
			t.Fatal(err)
		}
	})
	d := &fake{}
	b := newBridge(stub{d})
	b.focus = focusMonitor{parent: 17, foregroundPID: func() uint32 { return 17 }}
	t.Cleanup(b.shutdown)
	// Synthetic private addresses exercise automatic LAN interface selection.
	b.list = func() []string { return []string{"192.168.10.11", "10.10.10.2"} }
	now := time.Now()
	b.clock = func() time.Time { return now }
	b.poll(now)
	if b.dirty || b.turn != 1 || d.Server || d.Armed {
		t.Fatal("unsafe bootstrap")
	}
	finishScan(t, b, now)
	return b, d, now
}

func finishScan(t *testing.T, b *bridge, now time.Time) {
	t.Helper()
	if b.scan == nil {
		t.Fatal("missing scan")
	}
	<-b.scan.done
	b.poll(now)
}

func packet(b *bridge, action string) string {
	return fmt.Sprintf("%s %d %s auto 8877 4 playing 2 7 10 100 60 0 10 0 each 10 500 50 100 end\n", b.session, b.turn, action)
}
func post(t *testing.T, b *bridge, now time.Time, data string) {
	t.Helper()
	if err := os.WriteFile("frame.txt", []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	b.poll(now)
}
func TestClaimFrameOnce(t *testing.T) {
	b, d, now := mailbox(t)
	for _, action := range []string{"tick", "stop"} {
		post(t, b, now, packet(b, action))
		for _, name := range []string{"frame.txt", "frame.read"} {
			if _, err := os.Stat(name); !os.IsNotExist(err) {
				t.Fatalf("mailbox still occupied: %s (%v)", name, err)
			}
		}
	}
	// A leftover private claim from an interrupted read cannot authorize a start.
	if err := os.WriteFile("frame.read", []byte(packet(b, "start")), 0600); err != nil {
		t.Fatal(err)
	}
	b.poll(now)
	if d.updates != 2 || d.Armed {
		t.Fatal("private claim replayed")
	}
}

func TestExpiredDuringRead(t *testing.T) {
	b, d, now := mailbox(t)
	d.Server, d.Connected, d.Ready = true, true, true
	post(t, b, now, packet(b, "tick"))
	b.read = func() ([]byte, error) {
		b.clock = func() time.Time { return now.Add(lease) }
		return readFrame()
	}
	post(t, b, now.Add(399*time.Millisecond), packet(b, "start"))
	if d.starts != 0 || d.updates != 1 || b.canStart {
		t.Fatal("accepted a stale click after reading the mailbox")
	}
}

func TestFrameStrict(t *testing.T) {
	b, _, _ := mailbox(t)
	good := packet(b, "tick")
	after := strings.Replace(good, "playing 2 7 10", "postloss 2 0 0", 1)
	if f, ok := parseFrame([]byte(after), b.session, b.turn); !ok || f.Phase != "postloss" || f.Max != 0 || f.Current != 0 {
		t.Fatal(f)
	}
	if f, ok := parseFrame([]byte(good), b.session, b.turn); !ok || f.Config.LimitB != 60 || f.Config.Loss != "each" || f.Max != 10 {
		t.Fatal(f)
	}
	for _, bad := range []string{good[:len(good)-2], good + good, strings.Replace(good, "tick", "arm", 1), strings.Replace(good, "auto", "0.0.0.0;cmd", 1), strings.Replace(good, " 100 ", " 201 ", 1), strings.Replace(good, " 50 100", " 90 40", 1), strings.Replace(good, " 500 ", " -1 ", 1), strings.Replace(good, "playing", "not-a-state", 1)} {
		if _, ok := parseFrame([]byte(bad), b.session, b.turn); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}
func TestStartInLobby(t *testing.T) {
	b, d, now := mailbox(t)
	d.Server, d.Connected, d.Ready = true, true, true
	for _, action := range []string{"tick", "start"} {
		data := strings.Replace(packet(b, action), "playing 2 7 10", "idle 0 0 0", 1)
		post(t, b, now, data)
	}
	if !d.Armed || d.updates != 2 {
		t.Fatal("lobby could not start a session")
	}
}

func TestReplayTimeoutAndEpoch(t *testing.T) {
	b, d, now := mailbox(t)
	d.Server, d.Connected, d.Ready, d.Epoch = true, true, true, 3
	post(t, b, now, packet(b, "start"))
	if d.Armed {
		t.Fatal("first packet armed")
	}
	d.Epoch++
	post(t, b, now, packet(b, "start"))
	if d.Armed {
		t.Fatal("stale slot armed")
	}
	d.Epoch++ // a game transition cannot rescue an obsolete permission
	post(t, b, now, strings.Replace(packet(b, "start"), "playing 2", "playing 3", 1))
	if d.Armed {
		t.Fatal("wrong epoch armed on new round")
	}
	post(t, b, now, packet(b, "tick"))
	start := packet(b, "start")
	post(t, b, now, start)
	if !d.Armed || d.starts != 1 {
		t.Fatal("expected explicit start")
	}
	updates := d.updates
	post(t, b, now.Add(100*time.Millisecond), start)
	post(t, b, now.Add(200*time.Millisecond), strings.Replace(packet(b, "tick"), b.session, "old", 1))
	if d.updates != updates {
		t.Fatal("replay refreshed watchdog")
	}
	post(t, b, now.Add(lease), packet(b, "start"))
	if d.Armed || d.starts != 1 {
		t.Fatal("late response armed")
	}
	b.poll(now.Add(lease + 1))
	if d.Armed || d.starts != 1 {
		t.Fatal("late frame replayed")
	}
	post(t, b, now.Add(lease+2), packet(b, "tick"))
	if d.Armed {
		t.Fatal("automatic restart")
	}
	if b.poll(now.Add(2 * reap)) {
		t.Fatal("orphan kept alive")
	}
}

func TestStatusSeparatesPhoneAndPermission(t *testing.T) {
	b, d, now := mailbox(t)
	d.Server, d.Connected, d.Armed = true, true, true
	d.PhoneA, d.PhoneB, d.CapA, d.CapB = 140, 70, 32, 0
	post(t, b, now, packet(b, "tick"))
	data, err := os.ReadFile("status.txt")
	if err != nil || !strings.Contains(string(data), "\nphoneA=140\nphoneB=70\ncapA=32\ncapB=0\n") {
		t.Fatal("phone limits and permission should reach Lua in the same status", err)
	}
}

func TestWaitingSupersedesRejectedStart(t *testing.T) {
	b, d, now := mailbox(t)
	d.Server, d.Connected, d.Message = true, true, "Проверка нуля"
	post(t, b, now, packet(b, "start"))
	if !strings.Contains(statusField(t, "message"), "Старт отклонён") {
		t.Fatal("missing Start rejection")
	}
	d.Connected, d.Waiting, d.Message = false, true, "Проверьте Bluetooth"
	for _, action := range []string{"tick", "start"} {
		post(t, b, now, packet(b, action))
		if statusField(t, "message") != d.Message {
			t.Fatal("rejected Start hid the device hint", action)
		}
	}
	d.Waiting, d.Connected, d.Message = false, true, "Устройство подключено"
	post(t, b, now, packet(b, "tick"))
	if statusField(t, "message") != d.Message || d.Armed {
		t.Fatal("stale rejection or permission returned with the device")
	}
}

func TestNetworkQRAndTeardown(t *testing.T) {
	b, d, now := mailbox(t)
	post(t, b, now, strings.Replace(packet(b, "openServer"), "auto", "192.168.10.42", 1))
	if d.Server || b.qr != "" {
		t.Fatal("substituted invalid address")
	}
	post(t, b, now, strings.Replace(packet(b, "openServer"), "8877", "1", 1))
	if d.Server || b.qr != "" {
		t.Fatal("busy port")
	}
	post(t, b, now, packet(b, "openServer"))
	name := b.qr
	if !d.Server || b.ip != "192.168.10.11" || d.Armed {
		t.Fatal("open failed")
	}
	fd, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(fd)
	fd.Close()
	if err != nil || img.Bounds().Dx() < 200 {
		t.Fatal("unreadable PNG")
	}
	post(t, b, now, packet(b, "tick"))
	if b.qr != name {
		t.Fatal("rebuilt QR")
	}
	data, _ := os.ReadFile("status.txt")
	if strings.Contains(string(data), "example.invalid") {
		t.Fatal("URL leaked")
	}
	d.Connected = true
	post(t, b, now, packet(b, "tick"))
	if _, err := os.Stat(name); !os.IsNotExist(err) {
		t.Fatal("QR not removed")
	}
	if b.scan != nil {
		finishScan(t, b, now)
	}
	b.list = func() []string { return []string{"10.10.10.2"} }
	post(t, b, now, packet(b, "refresh"))
	finishScan(t, b, now)
	if d.Server {
		t.Fatal("listener survived address loss")
	}
	b.shutdown()
	if _, err := os.Stat("status.txt"); !os.IsNotExist(err) {
		t.Fatal("status survived exit")
	}
}
func TestLuaRoundTrip(t *testing.T) {
	path, err := filepath.Abs("../../mod/Scripts/?.lua")
	if err != nil {
		t.Fatal(err)
	}
	lua, err := exec.LookPath("lua5.4")
	if err != nil {
		t.Skip("lua5.4 unavailable")
	}
	b, d, now := mailbox(t)
	run := func(code string) {
		t.Helper()
		cmd := exec.Command(lua, "-e", `package.path=os.getenv('MOD_PATH');local s=require('settings');local c=s.defaults();c.limitA=100;c.limitB=60;local l=require('link').new('./');l.active=true;local g={phase='playing',round=2,current=7,max=10};`+code)
		cmd.Env = append(os.Environ(), "MOD_PATH="+path)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		b.poll(now)
	}
	run(`l:step(l:capture(),c,g,'start');assert(not l.status.online)`)
	if d.updates != 1 || d.sample.Config.LimitA != 100 || d.sample.Current != 7 || d.Armed {
		t.Fatal("frame contract")
	}
	run(fmt.Sprintf(`l.session='%s';l.turn=1;l:step(l:capture(),c,g,'openServer');assert(l.status.online and #l.status.ips==2)`, b.session))
	if !d.Server || d.Armed {
		t.Fatal("openServer")
	}
	run(fmt.Sprintf(`l.session='%s';l.turn=2;l:step(l:capture(),c,g,'closeServer');assert(l.status.server and l.status.qr~='')`, b.session))
	if d.Server || d.Armed {
		t.Fatal("closeServer")
	}
	bad := strings.Replace(packet(b, "checkServer"), " 4 playing", " 3 playing", 1)
	if _, ok := parseFrame([]byte(bad), b.session, b.turn); ok {
		t.Fatal("V3 accepted as V4 check")
	}
	run(fmt.Sprintf(`l.session='%s';l.turn=3;l:step(l:capture(),c,g,'checkServer')`, b.session))
	if !d.Server || !d.CheckOnly || d.Armed {
		t.Fatal("checkServer")
	}
	d.Waiting, d.State = true, "await-device"
	post(t, b, now, packet(b, "tick"))
	run(fmt.Sprintf(`l.session='%s';l.turn=4;l:step(l:capture(),c,g,'tick');assert(l.status.state=='await-device' and l.status.waiting and not l.status.connected and not l.status.ready and l.status.qr=='')`, b.session))
	d.Waiting = false
	d.Ready, d.Connected, d.ZeroConfirmed, d.State = true, true, true, "ready" // even if the device reports Ready
	post(t, b, now, packet(b, "tick"))
	run(fmt.Sprintf(`l.session='%s';l.turn=4;l:step(l:capture(),c,g,'tick');assert(l.status.state=='ready' and l.status.checkOnly and l.status.zeroConfirmed and not l.status.ready and l.status.qr=='')`, b.session))
	post(t, b, now, packet(b, "start"))
	if d.starts != 0 || d.Armed || !d.CheckOnly {
		t.Fatal("diagnostic session started")
	}
	post(t, b, now, packet(b, "closeServer"))
	bad = strings.Replace(packet(b, "openUnloaded"), " 4 playing", " 3 playing", 1)
	if _, ok := parseFrame([]byte(bad), b.session, b.turn); ok {
		t.Fatal("V3 accepted code 1 option")
	}
	run(fmt.Sprintf(`l.session='%s';l.turn=4;l:step(l:capture(),c,g,'openUnloaded')`, b.session))
	if !d.Server || !d.IgnoreOpen || d.Armed || d.CheckOnly {
		t.Fatal("V4 option")
	}
	run(fmt.Sprintf(`l.session='%s';l.turn=4;l:step(l:capture(),c,g,'closeServer');assert(l.status.ignoreOpen)`, b.session))
	post(t, b, now, packet(b, "openServer"))
	if !d.Server || d.IgnoreOpen {
		t.Fatal("option persisted")
	}
	d.StopReason, d.Diagnostic, d.Connections = "ipc-expired", "v4 seq=6", 7
	post(t, b, now, packet(b, "tick"))
	run(fmt.Sprintf(`l.session='%s';l.turn=4;l:step(l:capture(),c,g,'tick');assert(l.status.connections==7 and l.status.stopReason=='ipc-expired' and l.status.diagnostic:match('^ipc ms turnAge=') and l.status.diagnostic:match('v4 seq=6$'))`, b.session))
	run(fmt.Sprintf(`l.session='%s';l.turn=4;l:step(l:capture(),c,g,'tick');assert(l.status.gameWait==false)`, b.session))
	d.Connected, d.Armed, d.Holding, d.FocusWait, d.GameWait = true, true, true, true, true
	d.State, d.ZeroConfirmed, d.Ready, d.Seconds = "await-zero", false, false, 0
	d.PhoneA, d.PhoneB, d.CapA, d.CapB = 120, 80, 100, 60
	d.SentA, d.SentB = 24, 16 // the previous levels may still be reported during zero proof
	d.StopReason, d.Diagnostic = "", ""
	if err := b.publish(now); err != nil {
		t.Fatal(err)
	}
	watchWindow(b, now)
	run(fmt.Sprintf(`l.session='%s';l.turn=4;l.phase='playing';l.round=2
		g.phase='unknown';g.current=5;g.max=10
		l:step(l:capture(),c,g,'tick')
		assert(l.status.connected and l.status.gameWait and l.status.armed and l.status.holding and l.status.focusWait and not l.status.ready)
		assert(l.status.state=='await-zero' and not l.status.zeroConfirmed and l.status.seconds==0)
		assert(l.status.sentA==24 and l.status.sentB==16)`, b.session))
	if s := d.sample; s.Phase != "unknown" || s.Round != 2 || s.Current != 0 || s.Max != 0 {
		t.Fatal("Go did not receive Lua's unknown 0/0 sample", s)
	}
}
