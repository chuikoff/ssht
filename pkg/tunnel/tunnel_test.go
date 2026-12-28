package tunnel

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTunnelSpecs(t *testing.T) {
	localTun := &Tunnel{
		ID:          "123",
		Name:        "Postgres",
		Type:        TypeLocal,
		Host:        "db-server",
		BindAddress: "127.0.0.1",
		LocalPort:   5432,
		RemoteHost:  "localhost",
		RemotePort:  5432,
	}

	if localTun.ForwardFlag() != "-L" {
		t.Errorf("Expected -L, got %s", localTun.ForwardFlag())
	}
	if localTun.ForwardSpec() != "127.0.0.1:5432:localhost:5432" {
		t.Errorf("Unexpected spec: %s", localTun.ForwardSpec())
	}

	remoteTun := &Tunnel{
		ID:         "456",
		Name:       "Web Hook",
		Type:       TypeRemote,
		Host:       "remote-vps",
		RemotePort: 8080,
		RemoteHost: "127.0.0.1",
		LocalPort:  3000,
	}
	if remoteTun.ForwardFlag() != "-R" {
		t.Errorf("Expected -R, got %s", remoteTun.ForwardFlag())
	}
	if remoteTun.ForwardSpec() != "8080:127.0.0.1:3000" {
		t.Errorf("Unexpected remote spec: %s", remoteTun.ForwardSpec())
	}
	remoteTun.BindAddress = "0.0.0.0"
	if remoteTun.ForwardSpec() != "0.0.0.0:8080:127.0.0.1:3000" {
		t.Errorf("Unexpected remote bind spec: %s", remoteTun.ForwardSpec())
	}
	if probeHost("0.0.0.0") != "127.0.0.1" || probeHost("::") != "127.0.0.1" || probeHost("10.0.0.1") != "10.0.0.1" {
		t.Fatalf("probeHost mismatch: %q %q %q", probeHost("0.0.0.0"), probeHost("::"), probeHost("10.0.0.1"))
	}

	dynamicTun := &Tunnel{
		ID:          "789",
		Name:        "SOCKS Proxy",
		Type:        TypeDynamic,
		Host:        "proxy-host",
		BindAddress: "127.0.0.1",
		LocalPort:   1080,
	}
	if dynamicTun.ForwardFlag() != "-D" {
		t.Errorf("Expected -D, got %s", dynamicTun.ForwardFlag())
	}
	if dynamicTun.ForwardSpec() != "127.0.0.1:1080" {
		t.Errorf("Unexpected dynamic spec: %s", dynamicTun.ForwardSpec())
	}
}

func TestTunnelStore(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "ssht-test-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	filePath := filepath.Join(tmpDir, "tunnels.json")
	store := &TunnelStore{filePath: filePath}

	tunnels, err := store.Load()
	if err != nil {
		t.Fatalf("Load on empty failed: %v", err)
	}
	if len(tunnels) != 0 {
		t.Fatalf("Expected 0 tunnels, got %d", len(tunnels))
	}

	tun := &Tunnel{
		ID:        "t1",
		Name:      "Test Tunnel",
		Type:      TypeLocal,
		Host:      "myserver",
		LocalPort: 8080,
	}

	if err := store.Save([]*Tunnel{tun}); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	loaded, err := store.Load()
	if err != nil {
		t.Fatalf("Load after save failed: %v", err)
	}
	if len(loaded) != 1 || loaded[0].Name != "Test Tunnel" {
		t.Fatalf("Loaded unexpected data: %+v", loaded)
	}
}

func TestRunningTracker(t *testing.T) {
	tmpDir := t.TempDir()
	runPath := filepath.Join(tmpDir, "running.json")
	tracker := NewRunningTrackerWithPath(runPath)

	// Set running with current process PID (which is alive!)
	currentPid := os.Getpid()
	tracker.SetRunning("t1", currentPid, time.Now())

	records := tracker.Load()
	if rec, ok := records["t1"]; !ok || rec.PID != currentPid {
		t.Fatalf("Expected t1 to be recorded with PID %d, got %+v", currentPid, records)
	}

	// Set running with an invalid/dead PID (e.g. 99999999)
	tracker.SetRunning("t2", 99999999, time.Now())
	records = tracker.Load()
	if _, ok := records["t2"]; ok {
		t.Fatalf("Dead PID should have been cleaned up automatically by Load")
	}

	// Remove t1
	tracker.Remove("t1")
	records = tracker.Load()
	if len(records) != 0 {
		t.Fatalf("Expected 0 records after Remove, got %d", len(records))
	}
}

