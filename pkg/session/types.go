package session

import (
	"fmt"
	"io"
	"sync"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"sshtunnels/pkg/session/vt"
)

// PTYDevice defines the interface for an OS pseudoconsole device.
type PTYDevice interface {
	io.ReadWriteCloser
	Resize(cols, rows int) error
	Wait() (int, error)
}

// SessionState represents the connection lifecycle state of an embedded SSH session.
type SessionState int

const (
	SessionStateConnecting SessionState = iota // 🟡 Подключение...
	SessionStateConnected                      // 🟢 В сети
	SessionStateClosed                         // 🔴 Отключен
)

// Session represents a single embedded SSH or shell session.
type Session struct {
	ID                string
	Alias             string
	Target            string
	PTY               PTYDevice
	VT                vt.Terminal
	ScrollOffset      int
	StartedAt         time.Time
	ConnectedAt       time.Time
	ExitCode          int
	State             SessionState
	Closed            bool
	connectedReported bool
	mu                sync.Mutex
}

// Close terminates the session and its underlying PTY device.
func (s *Session) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Closed {
		return nil
	}
	s.Closed = true
	s.State = SessionStateClosed
	if s.PTY != nil {
		return s.PTY.Close()
	}
	return nil
}

// IsClosed checks if session is closed.
func (s *Session) IsClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Closed || s.State == SessionStateClosed
}

// IsConnected checks if session is alive and connected.
func (s *Session) IsConnected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.Closed && s.State == SessionStateConnected
}

// GetState returns the current SessionState thread-safely.
func (s *Session) GetState() SessionState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.State
}

// SetConnected marks the session as successfully established. Returns true if state changed.
func (s *Session) SetConnected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Closed || s.State == SessionStateConnected {
		return false
	}
	s.State = SessionStateConnected
	s.ConnectedAt = time.Now()
	return true
}

// ReportConnected returns true the first time it is called after the session enters Connected state.
func (s *Session) ReportConnected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.State == SessionStateConnected && !s.connectedReported {
		s.connectedReported = true
		return true
	}
	return false
}

// StatusIcon returns a visual status badge icon ("🟡", "🟢", "🔴").
func (s *Session) StatusIcon() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch s.State {
	case SessionStateConnected:
		return "🟢"
	case SessionStateClosed:
		return "🔴"
	default:
		return "🟡"
	}
}

// StatusText returns a human-readable status description.
func (s *Session) StatusText() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch s.State {
	case SessionStateConnected:
		return "🟢 В сети"
	case SessionStateClosed:
		return "🔴 Отключен"
	default:
		return "🟡 Подключение..."
	}
}

var specialKeySeqs = map[tea.KeyType]string{
	tea.KeyUp:             "\x1b[A",
	tea.KeyDown:           "\x1b[B",
	tea.KeyRight:          "\x1b[C",
	tea.KeyLeft:           "\x1b[D",
	tea.KeyHome:           "\x1b[H",
	tea.KeyEnd:            "\x1b[F",
	tea.KeyPgUp:           "\x1b[5~",
	tea.KeyPgDown:         "\x1b[6~",
	tea.KeyDelete:         "\x1b[3~",
	tea.KeyInsert:         "\x1b[2~",
	tea.KeyShiftTab:       "\x1b[Z",
	tea.KeyShiftUp:        "\x1b[1;2A",
	tea.KeyShiftDown:      "\x1b[1;2B",
	tea.KeyShiftRight:     "\x1b[1;2C",
	tea.KeyShiftLeft:      "\x1b[1;2D",
	tea.KeyShiftHome:      "\x1b[1;2H",
	tea.KeyShiftEnd:       "\x1b[1;2F",
	tea.KeyCtrlUp:         "\x1b[1;5A",
	tea.KeyCtrlDown:       "\x1b[1;5B",
	tea.KeyCtrlRight:      "\x1b[1;5C",
	tea.KeyCtrlLeft:       "\x1b[1;5D",
	tea.KeyCtrlHome:       "\x1b[1;5H",
	tea.KeyCtrlEnd:        "\x1b[1;5F",
	tea.KeyCtrlShiftUp:    "\x1b[1;6A",
	tea.KeyCtrlShiftDown:  "\x1b[1;6B",
	tea.KeyCtrlShiftRight: "\x1b[1;6C",
	tea.KeyCtrlShiftLeft:  "\x1b[1;6D",
	tea.KeyCtrlShiftHome:  "\x1b[1;6H",
	tea.KeyCtrlShiftEnd:   "\x1b[1;6F",
	tea.KeyF1:             "\x1bOP",
	tea.KeyF2:             "\x1bOQ",
	tea.KeyF3:             "\x1bOR",
	tea.KeyF4:             "\x1bOS",
	tea.KeyF5:             "\x1b[15~",
	tea.KeyF6:             "\x1b[17~",
	tea.KeyF7:             "\x1b[18~",
	tea.KeyF8:             "\x1b[19~",
	tea.KeyF9:             "\x1b[20~",
	tea.KeyF10:            "\x1b[21~",
	tea.KeyF11:            "\x1b[23~",
	tea.KeyF12:            "\x1b[24~",
	tea.KeyF13:            "\x1b[25~",
	tea.KeyF14:            "\x1b[26~",
	tea.KeyF15:            "\x1b[28~",
	tea.KeyF16:            "\x1b[29~",
	tea.KeyF17:            "\x1b[31~",
	tea.KeyF18:            "\x1b[32~",
	tea.KeyF19:            "\x1b[33~",
	tea.KeyF20:            "\x1b[34~",
}

