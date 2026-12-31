package main

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// resolvePackages resolves a list of package names into Package structs using getPackageByName with a fallback.
func (m *model) resolvePackages(names []string) []Package {
	packages := make([]Package, 0, len(names))
	for _, name := range names {
		cleanName := sanitizeUntrusted(name)
		if pkg := m.getPackageByName(name); pkg != nil {
			cp := *pkg
			cp.Name = sanitizeUntrusted(pkg.Name)
			packages = append(packages, cp)
		} else {
			if repo, pkgName, ok := strings.Cut(cleanName, "/"); ok {
				packages = append(packages, Package{Source: repo, Name: pkgName})
			} else {
				packages = append(packages, Package{Name: cleanName})
			}
		}
	}
	return packages
}

// renderCacheBreakdown formats the pacman and AUR helper cache freed breakdown lines.
func (m *model) renderCacheBreakdown(contentWidth int, pacmanEst, aurEst string) []string {
	if pacmanEst == "" {
		pacmanEst = "calculating..."
	}
	if aurEst == "" {
		aurEst = "calculating..."
	}

	valStyle := lipgloss.NewStyle().Foreground(currentTheme.TextColor)
	pacmanLabel := sourceStyle("core").Render("  pacman:")
	helperLabel := m.config.Commands.AurHelper + ":"
	if len(helperLabel) < 7 {
		helperLabel += strings.Repeat(" ", 7-len(helperLabel))
	}
	aurLabel := sourceStyle("aur").Render("  " + helperLabel)

	return []string{
		lipgloss.PlaceHorizontal(contentWidth, lipgloss.Center, fmt.Sprintf("%s %s", pacmanLabel, valStyle.Render(pacmanEst))),
		lipgloss.PlaceHorizontal(contentWidth, lipgloss.Center, fmt.Sprintf("%s %s", aurLabel, valStyle.Render(aurEst))),
	}
}

