package main

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

func (m *model) handleAsyncMsg(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case repoPackagesMsg:
		m.loadingRepo = false
		m.syncLoadingState()
		if msg.err == nil {
			m.repoPackages = msg.packages
			m.customRepos = collectCustomRepos(msg.packages)
			m.recalculateTextInputWidth()
			m.statusMessage = fmt.Sprintf("Loaded %d packages", len(msg.packages))
			return m, m.performFiltering()
		}
		m.statusMessage = "Failed to load packages"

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
		}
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
		}
		m.statusMessage = "Failed to load installed packages"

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

	return m, nil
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
