package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"sshtunnels/pkg/session"
	"sshtunnels/pkg/session/vt"
	"sshtunnels/pkg/sshconfig"
)

// startRemote is replaced only by tests. Production starts a real ssh PTY.
var startRemote = session.StartRemote

type btopAction int

const (
	btopStop btopAction = iota
	btopKeep
	btopResize
	btopHold
	btopStart
)

// btopActionFor decides what to do with the ssh process this frame.
// A dead or failed btop is held: the next frame must not start ssh again.
func btopActionFor(alias string, cols, rows int, target, held string, live, closed bool, curC, curR int) btopAction {
	if alias == "" || cols < 20 || rows < 5 {
		return btopStop
	}
	same := target == alias && target != ""
	if live && !closed && same {
		if curC != cols || curR != rows {
			return btopResize
		}
		return btopKeep
	}
	// shortcut: a dead btop is not restarted, otherwise a missing btop loops ssh. Enter or another server starts it.
	if same && (held == alias || closed) {
		return btopHold
	}
	return btopStart
}

// btopPaneSize is the left list and the right PTY inside the dashboard panel.
// The panel wraps at screenW-4, so list + separator + PTY must stay inside that.
func btopPaneSize(screenW, contentH int) (listW, termW, termH int, ok bool) {
	inner := screenW - 4
	termH = contentH
	if inner < 29 || termH < 5 {
		return 0, 0, termH, false
	}
	listW = 22
	if inner < 70 {
		listW = 16
	}
	maxList := inner - 21
	if listW > maxList {
		listW = maxList
	}
	termW = inner - listW - 1
	return listW, termW, termH, termW >= 20 && listW >= 8
}

// btopAlias is the ssh target for one row of the hosts list.
// Wildcard rows stay in the list so the numbers match, but ssh is not started.
func btopAlias(h *sshconfig.HostConfig) string {
	if h == nil || h.IsWildcardHost() {
		return ""
	}
	return h.PrimaryAlias()
}

// BtopView is the server list plus the btop of the selected server.
type BtopView struct {
	Selected  int
	FocusTerm bool

	term    *session.RemoteTerm
	target  string
	held    string
	alias   string
	errText string
	cols    int
	rows    int

	n      int
	scroll int
	page   int

	OriginX  int
	OriginY  int
	RowY     int
	ListW    int
	TermX    int
	TermCols int
	TermRows int
}

// Suspend kills btop and forgets the server. The next visit starts a new ssh.
func (v *BtopView) Suspend() {
	v.drop()
	v.FocusTerm = false
	v.target = ""
	v.held = ""
	v.alias = ""
	v.errText = ""
	v.cols, v.rows = 0, 0
}

func (v *BtopView) drop() {
	if v.term != nil {
		v.term.Close()
		v.term = nil
	}
}

// Move changes the selected server. The list owns the keys, so focus returns to it.
func (v *BtopView) Move(delta int) {
	if v.n == 0 || delta == 0 {
		return
	}
	v.Selected += delta
	if v.Selected < 0 {
		v.Selected = 0
	}
	if v.Selected >= v.n {
		v.Selected = v.n - 1
	}
	v.FocusTerm = false
}

// Page is how many server rows fit under the list header.
func (v *BtopView) Page() int {
	if v.page < 1 {
		return 1
	}
	return v.page
}

// FocusOrRestart focuses btop. A dead pane starts again on the next draw.
func (v *BtopView) FocusOrRestart() {
	if v.alias == "" {
		return
	}
	v.FocusTerm = true
	if v.term != nil && !v.term.Closed() {
		return
	}
	v.drop()
	v.held = ""
}

// Write forwards keys to the remote PTY.
func (v *BtopView) Write(b []byte) {
	if v.term == nil || len(b) == 0 {
		return
	}
	_ = v.term.Write(b)
}

// WriteKey encodes a Bubble Tea KeyMsg using the remote terminal's mode and writes it to the PTY.
func (v *BtopView) WriteKey(msg tea.KeyMsg) {
	if v.term == nil {
		return
	}
	if b := session.KeyToBytesForMode(msg, v.term.VTMode()); len(b) > 0 {
		_ = v.term.Write(b)
	}
}

func (v *BtopView) layoutScroll(n, page int) {
	v.n = n
	if page < 1 {
		page = 1
	}
	v.page = page
	if n == 0 {
		v.Selected = 0
		v.scroll = 0
		return
	}
	if v.Selected >= n {
		v.Selected = n - 1
	}
	if v.Selected < 0 {
		v.Selected = 0
	}
	if v.scroll > v.Selected {
		v.scroll = v.Selected
	}
	if v.Selected >= v.scroll+page {
		v.scroll = v.Selected - page + 1
	}
	if v.scroll < 0 {
		v.scroll = 0
	}
}

func (v *BtopView) attach(alias string, cols, rows int, notify func()) {
	closed := v.term != nil && v.term.Closed()
	live := v.term != nil
	switch btopActionFor(alias, cols, rows, v.target, v.held, live, closed, v.cols, v.rows) {
	case btopStop:
		v.drop()
		v.target, v.held = "", ""
		v.errText = ""
		v.FocusTerm = false
	case btopKeep:
	case btopResize:
		v.term.Resize(cols, rows)
		v.cols, v.rows = cols, rows
	case btopHold:
		if closed {
			v.held = alias
		}
	case btopStart:
		v.drop()
		v.target = alias
		v.held = ""
		v.cols, v.rows = cols, rows
		v.errText = ""
		rt, err := startRemote(alias, cols, rows, notify)
		if err != nil {
			v.errText = err.Error()
			v.held = alias
			return
		}
		v.term = rt
	}
}

