package tunnel

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// logBuf is the stderr capture for one ssh process.
// ssh writes it while the UI and the exit watcher read it.
type logBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *logBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *logBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// ActiveProcess holds the running command and captured logs.
type ActiveProcess struct {
	Cmd    *exec.Cmd
	stderr *logBuf
}

// Manager orchestrates tunnel lifecycle and persistence.
type Manager struct {
	mu                sync.RWMutex
	store             *TunnelStore
	running           *RunningTracker
	tunnels           []*Tunnel
	processes         map[string]*ActiveProcess // key: tunnel.ID
	userStopped       map[string]bool           // key: tunnel.ID
	reconnectAttempts map[string]int            // key: tunnel.ID
	stopWatchdog      chan struct{}
}

// NewManager creates a manager and loads existing tunnel configs.
func NewManager() (*Manager, error) {
	store, err := NewTunnelStore()
	if err != nil {
		return nil, err
	}
	return NewManagerWithStore(store)
}

// NewManagerWithStore creates a manager using an injected TunnelStore.
func NewManagerWithStore(store *TunnelStore) (*Manager, error) {
	tunnels, err := store.Load()
	if err != nil {
		return nil, err
	}

	running := NewRunningTrackerWithPath(filepath.Join(filepath.Dir(store.filePath), "ssht_running.json"))

	m := &Manager{
		store:             store,
		running:           running,
		tunnels:           tunnels,
		processes:         make(map[string]*ActiveProcess),
		userStopped:       make(map[string]bool),
		reconnectAttempts: make(map[string]int),
		stopWatchdog:      make(chan struct{}),
	}

	// Initial sync with OS running processes
	m.syncRunningStateLocked()

	// Start post-sleep watchdog timer
	go m.runWatchdog()

	return m, nil
}

// syncRunningStateLocked synchronizes in-memory tunnel statuses with OS process table.
func (m *Manager) syncRunningStateLocked() {
	records := m.running.Load()
	for _, t := range m.tunnels {
		if rec, ok := records[t.ID]; ok && isRecordedProcess(rec.PID, rec.StartedAt) {
			t.Status = StatusActive
			t.PID = rec.PID
			t.StartedAt = rec.StartedAt
			continue
		}
		if _, localRunning := m.processes[t.ID]; localRunning {
			continue
		}
		// Inherited ssh exited. A local waiter handles its own reconnect.
		if t.Status == StatusActive && t.AutoReconnect && !m.userStopped[t.ID] {
			t.Status = StatusReconnecting
			t.PID = 0
			continue
		}
		if t.Status == StatusActive {
			t.Status = StatusInactive
			t.PID = 0
		}
	}
}

// Close stops the manager's background watchdog.
func (m *Manager) Close() {
	select {
	case <-m.stopWatchdog:
	default:
		close(m.stopWatchdog)
	}
}

// runWatchdog restarts inherited tunnels after they exit, and restarts
// listeners that died while the machine was asleep.
func (m *Manager) runWatchdog() {
	ticker := time.NewTicker(4 * time.Second)
	defer ticker.Stop()
	lastTick := time.Now()

	for {
		select {
		case <-m.stopWatchdog:
			return
		case now := <-ticker.C:
			woke := now.Sub(lastTick) > 12*time.Second
			lastTick = now

			m.mu.Lock()
			m.syncRunningStateLocked()
			var inherited []string
			var sleepy []Tunnel
			for _, t := range m.tunnels {
				if m.userStopped[t.ID] {
					continue
				}
				// attempts > 0 means the process waiter already scheduled a retry.
				if t.Status == StatusReconnecting && m.reconnectAttempts[t.ID] == 0 {
					inherited = append(inherited, t.ID)
					continue
				}
				if woke && t.Status == StatusActive && t.Type != TypeRemote {
					sleepy = append(sleepy, *t)
				}
			}
			m.mu.Unlock()

			for i := range sleepy {
				if !sleepy[i].IsPortListening() {
					_ = m.StopTunnel(sleepy[i].ID)
					time.Sleep(500 * time.Millisecond)
					_ = m.StartTunnel(sleepy[i].ID)
				}
			}
			for _, id := range inherited {
				_ = m.startTunnel(id, false)
			}
			// Restart work can take longer than one tick. Don't treat that delay as machine sleep.
			lastTick = time.Now()
		}
	}
}

