package main

import (
	"os/exec"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
)

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.MouseMsg:
		return m.handleMouse(msg)

	case tea.KeyMsg:
		return m.handleKeyMsg(msg)

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.recalculateTextInputWidth()
		return m, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	default:
		return m.handleAsyncMsg(msg)
	}
}

func (m *model) handleKeyMsg(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// Hardcoded fail-safe: Ctrl+C always quits regardless of configured bindings
	if msg.Type == tea.KeyCtrlC {
		if m.cancelFunc != nil {
			m.cancelFunc()
		}
		m.saveSettingsToDisk()
		return m, tea.Quit
	}

	// 1. Global Intercepts (Highest Priority)
	if key.Matches(msg, m.keys.Quit) {
		// 'q' should only quit if input is not focused, no mirror update is running,
		// and the error overlay is not open (error overlay handles 'q' to dismiss).
		if !m.textInput.Focused() && !m.mirrorUpdating && !m.showErrorOverlay {
			if m.cancelFunc != nil {
				m.cancelFunc()
			}
			m.saveSettingsToDisk()
			return m, tea.Quit
		}
	}
	if msg.String() == "ctrl+r" && m.mode == modeDashboard {
		m.loadingDashboard = true
		m.syncLoadingState()
		m.statusMessage = "Refreshing dashboard..."
		return m, getDashboardDataWithContext(m.getContext(), &m.config, m.getRunner())
	}

	// 2. Overlays & Panel Intercepts
	if m.showMirrorOverlay {
		return m.handleMirrorOverlayKey(msg)
	}
	if m.mode == modeSettings {
		return m.handleSettingsKey(msg)
	}
	if m.showErrorOverlay {
		return m.handleErrorOverlayKey(msg)
	}
	if m.showConfirmation {
		return m.handleConfirmationKey(msg)
	}
	if m.selectionPanelFocused {
		return m.handleSelectionPanelKey(msg)
	}

	// 3. Navigation (Arrows, Page Keys, and JK when not focused)
	isNav := false
	switch msg.Type {
	case tea.KeyUp, tea.KeyDown, tea.KeyPgUp, tea.KeyPgDown:
		isNav = true
	}
	if !m.textInput.Focused() && (msg.String() == "j" || msg.String() == "k") {
		isNav = true
	}
	if isNav {
		return m.handleNavigation(msg)
	}

	// 4. Alt+N Mode Switching (work regardless of text input focus)
	// Only Alt+1/2/3/4 are intercepted here; regular keys (d/i/u/r) are handled later
	isAltKey := msg.Alt && len(msg.Runes) == 1
	if isAltKey {
		switch msg.Runes[0] {
		case '1':
			if key.Matches(msg, m.keys.DashboardMode) {
				return m, m.switchToMode(modeDashboard)
			}
		case '2':
			if key.Matches(msg, m.keys.InstallMode) {
				return m, m.switchToMode(modeInstall)
			}
		case '3':
			if key.Matches(msg, m.keys.UpdateMode) {
				return m, m.switchToMode(modeUpdate)
			}
		case '4':
			if key.Matches(msg, m.keys.RemoveMode) {
				return m, m.switchToMode(modeRemove)
			}
		}
	}

	// 5. Input Focus Mode
	if m.textInput.Focused() {
		if key.Matches(msg, m.keys.Cancel) {
			if m.mode == modeUpdateSelective {
				m.mode = modeUpdate
				m.resetState()
				m.textInput.SetValue("")
				m.lastQuery = ""
				m.packageDetails = ""
				m.detailsForPackage = ""
				m.detailsScrollOffset = 0
			}
			m.textInput.Blur()
			return m, nil
		}
		if key.Matches(msg, m.keys.Confirm) {
			return m.handleActionTrigger()
		}
		if key.Matches(msg, m.keys.Mark) {
			return m.handleMarking()
		}

		var cmd tea.Cmd
		m.textInput, cmd = m.textInput.Update(msg)
		filterCmd := m.performFiltering()
		return m, tea.Batch(cmd, filterCmd)
	}

	// 6. General Mode Keys (Unfocused)
	switch {
	case key.Matches(msg, m.keys.Cancel):
		if m.mode == modeCacheSelective {
			m.mode = modeCacheMenu
			m.resetState()
			m.statusMessage = "Selective cache cleaning cancelled"
			return m, nil
		}
		if m.mode == modeCacheMenu {
			m.mode = modeDashboard
			m.statusMessage = "Cache menu cancelled"
			m.resetState()
			return m, nil
		}
		if len(m.markedPackages) > 0 {
			m.resetState()
			m.statusMessage = "Selections cleared"
			return m, nil
		}
		return m, nil
	case key.Matches(msg, m.keys.Settings):
		m.previousMode = m.mode
		m.mode = modeSettings
		m.originalHelper = m.config.Commands.AurHelper
		return m, nil
	case key.Matches(msg, m.keys.Search):
		m.textInput.Focus()
		return m, nil
	case msg.String() == "c":
		if m.mode == modeDashboard && !m.loading {
			m.mode = modeCacheMenu
			m.cacheMenuIndex = 0
			m.resetState()
		}
	case msg.String() == "R":
		if m.mode == modeDashboard && !m.loading && m.dashboard.Orphans > 0 {
			ctx := m.getContext()
			activeRunner := m.getRunner()
			helper := GetAurDriver(m.config.Commands.AurHelper).Name()
			return m, func() tea.Msg {
				out, err := activeRunner.RunContext(ctx, helper, "-Qdtq")
				if err != nil {
					if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 && len(out) == 0 {
						return orphanListMsg{packages: nil, err: nil}
					}
					return orphanListMsg{err: err}
				}
				valid, _ := sanitizePackageNames(strings.Fields(string(out)))
				return orphanListMsg{packages: valid}
			}
		}
	case msg.String() == "t", msg.String() == "e", msg.String() == "f", msg.String() == "o":
		if m.mode == modeDashboard && !m.loading {
			m.mode = modeRemove
			m.resetState()
			m.textInput.SetValue(msg.String() + ":")

			if len(m.installed) > 0 {
				m.loadingInstalled = false
				m.syncLoadingState()
				return m, m.performFiltering()
			}
			m.loadingInstalled = true
			m.syncLoadingState()
			return m, getInstalledPackagesWithContext(m.getContext(), m.getRunner())
		}
	case key.Matches(msg, m.keys.DashboardMode):
		return m, m.switchToMode(modeDashboard)
	case key.Matches(msg, m.keys.InstallMode):
		return m, m.switchToMode(modeInstall)
	case key.Matches(msg, m.keys.UpdateMode):
		return m, m.switchToMode(modeUpdate)
	case key.Matches(msg, m.keys.RemoveMode):
		return m, m.switchToMode(modeRemove)
	case key.Matches(msg, m.keys.Selective):
		if m.mode == modeUpdate {
			m.mode = modeUpdateSelective
			m.resetState()
			m.textInput.Focus()
			if len(m.pendingUpdates) > 0 {
				m.filtered = m.pendingUpdates
				m.loadingDetails = true
				m.detailsForPackage = m.filtered[0].Name
				return m, getPackageDetails(m, m.filtered[0])
			}
		}
	case msg.String() == "m" || msg.String() == "M":
		if m.mode == modeUpdate && !m.loading {
			m.showMirrorOverlay = true
			m.reflectorCheckDone = false
			m.mirrorSelectedItem = mirrorItemSortBy
			m.mirrorError = ""
			LogDebug("MIRROR", "Mirror overlay opened")
			return m, nil
		}
	case key.Matches(msg, m.keys.Confirm):
		return m.handleActionTrigger()
	case msg.String() == "y" || msg.String() == "Y" || msg.String() == "a":
		if m.mode == modeUpdate && !m.loading && len(m.pendingUpdates) > 0 {
			m.statusMessage = "Running system update..."
			return m, executeUpdateInTerminal(m)
		}
	case key.Matches(msg, m.keys.Mark):
		return m.handleMarking()
	case msg.String() == "*":
		if len(m.markedPackages) > 0 && (m.mode == modeInstall || m.mode == modeRemove || m.mode == modeUpdateSelective) {
			m.selectionPanelFocused = true
			m.selectionPanelIndex = 0
		}
	}

	return m, nil
}
