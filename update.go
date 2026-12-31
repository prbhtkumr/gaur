package main

import (
	"context"
	"fmt"
	"os/exec"
	"sort"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
)

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd

	switch msg := msg.(type) {
	case tea.MouseMsg:
		return m.handleMouse(msg)

	case tea.KeyMsg:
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
			// 'q' should only quit if input is not focused and no mirror update is running
			if !m.textInput.Focused() && !m.mirrorUpdating {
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

		if m.showErrorOverlay {
			if key.Matches(msg, m.keys.Cancel) || key.Matches(msg, m.keys.Confirm) || key.Matches(msg, m.keys.Quit) {
				m.resetErrorOverlay()
			}
			return m, nil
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

		// 5. General Mode Keys (Unfocused)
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
			if len(m.markedPackages) > 0 {
				m.selectionPanelFocused = true
				m.selectionPanelIndex = 0
			}
		}

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.recalculateTextInputWidth()

	case repoPackagesMsg:
		m.loadingRepo = false
		m.syncLoadingState()
		if msg.err == nil {
			m.repoPackages = msg.packages
			m.statusMessage = fmt.Sprintf("Loaded %d packages", len(msg.packages))
			return m, m.performFiltering()
		} else {
			m.statusMessage = "Failed to load packages"
		}

	case syncRepositoriesMsg:
		if msg.err == nil {
			m.statusMessage = "Sync completed successfully"
			return m, m.refreshAll()
		}
		m.loadingUpdates = false
		m.syncLoadingState()
		m.statusMessage = "Sync failed"
		m.showErrorOverlay = true
		m.errorTitle = "Repository Sync Failed"
		m.errorMessage = sanitizeUntrusted(msg.err.Error())

	case orphanListMsg:
		if msg.err != nil {
			LogError("ORPHAN", "Failed to list orphans: %v", msg.err)
			m.statusMessage = sanitizeUntrusted(fmt.Sprintf("Failed to list orphans: %s", simplifyErrorMessage(msg.err.Error())))
			return m, nil
		}
		if len(msg.packages) == 0 {
			m.statusMessage = "No orphan packages found"
			return m, nil
		}
		m.confirmPackages = msg.packages
		m.showConfirmation = true
		m.confirmType = confirmRemoveOrphans

	case updateCheckMsg:
		m.loadingUpdates = false
		m.syncLoadingState()
		m.updateScrollOffset = 0
		m.maxUpdateScroll = 0
		if msg.err == nil {
			m.pendingUpdates = msg.packages
			m.updatableAll = msg.packages
			if len(msg.packages) == 0 {
				m.statusMessage = "System is up to date"
			} else {
				m.statusMessage = fmt.Sprintf("%d updates available", len(msg.packages))
			}
			if m.mode == modeUpdateSelective {
				m.filterRequestID++
				m.filterPending = false
				validUpdates := make(map[string]bool, len(msg.packages))
				for _, pkg := range msg.packages {
					validUpdates[pkg.Name] = true
				}
				for name := range m.markedPackages {
					if !validUpdates[name] {
						delete(m.markedPackages, name)
					}
				}
				if len(m.markedPackages) == 0 {
					m.resetSelectionPanel()
				} else if m.selectionPanelIndex >= len(m.markedPackages) {
					m.selectionPanelIndex = len(m.markedPackages) - 1
				}
				if len(m.updatableAll) == 0 {
					m.filtered = nil
					m.matchIndices = nil
					m.selectedIndex = 0
				} else if m.textInput.Value() != "" {
					return m, m.performFiltering()
				} else {
					m.filtered = m.updatableAll
					m.matchIndices = nil
					if m.selectedIndex >= len(m.filtered) {
						m.selectedIndex = len(m.filtered) - 1
					}
				}
			}
		} else {
			m.statusMessage = "Failed to check for updates"
			m.showErrorOverlay = true
			m.errorTitle = "Update Check Error"
			m.errorMessage = sanitizeUntrusted(msg.err.Error())
		}

	case aurSearchMsg:
		if msg.id != 0 && msg.id != m.aurSearchID {
			return m, nil
		}
		m.searchingAUR = false
		m.aurCancelFunc = nil
		query := m.textInput.Value()
		repoFilters, searchQuery := parseRepoFilter(query)
		shouldSearchAUR := repoFilters["aur"] || (len(repoFilters) == 0 && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(query)), "repo:"))

		if msg.err == nil {
			m.searchError = false
			if shouldSearchAUR && searchQuery == msg.query {
				m.aurPackages = msg.packages
				m.searchTerm = msg.query // Mark this query as complete/current
				if len(msg.packages) == 0 {
					m.searchStatus = fmt.Sprintf("No AUR packages found. Took %.2f seconds.", msg.timeTaken.Seconds())
				} else {
					m.searchStatus = fmt.Sprintf("AUR search complete. Took %.2f seconds.", msg.timeTaken.Seconds())
				}
			}
			return m, m.performFiltering()
		} else {
			if shouldSearchAUR && searchQuery == msg.query {
				m.searchError = true
				m.searchTerm = msg.query // Mark this query as complete (even if failed)
				errMsg := msg.err.Error()
				if strings.Contains(errMsg, "Too many package results") {
					m.searchStatus = "Search term too broad (too many results)."
				} else {
					m.searchStatus = sanitizeUntrusted(fmt.Sprintf("AUR search failed: %s", simplifyErrorMessage(errMsg)))
				}
			}
			return m, m.performFiltering()
		}

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case packageDetailsMsg:
		cleanDetails := sanitizeUntrusted(msg.details)
		if msg.err == nil {
			m.cachePackageDetails(msg.packageName, cleanDetails)
		}
		if msg.packageName == m.detailsForPackage {
			m.loadingDetails = false
			m.packageDetails = cleanDetails
		}

	case debounceTickMsg:
		if m.mode != modeInstall && m.mode != modeRemove && m.mode != modeUpdateSelective {
			return m, nil
		}
		if msg.packageName == m.pendingDetailsPackage {
			m.detailsForPackage = msg.packageName
			pkg := m.getPackageByName(msg.packageName)
			if pkg != nil {
				m.detailsScrollOffset = 0
				return m, getPackageDetails(m, *pkg)
			}
		}

	case filterResultMsg:
		if msg.mode != m.mode || msg.query != m.textInput.Value() || (msg.id != 0 && msg.id != m.filterRequestID) {
			// Drop stale filter result if mode, query, or request ID changed while filtering was in-flight
			return m, nil
		}
		m.filterPending = false
		if m.mode == modeInstall || m.mode == modeUpdateSelective || m.mode == modeCacheSelective {
			m.filtered = msg.packages
			m.matchIndices = msg.matchIndices
		} else if m.mode == modeRemove {
			m.filteredInstalled = msg.packages
			m.matchIndices = msg.matchIndices
		}
		if pkgLen := len(m.currentPackageList()); pkgLen == 0 {
			m.selectedIndex = 0
		} else if m.selectedIndex >= pkgLen {
			m.selectedIndex = pkgLen - 1
		}
		return m, m.ensureDetailsLoaded(m.selectedPackage())

	case installedPackagesMsg:
		m.loadingInstalled = false
		m.syncLoadingState()
		if msg.err == nil {
			m.installed = msg.packages
			// Always initialize the filtered list so it's ready even if we aren't in remove mode yet
			m.filteredInstalled = m.installed
			m.statusMessage = fmt.Sprintf("Loaded %d installed packages", len(msg.packages))
			return m, m.performFiltering()
		} else {
			m.statusMessage = "Failed to load installed packages"
		}

	case dashboardMsg:
		m.loadingDashboard = false
		m.syncLoadingState()
		m.dashboard = msg.data
		if msg.err != nil {
			LogError("DASHBOARD", "Partial dashboard load error: %v", msg.err)
			m.statusMessage = sanitizeUntrusted(fmt.Sprintf("Dashboard loaded with errors: %s", simplifyErrorMessage(msg.err.Error())))
		}
		// If we are in selective cache mode, we need to update our list from the fresh dashboard data
		if m.mode == modeCacheSelective {
			allPkgs := cacheHogsToPackages(m.dashboard.AllCacheHogs)
			query := m.textInput.Value()
			if query != "" && len(allPkgs) > 0 {
				return m, m.filterPackagesCmd(modeCacheSelective, allPkgs, query)
			}
			m.filterRequestID++
			m.filterPending = false
			m.filtered = allPkgs
			m.matchIndices = nil
			if len(m.filtered) == 0 {
				m.selectedIndex = 0
			} else if m.selectedIndex >= len(m.filtered) {
				m.selectedIndex = len(m.filtered) - 1
			}
		}

	case actionCompleteMsg:
		m.loading = false
		m.statusMessage = msg.message
		if msg.err != nil {
			m.showErrorOverlay = true
			m.errorTitle = "Action Failed"
			m.errorMessage = sanitizeUntrusted(msg.err.Error())
			return m, nil
		}
		return m, m.refreshAll()

	case updateOutputMsg:
		if msg.done {
			m.loading = false
			if msg.err != nil {
				m.showErrorOverlay = true
				m.errorTitle = "Update Failed"
				m.errorMessage = sanitizeUntrusted(msg.err.Error())
			} else {
				m.statusMessage = "Update completed successfully"
			}
			return m, checkUpdatesWithContext(m.getContext(), &m.config, m.getRunner())
		}

	case execCompleteMsg:
		return m.handleExecComplete(msg)

	case mirrorSudoReadyMsg:
		if msg.err != nil {
			m.mirrorUpdating = false
			m.mirrorError = "sudo authentication failed"
			LogError("MIRROR", "Sudo authentication failed: %v", msg.err)
			return m, nil
		}
		LogInfo("MIRROR", "Sudo credentials acquired, executing mirror update")
		return m, executeMirrorUpdateWithContext(m.getContext(), m.mirrorConfig, m.getRunner())

	case mirrorProgressMsg:
		m.mirrorProgressCurrent = msg.current
		m.mirrorProgressTotal = msg.total
		return m, waitForMirrorProgressWithContext(m.getContext(), msg.ch)

	case mirrorUpdateMsg:
		m.mirrorUpdating = false
		if msg.err != nil {
			m.mirrorError = sanitizeUntrusted(msg.err.Error())
			LogError("MIRROR", "Mirror update failed: %v", msg.err)
		} else {
			m.showMirrorOverlay = false
			m.mirrorError = ""
			m.statusMessage = "Mirrors updated successfully"
			LogInfo("MIRROR", "Mirror update completed successfully")
			// Refresh updates after mirror change
			m.loadingUpdates = true
			m.syncLoadingState()
			return m, syncRepositoriesInTerminal(m)
		}
	}

	return m, tea.Batch(cmds...)
}