var altKeySeqs = map[tea.KeyType]string{
	tea.KeyUp:             "\x1b[1;3A",
	tea.KeyDown:           "\x1b[1;3B",
	tea.KeyRight:          "\x1b[1;3C",
	tea.KeyLeft:           "\x1b[1;3D",
	tea.KeyHome:           "\x1b[1;3H",
	tea.KeyEnd:            "\x1b[1;3F",
	tea.KeyShiftUp:        "\x1b[1;4A",
	tea.KeyShiftDown:      "\x1b[1;4B",
	tea.KeyShiftRight:     "\x1b[1;4C",
	tea.KeyShiftLeft:      "\x1b[1;4D",
	tea.KeyShiftHome:      "\x1b[1;4H",
	tea.KeyShiftEnd:       "\x1b[1;4F",
	tea.KeyCtrlUp:         "\x1b[1;7A",
	tea.KeyCtrlDown:       "\x1b[1;7B",
	tea.KeyCtrlRight:      "\x1b[1;7C",
	tea.KeyCtrlLeft:       "\x1b[1;7D",
	tea.KeyCtrlHome:       "\x1b[1;7H",
	tea.KeyCtrlEnd:        "\x1b[1;7F",
	tea.KeyCtrlShiftUp:    "\x1b[1;8A",
	tea.KeyCtrlShiftDown:  "\x1b[1;8B",
	tea.KeyCtrlShiftRight: "\x1b[1;8C",
	tea.KeyCtrlShiftLeft:  "\x1b[1;8D",
	tea.KeyCtrlShiftHome:  "\x1b[1;8H",
	tea.KeyCtrlShiftEnd:   "\x1b[1;8F",
	tea.KeyPgUp:           "\x1b[5;3~",
	tea.KeyPgDown:         "\x1b[6;3~",
	tea.KeyDelete:         "\x1b[3;3~",
	tea.KeyInsert:         "\x1b[2;3~",
}

var appCursorSeqs = map[tea.KeyType]string{
	tea.KeyUp:    "\x1bOA",
	tea.KeyDown:  "\x1bOB",
	tea.KeyRight: "\x1bOC",
	tea.KeyLeft:  "\x1bOD",
	tea.KeyHome:  "\x1bOH",
	tea.KeyEnd:   "\x1bOF",
}

// KeyToBytes converts a Bubble Tea KeyMsg to raw bytes suitable for PTY input.
func KeyToBytes(k tea.KeyMsg) []byte {
	return KeyToBytesForMode(k, 0)
}

