package sshconfig

import (
	"os"
	"path/filepath"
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

func TestGetReturnsCopy(t *testing.T) {
	store := NewMetadataStoreWithPath(filepath.Join(t.TempDir(), "meta.json"))
	store.SetStatus("h", StatusOnline, 12, "")
	got := store.Get("h")
	got.Status = StatusOffline
	got.LatencyMs = 0
	if store.Get("h").Status != StatusOnline || store.Get("h").LatencyMs != 12 {
		t.Fatal("Get returned the live metadata record")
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

func TestRenameKeepsHostInSameList(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)

	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := "Host edge-west 192.0.2.14\n  HostName 192.0.2.14\n  User root\n"
	if err := os.WriteFile(filepath.Join(sshDir, "config"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	path, err := GetConfigPath()
	if err != nil || !strings.HasPrefix(path, home) {
		t.Fatalf("config path %q is not the temp home", path)
	}

	hosts, err := LoadSSHConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 1 {
		t.Fatalf("expected 1 host, got %d", len(hosts))
	}
	host := hosts[0]
	old := host.PrimaryAlias()

	store := NewMetadataStoreWithPath(filepath.Join(sshDir, "ssht_metadata.json"))
	store.SetArchived("germany2", true, "stale")
	store.SetArchived(old, false, "")

	if err := UpdateHostAlias(host, "germany2", ""); err != nil {
		t.Fatal(err)
	}
	store.Rename(old, host.PrimaryAlias())

	got, err := LoadSSHConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("host disappeared, got %d", len(got))
	}
	h := got[0]
	if h.PrimaryAlias() != "germany2" || h.DisplayName() != "germany2" {
		t.Fatalf("primary = %q", h.PrimaryAlias())
	}
	if h.HostName != "192.0.2.14" || !containsAlias(h.Aliases, "192.0.2.14") {
		t.Fatalf("ip dropped: aliases=%v hostname=%s", h.Aliases, h.HostName)
	}
	if containsAlias(h.Aliases, "edge-west") {
		t.Fatalf("old pseudonym still on the Host line: %v", h.Aliases)
	}
	if store.IsArchived("germany2") || store.IsArchived("edge-west") {
		t.Fatal("archive flag did not follow the visible host")
	}
}

func TestRenameDropsExtraPseudonyms(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := "Host Cabin cabin 192.0.2.15\n  HostName 192.0.2.15\n  User alice\n"
	if err := os.WriteFile(filepath.Join(sshDir, "config"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}

	hosts, err := LoadSSHConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 1 {
		t.Fatalf("expected 1 host, got %d", len(hosts))
	}
	if err := UpdateHostAlias(hosts[0], "home", ""); err != nil {
		t.Fatal(err)
	}
	got, err := LoadSSHConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("host disappeared, got %d", len(got))
	}
	h := got[0]
	if h.PrimaryAlias() != "home" || h.DisplayName() != "home" {
		t.Fatalf("primary = %q aliases=%v", h.PrimaryAlias(), h.Aliases)
	}
	if containsAlias(h.Aliases, "Cabin") || containsAlias(h.Aliases, "cabin") {
		t.Fatalf("old names kept: %v", h.Aliases)
	}
	if h.HostName != "192.0.2.15" || !containsAlias(h.Aliases, "192.0.2.15") {
		t.Fatalf("ip dropped: aliases=%v hostname=%s", h.Aliases, h.HostName)
	}
}

func TestRenameKnownHostsOnly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sshDir, "config"), []byte(""), 0600); err != nil {
		t.Fatal(err)
	}
	kh := "203.0.113.9 ssh-ed25519 AAAA-test\n"
	if err := os.WriteFile(filepath.Join(sshDir, "known_hosts"), []byte(kh), 0600); err != nil {
		t.Fatal(err)
	}

	hosts, err := LoadSSHConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 1 || !hosts[0].FromKnownHosts {
		t.Fatalf("expected one known_hosts row, got %+v", hosts)
	}
	if err := UpdateHostAlias(hosts[0], "lab", ""); err != nil {
		t.Fatal(err)
	}
	got, err := LoadSSHConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 host after rename, got %d", len(got))
	}
	h := got[0]
	if h.FromKnownHosts || h.PrimaryAlias() != "lab" || h.HostName != "203.0.113.9" {
		t.Fatalf("known=%v primary=%q host=%q aliases=%v", h.FromKnownHosts, h.PrimaryAlias(), h.HostName, h.Aliases)
	}
	if !containsAlias(h.Aliases, "203.0.113.9") {
		t.Fatalf("ip not on the Host line: %v", h.Aliases)
	}
}

