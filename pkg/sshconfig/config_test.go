package sshconfig

import (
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
	if h3.DisplayName() != "edge-west (192.0.2.13)" {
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