// renderConfirmationDialog renders a centered confirmation dialog for install/remove/update/cache operations.
func (m *model) renderConfirmationDialog(innerWidth, innerHeight int, activeColor lipgloss.Color) string {
	var title string
	var packages []Package
	var actionDesc string
	var simpleConfirm bool

	switch m.confirmType {
	case confirmInstall:
		title = "📦 Confirm Installation"
		actionDesc = "installed"
		packages = m.resolvePackages(m.confirmPackages)
	case confirmRemove:
		title = "🗑 Confirm Removal"
		actionDesc = "removed"
		packages = m.resolvePackages(m.confirmPackages)
	case confirmUpdate:
		title = "🔄 Confirm System Update"
		actionDesc = "updated"
		packages = m.pendingUpdates
	case confirmSelectiveUpdate:
		title = "🔄 Confirm Selective Update"
		actionDesc = "updated"
		packages = m.resolvePackages(m.confirmPackages)
	case confirmRemoveOrphans:
		title = "🧹 Confirm Orphan Removal"
		actionDesc = "removed"
		for _, name := range m.confirmPackages {
			packages = append(packages, Package{Name: sanitizeUntrusted(name)})
		}
	case confirmCleanKeep3, confirmCleanKeep1, confirmCleanNuke:
		title = "🧹 Confirm Cache Cleaning"
		actionDesc = "cleaned"
		simpleConfirm = true
	case confirmCleanRemoved:
		title = "🧹 Confirm Orphaned Cache Clean"
		actionDesc = "cleaned"
		for _, p := range m.dashboard.RemovedPacmanCache {
			packages = append(packages, Package{Name: sanitizeUntrusted(p.Name), Size: p.Size})
		}
		for _, p := range m.dashboard.RemovedAurCache {
			packages = append(packages, Package{Name: sanitizeUntrusted(p.Name), Size: p.Size})
		}
	case confirmCleanSelective:
		title = "🧹 Confirm Selective Clean"
		actionDesc = "removed from cache"
		for _, name := range m.confirmPackages {
			packages = append(packages, Package{Name: sanitizeUntrusted(name)})
		}
	}

	dialogWidth := clampModalWidth(innerWidth, 60, 90, 10)

	activeBorderColor := activeColor
	switch m.confirmType {
	case confirmInstall:
		activeBorderColor = currentTheme.ConfirmInstall
	case confirmRemove:
		activeBorderColor = currentTheme.ConfirmRemove
	case confirmCleanRemoved:
		activeBorderColor = currentTheme.ConfirmClean
	case confirmCleanNuke:
		activeBorderColor = currentTheme.ConfirmNuke
	case confirmCleanSelective:
		activeBorderColor = currentTheme.ConfirmSelective
	}

	titleStyle := lipgloss.NewStyle().Bold(true).Foreground(activeBorderColor)
	packageNameStyle := lipgloss.NewStyle().Foreground(currentTheme.TextColor).Bold(true)
	countStyle := lipgloss.NewStyle().Foreground(currentTheme.WarningColor).Bold(true)
	promptStyle := lipgloss.NewStyle().Foreground(currentTheme.TextColor).MarginTop(1)
	keyStyle := lipgloss.NewStyle().Foreground(activeBorderColor).Bold(true)
	scrollHintStyle := lipgloss.NewStyle().Foreground(currentTheme.DimText)

	var dialogContent []string
	contentWidth := dialogWidth - 4

	dialogContent = append(dialogContent, lipgloss.PlaceHorizontal(contentWidth, lipgloss.Center, titleStyle.Render(title)))
	dialogContent = append(dialogContent, "")

	descStyle := lipgloss.NewStyle().Width(contentWidth).Align(lipgloss.Center)
	if simpleConfirm {
		if m.confirmType == confirmCleanNuke {
			warningStyle := lipgloss.NewStyle().Foreground(currentTheme.ErrorColor).Bold(true).Width(contentWidth).Align(lipgloss.Center)
			dialogContent = append(dialogContent, warningStyle.Render("WARNING: This will completely empty the package cache."))
			dialogContent = append(dialogContent, "")
		} else {
			if m.confirmType == confirmCleanKeep3 {
				dialogContent = append(dialogContent, descStyle.Render("This will remove all but the 3 most recent cached versions of packages."))
			} else {
				dialogContent = append(dialogContent, descStyle.Render("This will aggressively remove all but the currently installed cached versions."))
			}
			dialogContent = append(dialogContent, "")
		}

		if m.confirmType != confirmCleanNuke {
			labelStyle := lipgloss.NewStyle().Width(8).Foreground(currentTheme.DimText)
			dialogContent = append(dialogContent, packageNameStyle.Render("System Cache:"))
			dialogContent = append(dialogContent, fmt.Sprintf("  %s %s", labelStyle.Render("Path:"), scrollHintStyle.Render(m.dashboard.PacmanCachePath)))
			dialogContent = append(dialogContent, packageNameStyle.Render("User Cache:"))
			dialogContent = append(dialogContent, fmt.Sprintf("  %s %s", labelStyle.Render("Path:"), scrollHintStyle.Render(m.dashboard.AurCachePath)))
			dialogContent = append(dialogContent, "")
		}

		breakdownHeaderStyle := lipgloss.NewStyle().Foreground(currentTheme.DimText).Bold(true).Width(contentWidth).Align(lipgloss.Center)
		dialogContent = append(dialogContent, breakdownHeaderStyle.Render("Breakdown:"))

		pacmanEstimate := m.dashboard.CacheFreedPacman[m.confirmType]
		aurEstimate := m.dashboard.CacheFreedAur[m.confirmType]
		if m.confirmType == confirmCleanNuke {
			pacmanEstimate = m.dashboard.PacmanCacheSize
			aurEstimate = m.dashboard.AurCacheSize
		}
		dialogContent = append(dialogContent, m.renderCacheBreakdown(contentWidth, pacmanEstimate, aurEstimate)...)
		dialogContent = append(dialogContent, "")

		estStyle := lipgloss.NewStyle().Width(contentWidth).Align(lipgloss.Center)
		estimate := m.dashboard.CacheFreedEstimates[m.confirmType]
		if estimate == "" {
			estimate = "calculating..."
		}
		dialogContent = append(dialogContent, estStyle.Render(fmt.Sprintf("Estimated space to be freed: %s", lipgloss.NewStyle().Bold(true).Foreground(currentTheme.WarningColor).Render(estimate))))
	} else {
		listTitleStyle := lipgloss.NewStyle().Width(contentWidth).Align(lipgloss.Center)
		if m.confirmType == confirmUpdate {
			dialogContent = append(dialogContent, listTitleStyle.Render(fmt.Sprintf("The following %s updates are available:", countStyle.Render(fmt.Sprintf("%d", len(packages))))))
		} else if m.confirmType == confirmCleanRemoved {
			dialogContent = append(dialogContent, listTitleStyle.Render("This will remove cached packages that are no longer installed."))
		} else {
			dialogContent = append(dialogContent, listTitleStyle.Render(fmt.Sprintf("The following %s packages will be %s:", countStyle.Render(fmt.Sprintf("%d", len(packages))), actionDesc)))
		}
		dialogContent = append(dialogContent, "")

		maxVisible := 10
		startIdx := m.confirmScrollOffset
		endIdx := startIdx + maxVisible
		if endIdx > len(packages) {
			endIdx = len(packages)
		}
		m.maxConfirmScroll = len(packages) - maxVisible
		if m.maxConfirmScroll < 0 {
			m.maxConfirmScroll = 0
		}

		maxRepoWidth := 0
		if m.confirmType == confirmUpdate {
			maxRepoWidth = maxUpdateRepoWidth(packages)
		}

		for i := startIdx; i < endIdx; i++ {
			pkg := packages[i]
			var line string
			if m.confirmType == confirmUpdate {
				line = formatUpdatePackageRow(pkg, maxRepoWidth, "  • ", true)
			} else if m.confirmType == confirmInstall && pkg.Source != "" {
				line = "  • " + packageNameStyle.Render(pkg.String())
			} else if pkg.Version == "HEADER" {
				line = lipgloss.NewStyle().Bold(true).Foreground(currentTheme.TitleColor).Render(pkg.Name)
			} else if m.confirmType == confirmCleanRemoved || m.confirmType == confirmCleanSelective {
				namePart := "  • " + packageNameStyle.Render(pkg.Name)
				sizePart := lipgloss.NewStyle().Foreground(currentTheme.DimText).Render(pkg.Size)
				spacing := (dialogWidth - 10) - lipgloss.Width(namePart) - lipgloss.Width(sizePart)
				if spacing < 1 {
					spacing = 1
				}
				line = namePart + strings.Repeat(" ", spacing) + sizePart
			} else {
				line = fmt.Sprintf("  • %s", packageNameStyle.Render(pkg.Name))
			}
			dialogContent = append(dialogContent, line)
		}

		if len(packages) > maxVisible {
			dialogContent = append(dialogContent, "")
			dialogContent = append(dialogContent, lipgloss.PlaceHorizontal(contentWidth, lipgloss.Center, scrollHintStyle.Render("  Use [↑/↓] or [j/k] to scroll")))
		}

		if m.confirmType == confirmCleanRemoved {
			dialogContent = append(dialogContent, "")
			breakdownHeaderStyle := lipgloss.NewStyle().Foreground(currentTheme.DimText).Bold(true).Width(contentWidth).Align(lipgloss.Center)
			dialogContent = append(dialogContent, breakdownHeaderStyle.Render("Breakdown:"))
			pacmanEst := m.dashboard.CacheFreedPacman[m.confirmType]
			aurEst := m.dashboard.CacheFreedAur[m.confirmType]
			dialogContent = append(dialogContent, m.renderCacheBreakdown(contentWidth, pacmanEst, aurEst)...)
		}

		if m.confirmType == confirmCleanRemoved || m.confirmType == confirmCleanSelective {
			dialogContent = append(dialogContent, "")
			est := m.dashboard.CacheFreedEstimates[m.confirmType]
			if m.confirmType == confirmCleanSelective {
				est = formatBytes(m.cacheToFree)
			}
			if est == "" {
				est = "calculating..."
			}
			dialogContent = append(dialogContent, lipgloss.PlaceHorizontal(contentWidth, lipgloss.Center, fmt.Sprintf("Estimated space to be freed: %s", lipgloss.NewStyle().Bold(true).Foreground(currentTheme.WarningColor).Render(est))))
		}
	}

	dialogContent = append(dialogContent, "")
	dialogContent = append(dialogContent, lipgloss.PlaceHorizontal(contentWidth, lipgloss.Center, promptStyle.Render(fmt.Sprintf("Proceed? %s  %s",
		renderKeyHint("yes", m.keys.Confirm, keyStyle),
		renderKeyHint("no", m.keys.Cancel, keyStyle)))))

	return m.renderCenteredModal(innerWidth, innerHeight, strings.Join(dialogContent, "\n"), modalOptions{
		width:       dialogWidth,
		borderColor: activeBorderColor,
		align:       lipgloss.Left,
		place:       true,
		wrapSafe:    true,
	})
}

