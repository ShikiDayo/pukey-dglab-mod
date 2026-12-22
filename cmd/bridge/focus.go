package main

type focusMonitor struct {
	parent        uint32
	foregroundPID func() uint32 // zero: no foreground window or lookup failed
	foreground    bool
	resume        bool // this challenge was issued in foreground and no loss was observed since
}

func (b *bridge) observeFocus() {
	m := &b.focus
	if m.foregroundPID == nil {
		return
	}
	pid := m.foregroundPID()
	m.foreground = pid != 0 && pid == m.parent
	if !m.foreground {
		m.resume = false // don't rotate the turn: it could carry an emergency stop
	}
	// A NULL HWND under Proton can mean a native Linux window. Treat it
	// like any other background window; only a matching PID permits return.
	if !m.foreground && b.ip != "" && b.prev.protocol == 4 {
		b.d.ObserveFocus()
	}
}