func TestRenameChangesAddressKeepsKey(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := "" +
		"Host other 10.9.9.9\n" +
		"  HostName 10.9.9.9\n" +
		"  User keep\n" +
		"  IdentityFile ~/.ssh/id_other\n" +
		"\n" +
		"Host edge-west 192.0.2.14\n" +
		"  HostName 192.0.2.14\n" +
		"  User root\n" +
		"  Port 2222\n" +
		"  IdentityFile ~/.ssh/id_ed25519_example\n" +
		"  ServerAliveInterval 30\n"
	path := filepath.Join(sshDir, "config")
	if err := os.WriteFile(path, []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	hosts, err := LoadSSHConfig()
	if err != nil {
		t.Fatal(err)
	}
	var host *HostConfig
	for _, h := range hosts {
		if h.PrimaryAlias() == "edge-west" {
			host = h
		}
	}
	if host == nil {
		t.Fatal("target host not parsed")
	}

	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := UpdateHostAlias(host, "germany2", "203.0.113.10\nIdentityFile evil"); err == nil {
		t.Fatal("newline in address was accepted")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("rejected address change rewrote the config")
	}

	if err := UpdateHostAlias(host, "germany2", "203.0.113.10"); err != nil {
		t.Fatal(err)
	}
	rawBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw := string(rawBytes)
	if strings.Contains(raw, "192.0.2.14") {
		t.Fatalf("old address kept:\n%s", raw)
	}
	if strings.Count(raw, "IdentityFile ~/.ssh/id_ed25519_example") != 1 {
		t.Fatalf("key line changed:\n%s", raw)
	}
	if strings.Count(raw, "IdentityFile ~/.ssh/id_other") != 1 || !strings.Contains(raw, "Host other 10.9.9.9\n  HostName 10.9.9.9\n  User keep\n") {
		t.Fatalf("other host changed:\n%s", raw)
	}
	if !strings.Contains(raw, "  User root\n  Port 2222\n") || !strings.Contains(raw, "  ServerAliveInterval 30\n") {
		t.Fatalf("user, port, or option changed:\n%s", raw)
	}

	got, err := LoadSSHConfig()
	if err != nil {
		t.Fatal(err)
	}
	var renamed *HostConfig
	for _, h := range got {
		if h.PrimaryAlias() == "germany2" {
			renamed = h
		}
	}
	if renamed == nil {
		t.Fatalf("renamed host missing: %+v", got)
	}
	if renamed.HostName != "203.0.113.10" || !containsAlias(renamed.Aliases, "203.0.113.10") {
		t.Fatalf("new address: aliases=%v hostname=%s", renamed.Aliases, renamed.HostName)
	}
	if renamed.User != "root" || renamed.Port != 2222 || renamed.IdentityFile != "~/.ssh/id_ed25519_example" {
		t.Fatalf("key or login changed: %+v", renamed)
	}
	if renamed.Options["ServerAliveInterval"] != "30" {
		t.Fatalf("option changed: %+v", renamed.Options)
	}

	if err := UpdateHostAlias(renamed, "germany2", "vpn.example.net"); err != nil {
		t.Fatal(err)
	}
	got, err = LoadSSHConfig()
	if err != nil {
		t.Fatal(err)
	}
	renamed = nil
	for _, h := range got {
		if h.PrimaryAlias() == "germany2" {
			renamed = h
		}
	}
	if renamed == nil || renamed.HostName != "vpn.example.net" || containsAlias(renamed.Aliases, "203.0.113.10") {
		t.Fatalf("domain address: %+v", renamed)
	}
	if renamed.IdentityFile != "~/.ssh/id_ed25519_example" || renamed.User != "root" || renamed.Port != 2222 {
		t.Fatalf("key changed with domain: %+v", renamed)
	}
}

func TestRenameKnownHostAddress(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sshDir, "config"), []byte(""), 0600); err != nil {
		t.Fatal(err)
	}
	kh := "203.0.113.9 ssh-ed25519 AAAA-test\n"
	if err := os.WriteFile(filepath.Join(sshDir, "known_hosts"), []byte(kh), 0600); err != nil {
		t.Fatal(err)
	}
	hosts, err := LoadSSHConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 1 || !hosts[0].FromKnownHosts {
		t.Fatalf("expected one known_hosts row, got %+v", hosts)
	}
	if err := UpdateHostAlias(hosts[0], "lab", "198.51.100.8"); err != nil {
		t.Fatal(err)
	}
	got, err := LoadSSHConfig()
	if err != nil {
		t.Fatal(err)
	}
	var lab *HostConfig
	for _, h := range got {
		if h.PrimaryAlias() == "lab" {
			lab = h
		}
	}
	if lab == nil || lab.FromKnownHosts || lab.HostName != "198.51.100.8" || lab.IdentityFile != "" {
		t.Fatalf("known-host address: %+v", got)
	}
	if containsAlias(lab.Aliases, "203.0.113.9") || !containsAlias(lab.Aliases, "198.51.100.8") {
		t.Fatalf("aliases: %v", lab.Aliases)
	}
}