func TestRecordedProcessMatchesCurrentPID(t *testing.T) {
	pid := os.Getpid()
	if !isRecordedProcess(pid, time.Now()) {
		t.Fatal("current process should match a stamp taken now")
	}
	if isRecordedProcess(pid, time.Now().Add(-time.Hour)) {
		t.Fatal("current process must not match a stamp from an hour ago")
	}
	if isRecordedProcess(99999999, time.Now()) {
		t.Fatal("dead pid matched")
	}
}

func TestToggleStopsReconnecting(t *testing.T) {
	mgr := testManager(t)
	tun := &Tunnel{ID: "t1", Name: "n", Type: TypeLocal, Host: "h", LocalPort: 9, AutoReconnect: true}
	if err := mgr.AddTunnel(tun); err != nil {
		t.Fatal(err)
	}
	mgr.mu.Lock()
	for _, item := range mgr.tunnels {
		if item.ID == "t1" {
			item.Status = StatusReconnecting
		}
	}
	mgr.mu.Unlock()

	if err := mgr.ToggleTunnel("t1"); err != nil {
		t.Fatal(err)
	}
	if mgr.FindTunnel("t1").Status != StatusInactive {
		t.Fatalf("status %s, want INACTIVE", mgr.FindTunnel("t1").Status)
	}
	if err := mgr.startTunnel("t1", false); err != nil {
		t.Fatal(err)
	}
	if mgr.FindTunnel("t1").Status == StatusActive || mgr.FindTunnel("t1").Status == StatusStarting {
		t.Fatal("auto retry started a tunnel the user stopped")
	}
}

func testManager(t *testing.T) *Manager {
	t.Helper()
	mgr, err := NewManagerWithStore(NewTunnelStoreWithPath(filepath.Join(t.TempDir(), "tunnels.json")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mgr.Close() })
	return mgr
}

func TestGetLogNoDeadlock(t *testing.T) {
	tmpDir := t.TempDir()
	store := NewTunnelStoreWithPath(filepath.Join(tmpDir, "tunnels.json"))
	mgr, err := NewManagerWithStore(store)
	if err != nil {
		t.Fatalf("NewManagerWithStore failed: %v", err)
	}
	defer mgr.Close()

	tun := &Tunnel{
		ID:        "test1",
		Name:      "Test",
		LastError: "Some error occurred",
	}
	_ = mgr.AddTunnel(tun)

	// This must not deadlock (previously called FindTunnel inside RLock)
	log := mgr.GetLog("test1")
	if log != "Some error occurred" {
		t.Errorf("Expected 'Some error occurred', got %q", log)
	}
}

func TestBindExposed(t *testing.T) {
	exposed := []string{"0.0.0.0", "::", "[::]", "192.168.1.5", " 10.0.0.1 ", "example"}
	safe := []string{"", "127.0.0.1", "::1", "[::1]", "localhost", "LocalHost"}
	for _, b := range exposed {
		if !BindExposed(b) {
			t.Errorf("BindExposed(%q) = false", b)
		}
	}
	for _, b := range safe {
		if BindExposed(b) {
			t.Errorf("BindExposed(%q) = true", b)
		}
	}
}

func TestWriteFileAtomicKeepsTarget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "tunnels.json")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(target, []byte("{")); err == nil {
		t.Fatal("rename onto a directory must fail")
	}
	info, err := os.Stat(target)
	if err != nil || !info.IsDir() {
		t.Fatalf("directory target was destroyed: %v", err)
	}
	left, err := filepath.Glob(target + ".tmp.*")
	if err != nil || len(left) != 0 {
		t.Fatalf("temp left behind: %v %v", left, err)
	}

	file := filepath.Join(dir, "ok.json")
	if err := os.WriteFile(file, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(file, []byte("new")); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(file)
	if err != nil || string(got) != "new" {
		t.Fatalf("replace: %q %v", got, err)
	}
}