// --- Internal Helper Methods ---

func (m *model) handleNavigation(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := strings.ToLower(msg.String())

	// 1. Cache Menu Navigation
	if m.mode == modeCacheMenu {
		switch key {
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

	// 2. Mode Update Scroll
	if m.mode == modeUpdate {
		switch key {
		case "up", "k":
			if m.updateScrollOffset > 0 {
				m.updateScrollOffset--
			}
		case "down", "j":
			if m.updateScrollOffset < len(m.pendingUpdates)-1 {
				m.updateScrollOffset++
			}
		case "pgup":
			m.updateScrollOffset = 0
		case "pgdown":
			m.updateScrollOffset = max(0, len(m.pendingUpdates)-1)
		}
		return m, nil
	}

	// 3. Selection List Navigation
	maxIndex := 0
	if m.mode == modeRemove {
		maxIndex = len(m.filteredInstalled) - 1
	} else {
		maxIndex = len(m.filtered) - 1
	}

	oldIdx := m.selectedIndex
	jump := 1
	if key == "pgup" || key == "pgdown" {
		jump = 10
	}

	// For bottom-up menus (modeInstall, modeRemove, modeUpdateSelective, modeCacheSelective), navigation is inverted:
	// - Visual "up" (pressing up arrow) should increase index (move toward higher indices shown at top)
	// - Visual "down" (pressing down arrow) should decrease index (move toward lower indices shown at bottom)
	isBottomUpMenu := m.mode == modeInstall || m.mode == modeRemove || m.mode == modeUpdateSelective || m.mode == modeCacheSelective
	if isBottomUpMenu {
		// Invert navigation for bottom-up rendering
		if key == "up" || key == "k" || key == "pgup" {
			m.selectedIndex += jump
		} else {
			m.selectedIndex -= jump
		}
	} else {
		// Standard top-down navigation
		if key == "up" || key == "k" || key == "pgup" {
			m.selectedIndex -= jump
		} else {
			m.selectedIndex += jump
		}
	}

	// Clamp
	if m.selectedIndex > maxIndex {
		m.selectedIndex = maxIndex
	}
	if m.selectedIndex < 0 {
		m.selectedIndex = 0
	}

	if m.selectedIndex != oldIdx {
		m.detailsScrollOffset = 0
		cmd := m.ensureDetailsLoaded(m.selectedPackage())
		return m, cmd
	}
	return m, nil
}

// Only install candidates distinguish providers of the same package.
func (m *model) packageKey(pkg Package) string {
	if m.mode == modeInstall && pkg.Source != "" {
		return pkg.String()
	}
	return pkg.Name
}

func (m *model) handleMarking() (tea.Model, tea.Cmd) {
	if m.filterPending && (m.mode == modeUpdateSelective || m.mode == modeCacheSelective) {
		return m, nil
	}
	pkg := m.selectedPackage()
	if pkg == nil {
		return m, nil
	}
	key := m.packageKey(*pkg)
	if m.mode == modeCacheSelective {
		if m.markedPackages[key] {
			m.cacheToFree -= pkg.SizeBytes
			delete(m.markedPackages, key)
		} else {
			m.cacheToFree += pkg.SizeBytes
			m.markedPackages[key] = true
		}
	} else {
		if m.markedPackages[key] {
			delete(m.markedPackages, key)
		} else {
			m.markedPackages[key] = true
		}
	}
	return m, nil
}

func (m *model) handleActionTrigger() (tea.Model, tea.Cmd) {
	if m.filterPending && (m.mode == modeUpdateSelective || m.mode == modeCacheSelective) {
		return m, nil
	}
	switch m.mode {
	case modeInstall, modeRemove, modeUpdateSelective:
		var pkgs []string
		for n := range m.markedPackages {
			pkgs = append(pkgs, n)
		}
		if len(pkgs) == 0 {
			p := m.selectedPackage()
			if p != nil {
				pkgs = []string{m.packageKey(*p)}
			}
		}
		if len(pkgs) > 0 {
			sort.Strings(pkgs)
			m.showConfirmation = true
			m.confirmPackages = pkgs
			if m.mode == modeInstall {
				m.confirmType = confirmInstall
			}
			if m.mode == modeRemove {
				m.confirmType = confirmRemove
			}
			if m.mode == modeUpdateSelective {
				m.confirmType = confirmSelectiveUpdate
			}
		}
	case modeCacheMenu:
		switch m.cacheMenuIndex {
		case cacheMenuSelective:
			m.mode = modeCacheSelective
			m.selectedIndex = 0
			m.textInput.SetValue("")
			m.lastQuery = ""
			m.packageDetails = ""
			m.detailsForPackage = ""
			m.detailsScrollOffset = 0
			m.resetState()
			m.filtered = cacheHogsToPackages(m.dashboard.AllCacheHogs)
		default:
			m.showConfirmation = true
			types := []confirmationType{confirmCleanKeep3, confirmCleanKeep1, confirmCleanRemoved, confirmCleanNuke}
			m.confirmType = types[m.cacheMenuIndex]
		}
	case modeCacheSelective:
		if len(m.markedPackages) > 0 {
			var pkgs []string
			for n := range m.markedPackages {
				pkgs = append(pkgs, n)
			}
			sort.Strings(pkgs)
			m.showConfirmation = true
			m.confirmType = confirmCleanSelective
			m.confirmPackages = pkgs
		}
	case modeUpdate:
		if len(m.pendingUpdates) > 0 {
			var pkgs []string
			for _, p := range m.pendingUpdates {
				pkgs = append(pkgs, p.Name)
			}
			m.showConfirmation = true
			m.confirmType = confirmUpdate
			m.confirmPackages = pkgs
			m.statusMessage = fmt.Sprintf("Confirm update for %d packages", len(m.pendingUpdates))
		}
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
	key := strings.ToLower(msg.String())
	if key == "up" || key == "k" {
		if m.confirmScrollOffset > 0 {
			m.confirmScrollOffset--
		}
	}
	if key == "down" || key == "j" {
		if m.confirmScrollOffset < m.maxConfirmScroll {
			m.confirmScrollOffset++
		}
	}
	if key == "pgup" {
		m.confirmScrollOffset = 0
	}
	if key == "pgdown" {
		m.confirmScrollOffset = m.maxConfirmScroll
	}

	return m, nil
}

func (m *model) handleSelectionPanelKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	var names []string
	for n := range m.markedPackages {
		names = append(names, n)
	}
	sort.Strings(names)

	switch {
	case key.Matches(msg, m.keys.Cancel):
		m.selectionPanelFocused = false
	case msg.String() == "up", msg.String() == "k":
		if m.selectionPanelIndex > 0 {
			m.selectionPanelIndex--
		}
	case msg.String() == "down", msg.String() == "j":
		if m.selectionPanelIndex < len(names)-1 {
			m.selectionPanelIndex++
		}
	case key.Matches(msg, m.keys.Mark):
		if m.selectionPanelIndex < len(names) {
			unmarked := names[m.selectionPanelIndex]
			delete(m.markedPackages, unmarked)
			if m.mode == modeCacheSelective {
				subtracted := false
				for _, p := range m.filtered {
					if p.Name == unmarked {
						m.cacheToFree -= p.SizeBytes
						subtracted = true
						break
					}
				}
				if !subtracted {
					for _, h := range m.dashboard.AllCacheHogs {
						if h.Name == unmarked {
							m.cacheToFree -= h.SizeBytes
							break
						}
					}
				}
				if m.cacheToFree < 0 {
					m.cacheToFree = 0
				}
			}
			if len(m.markedPackages) == 0 {
				m.selectionPanelFocused = false
				m.selectionPanelIndex = 0
			} else if m.selectionPanelIndex >= len(m.markedPackages) {
				m.selectionPanelIndex = len(m.markedPackages) - 1
			}
		}
	case key.Matches(msg, m.keys.Confirm):
		m.selectionPanelFocused = false
		return m.handleActionTrigger()
	}
	return m, nil
}

func (m *model) performFiltering() tea.Cmd {
	query := m.textInput.Value()
	m.lastQuery = query
	m.selectedIndex = 0

	var cmds []tea.Cmd

	if m.mode == modeInstall {
		// Trigger AUR search if query is long enough and different from last AUR search
		repoFilters, searchQuery := parseRepoFilter(query)

		// Don't send a partially typed repo:<name>: prefix to the AUR.
		shouldSearchAUR := repoFilters["aur"] || (len(repoFilters) == 0 && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(query)), "repo:"))

		// Always update the status display if the user is typing a new query
		if shouldSearchAUR && len(searchQuery) >= minSearchQueryLen {
			// Only show "Searching..." if:
			// 1. We ARE searching and the in-flight query is NOT this one
			// 2. OR we NEED to search (query changed)
			if (m.searchingAUR && searchQuery != m.searchTerm) || searchQuery != m.lastAURQuery {
				m.searchError = false // Reset error state
				m.searchTerm = searchQuery
				m.searchStatus = fmt.Sprintf("Searching AUR for \"%s\"...", sanitizeUntrusted(searchQuery))
			}
		} else {
			m.resetAURSearch()
		}

		if shouldSearchAUR && len(searchQuery) >= minSearchQueryLen && searchQuery != m.lastAURQuery && !m.searchingAUR {
			if m.aurCancelFunc != nil {
				m.aurCancelFunc()
			}
			var aurCtx context.Context
			aurCtx, m.aurCancelFunc = context.WithCancel(m.getContext())
			m.aurSearchID++
			searchID := m.aurSearchID
			m.searchingAUR = true
			m.lastAURQuery = searchQuery
			searchCmd := searchAURWithContext(aurCtx, &m.config, searchQuery, m.getRunner())
			cmds = append(cmds, m.spinner.Tick, func() tea.Msg {
				msg := searchCmd()
				if am, ok := msg.(aurSearchMsg); ok {
					am.id = searchID
					return am
				}
				return msg
			})
		}

		if query == "" {
			m.filterRequestID++
			m.filtered = []Package{}
			m.matchIndices = nil
		} else {
			cmds = append(cmds, m.filterAllPackagesCmd(query))
		}
	}
	if m.mode == modeRemove {
		if query == "" {
			m.filterRequestID++
			m.filteredInstalled = m.installed
			m.matchIndices = nil
		} else {
			cmds = append(cmds, m.filterInstalledPackagesCmd(query))
		}
	}
	if m.mode == modeUpdateSelective {
		if query == "" {
			m.filterRequestID++
			m.filterPending = false
			m.filtered = m.updatableAll
			m.matchIndices = nil
		} else if len(m.updatableAll) == 0 {
			m.filterRequestID++
			m.filterPending = false
			m.filtered = nil
			m.matchIndices = nil
		} else {
			cmds = append(cmds, m.filterPackagesCmd(modeUpdateSelective, m.updatableAll, query))
		}
	}
	if m.mode == modeCacheSelective {
		allPkgs := cacheHogsToPackages(m.dashboard.AllCacheHogs)
		if query == "" {
			m.filterRequestID++
			m.filterPending = false
			m.filtered = allPkgs
			m.matchIndices = nil
		} else if len(allPkgs) == 0 {
			m.filterRequestID++
			m.filterPending = false
			m.filtered = nil
			m.matchIndices = nil
		} else {
			cmds = append(cmds, m.filterPackagesCmd(modeCacheSelective, allPkgs, query))
		}
	}

	// Fetch details for the first item automatically when query is empty (synchronous reset)
	if query == "" {
		if cmd := m.ensureDetailsLoaded(m.selectedPackage()); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	return tea.Batch(cmds...)
}

// ensureDetailsLoaded checks cache and triggers debounce loading for the given package.
func (m *model) ensureDetailsLoaded(pkg *Package) tea.Cmd {
	if pkg == nil || m.mode == modeCacheSelective {
		m.loadingDetails = false
		m.packageDetails = ""
		m.detailsForPackage = ""
		m.pendingDetailsPackage = ""
		return nil
	}
	key := m.packageKey(*pkg)
	m.detailsForPackage = key
	if cached, ok := m.detailsCache[key]; ok {
		m.packageDetails = cached
		m.loadingDetails = false
		m.pendingDetailsPackage = ""
		return nil
	}
	m.loadingDetails = true
	m.pendingDetailsPackage = key
	return debouncePackageDetails(m, m.pendingDetailsPackage)
}

func (m *model) getPackageByName(name string) *Package {
	repo, pkgName, qualified := strings.Cut(name, "/")
	if !qualified {
		pkgName = name
	}
	list := m.filtered
	if m.mode == modeRemove {
		list = m.filteredInstalled
	}
	for _, packages := range [][]Package{list, m.installed, m.repoPackages, m.aurPackages, m.pendingUpdates} {
		for i := range packages {
			if packages[i].Name == pkgName && (!qualified || packages[i].Source == repo) {
				return &packages[i]
			}
		}
	}

	return nil
}

func (m *model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	isScrollUp := msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonWheelUp
	isScrollDown := msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonWheelDown

	if m.showConfirmation {
		if isScrollUp {
			if m.confirmScrollOffset > 0 {
				m.confirmScrollOffset--
			}
		}
		if isScrollDown {
			if m.confirmScrollOffset < m.maxConfirmScroll {
				m.confirmScrollOffset++
			}
		}
		return m, nil
	}

	if !isScrollUp && !isScrollDown {
		return m, nil
	}

	// Details pane scroll check
	if (m.mode == modeInstall || m.mode == modeRemove) && msg.Y < m.height/2 {
		if isScrollUp {
			if m.detailsScrollOffset > 0 {
				m.detailsScrollOffset--
			}
		} else {
			if m.detailsScrollOffset < m.maxDetailsScroll {
				m.detailsScrollOffset++
			}
		}
		return m, nil
	}
	if m.mode == modeUpdateSelective && msg.X >= m.width/2 {
		if isScrollUp {
			if m.detailsScrollOffset > 0 {
				m.detailsScrollOffset--
			}
		} else {
			if m.detailsScrollOffset < m.maxDetailsScroll {
				m.detailsScrollOffset++
			}
		}
		return m, nil
	}

	fake := tea.KeyMsg{Type: tea.KeyUp}
	if isScrollDown {
		fake.Type = tea.KeyDown
	}
	return m.handleNavigation(fake)
}

func (m *model) handleExecComplete(msg execCompleteMsg) (tea.Model, tea.Cmd) {
	m.loading = false
	if msg.err != nil {
		m.showErrorOverlay = true
		m.errorTitle = "Operation Failed"
		m.errorMessage = sanitizeUntrusted(msg.err.Error())
		if msg.operation == confirmCleanSelective {
			m.resetSelectionPanel()
			m.cacheToFree = 0
			return m, m.refreshAll()
		}
		return m, nil
	}

	// Clear selection state on success
	m.resetState()
	m.confirmPackages = nil

	m.statusMessage = "Operation completed successfully"
	return m, m.refreshAll()
}

func (m *model) recalculateTextInputWidth() {
	if m.mode == modeInstall {
		// Leave room for hints "c: e: m: a:" (11 chars) + padding (3 chars)
		m.textInput.Width = max(20, m.width-20)
	} else {
		m.textInput.Width = max(20, m.width-6)
	}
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
