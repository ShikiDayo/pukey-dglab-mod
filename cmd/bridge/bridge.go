// Package main connects the game mailbox to the single device controller.
package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ShikiDayo/pukey-dglab-mod/internal/device"
	qrcode "github.com/skip2/go-qrcode"
)

const (
	lease = 400 * time.Millisecond
	reap  = 30 * time.Second
	// Start a little early; a slow or stuck enumeration must not leave
	// a listener on an unchecked address indefinitely.
	scanEvery = 4 * time.Second
	scanLimit = 5 * time.Second

	startRejected = "Старт отклонён. Проверьте подключение и лимиты"
)

type controller interface {
	Open(string, int, int) error
	OpenCheck(string, int) error
	OpenV4(string, int, bool) error
	Close()
	ApplyBefore(device.Sample, time.Time, uint64, bool, bool) (fresh, started bool)
	ObserveFocus()
	ObserveGap() bool
	StopBecause(string)
	Status() device.Status
}

type frame struct {
	device.Sample
	action, ip     string
	port, protocol int
}

// A response is usable exactly once, in the session and time window that
// issued the challenge. No timestamp from Lua or from the filesystem is trusted.
func parseFrame(buf []byte, session string, turn int) (frame, bool) {
	var f frame
	p := strings.Split(strings.TrimSuffix(string(buf), "\n"), " ")
	if len(p) != 21 || p[0] != session || p[1] != strconv.Itoa(turn) || p[20] != "end" {
		return f, false
	}
	f.Session, f.action, f.ip, f.Phase, f.Config.Loss = session, p[2], p[3], p[6], p[15]
	switch f.action {
	case "tick", "openServer", "openUnloaded", "checkServer", "closeServer", "refresh", "start", "stop":
	default:
		return f, false
	}
	switch f.Phase {
	case "playing", "loss", "gameover", "postloss", "paused", "win", "draw", "idle", "unknown", "settling", "finished":
	default:
		return f, false
	}
	c := &f.Config
	if c.Loss != "off" && c.Loss != "each" && c.Loss != "gameover" {
		return f, false
	}
	if f.ip != "auto" {
		if a, err := netip.ParseAddr(f.ip); err != nil || !a.Is4() {
			return f, false
		}
	}
	var manual, wave int
	fields := []struct {
		at, min, max int
		dst          *int
	}{
		{4, 1, 65535, &f.port}, {5, 3, 4, &f.protocol}, {7, 0, 1<<31 - 1, &f.Round},
		{8, 0, 1<<31 - 1, &f.Current}, {9, 0, 1<<31 - 1, &f.Max},
		{10, 0, 200, &c.LimitA}, {11, 0, 200, &c.LimitB}, {12, 0, 1, &manual},
		{13, 1, 9999, &c.ScaleMax}, {14, 0, 1, &wave}, {16, 1, 30, &c.Duration},
		{17, 200, 2000, &c.Interval}, {18, 0, 100, &c.Low}, {19, 0, 100, &c.High},
	}
	for _, v := range fields {
		n, err := strconv.Atoi(p[v.at])
		if err != nil || n < v.min || n > v.max {
			return f, false
		}
		*v.dst = n
	}
	c.Manual, c.Wave = manual == 1, wave == 1
	return f, c.Low <= c.High && (f.Phase != "unknown" || f.Current == 0 && f.Max == 0) &&
		(f.Phase != "playing" || f.Round > 0 && f.Max > 0) &&
		(f.protocol == 4 || f.action != "checkServer" && f.action != "openUnloaded")
}

func interfaces() []string {
	var result []string
	nics, _ := net.Interfaces()
	for _, nic := range nics {
		if nic.Flags&net.FlagUp == 0 || nic.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := nic.Addrs()
		for _, addr := range addrs {
			a, err := netip.ParsePrefix(addr.String())
			if err != nil || !a.Addr().Is4() || !a.Addr().IsGlobalUnicast() {
				continue
			}
			result = append(result, a.Addr().String())
		}
	}
	sort.Strings(result)
	return result
}