// View draws the list and btop. run is false on the quitting frame so ssh is not started again.
func (v *BtopView) View(hosts []*sshconfig.HostConfig, screenW, contentH int, notify func(), run bool) string {
	listW, termW, termH, ok := btopPaneSize(screenW, contentH)
	if !ok {
		if run {
			v.attach("", 0, 0, notify)
		}
		v.ListW = 0
		v.TermCols = 0
		return "окно слишком мало"
	}
	page := termH - 1
	if page < 1 {
		page = 1
	}
	v.layoutScroll(len(hosts), page)
	alias := ""
	if v.Selected >= 0 && v.Selected < len(hosts) {
		alias = btopAlias(hosts[v.Selected])
	}
	v.alias = alias
	if run {
		v.attach(alias, termW, termH, notify)
	}

	v.OriginX = 2
	v.OriginY = 2
	v.RowY = 3
	v.ListW = listW
	v.TermX = 2 + listW + 1
	v.TermCols = termW
	v.TermRows = termH

	sep := strings.Repeat("│\n", termH-1) + "│"
	return lipgloss.JoinHorizontal(lipgloss.Top,
		v.renderList(hosts, listW, termH),
		sep,
		v.renderTerm(termH),
	)
}

func (v *BtopView) renderList(hosts []*sshconfig.HostConfig, listW, termH int) string {
	clip := func(st lipgloss.Style, text string) string {
		return st.Width(listW).MaxHeight(1).Render(text)
	}
	lines := []string{clip(lipgloss.NewStyle().Bold(true).Foreground(AccentColor), "Серверы")}
	if len(hosts) == 0 {
		lines = append(lines, clip(lipgloss.NewStyle().Foreground(TextMuted), "пусто"))
	}
	end := v.scroll + v.page
	if end > len(hosts) {
		end = len(hosts)
	}
	for i := v.scroll; i < end; i++ {
		st := TableRowNormalStyle
		if i == v.Selected {
			st = TableRowSelectedStyle
		}
		name := "—"
		if hosts[i] != nil {
			name = hosts[i].DisplayName()
		}
		label := formatHostNumber(i, len(hosts), i == v.Selected) + " " + name
		lines = append(lines, clip(st, label))
	}
	blank := lipgloss.NewStyle().Width(listW)
	for len(lines) < termH {
		lines = append(lines, blank.Render(""))
	}
	if len(lines) > termH {
		lines = lines[:termH]
	}
	return strings.Join(lines, "\n")
}

func (v *BtopView) renderTerm(termH int) string {
	text := ""
	if v.term != nil {
		text = strings.ReplaceAll(v.term.Render(), "\r\n", "\n")
	}
	if strings.TrimSpace(text) == "" {
		switch {
		case v.errText != "":
			text = v.errText
		case v.alias == "" && v.n == 0:
			text = "нет серверов"
		case v.alias == "":
			text = "для этой строки btop не запускается"
		case v.held != "":
			text = "btop завершился. Enter — снова."
		default:
			text = "запуск btop…"
		}
		text = clipPlain(text, v.TermCols)
	}
	return padLines(text, termH)
}

func clipPlain(s string, n int) string {
	if n < 1 || s == "" {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n == 1 {
		return "…"
	}
	return string(r[:n-1]) + "…"
}

func padLines(s string, n int) string {
	if n < 1 {
		return ""
	}
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	for len(lines) < n {
		lines = append(lines, "")
	}
	return strings.Join(lines, "\n")
}

// HandleMouse selects a server on the left and forwards clicks to btop on the right.
func (v *BtopView) HandleMouse(msg tea.MouseMsg) {
	if v.ListW <= 0 {
		return
	}
	if msg.X >= v.OriginX && msg.X < v.OriginX+v.ListW {
		switch msg.Button {
		case tea.MouseButtonWheelUp:
			v.Move(-3)
		case tea.MouseButtonWheelDown:
			v.Move(3)
		case tea.MouseButtonLeft:
			if msg.Action != tea.MouseActionPress {
				return
			}
			row := msg.Y - v.RowY
			if row < 0 || row >= v.page {
				return
			}
			idx := v.scroll + row
			if idx >= 0 && idx < v.n {
				v.Selected = idx
				v.FocusTerm = false
			}
		}
		return
	}
	if v.TermCols <= 0 || msg.X < v.TermX || msg.X >= v.TermX+v.TermCols || msg.Y < v.OriginY || msg.Y >= v.OriginY+v.TermRows {
		return
	}
	if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft {
		v.FocusTerm = true
	}
	v.writeMouse(msg)
}

func (v *BtopView) writeMouse(msg tea.MouseMsg) {
	if v.term == nil || v.term.Closed() {
		return
	}
	x := msg.X - v.TermX + 1
	y := msg.Y - v.OriginY + 1
	mode := v.term.VTMode()
	if mode&vt.ModeMouseMask == 0 {
		switch msg.Button {
		case tea.MouseButtonWheelUp:
			seq := "\x1b[A\x1b[A\x1b[A"
			if mode&vt.ModeAppCursor != 0 {
				seq = "\x1bOA\x1bOA\x1bOA"
			}
			_ = v.term.Write([]byte(seq))
		case tea.MouseButtonWheelDown:
			seq := "\x1b[B\x1b[B\x1b[B"
			if mode&vt.ModeAppCursor != 0 {
				seq = "\x1bOB\x1bOB\x1bOB"
			}
			_ = v.term.Write([]byte(seq))
		}
		return
	}
	if data := session.MouseToBytes(msg, x, y, v.TermCols, v.TermRows, mode); len(data) > 0 {
		_ = v.term.Write(data)
	}
}