// renderCenteredWrappedText wraps text to width, trims whitespace from each non-empty line,
// and centers each line within width, returning the joined vertical string.
func renderCenteredWrappedText(text string, width int) string {
	if text == "" || width <= 0 {
		return ""
	}
	wrapped := lipgloss.NewStyle().Width(width).Render(text)
	var lines []string
	lineStyle := lipgloss.NewStyle().Width(width).Align(lipgloss.Center)
	for _, line := range strings.Split(wrapped, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			lines = append(lines, lineStyle.Render(trimmed))
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return lipgloss.JoinVertical(lipgloss.Center, lines...)
}

// renderErrorOverlay renders a centered error overlay dialog.
func (m *model) renderErrorOverlay(innerWidth, innerHeight int) string {
	dialogWidth := clampModalWidth(innerWidth, 50, 100, 20)

	titleStyle := lipgloss.NewStyle().
		Bold(true).
		Width(dialogWidth - 4).
		Align(lipgloss.Center)

	hintStyle := lipgloss.NewStyle().
		Width(dialogWidth - 4).
		Align(lipgloss.Center)

	title := titleStyle.Render("⚠  " + m.errorTitle + "  ⚠")
	msgWidth := dialogWidth - 4
	message := renderCenteredWrappedText(sanitizeUntrusted(m.errorMessage), msgWidth)

	var details string
	if m.errorDetails != "" {
		if renderedDetails := renderCenteredWrappedText(sanitizeUntrusted(m.errorDetails), msgWidth); renderedDetails != "" {
			details = "\n" + renderedDetails
		}
	}

	hint := "\n" + hintStyle.Render(fmt.Sprintf("Press %s, %s, or %s to dismiss",
		renderKeyHint("esc", m.keys.Cancel, hintStyle),
		renderKeyHint("enter", m.keys.Confirm, hintStyle),
		renderKeyHint("quit", m.keys.Quit, hintStyle)))

	dialogContent := lipgloss.JoinVertical(lipgloss.Center, title, "", message, details, hint)

	return m.renderCenteredModal(innerWidth, innerHeight, dialogContent, modalOptions{
		width:       dialogWidth,
		borderColor: currentTheme.ErrorColor,
		align:       lipgloss.Center,
		place:       true,
		wrapSafe:    true,
	})
}

// renderMirrorOverlay renders the mirror configuration overlay.
func (m *model) renderMirrorOverlay(innerWidth, innerHeight int) string {
	overlayWidth := 70
	if overlayWidth > innerWidth-4 {
		overlayWidth = innerWidth - 4
	}

	activeColor := currentTheme.DialogBorder
	dimPurple := currentTheme.DimText
	dimStyle := styleWithForeground(colorLightGray)
	descStyle := lipgloss.NewStyle().Foreground(colorDimGray).Italic(true)
	titleStyle := lipgloss.NewStyle().Bold(true).Foreground(activeColor).Width(overlayWidth - 4).Align(lipgloss.Center)

	var content []string
	content = append(content, titleStyle.Render("Mirror Configuration"))
	content = append(content, "")

	if !m.isReflectorInstalled() {
		errorStyle := lipgloss.NewStyle().Foreground(colorRed).Width(overlayWidth - 4).Align(lipgloss.Center)
		content = append(content, errorStyle.Render("reflector is not installed!"))
		content = append(content, "")
		content = append(content, dimStyle.Render("Install with: sudo pacman -S reflector"))
		content = append(content, "")
		content = append(content, dimStyle.Render("Press [esc] to close"))
	} else {
		infoStyle := lipgloss.NewStyle().Foreground(colorLightGray).Width(overlayWidth - 4).Align(lipgloss.Center)
		content = append(content, infoStyle.Render("Update pacman mirrorlist using reflector"))
		content = append(content, "")

		countryDesc := "Filter mirrors by geographic location"
		if m.mirrorConfig.CountryIndex == 0 {
			countryDesc = "Use mirrors from all countries"
		}

		protocolDesc := "Use both HTTP and HTTPS connections"
		if m.mirrorConfig.Protocol == 0 {
			protocolDesc = "Use only secure HTTPS connections"
		} else if m.mirrorConfig.Protocol == 1 {
			protocolDesc = "Use only HTTP connections (not recommended)"
		}

		mirrorRows := []struct {
			item  MirrorOverlayItem
			label string
			value string
			desc  string
		}{
			{mirrorItemSortBy, "Sort by:", MirrorSortOptions[m.mirrorConfig.SortBy].Name, MirrorSortOptions[m.mirrorConfig.SortBy].Description},
			{mirrorItemCountry, "Country:", MirrorCountries[m.mirrorConfig.CountryIndex].Name, countryDesc},
			{mirrorItemLatest, "Latest:", fmt.Sprintf("%d", m.mirrorConfig.Latest), fmt.Sprintf("Use the %d most recently synchronized mirrors", m.mirrorConfig.Latest)},
			{mirrorItemProtocol, "Protocol:", MirrorProtocols[m.mirrorConfig.Protocol].Name, protocolDesc},
		}

		for _, row := range mirrorRows {
			content = append(content, renderCarouselOptionRow(row.label, 12, row.value, m.mirrorSelectedItem == row.item, activeColor, true, false))
			content = append(content, "             "+descStyle.Render(row.desc))
			content = append(content, "")
		}

		content = append(content, m.renderMirrorCommandPreview(overlayWidth-6, dimPurple))

		if m.mirrorUpdating {
			content = append(content, "")
			pct := 0
			if m.mirrorProgressTotal > 0 {
				pct = m.mirrorProgressCurrent * 100 / m.mirrorProgressTotal
				if pct > 100 {
					pct = 100
				}
			}
			progressLabel := fmt.Sprintf("Updating mirrors... %d%%", pct)
			content = append(content, lipgloss.PlaceHorizontal(overlayWidth-4, lipgloss.Center, dimStyle.Render(progressLabel)))

			barWidth := overlayWidth - 12
			if barWidth < 10 {
				barWidth = 10
			}
			filled := 0
			if m.mirrorProgressTotal > 0 {
				filled = m.mirrorProgressCurrent * barWidth / m.mirrorProgressTotal
				if filled > barWidth {
					filled = barWidth
				}
			}
			empty := barWidth - filled

			bar := lipgloss.NewStyle().Background(activeColor).Render(strings.Repeat(" ", filled)) +
				lipgloss.NewStyle().Background(currentTheme.ProgressTrack).Render(strings.Repeat(" ", empty))
			content = append(content, lipgloss.PlaceHorizontal(overlayWidth-4, lipgloss.Center, bar))
		}

		if m.mirrorError != "" {
			content = append(content, "")
			errorStyle := lipgloss.NewStyle().Foreground(colorRed).Width(overlayWidth - 4).Align(lipgloss.Center)
			content = append(content, errorStyle.Render(m.mirrorError))
		}

		content = append(content, "")
		hintStyle := lipgloss.NewStyle().Foreground(colorDimGray).Width(overlayWidth - 4).Align(lipgloss.Center)
		content = append(content, hintStyle.Render("[j/k] navigate  [h/l] change  [enter] update  [esc] close"))
	}

	return m.renderCenteredModal(innerWidth, innerHeight, strings.Join(content, "\n"), modalOptions{
		width:       overlayWidth,
		borderColor: activeColor,
		align:       lipgloss.Left,
		paddingV:    1,
		paddingH:    2,
		place:       true,
	})
}

// renderMirrorCommandPreview renders the command preview with highlighted parts based on selection.
func (m *model) renderMirrorCommandPreview(maxWidth int, highlightColor lipgloss.Color) string {
	baseStyle := lipgloss.NewStyle().Foreground(colorDimGray)
	highlightStyle := lipgloss.NewStyle().Foreground(highlightColor)

	renderPart := func(text string, active bool) string {
		if active {
			return highlightStyle.Render(text)
		}
		return baseStyle.Render(text)
	}

	parts := []string{
		baseStyle.Render("sudo reflector"),
		renderPart(fmt.Sprintf("--latest %d", m.mirrorConfig.Latest), m.mirrorSelectedItem == mirrorItemLatest),
		renderPart(fmt.Sprintf("--sort %s", MirrorSortOptions[m.mirrorConfig.SortBy].Flag), m.mirrorSelectedItem == mirrorItemSortBy),
	}

	if m.mirrorConfig.CountryIndex > 0 {
		parts = append(parts, renderPart(fmt.Sprintf("--country %s", MirrorCountries[m.mirrorConfig.CountryIndex].Code), m.mirrorSelectedItem == mirrorItemCountry))
	}

	if m.mirrorConfig.Protocol < len(MirrorProtocols) && MirrorProtocols[m.mirrorConfig.Protocol].Flag != "" {
		parts = append(parts, renderPart(fmt.Sprintf("--protocol %s", MirrorProtocols[m.mirrorConfig.Protocol].Flag), m.mirrorSelectedItem == mirrorItemProtocol))
	}

	parts = append(parts, baseStyle.Render("--save /etc/pacman.d/mirrorlist"))

	return lipgloss.NewStyle().Width(maxWidth).Render(strings.Join(parts, " "))
}
