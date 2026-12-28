package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func filledTunnelModal(bind string) *TunnelModal {
	m := NewTunnelModal(ModalModeAdd, nil, []string{"edge"})
	m.Inputs[fieldTunnelName].SetValue("db")
	m.Inputs[fieldTunnelHost].SetValue("edge")
	m.Inputs[fieldLocalPort].SetValue("5432")
	m.Inputs[fieldRemoteHost].SetValue("127.0.0.1")
	m.Inputs[fieldRemotePort].SetValue("5432")
	m.Inputs[fieldBindAddress].SetValue(bind)
	return m
}

func TestTunnelModalConfirmsExposedBind(t *testing.T) {
	m := filledTunnelModal("0.0.0.0")
	tun, closed, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if closed || tun != nil {
		t.Fatal("first enter on 0.0.0.0 should stay open")
	}
	if m.ErrMessage == "" {
		t.Fatal("expected confirmation")
	}

	m.Inputs[fieldBindAddress].SetValue("192.168.1.5")
	tun, closed, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if closed || tun != nil {
		t.Fatal("a new address should ask again")
	}

	tun, closed, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !closed || tun == nil || tun.BindAddress != "192.168.1.5" {
		t.Fatalf("second enter should save, closed=%v tun=%v", closed, tun)
	}
}

func TestTunnelModalLoopbackSavesOnce(t *testing.T) {
	m := filledTunnelModal("127.0.0.1")
	tun, closed, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !closed || tun == nil || tun.BindAddress != "127.0.0.1" {
		t.Fatalf("loopback should save on the first enter, closed=%v tun=%v", closed, tun)
	}
}

func TestTunnelModalMouseSaveConfirms(t *testing.T) {
	m := filledTunnelModal("0.0.0.0")
	click := tea.MouseMsg{X: 50, Y: 27, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft}
	tun, closed := m.HandleMouse(click, 100, 40)
	if closed || tun != nil {
		t.Fatal("first save click should stay open")
	}
	tun, closed = m.HandleMouse(click, 100, 40)
	if !closed || tun == nil || tun.BindAddress != "0.0.0.0" {
		t.Fatalf("second save click should save, closed=%v tun=%v", closed, tun)
	}
}