func chooseIP(ips []string, selected string) string {
	for _, ip := range ips {
		if selected == ip || selected == "auto" && net.ParseIP(ip).IsPrivate() {
			return ip
		}
	}
	return ""
}

type bridge struct {
	d                     controller
	session               string
	turn                  int
	issued, last, scanned time.Time
	waitNotice            time.Time
	ips                   []string
	ip, message, qr, url  string
	prev                  frame
	epoch                 uint64
	canStart              bool
	focus                 focusMonitor
	dirty                 bool
	scan                  *ipScan
	timing                timings
	diagnostic            string
	list                  func() []string
	read                  func() ([]byte, error)
	clock                 func() time.Time
}

func newBridge(d controller) *bridge {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		panic("no session entropy")
	}
	// Never serve a pairing image left by an interrupted session.
	old, _ := filepath.Glob("pair-*.png")
	for _, path := range old {
		if _, err := hex.DecodeString(strings.TrimSuffix(strings.TrimPrefix(path, "pair-"), ".png")); err == nil && len(path) == len("pair-")+32+len(".png") {
			os.Remove(path)
		}
	}
	return &bridge{d: d, session: hex.EncodeToString(nonce[:]), list: interfaces, read: readFrame, clock: time.Now}
}

func (b *bridge) dropQR() {
	if b.qr != "" {
		os.Remove(b.qr)
	}
	b.qr, b.url = "", ""
}

