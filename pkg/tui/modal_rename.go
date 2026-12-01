package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"sshtunnels/pkg/sshconfig"
)

const (
	renameFieldAlias = iota
	renameFieldHost
	renameFieldCount
)

type RenameModal struct {
	Host       *sshconfig.HostConfig
	FocusIndex int
	Inputs     []textinput.Model
	ErrMessage string
}

func NewRenameModal(host *sshconfig.HostConfig) *RenameModal {
	inputs := make([]textinput.Model, renameFieldCount)
	for i := range inputs {
		ti := textinput.New()
		ti.Cursor.Style = lipgloss.NewStyle().Foreground(AccentColor)
		ti.CharLimit = 120
		inputs[i] = ti
	}
	inputs[renameFieldAlias].CharLimit = 60
	inputs[renameFieldAlias].Placeholder = "например: prod-server, main-vps"
	inputs[renameFieldHost].Placeholder = "IP или домен, например 192.168.1.100"
	if name := host.CustomName(); name != "" {
		inputs[renameFieldAlias].SetValue(name)
	}
	if dest := host.Destination(); dest != "" {
		inputs[renameFieldHost].SetValue(dest)
	}
	inputs[renameFieldAlias].Focus()

	return &RenameModal{
		Host:   host,
		Inputs: inputs,
	}
}

func (m *RenameModal) setFocus(idx int) {
	if idx < 0 || idx >= renameFieldCount {
		return
	}
	m.Inputs[m.FocusIndex].Blur()
	m.FocusIndex = idx
	m.Inputs[m.FocusIndex].Focus()
}

func (m *RenameModal) values() (string, string, error) {
	alias := strings.TrimSpace(m.Inputs[renameFieldAlias].Value())
	host := strings.TrimSpace(m.Inputs[renameFieldHost].Value())
	if alias == "" {
		return "", "", fmt.Errorf("псевдоним не может быть пустым")
	}
	if strings.ContainsAny(alias, " \t") {
		return "", "", fmt.Errorf("псевдоним не может содержать пробел")
	}
	if host == "" {
		return "", "", fmt.Errorf("адрес не может быть пустым")
	}
	if strings.ContainsAny(host, " \t") {
		return "", "", fmt.Errorf("адрес не может содержать пробел")
	}
	return alias, host, nil
}

func (m *RenameModal) confirm() (string, string, bool) {
	alias, host, err := m.values()
	if err != nil {
		m.ErrMessage = err.Error()
		return "", "", false
	}
	return alias, host, true
}

func (m *RenameModal) HandleMouse(msg tea.MouseMsg, screenWidth, screenHeight int) (string, string, bool) {
	if msg.Action != tea.MouseActionPress || msg.Button != tea.MouseButtonLeft {
		return "", "", false
	}

	view := m.View()
	lines := strings.Split(view, "\n")
	modalHeight := len(lines)
	modalWidth := lipgloss.Width(view)
	topY := (screenHeight - modalHeight) / 2
	leftX := (screenWidth - modalWidth) / 2
	relY := msg.Y - topY

	aliasRow, hostRow, buttonRow := -1, -1, -1
	for i, line := range lines {
		if aliasRow < 0 && strings.Contains(line, "Псевдоним") {
			aliasRow = i
		}
		if hostRow < 0 && strings.Contains(line, "Адрес:") {
			hostRow = i
		}
		if strings.Contains(line, "Отмена") {
			buttonRow = i
		}
	}
	if relY == aliasRow {
		m.setFocus(renameFieldAlias)
		return "", "", false
	}
	if relY == hostRow {
		m.setFocus(renameFieldHost)
		return "", "", false
	}
	if relY == buttonRow {
		relX := msg.X - leftX
		if relX >= 0 && relX < modalWidth/2 {
			return m.confirm()
		}
		if relX >= modalWidth/2 && relX < modalWidth {
			return "", "", true
		}
	}
	return "", "", false
}

func (m *RenameModal) Update(msg tea.Msg) (string, string, bool, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "esc":
			return "", "", true, nil
		case "tab", "down", "shift+tab", "up":
			next := renameFieldHost
			if m.FocusIndex == renameFieldHost {
				next = renameFieldAlias
			}
			m.setFocus(next)
			return "", "", false, nil
		case "enter":
			alias, host, ok := m.confirm()
			return alias, host, ok, nil
		}
	}

	var cmd tea.Cmd
	m.Inputs[m.FocusIndex], cmd = m.Inputs[m.FocusIndex].Update(msg)
	return "", "", false, cmd
}

func (m *RenameModal) View() string {
	labels := []string{"Псевдоним: ", "Адрес:     "}

	var sb strings.Builder
	sb.WriteString(ModalTitleStyle.Render("  ИМЯ И АДРЕС SSH ПОДКЛЮЧЕНИЯ  "))
	sb.WriteString("\n\n")

	for i := 0; i < renameFieldCount; i++ {
		labelStyle := lipgloss.NewStyle().Foreground(TextMuted).Width(12)
		if m.FocusIndex == i {
			labelStyle = labelStyle.Bold(true).Foreground(AccentColor)
		}
		sb.WriteString(labelStyle.Render(labels[i]))
		sb.WriteString(m.Inputs[i].View())
		sb.WriteString("\n")
	}

	sb.WriteString(lipgloss.NewStyle().Foreground(TextMuted).Render("Ключ SSH остаётся прежним"))
	sb.WriteString("\n")

	if m.ErrMessage != "" {
		sb.WriteString("\n" + ErrorNotificationStyle.Render("Ошибка: "+m.ErrMessage) + "\n")
	} else {
		sb.WriteString("\n")
	}

	sb.WriteString(lipgloss.NewStyle().Foreground(SubtleColor).Render(
		"[Tab] Поле   [Enter/Клик] Сохранить   [Esc/Клик] Отмена",
	))

	return ModalContainerStyle.Render(sb.String())
}
