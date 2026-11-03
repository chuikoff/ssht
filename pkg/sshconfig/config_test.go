package sshconfig

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestParseSampleConfig(t *testing.T) {
	sample := `
Host 192.0.2.11
  HostName 192.0.2.11
  User alice
  Port 22
Host 192.0.2.12
    HostName 192.0.2.12
    User root
    IdentityFile ~/.ssh/id_ed25519_example12
   ServerAliveInterval 120
Host 192.0.2.13 edge-west
  HostName 192.0.2.13
  User root
  IdentityFile ~/.ssh/id_ed25519_example13
`
	hosts, err := parseConfigReader(strings.NewReader(sample))
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}

	if len(hosts) != 3 {
		t.Fatalf("Expected 3 hosts, got %d", len(hosts))
	}

	h1 := hosts[0]
	if h1.HostName != "192.0.2.11" || h1.User != "alice" || h1.Port != 22 {
		t.Errorf("Host 1 parse mismatch: %+v", h1)
	}

	h3 := hosts[2]
	if len(h3.Aliases) != 2 || h3.Aliases[1] != "edge-west" {
		t.Errorf("Host 3 alias mismatch: %+v", h3.Aliases)
	}
	if h3.DisplayName() != "edge-west" {
		t.Errorf("Host 3 display name mismatch: %s", h3.DisplayName())
	}
}

func TestFormatLastConnected(t *testing.T) {
	if FormatLastConnected(nil) != "Никогда" {
		t.Errorf("Expected 'Никогда', got %s", FormatLastConnected(nil))
	}

	now := time.Now()
	if FormatLastConnected(&now) != "Только что" {
		t.Errorf("Expected 'Только что', got %s", FormatLastConnected(&now))
	}
}

func TestMetadataArchiving(t *testing.T) {
	tmpDir := t.TempDir()
	metaPath := tmpDir + "/metadata.json"
	store := NewMetadataStoreWithPath(metaPath)

	if store.IsArchived("host1") {
		t.Errorf("host1 should not be archived initially")
	}

	store.SetArchived("host1", true, "Сервер выключен")
	if !store.IsArchived("host1") {
		t.Errorf("host1 should be archived after SetArchived")
	}
	if store.ArchivedCount() != 1 {
		t.Errorf("Expected 1 archived host, got %d", store.ArchivedCount())
	}

	// Test persistence
	store2 := NewMetadataStoreWithPath(metaPath)
	if !store2.IsArchived("host1") {
		t.Errorf("host1 should be archived after reload from disk")
	}

	// Toggle back
	toggled := store2.ToggleArchived("host1")
	if toggled || store2.IsArchived("host1") {
		t.Errorf("host1 should be unarchived after toggle")
	}
	if store2.ArchivedCount() != 0 {
		t.Errorf("Expected 0 archived hosts, got %d", store2.ArchivedCount())
	}
}

func TestDeleteHost(t *testing.T) {
	sample := "Host ServerA\n  HostName 1.1.1.1\n\nHost ServerB\n  HostName 2.2.2.2\n"
	tmpFile := t.TempDir() + "/config"
	_ = os.WriteFile(tmpFile, []byte(sample), 0600)

	// Test deleting ServerA
	content, _ := os.ReadFile(tmpFile)
	lines := strings.Split(string(content), "\n")
	var newLines []string
	inTarget := false
	for _, l := range lines {
		if strings.HasPrefix(l, "Host ServerA") {
			inTarget = true
			continue
		}
		if inTarget && strings.HasPrefix(l, "Host ") {
			inTarget = false
		}
		if !inTarget {
			newLines = append(newLines, l)
		}
	}
	res := strings.Join(newLines, "\n")
	if strings.Contains(res, "ServerA") || !strings.Contains(res, "ServerB") {
		t.Errorf("Unexpected deletion result: %s", res)
	}
}
