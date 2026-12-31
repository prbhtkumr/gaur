package main

import (
	"testing"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
)

func TestStateResetOnModeSwitch(t *testing.T) {
	cfg := DefaultConfig()
	m := testModel(t, modeInstall, cfg)

	// 1. Simulate user state in modeInstall
	m.textInput.SetValue("vim")
	m.lastQuery = "vim"
	m.packageDetails = "Some details about vim"
	m.detailsForPackage = "vim"

	// 2. Switch to Dashboard (n)
	newModel, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(cfg.Keys.DashboardMode[0])})
	m = newModel.(*model)

	if m.mode != modeDashboard {
		t.Errorf("Expected modeDashboard, got %v", m.mode)
	}

	// Verify resets
	if m.textInput.Value() != "" {
		t.Error("Search input was not cleared after switching to dashboard")
	}
	if m.packageDetails != "" {
		t.Error("Package details was not cleared after switching to dashboard")
	}
}

func TestStateResetTransitionToRemove(t *testing.T) {
	cfg := DefaultConfig()
	m := testModel(t, modeInstall, cfg)
	m.textInput.SetValue("fzf")
	m.packageDetails = "fzf details"

	// Switch to Remove (r)
	newModel, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(cfg.Keys.RemoveMode[0])})
	m = newModel.(*model)

	if m.mode != modeRemove {
		t.Fatalf("Expected modeRemove, got %v", m.mode)
	}

	if m.textInput.Value() != "" {
		t.Error("Search input should be empty in new mode")
	}
	if m.packageDetails != "" {
		t.Error("Package details should be cleared in new mode")
	}
}

func TestStateResetOnSelectiveExit(t *testing.T) {
	cfg := DefaultConfig()
	m := testModel(t, modeUpdate, cfg)
	m.mode = modeUpdateSelective
	m.textInput.Focus()
	m.textInput.SetValue("lib")
	m.packageDetails = "lib details"

	// Exit via ESC
	newModel, _ := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = newModel.(*model)

	if m.mode != modeUpdate {
		t.Errorf("Expected return to modeUpdate, got %v", m.mode)
	}

	if m.textInput.Value() != "" {
		t.Error("Search input should be cleared when exiting selective update")
	}
}

func TestUIStateIsolationOnModeSwitch(t *testing.T) {
	// Start in Dashboard mode
	m := testModel(t, modeDashboard, DefaultConfig())

	// Set up keys for switching
	m.keys.InstallMode = key.NewBinding(key.WithKeys("i"))
	m.keys.RemoveMode = key.NewBinding(key.WithKeys("r"))
	m.keys.DashboardMode = key.NewBinding(key.WithKeys("d"))
	m.keys.UpdateMode = key.NewBinding(key.WithKeys("u"))

	if m.textInput.Placeholder != "View system dashboard" {
		t.Errorf("Dashboard mode: expected placeholder 'View system dashboard', got %q", m.textInput.Placeholder)
	}

	// 1. Switch to Install mode
	resModel, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("i")})
	m = resModel.(*model)

	if m.mode != modeInstall {
		t.Fatalf("Expected modeInstall, got %v", m.mode)
	}
	if m.textInput.Placeholder != "Search packages..." {
		t.Errorf("Install mode: expected placeholder 'Search packages...', got %q", m.textInput.Placeholder)
	}

	// Blur input before switching back (since modeInstall focuses it)
	m.textInput.Blur()

	// 2. Switch back to Dashboard mode
	resModel, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("d")})
	m = resModel.(*model)
	if m.mode != modeDashboard {
		t.Fatalf("Expected modeDashboard, got %v", m.mode)
	}
	if m.textInput.Placeholder != "View system dashboard" {
		t.Errorf("Dashboard mode: expected placeholder 'View system dashboard', got %q", m.textInput.Placeholder)
	}

	// 3. Switch to Remove mode
	resModel, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	m = resModel.(*model)
	if m.mode != modeRemove {
		t.Fatalf("Expected modeRemove, got %v", m.mode)
	}
	if m.textInput.Placeholder != "Filter installed packages..." {
		t.Errorf("Remove mode: expected placeholder 'Filter installed packages...', got %q", m.textInput.Placeholder)
	}

	// Blur input (modeRemove also focuses it via resetState -> updatePlaceholder? No, Remove switch focuses it manually if it wants)
	// Wait, Remove switch doesn't focus it.

	// 4. Switch to Update mode
	resModel, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("u")})
	m = resModel.(*model)
	if m.mode != modeUpdate {
		t.Fatalf("Expected modeUpdate, got %v", m.mode)
	}
	if m.textInput.Placeholder != "Checking for updates..." {
		t.Errorf("Update mode: expected placeholder 'Checking for updates...', got %q", m.textInput.Placeholder)
	}
}

