package main

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

func (m *model) handleNavigation(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := strings.ToLower(msg.String())

	// 1. Cache Menu Navigation
	if m.mode == modeCacheMenu {
		return m.handleCacheMenuNavigation(key)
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

func setTextInputWidth(ti *textinput.Model, newWidth int) {
	if newWidth < 1 {
		newWidth = 1
	}
	if ti.Width == newWidth {
		return
	}
	pos := ti.Position()
	valLen := len([]rune(ti.Value()))
	ti.Width = newWidth
	// Bubbles textinput does not recompute offset/offsetRight when Width changes.
	// Re-anchor from the end then restore pos so both end-of-line and mid-line
	// cursors fit within the new viewport width.
	if valLen > 0 && pos < valLen {
		ti.SetCursor(valLen)
	}
	ti.SetCursor(pos)
}

func (m *model) recalculateTextInputWidth() {
	if m.mode == modeInstall {
		// Leave room for hints "c: e: m: a:" (11 chars) + padding (3 chars)
		baseWidth := max(20, m.width-20)
		if len(m.customRepos) > 0 {
			availableWidth := m.width - 2
			_, _, inputPaneWidth := m.installFilterHints(availableWidth, nil)
			promptWidth := lipgloss.Width(m.textInput.Prompt)
			hintAwareWidth := max(20, inputPaneWidth-promptWidth-1)
			setTextInputWidth(&m.textInput, min(baseWidth, hintAwareWidth))
			return
		}
		setTextInputWidth(&m.textInput, baseWidth)
	} else {
		setTextInputWidth(&m.textInput, max(20, m.width-6))
	}
}