// GetTunnels returns the list of all tunnels with updated runtime statuses.
func (m *Manager) GetTunnels() []*Tunnel {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.syncRunningStateLocked()

	// Return cloned copies to prevent race conditions during rendering
	copies := make([]*Tunnel, len(m.tunnels))
	for i, t := range m.tunnels {
		cp := *t
		copies[i] = &cp
	}
	return copies
}

// SetTunnels replaces all tunnels and persists them.
func (m *Manager) SetTunnels(tunnels []*Tunnel) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	var unique []*Tunnel
	seen := make(map[string]bool)
	for _, t := range tunnels {
		if t.ID != "" && seen[t.ID] {
			continue
		}
		if t.ID != "" {
			seen[t.ID] = true
		}
		t.Status = StatusInactive
		unique = append(unique, t)
	}

	m.tunnels = unique
	return m.store.Save(m.tunnels)
}

// FindTunnel finds a tunnel by ID.
func (m *Manager) FindTunnel(id string) *Tunnel {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, t := range m.tunnels {
		if t.ID == id {
			return t
		}
	}
	return nil
}

// AddTunnel adds a new tunnel (or updates if ID already exists) and persists it.
func (m *Manager) AddTunnel(t *Tunnel) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if t.ID == "" {
		t.ID = GenerateID()
	}
	t.Status = StatusInactive

	for i, existing := range m.tunnels {
		if existing.ID == t.ID {
			m.tunnels[i] = t
			return m.store.Save(m.tunnels)
		}
	}

	m.tunnels = append(m.tunnels, t)
	return m.store.Save(m.tunnels)
}

// UpdateTunnel updates an existing tunnel.
func (m *Manager) UpdateTunnel(t *Tunnel) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	for i, existing := range m.tunnels {
		if existing.ID == t.ID {
			if proc, ok := m.processes[t.ID]; ok && proc.Cmd != nil && proc.Cmd.Process != nil {
				killProcess(proc.Cmd.Process.Pid, existing.StartedAt)
				delete(m.processes, t.ID)
			}
			m.running.Remove(t.ID)
			t.Status = StatusInactive
			m.tunnels[i] = t
			return m.store.Save(m.tunnels)
		}
	}
	return fmt.Errorf("tunnel not found: %s", t.ID)
}

// DeleteTunnel removes a tunnel and stops it if running.
func (m *Manager) DeleteTunnel(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	var startedAt time.Time
	for _, t := range m.tunnels {
		if t.ID == id {
			startedAt = t.StartedAt
			break
		}
	}
	if proc, ok := m.processes[id]; ok && proc.Cmd != nil && proc.Cmd.Process != nil {
		killProcess(proc.Cmd.Process.Pid, startedAt)
		delete(m.processes, id)
	}
	m.running.Remove(id)

	var filtered []*Tunnel
	for _, t := range m.tunnels {
		if t.ID != id {
			filtered = append(filtered, t)
		}
	}
	m.tunnels = filtered
	return m.store.Save(m.tunnels)
}

// StartTunnel launches the SSH tunnel process because the user asked.
func (m *Manager) StartTunnel(id string) error {
	return m.startTunnel(id, true)
}

