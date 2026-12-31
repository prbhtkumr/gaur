package main

import (
	"strings"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
)

func (m *model) handleSettingsKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, m.keys.Cancel) || key.Matches(msg, m.keys.Settings):
		m.saveSettingsToDisk()
		m.mode = m.previousMode
		m.syncLoadingState()
		if m.config.Commands.AurHelper != m.originalHelper {
			return m, m.refreshAll()
		}
		return m, nil
	case msg.String() == "up" || msg.String() == "k":
		if m.settingsIndex > 0 {
			m.settingsIndex--
		}
	case msg.String() == "down" || msg.String() == "j":
		if m.settingsIndex < len(m.settingsItems)-1 {
			m.settingsIndex++
		}
	case msg.String() == "left" || msg.String() == "h":
		item := &m.settingsItems[m.settingsIndex]
		item.ActiveIndex--
		if item.ActiveIndex < 0 {
			item.ActiveIndex = len(item.Options) - 1
		}
		m.updateConfigFromSettings()
	case msg.String() == "right" || msg.String() == "l":
		item := &m.settingsItems[m.settingsIndex]
		item.ActiveIndex++
		if item.ActiveIndex >= len(item.Options) {
			item.ActiveIndex = 0
		}
		m.updateConfigFromSettings()
	}
	return m, nil
}

func (m *model) handleErrorOverlayKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if key.Matches(msg, m.keys.Cancel) || key.Matches(msg, m.keys.Confirm) || key.Matches(msg, m.keys.Quit) {
		m.resetErrorOverlay()
	}
	return m, nil
}

func (m *model) handleCacheMenuNavigation(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "up", "k":
		if m.cacheMenuIndex > 0 {
			m.cacheMenuIndex--
		}
	case "down", "j":
		if m.cacheMenuIndex < cacheMenuItemCount-1 {
			m.cacheMenuIndex++
		}
	case "pgup":
		m.cacheMenuIndex = 0
	case "pgdown":
		m.cacheMenuIndex = cacheMenuItemCount - 1
	}
	return m, nil
}

func (m *model) handleConfirmationKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if key.Matches(msg, m.keys.Confirm) || msg.String() == "y" || msg.String() == "Y" {
		m.showConfirmation = false
		switch m.confirmType {
		case confirmInstall:
			return m, executeInstallInTerminal(m, m.confirmPackages)
		case confirmRemove:
			return m, executeRemoveInTerminal(m, m.confirmPackages)
		case confirmUpdate:
			return m, executeUpdateInTerminal(m)
		case confirmSelectiveUpdate:
			return m, executeSelectiveUpdateInTerminal(m, m.confirmPackages)
		case confirmCleanKeep3:
			return m, executeCleanCache(m, confirmCleanKeep3, 3, false)
		case confirmCleanKeep1:
			return m, executeCleanCache(m, confirmCleanKeep1, 1, false)
		case confirmCleanRemoved:
			return m, executeCleanCache(m, confirmCleanRemoved, 0, true)
		case confirmCleanNuke:
			return m, executeCleanCache(m, confirmCleanNuke, 0, false)
		case confirmCleanSelective:
			return m, executeSelectiveClean(m, m.confirmPackages, m.dashboard.PacmanCachePath, m.dashboard.AurCachePath)
		case confirmRemoveOrphans:
			return m, executeRemoveOrphansInTerminal(m, m.confirmPackages)
		}
	} else if key.Matches(msg, m.keys.Cancel) || msg.String() == "n" || msg.String() == "N" {
		m.resetConfirmation()
	}

	// Scrolling in confirmation
	k := strings.ToLower(msg.String())
	if k == "up" || k == "k" {
		if m.confirmScrollOffset > 0 {
			m.confirmScrollOffset--
		}
	}
	if k == "down" || k == "j" {
		if m.confirmScrollOffset < m.maxConfirmScroll {
			m.confirmScrollOffset++
		}
	}
	if k == "pgup" {
		m.confirmScrollOffset = 0
	}
	if k == "pgdown" {
		m.confirmScrollOffset = m.maxConfirmScroll
	}

	return m, nil
}

// handleMirrorOverlayKey handles keyboard input when the mirror overlay is active
func (m *model) handleMirrorOverlayKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.mirrorUpdating {
		// Don't allow interaction while updating
		return m, nil
	}

	switch {
	case key.Matches(msg, m.keys.Cancel):
		m.showMirrorOverlay = false
		m.mirrorError = ""
		LogDebug("MIRROR", "Mirror overlay closed")
		return m, nil

	case msg.String() == "up" || msg.String() == "k":
		if m.mirrorSelectedItem > 0 {
			m.mirrorSelectedItem--
		}

	case msg.String() == "down" || msg.String() == "j":
		if m.mirrorSelectedItem < mirrorItemCount-1 {
			m.mirrorSelectedItem++
		}

	case msg.String() == "left" || msg.String() == "h":
		m.adjustMirrorOption(-1)

	case msg.String() == "right" || msg.String() == "l":
		m.adjustMirrorOption(1)

	case key.Matches(msg, m.keys.Confirm):
		if !checkReflectorInstalled(m.getRunner()) {
			m.mirrorError = "reflector is not installed"
			return m, nil
		}
		m.mirrorUpdating = true
		m.mirrorProgressCurrent = 0
		m.mirrorProgressTotal = m.mirrorConfig.Latest
		m.mirrorError = ""
		LogInfo("MIRROR", "Acquiring sudo credentials for mirror update")
		return m, acquireSudoForMirror(m.getRunner())
	}

	return m, nil
}

// adjustMirrorOption adjusts the currently selected mirror option by delta
func (m *model) adjustMirrorOption(delta int) {
	switch m.mirrorSelectedItem {
	case mirrorItemSortBy:
		m.mirrorConfig.SortBy += delta
		if m.mirrorConfig.SortBy < 0 {
			m.mirrorConfig.SortBy = len(MirrorSortOptions) - 1
		} else if m.mirrorConfig.SortBy >= len(MirrorSortOptions) {
			m.mirrorConfig.SortBy = 0
		}

	case mirrorItemCountry:
		m.mirrorConfig.CountryIndex += delta
		if m.mirrorConfig.CountryIndex < 0 {
			m.mirrorConfig.CountryIndex = len(MirrorCountries) - 1
		} else if m.mirrorConfig.CountryIndex >= len(MirrorCountries) {
			m.mirrorConfig.CountryIndex = 0
		}

	case mirrorItemLatest:
		m.mirrorConfig.Latest += delta * 5 // Increment by 5
		if m.mirrorConfig.Latest < 5 {
			m.mirrorConfig.Latest = 5
		} else if m.mirrorConfig.Latest > 100 {
			m.mirrorConfig.Latest = 100
		}

	case mirrorItemProtocol:
		m.mirrorConfig.Protocol += delta
		if m.mirrorConfig.Protocol < 0 {
			m.mirrorConfig.Protocol = len(MirrorProtocols) - 1
		} else if m.mirrorConfig.Protocol >= len(MirrorProtocols) {
			m.mirrorConfig.Protocol = 0
		}
	}
}