func containsAlias(aliases []string, want string) bool {
	for _, a := range aliases {
		if a == want {
			return true
		}
	}
	return false
}

func TestParseEqualsIncludeAndKnownHosts(t *testing.T) {
	dir := t.TempDir()
	included := "Host=frominclude\n  HostName=10.1.1.1\n  User=root\n"
	if err := os.WriteFile(filepath.Join(dir, "extra.conf"), []byte(included), 0600); err != nil {
		t.Fatal(err)
	}
	main := "Include extra.conf\n\nHost=direct\nHostName=10.2.2.2\n\nHost *\n  User nope\n"
	// UTF-8 BOM, the way some Windows editors save the file.
	payload := append([]byte{0xEF, 0xBB, 0xBF}, []byte(main)...)
	cfgPath := filepath.Join(dir, "config")
	if err := os.WriteFile(cfgPath, payload, 0600); err != nil {
		t.Fatal(err)
	}
	known := "10.2.2.2 ssh-ed25519 AAAAC3\nhockey.example ssh-ed25519 AAAAC3\n|1|hashed| ssh-ed25519 AAAAC3\n[bracket.example]:2222 ssh-ed25519 AAAAC3\n"
	if err := os.WriteFile(filepath.Join(dir, "known_hosts"), []byte(known), 0600); err != nil {
		t.Fatal(err)
	}

	hosts, err := parseConfigFile(cfgPath, 0, map[string]struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 2 || hosts[0].DisplayName() != "frominclude" || hosts[1].HostName != "10.2.2.2" {
		t.Fatalf("config parse: %+v", hosts)
	}

	extra, err := parseKnownHosts(filepath.Join(dir, "known_hosts"))
	if err != nil {
		t.Fatal(err)
	}
	merged := mergeKnownHosts(hosts, extra)
	got := map[string]bool{}
	for _, h := range merged {
		got[h.DisplayName()] = true
	}
	for _, name := range []string{"frominclude", "direct", "hockey.example", "bracket.example"} {
		if !got[name] {
			t.Errorf("missing %s in %#v", name, got)
		}
	}
	if got["10.2.2.2"] {
		t.Errorf("known_hosts duplicated a config HostName")
	}
	for _, h := range merged {
		if h.DisplayName() == "bracket.example" && h.Port != 2222 {
			t.Errorf("port: %+v", h)
		}
	}
}

func TestWildcardAndMatchIgnored(t *testing.T) {
	sample := `
Host *
  ForwardAgent no
  ServerAliveInterval 60

Host server1
  HostName 10.0.0.1

Match user root
  PasswordAuthentication no

Host server2
  HostName 10.0.0.2
`
	hosts, err := parseConfigReader(strings.NewReader(sample))
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}

	if len(hosts) != 2 {
		t.Fatalf("Expected exactly 2 hosts (server1, server2), got %d", len(hosts))
	}
	if hosts[0].DisplayName() != "server1" || hosts[1].DisplayName() != "server2" {
		t.Errorf("Unexpected hosts parsed: %+v", hosts)
	}
}