// startTunnel launches ssh. An automatic retry bails out when the user has stopped the tunnel.
func (m *Manager) startTunnel(id string, userInitiated bool) error {
	m.mu.Lock()

	if !userInitiated && m.userStopped[id] {
		m.mu.Unlock()
		return nil
	}
	if userInitiated {
		m.userStopped[id] = false
	}

	var t *Tunnel
	for _, item := range m.tunnels {
		if item.ID == id {
			t = item
			break
		}
	}
	if t == nil {
		m.mu.Unlock()
		return fmt.Errorf("tunnel not found: %s", id)
	}

	// Check if already active and alive
	if t.Status == StatusActive && isRecordedProcess(t.PID, t.StartedAt) {
		m.mu.Unlock()
		return nil
	}

	// Check if local port is already in use
	if t.Type != TypeRemote && t.IsPortListening() {
		t.Status = StatusFailed
		t.LastError = fmt.Sprintf("Port %d is already in use by another application", t.LocalPort)
		m.mu.Unlock()
		return errors.New(t.LastError)
	}

	t.Status = StatusStarting
	t.LastError = ""

	args := []string{
		"-N",
		"-o", "ExitOnForwardFailure=yes",
		"-o", "ServerAliveInterval=30",
		"-o", "ServerAliveCountMax=3",
		"-o", "BatchMode=yes",
		"-o", "IdentitiesOnly=yes",
		t.ForwardFlag(), t.ForwardSpec(),
		"--",
		t.Host,
	}

	cmd := exec.Command("ssh", args...)
	stderrLog := &logBuf{}
	cmd.Stderr = stderrLog

	if err := cmd.Start(); err != nil {
		t.Status = StatusFailed
		t.LastError = fmt.Sprintf("Failed to spawn ssh: %v", err)
		m.mu.Unlock()
		return err
	}

	pid := cmd.Process.Pid
	t.PID = pid
	t.StartedAt = time.Now()
	startedAt := t.StartedAt

	act := &ActiveProcess{
		Cmd:    cmd,
		stderr: stderrLog,
	}
	m.processes[t.ID] = act
	m.running.SetRunning(t.ID, pid, t.StartedAt)

	// Goroutine monitoring process exit
	go func(tunID string, proc *ActiveProcess) {
		err := proc.Cmd.Wait()
		m.mu.Lock()
		defer m.mu.Unlock()

		m.running.Remove(tunID)

		var cur *Tunnel
		for _, item := range m.tunnels {
			if item.ID == tunID {
				cur = item
				break
			}
		}

		if m.processes[tunID] == proc {
			delete(m.processes, tunID)
			if cur != nil {
				cur.PID = 0
				stoppedByUser := m.userStopped[tunID]

				if !stoppedByUser && cur.AutoReconnect {
					attempt := m.reconnectAttempts[tunID]
					if attempt >= 10 {
						cur.Status = StatusFailed
						cur.LastError = "Превышен лимит попыток переподключения (10)"
						return
					}

					delaySec := 2 << attempt
					if delaySec > 60 {
						delaySec = 60
					}
					delay := time.Duration(delaySec) * time.Second
					m.reconnectAttempts[tunID]++

					cur.Status = StatusReconnecting
					cur.LastError = fmt.Sprintf("Переподключение #%d через %v...", attempt+1, delay)

					go func(reconnectID string, d time.Duration) {
						time.Sleep(d)
						_ = m.startTunnel(reconnectID, false)
					}(tunID, delay)
					return
				}

				if err != nil {
					cur.Status = StatusFailed
					msg := strings.TrimSpace(proc.stderr.String())
					if msg == "" {
						msg = err.Error()
					}
					cur.LastError = msg
				} else {
					cur.Status = StatusInactive
				}
			}
		}
	}(t.ID, act)

	// Release mutex before waiting to avoid deadlock & UI freeze
	m.mu.Unlock()

	// Wait briefly to verify whether process fast-fails
	failed := false
	for i := 0; i < 6; i++ {
		time.Sleep(250 * time.Millisecond)
		if !isRecordedProcess(pid, startedAt) {
			failed = true
			break
		}
		if t.Type != TypeRemote && t.IsPortListening() {
			break
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if m.userStopped[t.ID] {
		t.Status = StatusInactive
		t.LastError = ""
		return nil
	}

	if failed || !isRecordedProcess(pid, startedAt) {
		t.Status = StatusFailed
		m.running.Remove(t.ID)
		msg := strings.TrimSpace(stderrLog.String())
		if msg == "" {
			msg = "SSH процесс завершился с ошибкой (проверьте настройки хоста и ключи)"
		}
		t.LastError = msg
		return errors.New(msg)
	}

	m.reconnectAttempts[t.ID] = 0
	t.Status = StatusActive
	t.LastError = ""
	return nil
}

// StopTunnel stops a running tunnel process.
func (m *Manager) StopTunnel(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.userStopped[id] = true
	m.reconnectAttempts[id] = 0
	m.running.Remove(id)

	var t *Tunnel
	for _, item := range m.tunnels {
		if item.ID == id {
			t = item
			break
		}
	}

	if proc, ok := m.processes[id]; ok && proc.Cmd != nil && proc.Cmd.Process != nil {
		started := time.Time{}
		if t != nil {
			started = t.StartedAt
		}
		killProcess(proc.Cmd.Process.Pid, started)
		delete(m.processes, id)
	}

	if t != nil {
		if t.PID > 0 {
			killProcess(t.PID, t.StartedAt)
		}
		t.Status = StatusInactive
		t.PID = 0
		t.LastError = ""
	}

	return nil
}

// StopAll stops all active tunnels across this and external processes.
func (m *Manager) StopAll() {
	m.mu.Lock()
	defer m.mu.Unlock()

	startedByID := make(map[string]time.Time, len(m.tunnels))
	for _, t := range m.tunnels {
		startedByID[t.ID] = t.StartedAt
	}
	for id, proc := range m.processes {
		m.userStopped[id] = true
		m.reconnectAttempts[id] = 0
		if proc.Cmd != nil && proc.Cmd.Process != nil {
			killProcess(proc.Cmd.Process.Pid, startedByID[id])
		}
		delete(m.processes, id)
	}

	records := m.running.Load()
	for _, rec := range records {
		if rec.PID > 0 {
			killProcess(rec.PID, rec.StartedAt)
		}
	}
	m.running.Clear()

	for _, t := range m.tunnels {
		if t.PID > 0 {
			killProcess(t.PID, t.StartedAt)
		}
		t.Status = StatusInactive
		t.PID = 0
		t.LastError = ""
	}
}

// StartAll starts all configured tunnels.
func (m *Manager) StartAll() []error {
	var errs []error
	for _, t := range m.GetTunnels() {
		if err := m.StartTunnel(t.ID); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

// StartAutoStart starts tunnels configured with AutoStart.
func (m *Manager) StartAutoStart() []error {
	var errs []error
	for _, t := range m.GetTunnels() {
		if t.AutoStart {
			if err := m.StartTunnel(t.ID); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errs
}

// ToggleTunnel switches tunnel between active and inactive.
func (m *Manager) ToggleTunnel(id string) error {
	m.mu.RLock()
	var status TunnelStatus
	found := false
	for _, t := range m.tunnels {
		if t.ID == id {
			status = t.Status
			found = true
			break
		}
	}
	m.mu.RUnlock()
	if !found {
		return fmt.Errorf("tunnel not found: %s", id)
	}
	if status == StatusActive || status == StatusStarting || status == StatusReconnecting {
		return m.StopTunnel(id)
	}
	return m.StartTunnel(id)
}

// GetLog returns recent stderr output for a tunnel without recursive lock deadlock.
func (m *Manager) GetLog(id string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if proc, ok := m.processes[id]; ok && proc.stderr != nil {
		return proc.stderr.String()
	}
	for _, t := range m.tunnels {
		if t.ID == id && t.LastError != "" {
			return t.LastError
		}
	}
	return "No logs available."
}

// ActiveCount returns count of running tunnels.
func (m *Manager) ActiveCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.syncRunningStateLocked()

	count := 0
	for _, t := range m.tunnels {
		if t.Status == StatusActive {
			count++
		}
	}
	return count
}

func killProcess(pid int, startedAt time.Time) {
	if !isRecordedProcess(pid, startedAt) {
		return
	}
	if runtime.GOOS == "windows" {
		_ = exec.Command("taskkill", "/F", "/T", "/PID", strconv.Itoa(pid)).Run()
	} else {
		proc, err := os.FindProcess(pid)
		if err == nil {
			_ = proc.Kill()
		}
	}
}
