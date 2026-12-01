package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"sshtunnels/pkg/sshconfig"
)

func TestRenameModalEditsAddress(t *testing.T) {
	m := NewRenameModal(&sshconfig.HostConfig{
		Aliases:      []string{"box", "10.0.0.5"},
		HostName:     "10.0.0.5",
		IdentityFile: "~/.ssh/id_ed25519_example",
	})
	if m.Inputs[renameFieldAlias].Value() != "box" {
		t.Fatalf("alias prefilled %q", m.Inputs[renameFieldAlias].Value())
	}
	if m.Inputs[renameFieldHost].Value() != "10.0.0.5" {
		t.Fatalf("address prefilled %q", m.Inputs[renameFieldHost].Value())
	}
	if !strings.Contains(m.View(), "Ключ SSH остаётся прежним") {
		t.Fatal("modal does not say the key stays")
	}

	m.Inputs[renameFieldHost].SetValue("10.1.2.3")
	alias, host, closed, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !closed || alias != "box" || host != "10.1.2.3" {
		t.Fatalf("save: alias=%q host=%q closed=%v", alias, host, closed)
	}

	m.Inputs[renameFieldHost].SetValue("  ")
	alias, host, closed, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if closed || alias != "" || host != "" {
		t.Fatalf("empty address closed the modal: %q %q %v", alias, host, closed)
	}
	if m.ErrMessage == "" {
		t.Fatal("empty address produced no error")
	}
}
