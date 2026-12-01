package backup

import (
	"os"
	"path/filepath"
	"testing"

	"sshtunnels/pkg/sshconfig"
	"sshtunnels/pkg/tunnel"
)

func TestExportAndImport(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "ssht-backup-test-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	backupFile := filepath.Join(tmpDir, "backup.json")
	tunnels1File := filepath.Join(tmpDir, "tunnels1.json")
	tunnels2File := filepath.Join(tmpDir, "tunnels2.json")
	meta1File := filepath.Join(tmpDir, "meta1.json")
	meta2File := filepath.Join(tmpDir, "meta2.json")

	store1 := tunnel.NewTunnelStoreWithPath(tunnels1File)
	manager, err := tunnel.NewManagerWithStore(store1)
	if err != nil {
		t.Fatalf("Failed to create tunnel manager: %v", err)
	}

	tun := &tunnel.Tunnel{
		ID:        "b-tun-1",
		Name:      "Backup Test Tunnel",
		Type:      tunnel.TypeLocal,
		Host:      "test-host",
		LocalPort: 9090,
	}
	_ = manager.AddTunnel(tun)

	metaStore := sshconfig.NewMetadataStoreWithPath(meta1File)
	metaStore.RecordConnection("test-host")
	metaStore.SetArchived("test-host", true, "maintenance")

	// Export
	exportedPath, err := Export(backupFile, manager, metaStore)
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	if exportedPath != backupFile {
		t.Errorf("Expected path %s, got %s", backupFile, exportedPath)
	}

	// Verify file exists and is non-empty
	info, err := os.Stat(backupFile)
	if err != nil || info.Size() == 0 {
		t.Fatalf("Backup file was not created properly: %v", err)
	}

	// Import into new clean manager
	store2 := tunnel.NewTunnelStoreWithPath(tunnels2File)
	newManager, _ := tunnel.NewManagerWithStore(store2)
	newMetaStore := sshconfig.NewMetadataStoreWithPath(meta2File)

	// Import with overwrite=true
	res, err := Import(backupFile, newManager, newMetaStore, true)
	if err != nil {
		t.Fatalf("Import failed: %v", err)
	}
	if res.TunnelsImported != 1 {
		t.Errorf("Expected 1 tunnel imported, got %d", res.TunnelsImported)
	}

	// Verify archive state restored
	restoredMeta := newMetaStore.Get("test-host")
	if !restoredMeta.Archived {
		t.Errorf("Expected restored host to be archived")
	}
	if restoredMeta.ArchivedReason != "maintenance" {
		t.Errorf("Expected archived reason 'maintenance', got %q", restoredMeta.ArchivedReason)
	}
	if restoredMeta.LastConnected == nil {
		t.Errorf("Expected LastConnected timestamp to be preserved")
	}

	// Verify tunnel restored
	found := false
	for _, it := range newManager.GetTunnels() {
		if it.ID == "b-tun-1" && it.Name == "Backup Test Tunnel" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("Exported tunnel was not found after import")
	}
}

func TestImportMergeAssignsEmptyIDs(t *testing.T) {
	dir := t.TempDir()
	store := tunnel.NewTunnelStoreWithPath(filepath.Join(dir, "tunnels.json"))
	mgr, err := tunnel.NewManagerWithStore(store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mgr.Close() })
	meta := sshconfig.NewMetadataStoreWithPath(filepath.Join(dir, "meta.json"))

	raw := []byte(`{"version":"1.0.0","tunnels":[
		{"name":"a","type":"local","host":"h","local_port":1},
		{"name":"b","type":"local","host":"h","local_port":2}
	]}`)
	path := filepath.Join(dir, "backup.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	res, err := Import(path, mgr, meta, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.TunnelsImported != 2 {
		t.Fatalf("imported %d, want 2", res.TunnelsImported)
	}
	got := mgr.GetTunnels()
	if len(got) != 2 || got[0].ID == "" || got[1].ID == "" || got[0].ID == got[1].ID {
		t.Fatalf("ids = %q %q", got[0].ID, got[1].ID)
	}
}
