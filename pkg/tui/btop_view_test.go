package tui

import (
	"errors"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"sshtunnels/pkg/session"
	"sshtunnels/pkg/sshconfig"
	"sshtunnels/pkg/tunnel"
)

func TestBtopActionNoRestartLoop(t *testing.T) {
	const alias = "box"
	if got := btopActionFor(alias, 80, 24, "", "", false, false, 0, 0); got != btopStart {
		t.Fatalf("first open = %v, want start", got)
	}
	if got := btopActionFor(alias, 80, 24, alias, "", true, false, 80, 24); got != btopKeep {
		t.Fatalf("live = %v, want keep", got)
	}
	if got := btopActionFor(alias, 90, 24, alias, "", true, false, 80, 24); got != btopResize {
		t.Fatalf("resize = %v, want resize", got)
	}
	if got := btopActionFor(alias, 80, 24, alias, "", true, true, 80, 24); got != btopHold {
		t.Fatalf("exited = %v, want hold", got)
	}
	if got := btopActionFor(alias, 80, 24, alias, alias, false, false, 80, 24); got != btopHold {
		t.Fatalf("held = %v, want hold", got)
	}
	if got := btopActionFor(alias, 80, 24, alias, "", false, false, 80, 24); got != btopStart {
		t.Fatalf("enter retry = %v, want start", got)
	}
	if got := btopActionFor("other", 80, 24, alias, alias, true, false, 80, 24); got != btopStart {
		t.Fatalf("other server = %v, want start", got)
	}
	if got := btopActionFor("", 80, 24, alias, "", true, false, 80, 24); got != btopStop {
		t.Fatalf("no server = %v, want stop", got)
	}
	if got := btopActionFor(alias, 10, 4, alias, "", true, false, 80, 24); got != btopStop {
		t.Fatalf("tiny pane = %v, want stop", got)
	}
}

func TestBtopPaneFitsPanel(t *testing.T) {
	listW, termW, termH, ok := btopPaneSize(100, 20)
	if !ok || termH != 20 {
		t.Fatalf("size 100x20 ok=%v h=%d", ok, termH)
	}
	if listW+1+termW != 100-4 {
		t.Fatalf("pane %d+1+%d, want %d", listW, termW, 96)
	}
	listW, termW, _, ok = btopPaneSize(60, 10)
	if !ok || listW+1+termW != 56 {
		t.Fatalf("narrow pane list=%d term=%d ok=%v", listW, termW, ok)
	}
	if _, _, _, ok = btopPaneSize(40, 4); ok {
		t.Fatal("tiny window should not start btop")
	}
}

func TestBtopSelectionFollowsHosts(t *testing.T) {
	meta, err := sshconfig.NewMetadataStore()
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := tunnel.NewManager()
	if err != nil {
		t.Fatal(err)
	}
	app := NewAppModel(mgr, meta)
	app.HostsView.Hosts = []*sshconfig.HostConfig{
		{Aliases: []string{"one"}},
		{Aliases: []string{"two"}},
		{Aliases: []string{"three"}},
	}
	app.HostsView.ApplyFilter()
	app.HostsView.SelectedIndex = 2
	app.moveBtop(-1)
	if app.HostsView.SelectedIndex != 1 || app.Btop.Selected != 1 {
		t.Fatalf("hosts=%d btop=%d", app.HostsView.SelectedIndex, app.Btop.Selected)
	}
}

func TestBtopAliasKeepsRowNumbers(t *testing.T) {
	wild := &sshconfig.HostConfig{Aliases: []string{"*"}}
	box := &sshconfig.HostConfig{Aliases: []string{"box"}}
	if btopAlias(wild) != "" || btopAlias(nil) != "" {
		t.Fatal("wildcard and nil must not start ssh")
	}
	if btopAlias(box) != "box" {
		t.Fatal("alias")
	}
	if formatHostNumber(0, 2, false) != " 1" || formatHostNumber(1, 2, true) != ">2" {
		t.Fatalf("numbers %q %q", formatHostNumber(0, 2, false), formatHostNumber(1, 2, true))
	}
}

func TestBtopViewDoesNotLoopSSH(t *testing.T) {
	calls := 0
	orig := startRemote
	startRemote = func(string, int, int, func()) (*session.RemoteTerm, error) {
		calls++
		return nil, errors.New("нет btop")
	}
	t.Cleanup(func() { startRemote = orig })

	v := &BtopView{}
	hosts := []*sshconfig.HostConfig{{Aliases: []string{"box"}}}
	_ = v.View(hosts, 100, 20, nil, false)
	if calls != 0 {
		t.Fatalf("quitting frame started ssh %d times", calls)
	}
	_ = v.View(hosts, 100, 20, nil, true)
	_ = v.View(hosts, 100, 20, nil, true)
	if calls != 1 {
		t.Fatalf("ssh starts = %d, want 1", calls)
	}
	v.FocusOrRestart()
	_ = v.View(hosts, 100, 20, nil, true)
	if calls != 2 {
		t.Fatalf("after enter starts = %d, want 2", calls)
	}
}

func TestBtopMouseSelectsRow(t *testing.T) {
	v := &BtopView{OriginX: 2, RowY: 3, ListW: 22, n: 3, page: 10, TermX: 25, TermCols: 40, TermRows: 12, OriginY: 2}
	v.HandleMouse(tea.MouseMsg{X: 4, Y: 4, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if v.Selected != 1 || v.FocusTerm {
		t.Fatalf("list click selected=%d focus=%v", v.Selected, v.FocusTerm)
	}
	v.HandleMouse(tea.MouseMsg{X: 30, Y: 5, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if !v.FocusTerm {
		t.Fatal("term click should focus btop")
	}
}
