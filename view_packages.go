package main

import (
	"fmt"
	"sort"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// renderUpdateSelectiveView renders the selective update overlay on top of the simple update view.
func (m *model) renderUpdateSelectiveView(helpText string, innerWidth, innerHeight int, activeColor lipgloss.Color) string {
	overlayWidth := int(float64(innerWidth) * 0.75)
	overlayHeight := int(float64(innerHeight) * 0.75)

	if overlayWidth < 60 {
		overlayWidth = 60
	}
	if overlayHeight < 20 {
		overlayHeight = 20
	}
	if overlayWidth > innerWidth {
		overlayWidth = innerWidth
	}

	maxOverlayHeight := innerHeight - 1
	if overlayHeight > maxOverlayHeight {
		overlayHeight = maxOverlayHeight
	}
	if overlayHeight < 5 && innerHeight >= 6 {
		overlayHeight = 5
	}

	warningSymbol := styleWithForeground(colorRed).Render("⚠")
	warningText := styleWithForeground(colorRed).Render(" Selective updates can break system dependencies")
	warningBox := lipgloss.NewStyle().
		Border(m.getBorderStyle()).
		BorderForeground(colorRed).
		Padding(0, 1).
		Render(warningSymbol + warningText)

	warningOverlay := lipgloss.PlaceHorizontal(overlayWidth, lipgloss.Center, warningBox)
	warningHeight := lipgloss.Height(warningOverlay)

	overlayInnerHeight := overlayHeight - warningHeight - 1
	if overlayInnerHeight < 5 {
		overlayInnerHeight = 5
	}

	paneContent := m.renderVerticalSplitLayout(overlayWidth, overlayInnerHeight, activeColor)

	warningBoxWrapped := lipgloss.NewStyle().
		Height(warningHeight).
		Render(strings.TrimSuffix(warningOverlay, "\n"))

	paneContent = lipgloss.JoinVertical(lipgloss.Left, strings.TrimSuffix(paneContent, "\n"), strings.TrimSuffix(warningBoxWrapped, "\n"))
	paneContent = lipgloss.Place(overlayWidth, overlayHeight, lipgloss.Center, lipgloss.Center, paneContent)

	bg := strings.TrimSuffix(m.renderSimpleUpdateView(helpText, innerWidth, innerHeight, activeColor), "\n")
	output := overlayOnBase(bg, paneContent, innerWidth, innerHeight)
	return SafeJoinVertical(innerWidth, innerHeight, "", []string{output}, "")
}

// renderPackageListItem formats a single package row for package list views.
func (m *model) renderPackageListItem(pkg Package, index int, maxWidth int, showVersion bool, showInstalledBadge bool) string {
	marker := " "
	if m.markedPackages[m.packageKey(pkg)] {
		marker = "*"
	}
	prefix := " " + marker
	if index == m.selectedIndex {
		prefix = ">" + marker
	}

	srcStyle := lipgloss.NewStyle()
	if color, ok := sourceColors[pkg.Source]; ok {
		srcStyle = srcStyle.Foreground(color)
	}

	var displayPkgStr string
	if indices, ok := m.matchIndices[index]; ok {
		displayPkgStr = highlightMatchesWithSourceColor(pkg, indices)
	} else {
		displayPkgStr = srcStyle.Render(pkg.Source) + "/" + pkg.Name
	}

	var line string
	if showVersion {
		line = fmt.Sprintf("%s%s %s",
			prefix,
			displayPkgStr,
			styleWithForeground(colorMediumGray).Render(pkg.Version),
		)
		if showInstalledBadge && pkg.Installed {
			line += " " + installedBadge.Render("[installed]")
		}
	} else {
		line = fmt.Sprintf("%s%s", prefix, displayPkgStr)
	}

	if lipgloss.Width(line) > maxWidth {
		line = truncateWithAnsi(line, maxWidth-3) + "..."
	}

	if index == m.selectedIndex {
		line = selectedStyle.Render(line)
	}
	return line
}

// renderVerticalSplitLayout renders a side-by-side view (list on left, details on right).
func (m *model) renderVerticalSplitLayout(innerWidth, innerHeight int, activeColor lipgloss.Color) string {
	borderStyle := baseBorderStyle.BorderForeground(activeColor)

	listWidth := int(float64(innerWidth) * 0.4)
	detailsWidth := innerWidth - listWidth

	if listWidth < 25 {
		listWidth = 25
		detailsWidth = innerWidth - listWidth
	}
	if detailsWidth < 20 {
		detailsWidth = 20
		listWidth = innerWidth - detailsWidth
	}

	var pkgList []Package
	if m.mode == modeUpdateSelective {
		pkgList = m.filtered
	}

	resultsHeight := innerHeight - 5
	if resultsHeight < 1 {
		resultsHeight = 1
	}

	var resultsStr string
	if m.loading {
		resultsStr = "  Loading..."
	} else if len(pkgList) == 0 {
		resultsStr = "  No matches"
	} else {
		resultsStr = RenderPaginatedList(PaginatedListConfig{
			TotalCount:     len(pkgList),
			SelectedIndex:  m.selectedIndex,
			ViewportHeight: resultsHeight,
			ContentWidth:   listWidth - 4,
			ActiveColor:    activeColor,
			Reversed:       true,
			RenderItem: func(i int, itemWidth int) string {
				return m.renderPackageListItem(pkgList[i], i, itemWidth, false, false)
			},
		})
	}

	resultsContainer := lipgloss.NewStyle().
		Height(resultsHeight).
		Width(listWidth-4).
		Align(lipgloss.Left, lipgloss.Bottom).
		Render(strings.TrimSuffix(resultsStr, "\n"))

	listPanel := borderStyle.
		Width(listWidth-2).
		Height(innerHeight-2).
		Align(lipgloss.Left, lipgloss.Bottom).
		Render(strings.TrimSuffix(truncateHeight(lipgloss.JoinVertical(lipgloss.Left,
			resultsContainer,
			"",
			"",
			strings.TrimSuffix(m.textInput.View(), "\n"),
		), innerHeight-2), "\n"))

	detailsInnerHeight := innerHeight - 2
	detailsInnerWidth := detailsWidth - 6
	detailsBox := m.renderDetailsPane(detailsWidth-2, detailsInnerHeight, detailsInnerWidth, "Select an update to see details", true, true)

	detailsPanel := borderStyle.
		Width(detailsWidth - 2).
		Height(innerHeight - 2).
		Render(strings.TrimSuffix(truncateHeight(detailsBox, innerHeight-2), "\n"))

	return lipgloss.JoinHorizontal(lipgloss.Top, strings.TrimSuffix(listPanel, "\n"), strings.TrimSuffix(detailsPanel, "\n"))
}

// renderSelectionBox renders a box containing currently marked packages.
func (m *model) renderSelectionBox(maxWidth int) string {
	if len(m.markedPackages) == 0 {
		return ""
	}

	var pkgNames []string
	for name := range m.markedPackages {
		pkgNames = append(pkgNames, name)
	}
	sort.Strings(pkgNames)

	maxVisible := 8
	startIdx := m.selectionScrollOffset
	if m.selectionPanelFocused {
		if m.selectionPanelIndex >= startIdx+maxVisible {
			startIdx = m.selectionPanelIndex - maxVisible + 1
		} else if m.selectionPanelIndex < startIdx {
			startIdx = m.selectionPanelIndex
		}
	}
	m.selectionScrollOffset = startIdx

	endIdx := startIdx + maxVisible
	if endIdx > len(pkgNames) {
		endIdx = len(pkgNames)
	}

	titleStr := fmt.Sprintf(" Selected (%d) [*] ", len(pkgNames))
	maxContentWidth := lipgloss.Width(titleStr)

	for i := startIdx; i < endIdx; i++ {
		nameWidth := lipgloss.Width(pkgNames[i]) + 4
		if nameWidth > maxContentWidth {
			maxContentWidth = nameWidth
		}
	}

	panelWidth := 15
	if maxContentWidth+2 > 20 {
		panelWidth = 25
	} else if maxContentWidth+2 > 15 {
		panelWidth = 20
	}

	if panelWidth > maxWidth {
		panelWidth = maxWidth
	}

	panelStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(colorMagenta).
		Padding(0, 1)

	if m.selectionPanelFocused {
		panelStyle = panelStyle.BorderForeground(colorYellow)
	}

	titleText := styleBoldWithForeground(colorMagenta).Render(titleStr)

	itemStyle := styleWithForeground(colorWhite)
	selectedItemStyle := styleBoldWithForeground(colorYellow)

	var listBuilder strings.Builder
	nameMaxWidth := panelWidth - 6

	for i := startIdx; i < endIdx; i++ {
		name := pkgNames[i]
		displayName := name
		if lipgloss.Width(displayName) > nameMaxWidth {
			displayName = truncateWithAnsi(displayName, nameMaxWidth-3) + "..."
		}

		if i > startIdx {
			listBuilder.WriteString("\n")
		}
		if m.selectionPanelFocused && i == m.selectionPanelIndex {
			listBuilder.WriteString(selectedItemStyle.Render("> " + displayName))
		} else {
			listBuilder.WriteString(itemStyle.Render("  " + displayName))
		}
	}

	listStr := listBuilder.String()
	if len(pkgNames) > (endIdx - startIdx) {
		scrollbar := renderScrollbar(len(pkgNames), startIdx, (endIdx - startIdx), colorMagenta, false)
		listStr = lipgloss.JoinHorizontal(lipgloss.Top,
			styleWithWidth(panelWidth-4).Render(listStr),
			lipgloss.NewStyle().MarginLeft(1).Render(scrollbar))
	}

	return panelStyle.Width(panelWidth).Render(titleText + "\n" + listStr)
}

// isStandardRepo reports whether repo is one of the built-in repositories.
func isStandardRepo(repo string) bool {
	switch repo {
	case "core", "extra", "multilib", "aur":
		return true
	default:
		return false
	}
}

// collectCustomRepos returns sorted, unique valid custom repository names
// (excluding core, extra, multilib, and aur), preserving original case.
func collectCustomRepos(packages []Package) []string {
	seen := make(map[string]struct{})
	var repos []string
	for _, pkg := range packages {
		if isStandardRepo(pkg.Source) || !isValidRepoName(pkg.Source) {
			continue
		}
		if _, exists := seen[pkg.Source]; !exists {
			seen[pkg.Source] = struct{}{}
			repos = append(repos, pkg.Source)
		}
	}
	sort.Strings(repos)
	return repos
}

// installFilterHints renders the Install search-bar filter hints alongside
// complete repo:<name>: tokens that fit without crowding the search input.
func (m *model) installFilterHints(availableWidth int, repoFilters map[string]bool) (string, int, int) {
	dimStyle := styleWithForeground(colorLightGray)

	var hintParts []string
	filters := []struct {
		char rune
		repo string
	}{
		{'c', "core"},
		{'e', "extra"},
		{'m', "multilib"},
		{'a', "aur"},
	}

	for _, f := range filters {
		text := string(f.char) + ":"
		if repoFilters[f.repo] {
			color, ok := sourceColors[f.repo]
			if !ok {
				color = colorWhite
			}
			hintParts = append(hintParts, styleBoldWithForeground(color).Render(text))
		} else {
			hintParts = append(hintParts, dimStyle.Render(text))
		}
	}

	const rightPadding = 2
	baseHints := strings.Join(hintParts, " ")
	usedWidth := lipgloss.Width(baseHints)

	// Reserve at least 40 chars (or half the bar on wide terminals) for the text input
	// so narrow terminals never shrink or crowd the search bar.
	minInputPaneWidth := max(40, availableWidth/2)
	maxHintsTextWidth := availableWidth - minInputPaneWidth - rightPadding

	for _, repo := range m.customRepos {
		if isStandardRepo(repo) || !isValidRepoName(repo) {
			continue
		}
		token := "repo:" + repo + ":"
		tokenWidth := lipgloss.Width(token)
		if usedWidth+1+tokenWidth > maxHintsTextWidth {
			continue
		}
		if repoFilters[repo] {
			hintParts = append(hintParts, styleBoldWithForeground(colorWhite).Render(token))
		} else {
			hintParts = append(hintParts, dimStyle.Render(token))
		}
		usedWidth += 1 + tokenWidth
	}

	hints := strings.Join(hintParts, " ")
	hintsPaneWidth := lipgloss.Width(hints) + rightPadding
	inputPaneWidth := availableWidth - hintsPaneWidth
	if inputPaneWidth < 20 {
		inputPaneWidth = 20
	}
	return hints, hintsPaneWidth, inputPaneWidth
}

// renderRepoSummary creates a color-coded summary of packages by repository.
func (m *model) renderRepoSummary(pkgList []Package) string {
	if len(pkgList) == 0 {
		return ""
	}

	counts := make(map[string]int)
	for _, p := range pkgList {
		counts[p.Source]++
	}

	standardRepos := []string{"core", "extra", "multilib", "aur"}
	var parts []string
	for _, r := range standardRepos {
		if c, ok := counts[r]; ok && c > 0 {
			style := sourceStyle(r)
			parts = append(parts, fmt.Sprintf("%d %s", c, style.Render(r)))
		}
	}

	var others []string
	for r := range counts {
		isStandard := false
		for _, sr := range standardRepos {
			if r == sr {
				isStandard = true
				break
			}
		}
		if !isStandard {
			others = append(others, r)
		}
	}
	sort.Strings(others)
	for _, r := range others {
		style := sourceStyle(r)
		parts = append(parts, fmt.Sprintf("%d %s", counts[r], style.Render(r)))
	}

	return strings.Join(parts, ", ")
}

// renderPackageListLayout renders the split-pane list view for install and remove modes.
func (m *model) renderPackageListLayout(innerWidth, innerHeight int, activeColor lipgloss.Color, header, footer string) string {
	borderStyle := baseBorderStyle.BorderForeground(activeColor)

	calcHeight := func(s string) int {
		if s == "" {
			return 0
		}
		return len(strings.Split(s, "\n"))
	}

	headerHeight := calcHeight(header)
	footerHeight := calcHeight(footer)

	availableHeight := innerHeight - headerHeight - footerHeight
	if availableHeight < 6 {
		availableHeight = 6
	}

	targetDetailsPanelHeight := availableHeight / 2
	targetBottomPanelHeight := availableHeight - targetDetailsPanelHeight

	detailsInnerHeight := targetDetailsPanelHeight - 2
	bottomInnerHeight := targetBottomPanelHeight - 2

	if bottomInnerHeight < 5 {
		bottomInnerHeight = 5
		targetBottomPanelHeight = bottomInnerHeight + 2
		targetDetailsPanelHeight = availableHeight - targetBottomPanelHeight
		detailsInnerHeight = targetDetailsPanelHeight - 2
		if detailsInnerHeight < 1 {
			detailsInnerHeight = 1
		}
	}

	emptyText := "Select a package to see details"
	if m.mode == modeUpdateSelective {
		emptyText = "Select an update to see details"
	} else if m.mode == modeInstall && m.textInput.Value() == "" {
		emptyText = "Search for a package to see details"
	}

	contentWidth := innerWidth - 6
	if contentWidth < 10 {
		contentWidth = 10
	}

	detailsBox := m.renderDetailsPane(innerWidth-2, detailsInnerHeight, contentWidth, emptyText, false, false)

	detailsPanel := borderStyle.
		Width(innerWidth - 2).
		Height(max(0, targetDetailsPanelHeight-2)).
		Render(truncateHeight(detailsBox, max(0, targetDetailsPanelHeight-2)))

	inputLine := ""
	statusLine := ""

	displayMode := m.mode
	if m.mode == modeSettings {
		displayMode = m.previousMode
	}

	var pkgList []Package
	switch displayMode {
	case modeInstall, modeUpdateSelective:
		pkgList = m.filtered
	case modeRemove:
		pkgList = m.filteredInstalled
	}

	if displayMode == modeInstall || displayMode == modeRemove || displayMode == modeUpdateSelective {
		inputLine = m.textInput.View()

		if displayMode == modeInstall {
			repoFilters, _ := parseRepoFilter(m.textInput.Value())
			availableWidth := innerWidth - 2
			hints, hintsPaneWidth, inputPaneWidth := m.installFilterHints(availableWidth, repoFilters)

			hintsView := lipgloss.NewStyle().
				Width(hintsPaneWidth).
				Align(lipgloss.Right).
				PaddingRight(2).
				Render(hints)

			tiView := m.textInput.View()
			if lipgloss.Width(tiView) > inputPaneWidth {
				ti := m.textInput
				promptWidth := lipgloss.Width(ti.Prompt)
				safeWidth := max(1, inputPaneWidth-promptWidth-1)
				if ti.Width > safeWidth {
					setTextInputWidth(&ti, safeWidth)
				}
				tiView = ti.View()
				if lipgloss.Width(tiView) > inputPaneWidth {
					tiView = truncateWithAnsi(tiView, inputPaneWidth)
				}
			}

			inputLine = lipgloss.JoinHorizontal(lipgloss.Bottom,
				lipgloss.NewStyle().Width(inputPaneWidth).Render(tiView),
				hintsView,
			)
		}

		if m.searchStatus != "" {
			style := styleItalicDim()
			if m.searchError {
				style = style.Foreground(currentTheme.ErrorColor)
			}

			renderedStatus := style.Render(m.searchStatus)
			if m.searchingAUR {
				spinnerStr := m.spinner.View()
				if lipgloss.Width(spinnerStr) >= 2 {
					statusLine = spinnerStr + renderedStatus
				} else {
					statusLine = spinnerStr + " " + renderedStatus
				}
			} else {
				statusLine = "  " + renderedStatus
			}
		}

		repoSummary := m.renderRepoSummary(pkgList)
		if repoSummary != "" {
			if statusLine == "" {
				statusLine = "  "
			}
			summaryWidth := lipgloss.Width(repoSummary)
			statusWidth := lipgloss.Width(statusLine)
			padding := (innerWidth - 2) - statusWidth - summaryWidth - 2
			if padding > 0 {
				statusLine = statusLine + strings.Repeat(" ", padding) + repoSummary
			} else {
				statusLine = statusLine + " " + repoSummary
			}
		}
	} else {
		inputLine = statusStyle.Render(m.statusMessage)
	}

	overhead := 2
	if statusLine != "" {
		overhead++
	}
	resultsHeight := bottomInnerHeight - overhead
	if resultsHeight < 1 {
		resultsHeight = 1
	}

	var resultsStr string
	if m.loading {
		resultsStr = "  Loading..."
	} else if m.mode == modeUpdateSelective && len(pkgList) == 0 && !m.loading {
		resultsStr = "  " + m.statusMessage
	} else if len(pkgList) == 0 {
		resultsStr = "  No packages to display"
	} else {
		resultsStr = RenderPaginatedList(PaginatedListConfig{
			TotalCount:     len(pkgList),
			SelectedIndex:  m.selectedIndex,
			ViewportHeight: resultsHeight,
			ContentWidth:   innerWidth - 4,
			ActiveColor:    activeColor,
			Reversed:       true,
			RenderItem: func(i int, itemWidth int) string {
				return m.renderPackageListItem(pkgList[i], i, itemWidth, true, m.mode == modeInstall)
			},
		})
	}

	resultsBox := lipgloss.NewStyle().
		Width(innerWidth-4).
		Height(resultsHeight).
		Align(lipgloss.Left, lipgloss.Bottom).
		Render(resultsStr)

	bottomParts := []string{
		resultsBox,
		styleWithForeground(colorDimGray).Render(strings.Repeat("─", innerWidth-2)),
		inputLine,
	}
	if statusLine != "" {
		bottomParts = append(bottomParts, statusLine)
	}
	bottomContent := strings.Join(bottomParts, "\n")

	bottomPanel := borderStyle.
		Width(innerWidth-2).
		Height(max(0, targetBottomPanelHeight-2)).
		Align(lipgloss.Left, lipgloss.Bottom).
		Render(truncateHeight(bottomContent, max(0, targetBottomPanelHeight-2)))

	content := SafeJoinVertical(innerWidth, innerHeight, header, []string{detailsPanel, bottomPanel}, footer)

	if len(m.markedPackages) > 0 {
		content = m.overlaySelectionsPanel(content, innerWidth, headerHeight)
	}

	return content
}

// overlaySelectionsPanel renders a selection panel on the right edge of the details area.
func (m *model) overlaySelectionsPanel(content string, innerWidth int, headerHeight int) string {
	panel := m.renderSelectionBox(32)
	panelLines := strings.Split(panel, "\n")
	panelWidth := lipgloss.Width(panelLines[0])

	startCol := innerWidth - panelWidth
	if startCol < 0 {
		startCol = 0
	}

	lines := strings.Split(content, "\n")
	return overlayAt(content, panel, innerWidth, len(lines), 0, startCol)
}