// KeyToBytesForMode converts a Bubble Tea KeyMsg to raw PTY bytes respecting terminal modes such as DECCKM.
func KeyToBytesForMode(k tea.KeyMsg, mode vt.ModeFlag) []byte {
	// Standard ASCII control keys (0..31 and 127)
	if k.Type >= tea.KeyNull && k.Type <= tea.KeyCtrlQuestionMark {
		b := byte(k.Type)
		if k.Type == tea.KeyEnter {
			b = '\r'
		}
		if k.Alt {
			return []byte{0x1b, b}
		}
		return []byte{b}
	}

	if k.Type == tea.KeySpace {
		if k.Alt {
			return []byte{0x1b, ' '}
		}
		return []byte{' '}
	}

	if k.Type == tea.KeyRunes || len(k.Runes) > 0 {
		// Windows Console Input emits KeyRunes{0} for standalone modifier keys (Alt, Ctrl, Win, CapsLock, Alt+Shift).
		b := nonNullRunes(k.Runes)
		if len(b) == 0 {
			return nil
		}
		if altSendsEscape(k) {
			return append([]byte{0x1b}, b...)
		}
		return b
	}

	if k.Alt {
		if seq, ok := altKeySeqs[k.Type]; ok {
			return []byte(seq)
		}
	} else if mode&vt.ModeAppCursor != 0 {
		if seq, ok := appCursorSeqs[k.Type]; ok {
			return []byte(seq)
		}
	}

	if seq, ok := specialKeySeqs[k.Type]; ok {
		return []byte(seq)
	}
	return nil
}

func nonNullRunes(runes []rune) []byte {
	if len(runes) == 0 {
		return nil
	}
	out := make([]byte, 0, len(runes))
	var buf [utf8.UTFMax]byte
	for _, r := range runes {
		if r == 0 {
			continue
		}
		n := utf8.EncodeRune(buf[:], r)
		out = append(out, buf[:n]...)
	}
	return out
}

// MouseToBytes encodes a Bubble Tea mouse event for the remote application when mouse tracking is active.
// x and y are 1-based coordinates inside the terminal viewport.
func MouseToBytes(msg tea.MouseMsg, x, y, cols, rows int, mode vt.ModeFlag) []byte {
	if mode&vt.ModeMouseMask == 0 || cols < 1 || rows < 1 {
		return nil
	}
	if x < 1 {
		x = 1
	} else if x > cols {
		x = cols
	}
	if y < 1 {
		y = 1
	} else if y > rows {
		y = rows
	}

	var btn int
	switch msg.Button {
	case tea.MouseButtonLeft:
		btn = 0
	case tea.MouseButtonMiddle:
		btn = 1
	case tea.MouseButtonRight:
		btn = 2
	case tea.MouseButtonWheelUp:
		btn = 64
	case tea.MouseButtonWheelDown:
		btn = 65
	case tea.MouseButtonWheelLeft:
		btn = 66
	case tea.MouseButtonWheelRight:
		btn = 67
	case tea.MouseButtonNone:
		if msg.Action != tea.MouseActionMotion || mode&vt.ModeMouseMany == 0 {
			return nil
		}
		btn = 3
	default:
		return nil
	}

	switch msg.Action {
	case tea.MouseActionMotion:
		if mode&(vt.ModeMouseMotion|vt.ModeMouseMany) == 0 {
			return nil
		}
		btn += 32
	case tea.MouseActionRelease:
		if btn >= 64 || mode&vt.ModeMouseX10 != 0 {
			return nil
		}
	}

	if msg.Shift {
		btn += 4
	}
	if msg.Alt {
		btn += 8
	}
	if msg.Ctrl {
		btn += 16
	}

	if mode&vt.ModeMouseSgr != 0 {
		end := "M"
		if msg.Action == tea.MouseActionRelease {
			end = "m"
		}
		return []byte(fmt.Sprintf("\x1b[<%d;%d;%d%s", btn, x, y, end))
	}

	// Legacy X10/Normal mouse encoding encodes button=3 on release and shifts values by +32.
	if msg.Action == tea.MouseActionRelease {
		btn = (btn &^ 3) | 3
	}
	if x > 223 {
		x = 223
	}
	if y > 223 {
		y = 223
	}
	return []byte{0x1b, '[', 'M', byte(32 + btn), byte(32 + x), byte(32 + y)}
}

// altSendsEscape reports whether Alt should be encoded as ESC (meta).
// shortcut: Alt+punctuation is sent as the character itself. Windows AltGr arrives as Alt+symbol, and an ESC prefix makes ssh reject the password. ASCII letters stay meta (Alt+x).
func altSendsEscape(k tea.KeyMsg) bool {
	if !k.Alt || len(k.Runes) == 0 {
		return false
	}
	for _, r := range k.Runes {
		if r == 0 {
			continue
		}
		if r < 'A' || (r > 'Z' && r < 'a') || r > 'z' {
			return false
		}
	}
	return true
}