func TestMarkedPackagesIsolationOnModeSwitch(t *testing.T) {
	// Start in Install mode
	m := testModel(t, modeInstall, DefaultConfig())
	m.packages = []Package{{Source: "extra", Name: "vim", Version: "1.0"}}
	m.filtered = m.packages
	m.selectedIndex = 0

	// Set up keys
	m.keys.RemoveMode = key.NewBinding(key.WithKeys("u"))
	m.keys.DashboardMode = key.NewBinding(key.WithKeys("d"))
	m.keys.InstallMode = key.NewBinding(key.WithKeys("i"))
	m.keys.UpdateMode = key.NewBinding(key.WithKeys("U"))

	// 1. Mark a package in Install mode
	m.handleMarking()
	if !m.markedPackages["extra/vim"] {
		t.Fatal("Expected vim to be marked in Install mode")
	}

	// 2. Switch to Remove mode
	resModel, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("u")})
	m = resModel.(*model)

	if m.mode != modeRemove {
		t.Fatalf("Expected modeRemove, got %v", m.mode)
	}
	if len(m.markedPackages) != 0 {
		t.Errorf("markedPackages should be empty after switching to Remove mode, got %v", m.markedPackages)
	}

	// 3. Mark something else in Remove mode (mock installed list)
	m.installed = []Package{{Source: "core", Name: "linux", Version: "6.0"}}
	m.filteredInstalled = m.installed
	m.selectedIndex = 0
	m.handleMarking()
	if !m.markedPackages["linux"] {
		t.Fatal("Expected linux to be marked in Remove mode")
	}

	// 4. Switch to Dashboard (DashboardMode)
	resModel, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("d")})
	m = resModel.(*model)
	if m.mode != modeDashboard {
		t.Fatalf("Expected modeDashboard, got %v", m.mode)
	}
	if len(m.markedPackages) != 0 {
		t.Error("markedPackages should be empty after switching to Dashboard")
	}

	// 5. Switch to Update mode
	resModel, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("U")})
	m = resModel.(*model)
	if m.mode != modeUpdate {
		t.Fatalf("Expected modeUpdate, got %v", m.mode)
	}
	if len(m.markedPackages) != 0 {
		t.Error("markedPackages should be empty after switching to Update mode")
	}
}

func TestMarkedPackagesPersistenceDuringFiltering(t *testing.T) {
	// Marks should persist during search/filtering in the SAME mode
	m := testModel(t, modeInstall, DefaultConfig())
	m.packages = []Package{
		{Source: "extra", Name: "vim", Version: "1.0"},
		{Source: "extra", Name: "neovim", Version: "0.8"},
	}
	m.filtered = m.packages

	// Mark vim
	m.selectedIndex = 0
	m.handleMarking()
	if !m.markedPackages["extra/vim"] {
		t.Fatal("vim should be marked")
	}

	// Filter list
	m.repoPackages = m.packages
	m.textInput.SetValue("e:neo")
	cmd := m.performFiltering()
	m.Update(cmd())
	if len(m.filtered) != 1 || m.filtered[0].Name != "neovim" {
		t.Fatalf("expected only neovim after filtering, got %+v", m.filtered)
	}

	if !m.markedPackages["extra/vim"] {
		t.Error("vim should remain marked even if filtered out of view")
	}
}

func TestMarkedPackagesClearedOnCancel(t *testing.T) {
	m := testModel(t, modeInstall, DefaultConfig())
	m.markedPackages["extra/vim"] = true

	m.keys.Cancel = key.NewBinding(key.WithKeys("esc"))
	resModel, _ := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = resModel.(*model)

	if len(m.markedPackages) != 0 {
		t.Error("markedPackages should be cleared on Cancel (Esc) when items are selected")
	}
}
