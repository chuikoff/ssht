package session

import (
	"sync"

	"sshtunnels/pkg/session/vt"
)

// BtopSSHArgs is the OpenSSH command line for a remote btop.
// IdentitiesOnly matches every other ssh the app starts. -t asks for a remote TTY,
// which btop needs. The command is separate arguments, not one shell string.
// LANG is set on the command because ssh does not always forward the local UTF-8
// locale, and btop exits when it sees none. The name only has to end in UTF-8.
func BtopSSHArgs(target string) []string {
	return []string{"-o", "IdentitiesOnly=yes", "-t", "--", target, "env", "LC_ALL=C.UTF-8", "LANG=C.UTF-8", "btop"}
}

// RemoteTerm is one remote full-screen process (btop) outside SessionManager,
// so it does not show up as a dashboard SSH tab.
type RemoteTerm struct {
	pty    PTYDevice
	vt     vt.Terminal
	closed bool
	mu     sync.Mutex
	once   sync.Once
	notify func()
}

// StartRemote runs ssh to target and command btop inside a local PTY.
func StartRemote(target string, cols, rows int, notify func()) (*RemoteTerm, error) {
	if cols < 1 {
		cols = 80
	}
	if rows < 1 {
		rows = 24
	}
	ptyDev, err := StartPTY("ssh", BtopSSHArgs(target), cols, rows)
	if err != nil {
		return nil, err
	}
	term := newPTYTerm(ptyDev, cols, rows)
	r := &RemoteTerm{pty: ptyDev, vt: term, notify: notify}
	go r.readLoop()
	go func() {
		_, _ = ptyDev.Wait()
		r.Close()
	}()
	return r, nil
}

func (r *RemoteTerm) readLoop() {
	buf := make([]byte, 4096)
	var leftover []byte
	for {
		n, err := r.pty.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			if len(leftover) > 0 {
				chunk = append(leftover, chunk...)
				leftover = nil
			}
			valid, tail := splitIncompleteUTF8(chunk)
			if len(valid) > 0 {
				_, _ = r.vt.Write(valid)
				r.ping()
			}
			if len(tail) > 0 {
				leftover = append([]byte{}, tail...)
			}
		}
		if err != nil {
			break
		}
	}
	r.Close()
}

func (r *RemoteTerm) ping() {
	if r.notify != nil {
		r.notify()
	}
}

// Close kills the ssh process tree once.
func (r *RemoteTerm) Close() {
	if r == nil {
		return
	}
	r.once.Do(func() {
		r.mu.Lock()
		r.closed = true
		p := r.pty
		r.mu.Unlock()
		if p != nil {
			_ = p.Close()
		}
		r.ping()
	})
}

// Closed reports whether the process has exited or been killed.
func (r *RemoteTerm) Closed() bool {
	if r == nil {
		return true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closed
}

// Write sends bytes to the remote PTY.
func (r *RemoteTerm) Write(b []byte) error {
	if r == nil || len(b) == 0 {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.pty == nil {
		return nil
	}
	_, err := r.pty.Write(b)
	return err
}

// Resize updates the local PTY and the virtual terminal.
func (r *RemoteTerm) Resize(cols, rows int) {
	if r == nil || cols < 1 || rows < 1 {
		return
	}
	r.mu.Lock()
	if r.closed || r.pty == nil {
		r.mu.Unlock()
		return
	}
	p := r.pty
	t := r.vt
	r.mu.Unlock()
	_ = p.Resize(cols, rows)
	if t != nil {
		t.Resize(cols, rows)
	}
}

// VTMode returns the remote terminal's current mode flags.
func (r *RemoteTerm) VTMode() vt.ModeFlag {
	if r == nil || r.vt == nil {
		return 0
	}
	r.vt.Lock()
	m := r.vt.Mode()
	r.vt.Unlock()
	return m
}

// Mouse reports whether the remote app asked for mouse tracking.
func (r *RemoteTerm) Mouse() bool {
	return r.VTMode()&vt.ModeMouseMask != 0
}

// Render returns the current frame with \n line breaks.
func (r *RemoteTerm) Render() string {
	if r == nil || r.vt == nil {
		return ""
	}
	return RenderVT(r.vt)
}