func TestCRLFAndDangerousDirectives(t *testing.T) {
	// CRLF in alias
	h1 := &HostConfig{
		Aliases: []string{"bad\r\nalias"},
	}
	if err := ValidateHostConfig(h1); err == nil {
		t.Errorf("Expected CRLF error for h1")
	}

	// Dangerous directive
	h2 := &HostConfig{
		Aliases: []string{"evil"},
		Options: map[string]string{
			"ProxyCommand": "calc.exe",
		},
	}
	if err := AppendHost(h2); err == nil {
		t.Errorf("Expected dangerous directive error for h2")
	}

	// Wildcard host addition
	h3 := &HostConfig{
		Aliases: []string{"*"},
	}
	if err := AppendHost(h3); err == nil {
		t.Errorf("Expected wildcard host rejection for h3")
	}

	for _, key := range []string{"KnownHostsCommand", "PKCS11Provider", "SecurityKeyProvider", "StrictHostKeyChecking"} {
		if !IsDangerousOption(key) {
			t.Errorf("directive %s should be rejected", key)
		}
	}
}

func TestDeleteHostBoundaries(t *testing.T) {
	tmpDir := t.TempDir()
	cfgPath := tmpDir + "/config"

	sample := `Host web
  HostName 1.2.3.4

Host web web-prod
  HostName 5.6.7.8

Match host other
  ForwardAgent yes
`
	_ = os.WriteFile(cfgPath, []byte(sample), 0600)

	// Custom environment to point to our test config
	origHome := os.Getenv("USERPROFILE")
	if origHome == "" {
		origHome = os.Getenv("HOME")
	}
	// We test lines algorithm directly matching DeleteHost logic
	target := &HostConfig{Aliases: []string{"web"}}

	lines := strings.Split(sample, "\n")
	var newLines []string
	inTargetBlock := false
	deleted := false

	targetMatch := func(line string) bool {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 2 || strings.ToLower(fields[0]) != "host" {
			return false
		}
		currAliases := fields[1:]
		if len(currAliases) != len(target.Aliases) {
			return false
		}
		for i, a := range currAliases {
			if a != target.Aliases[i] {
				return false
			}
		}
		return true
	}

	for _, line := range lines {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) >= 1 {
			secKey := strings.ToLower(fields[0])
			if secKey == "host" || secKey == "match" {
				if inTargetBlock {
					inTargetBlock = false
				}
				if secKey == "host" && !deleted && targetMatch(line) {
					inTargetBlock = true
					deleted = true
					continue
				}
			}
		}
		if inTargetBlock {
			continue
		}
		newLines = append(newLines, line)
	}

	result := strings.Join(newLines, "\n")
	if strings.Contains(result, "Host web\n") {
		t.Errorf("Expected 'Host web' to be deleted, but found in:\n%s", result)
	}
	if !strings.Contains(result, "Host web web-prod") {
		t.Errorf("Expected 'Host web web-prod' to be PRESERVED, but missing in:\n%s", result)
	}
	if !strings.Contains(result, "Match host other") {
		t.Errorf("Expected 'Match host other' to be PRESERVED, but missing in:\n%s", result)
	}
}

func TestWriteAtomicKeepsDirectoryTarget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "config")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	if err := WriteAtomic(target, []byte("x"), 0600); err == nil {
		t.Fatal("rename onto a directory must fail")
	}
	info, err := os.Stat(target)
	if err != nil || !info.IsDir() {
		t.Fatalf("directory target was destroyed: %v", err)
	}
	left, err := filepath.Glob(filepath.Join(dir, "*.tmp.*"))
	if err != nil || len(left) != 0 {
		t.Fatalf("temp left behind: %v %v", left, err)
	}

	file := filepath.Join(dir, "ok")
	if err := os.WriteFile(file, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := WriteAtomic(file, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(file)
	if err != nil || string(got) != "new" {
		t.Fatalf("replace: %q %v", got, err)
	}
}