func (b *bridge) updateQR(url string) error {
	if b.url == url {
		return nil
	}
	b.dropQR()
	if url == "" {
		return nil
	}
	data, err := qrcode.Encode(url, qrcode.Medium, -8)
	if err != nil {
		return err
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	name := "pair-" + hex.EncodeToString(nonce[:]) + ".png"
	if err := os.WriteFile(name, data, 0600); err != nil {
		os.Remove(name)
		return err
	}
	b.qr, b.url = name, url
	return nil
}

func (b *bridge) closeServer() {
	b.d.Close()
	b.dropQR()
	b.ip = ""
}

func (b *bridge) shutdown() {
	b.closeServer()
	for _, path := range []string{"status.txt", "status.tmp", "frame.txt", "frame.tmp", "frame.read"} {
		os.Remove(path)
	}
}

// Only the poller touches the listener and cached addresses. One worker at
// most, even if an OS call hangs; it owns no bridge state or shutdown work.
type ipScan struct {
	start time.Time
	done  chan struct{}
	ips   []string
	took  time.Duration
}

func (b *bridge) refresh(now time.Time) {
	if b.scan != nil {
		return
	}
	s := &ipScan{start: now, done: make(chan struct{})}
	b.scan = s
	list := b.list
	go func() {
		start := time.Now()
		s.ips = list()
		s.took = time.Since(start)
		close(s.done)
	}()
}

func (b *bridge) checkIP(now time.Time) {
	if s := b.scan; s != nil {
		select {
		case <-s.done:
			b.scan = nil
			b.timing.scan = s.took
			b.ips, b.scanned = s.ips, s.start
		default:
		}
	}
	if now.Sub(b.scanned) >= scanEvery {
		b.refresh(now)
	}
	if now.Sub(b.scanned) >= scanLimit {
		b.ips = nil // a late result cannot renew itself at completion
	}
	if b.ip != "" && chooseIP(b.ips, b.ip) == "" {
		b.d.StopBecause("network-lost")
		b.closeServer()
		b.message = "Не удалось подтвердить сетевой адрес. Проверьте IP"
	}
}

func (b *bridge) accept(f frame, now time.Time) bool {
	if f.action != "tick" {
		b.message = ""
	}
	changed := f.ip != b.prev.ip || f.port != b.prev.port || f.protocol != b.prev.protocol
	if changed && b.ip != "" || f.action == "closeServer" {
		b.closeServer()
	}
	if f.action == "stop" {
		b.d.StopBecause("lua-stop")
	} else if f.Config != b.prev.Config {
		b.d.StopBecause("settings-change")
	}
	opening := f.action == "openServer" || f.action == "openUnloaded" || f.action == "checkServer"
	if f.action == "refresh" || opening {
		b.refresh(now)
	}
	newListener := opening && b.ip == ""
	if newListener {
		// Use only the current snapshot and let bind verify that exact IP.
		// Never queue an open for a future scan or fall back to another IP.
		ip := chooseIP(b.ips, f.ip)
		at := b.after(now)
		if !at.Before(b.issued.Add(lease)) {
			b.invalidate("ipc-expired")
			return false
		} else if ip == "" || at.Sub(b.scanned) >= scanLimit {
			b.message = "Нет подходящего IPv4. Выберите адрес активной локальной сети"
		} else {
			var err error
			if f.action == "checkServer" {
				err = b.d.OpenCheck(ip, f.port)
			} else if f.protocol == 4 {
				err = b.d.OpenV4(ip, f.port, f.action == "openUnloaded")
			} else {
				err = b.d.Open(ip, f.port, f.protocol)
			}
			if err != nil {
				b.message = "Не удалось открыть сервер. Проверьте IP и порт"
			} else {
				b.ip = ip
			}
		}
	}
	// Check the deadline under the device lock as well: waiting for a
	// socket write must not admit a late sample or a stale click.
	// V4 authorizes this connection and configuration, not a game snapshot.
	start := f.action == "start" && b.canStart && !changed && f.Config == b.prev.Config
	if f.protocol == 4 {
		start = start && b.focus.resume
	} else {
		start = start && f.Round == b.prev.Round && f.Phase == b.prev.Phase && f.Max == b.prev.Max
	}
	foregroundTick := b.focus.resume && f.action == "tick" && f.protocol == 4
	fresh, started := b.d.ApplyBefore(f.Sample, b.issued.Add(lease), b.epoch, start, foregroundTick)
	if !fresh {
		b.loseTurn()
		if newListener && b.ip != "" {
			b.closeServer() // bind itself may have outlived the open action
		}
		return false
	}
	if f.action == "start" && !started {
		b.message = startRejected
	}
	if started {
		b.diagnostic = ""
	}
	b.prev = f
	return true
}

// Freeze the poll/read maxima for the offending turn, the last publication
// and the latest scan on a stop. Never include a path, address or raw error.
type timings struct {
	polled                   time.Time
	gap, read, publish, scan time.Duration
	failures                 int
	operation                string
}

func (b *bridge) snapshot(now time.Time) string {
	ms := func(d time.Duration) int64 { return min(99999, max(0, d.Milliseconds())) }
	t := b.timing
	var pending time.Duration
	if b.scan != nil {
		pending = now.Sub(b.scan.start)
	}
	if t.operation == "" {
		t.operation = "ok"
	}
	return fmt.Sprintf("ipc ms turnAge=%d lastAcceptedAge=%d pollGap=%d scan=%d pending=%d read=%d publish=%d errors=%d io=%s",
		ms(now.Sub(b.issued)), ms(now.Sub(b.last)), ms(t.gap), ms(t.scan), ms(pending), ms(t.read), ms(t.publish), t.failures, t.operation)
}

func (b *bridge) publish(now time.Time) error {
	b.observeFocus() // accepting a response can block before the next challenge is issued
	s := b.d.Status()
	if !s.Server && b.ip != "" {
		// Serve failed. Even a dead listener owns a controller lifecycle
		// slot until Close joins its last client, before the next manual Open.
		b.message = s.Message
		b.closeServer()
		s = b.d.Status()
	}
	if !s.Server || s.Connected || s.Waiting {
		s.QR = ""
	}
	if err := b.updateQR(s.QR); err != nil {
		b.closeServer()
		b.message = "Ошибка записи QR. Проверьте права на папку мода"
		s = b.d.Status()
	}
	if b.message == startRejected && (s.Waiting || s.State == "await-zero" || s.State == "blocked") {
		b.message = "" // show the current device reason, not the rejected click
	}
	message := s.Message
	if b.message != "" && !s.Armed {
		message = b.message
	}
	if s.Ready && b.prev.protocol == 4 && !b.focus.foreground {
		message = "Не удалось подтвердить активное окно игры"
	}
	line := strings.NewReplacer("\r", " ", "\n", " ")
	message = line.Replace(message)
	if s.StopReason == "" {
		b.diagnostic = ""
	} else if b.diagnostic == "" {
		b.diagnostic = b.snapshot(b.after(now))
	}
	diagnostic := strings.TrimSpace(b.diagnostic + " " + line.Replace(s.Diagnostic))
	b.turn++
	b.issued = now    // publication itself spends the lease; never date it on completion
	b.epoch = s.Epoch // tied to this challenge even if zero is confirmed before its reply
	b.waitNotice = s.WaitNotice
	b.focus.resume = s.Server && b.prev.protocol == 4 && b.focus.foreground
	b.canStart = b.prev.Session == b.session && s.Ready && !s.FocusWait && !s.CheckOnly && !s.Armed
	if b.prev.protocol == 4 {
		b.canStart = b.canStart && b.focus.resume
	} else {
		b.canStart = b.canStart && (b.prev.Phase == "playing" || b.prev.Phase == "idle")
	}
	ip := b.ip
	if ip == "" {
		ip = chooseIP(b.ips, b.prev.ip)
	}
	data := fmt.Sprintf("session=%s\nturn=%d\nepoch=%d\nstate=%s\nserver=%t\nconnected=%t\nwaiting=%t\narmed=%t\nholding=%t\nfocusWait=%t\nipcWait=%t\ngameWait=%t\nwaitWarning=%t\nready=%t\ncheckOnly=%t\nignoreOpen=%t\nzeroConfirmed=%t\nmessage=%s\nstopReason=%s\ndiagnostic=%s\nconnections=%d\nips=%s\nip=%s\nqr=%s\nphoneA=%d\nphoneB=%d\ncapA=%d\ncapB=%d\nsentA=%d\nsentB=%d\nseconds=%.2f\nend=%d\n",
		b.session, b.turn, b.epoch, s.State, s.Server, s.Connected, s.Waiting, s.Armed, s.Holding, s.FocusWait, s.IPCWait, s.GameWait, s.WaitWarning, b.canStart, s.CheckOnly, s.IgnoreOpen, s.ZeroConfirmed, message, s.StopReason, diagnostic, s.Connections, strings.Join(b.ips, ","), ip, b.qr, s.PhoneA, s.PhoneB, s.CapA, s.CapB, s.SentA, s.SentB, s.Seconds, b.turn)
	if err := os.WriteFile("status.tmp", []byte(data), 0600); err != nil {
		return err
	}
	// Lua briefly holds status.txt without FILE_SHARE_DELETE on Windows.
	for retry := 0; ; retry++ {
		err := os.Rename("status.tmp", "status.txt")
		if err == nil || retry == 2 {
			return err
		}
		time.Sleep(time.Millisecond)
	}
}

func readFrame() ([]byte, error) {
	// Claim exactly one closed file. Opening the public name (even with
	// FILE_SHARE_DELETE) can leave a delete-pending entry under Proton and
	// make Lua's next rename fail with EEXIST. Never reread a claimed file.
	if err := os.Rename("frame.txt", "frame.read"); err != nil {
		return nil, err
	}
	defer os.Remove("frame.read")
	fd, err := os.Open("frame.read")
	if err != nil {
		return nil, err
	}
	defer fd.Close()
	data, err := io.ReadAll(io.LimitReader(fd, 513))
	if len(data) > 512 {
		return nil, errors.New("oversized frame")
	}
	return data, err
}

func (b *bridge) after(now time.Time) time.Time {
	if t := b.clock(); t.After(now) {
		return t
	}
	return now
}

func (b *bridge) invalidate(reason string) {
	b.d.StopBecause(reason)
	b.prev.Session = "" // require a new exchange; "unknown" is a legitimate V4 preview
	b.dirty = true
}

func (b *bridge) loseTurn() {
	if b.ip != "" && b.prev.protocol == 4 && b.d.ObserveGap() {
		b.dirty = true // rotate the challenge, not the sample or the wait clock
		return
	}
	b.invalidate("ipc-expired")
}

func (b *bridge) expireTurn(now time.Time) {
	if !b.dirty && now.Sub(b.issued) >= lease {
		b.loseTurn()
	}
}

// Old turns can only reduce permission. In particular a Stop delivered
// across a turn rotation is still a Stop, never a new heartbeat. A valid
// obsolete tick can signal a gap, but never start or recover the session.
func (b *bridge) receive(data []byte, now time.Time) bool {
	header := strings.SplitN(string(data), " ", 4)
	if len(header) < 3 || header[0] != b.session {
		b.invalidate("ipc-invalid")
		return false
	}
	turn, err := strconv.Atoi(header[1])
	if err != nil || turn < 1 || turn > b.turn {
		b.invalidate("ipc-invalid")
		return false
	}
	f, ok := parseFrame(data, b.session, turn)
	if ok && turn == b.turn && !b.dirty {
		b.dirty = true
		return b.accept(f, now)
	}
	switch header[2] {
	case "closeServer":
		b.closeServer()
		b.invalidate("close")
	case "stop":
		b.invalidate("lua-stop")
	default:
		prev := b.prev
		if !ok || f.Config != prev.Config || f.protocol != prev.protocol || f.ip != prev.ip || f.port != prev.port {
			b.invalidate("ipc-invalid")
		} else if f.action == "tick" && (f.Phase != prev.Phase || f.Round != prev.Round ||
			f.Phase == "playing" && f.Max != prev.Max) {
			b.loseTurn()
		}
	}
	return false
}

func (b *bridge) poll(now time.Time) bool {
	t := &b.timing
	if b.turn == 0 {
		b.last = now
		b.dirty = true
	} else {
		t.gap = max(t.gap, now.Sub(t.polled))
	}
	t.polled = now
	// An open server may outlive minutes with no Lua callbacks (e.g. AltTab).
	// Its process lifetime is owned by the parent PID and the launcher pipe.
	if b.ip == "" && now.Sub(b.last) >= reap {
		return false
	}
	b.observeFocus()
	now = b.after(now)
	b.expireTurn(now) // latch zero before any potentially blocking I/O
	var data []byte
	if b.turn != 0 {
		if frame, err := b.read(); err == nil {
			data = frame
		} else {
			// Only ENOENT while claiming the public file is an idle poll.
			// A vanished private file after the rename is a read error.
			var rename *os.LinkError
			if !errors.As(err, &rename) {
				t.failures++
				t.operation = "read"
			} else if !errors.Is(err, os.ErrNotExist) {
				t.failures++
				t.operation = "rename"
			}
		}
		now = b.after(now)
		t.read = max(t.read, now.Sub(t.polled))
	}
	b.checkIP(now)
	now = b.after(now)
	if b.turn != 0 {
		// Even an empty read may cross a lease or a notice deadline and
		// cause a new foreground challenge. Recheck the window after I/O.
		b.observeFocus()
		now = b.after(now)
	}
	if t.failures != 0 {
		b.invalidate("ipc-invalid")
	}
	b.expireTurn(now) // a read can itself cross the lease
	accepted := data != nil && b.receive(data, now)
	if !b.waitNotice.IsZero() && !now.Before(b.waitNotice) {
		b.dirty = true // show the advisory warning even if the game is paused
	}
	if b.dirty {
		start := b.after(now)
		err := b.publish(now)
		end := b.after(start)
		t.publish = end.Sub(start)
		if accepted {
			b.last = now
		}
		if err != nil {
			b.invalidate("ipc-publish")
		} else if end.Sub(b.issued) >= lease {
			// Even a successful but slow write can expose a dead challenge.
			// Skip its response and pause until a new turn is published.
			b.loseTurn()
		} else {
			b.dirty = false
			t.gap, t.read, t.failures, t.operation = 0, 0, 0, ""
		}
	}
	return true
}
