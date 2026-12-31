package main

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/lipgloss"
)

func sourceStyle(source string) lipgloss.Style {
	if color, ok := sourceColors[source]; ok {
		return styleWithForeground(color)
	}
	return styleWithForeground(colorWhite)
}

// renderHelpText creates the help menu with the active mode highlighted.
func (m *model) renderHelpText(activeColor lipgloss.Color) string {
	dimStyle := helpStyle
	activeStyle := styleBoldWithForeground(activeColor)

	entries := []struct {
		label  string
		key    key.Binding
		active bool
	}{
		{"search", m.keys.Search, false},
		{"mark", m.keys.Mark, false},
		{"dash", m.keys.DashboardMode, m.mode == modeDashboard},
		{"install", m.keys.InstallMode, m.mode == modeInstall},
		{"update", m.keys.UpdateMode, m.mode == modeUpdate || m.mode == modeUpdateSelective},
		{"remove", m.keys.RemoveMode, m.mode == modeRemove},
		{"settings", m.keys.Settings, m.mode == modeSettings},
		{"quit", m.keys.Quit, false},
	}

	separator := dimStyle.Render("  ")
	parts := make([]string, len(entries))
	for i, e := range entries {
		st := dimStyle
		if e.active {
			st = activeStyle
		}
		parts[i] = renderKeyHint(e.label, e.key, st)
	}

	return strings.Join(parts, separator)
}

func (m *model) View() string {
	if m.width == 0 {
		return "Loading..."
	}

	innerWidth := m.width
	innerHeight := m.height

	effectiveMode := m.mode
	if m.mode == modeSettings {
		effectiveMode = m.previousMode
	}

	baseBorderStyle = baseBorderStyle.Border(m.getBorderStyle())

	activeColor := modeColors[effectiveMode]
	if activeColor == "" {
		activeColor = defaultBorderColor
	}

	helpText := m.renderHelpText(activeColor)

	var content string

	if m.showConfirmation {
		content = m.renderConfirmationDialog(innerWidth, innerHeight, activeColor)
	} else if m.showErrorOverlay {
		content = m.renderErrorOverlay(innerWidth, innerHeight)
	} else if effectiveMode == modeCacheMenu {
		content = m.renderCacheMenu(helpText, innerWidth, innerHeight)
	} else if effectiveMode == modeCacheSelective {
		content = m.renderSelectiveCacheView(helpText, innerWidth, innerHeight, activeColor)
	} else if effectiveMode == modeDashboard {
		content = m.renderDashboard(helpText, innerWidth, innerHeight)
	} else if effectiveMode == modeUpdate {
		content = m.renderSimpleUpdateView(helpText, innerWidth, innerHeight, activeColor)
	} else if effectiveMode == modeUpdateSelective {
		content = m.renderUpdateSelectiveView(helpText, innerWidth, innerHeight, activeColor)
	} else {
		footer := renderCenteredFooter(helpText, innerWidth)
		content = m.renderPackageListLayout(innerWidth, innerHeight, activeColor, "", footer)
	}

	if m.mode == modeSettings {
		settingsOverlay := m.renderSettings(innerWidth, innerHeight)
		content = m.overlaySettings(content, settingsOverlay, innerWidth, innerHeight)
	}

	if m.showMirrorOverlay {
		mirrorOverlay := m.renderMirrorOverlay(innerWidth, innerHeight)
		content = overlayOnBase(content, mirrorOverlay, innerWidth, innerHeight)
	}

	return stripNonSGREscapes(content)
}

// overlaySettings manually layers the settings menu on top of base content.
func (m *model) overlaySettings(base, overlay string, width, height int) string {
	result := overlayOnBase(base, overlay, width, height)
	return SafeJoinVertical(width, height, "", []string{result}, "")
}

// prepareDetailsPane selects loading/empty/sanitized details text, wraps it to contentWidth,
// clamps scroll offsets against innerHeight, and returns the visible slice.
func (m *model) prepareDetailsPane(contentWidth, innerHeight int, emptyText string) string {
	var detailsContent string
	if m.loadingDetails {
		detailsContent = fmt.Sprintf("Loading details for %s...", m.detailsForPackage)
	} else if m.packageDetails != "" {
		detailsContent = sanitizeUntrusted(m.packageDetails)
	} else {
		detailsContent = emptyText
	}

	if contentWidth < 1 {
		contentWidth = 1
	}

	wrappedText := lipgloss.NewStyle().Width(contentWidth).Render(detailsContent)
	detailsLines := strings.Split(wrappedText, "\n")

	totalLines := len(detailsLines)
	if innerHeight > 0 && totalLines > innerHeight {
		maxScroll := totalLines - innerHeight
		m.maxDetailsScroll = maxScroll
		if m.detailsScrollOffset > maxScroll {
			m.detailsScrollOffset = maxScroll
		} else if m.detailsScrollOffset < 0 {
			m.detailsScrollOffset = 0
		}
		detailsLines = detailsLines[m.detailsScrollOffset : m.detailsScrollOffset+innerHeight]
	} else {
		m.maxDetailsScroll = 0
		m.detailsScrollOffset = 0
	}
	return strings.Join(detailsLines, "\n")
}

// renderDetailsPane renders the details pane box and optionally overlays the selection box.
func (m *model) renderDetailsPane(boxWidth, innerHeight, contentWidth int, emptyText string, fixHeight, overlaySelection bool) string {
	content := m.prepareDetailsPane(contentWidth, innerHeight, emptyText)
	if !fixHeight {
		content = truncateHeight(content, innerHeight)
	}

	boxStyle := lipgloss.NewStyle().
		Width(boxWidth).
		Padding(0, 2)
	if fixHeight {
		boxStyle = boxStyle.Height(innerHeight)
	}
	box := boxStyle.Render(content)

	if overlaySelection && len(m.markedPackages) > 0 {
		selectionPanel := m.renderSelectionBox(contentWidth)
		panelLines := strings.Split(selectionPanel, "\n")
		panelHeight := len(panelLines)
		panelWidth := lipgloss.Width(panelLines[0])

		startRow := innerHeight - panelHeight
		startCol := contentWidth + 2 - panelWidth
		if startRow < 0 {
			startRow = 0
		}
		if startCol < 0 {
			startCol = 0
		}

		box = overlayAt(box, selectionPanel, boxWidth, innerHeight, startRow, startCol)
	}
	return box
}

// clampModalWidth computes a responsive modal width constrained to terminal bounds.
func clampModalWidth(innerWidth, minWidth, maxWidth, margin int) int {
	w := innerWidth - margin
	if w > maxWidth {
		w = maxWidth
	}
	if w < minWidth {
		w = minWidth
	}
	if w > innerWidth-2 {
		w = innerWidth - 2
	}
	if w < 10 {
		w = 10
	}
	return w
}

type modalOptions struct {
	width       int
	height      int
	borderColor lipgloss.Color
	align       lipgloss.Position
	paddingV    int
	paddingH    int
	place       bool
	wrapSafe    bool
	placeOpts   []lipgloss.WhitespaceOption
}

// renderCenteredModal wraps content in a themed bordered modal and optionally centers it.
func (m *model) renderCenteredModal(innerWidth, innerHeight int, content string, opts modalOptions) string {
	st := lipgloss.NewStyle().
		Border(m.getBorderStyle()).
		BorderForeground(opts.borderColor).
		Align(opts.align).
		Width(max(0, opts.width))
	if opts.height > 0 {
		st = st.Height(max(0, opts.height))
	}
	if opts.paddingV > 0 || opts.paddingH > 0 {
		st = st.Padding(opts.paddingV, opts.paddingH)
	}
	dialog := st.Render(content)
	if !opts.place {
		return dialog
	}
	placed := lipgloss.Place(innerWidth, innerHeight, lipgloss.Center, lipgloss.Center, dialog, opts.placeOpts...)
	if opts.wrapSafe {
		return SafeJoinVertical(innerWidth, innerHeight, "", []string{placed}, "")
	}
	return placed
}

// renderCarouselOptionRow formats a labeled `< value >` carousel option row shared by mirror and settings overlays.
func renderCarouselOptionRow(label string, labelWidth int, value string, isFocused bool, activeColor lipgloss.Color, alwaysShowArrows, padValue bool) string {
	labelStyle := lipgloss.NewStyle().Width(labelWidth).Foreground(currentTheme.TextColor)
	valueStyle := lipgloss.NewStyle().Foreground(currentTheme.TextColor)
	leftArrow := "  "
	rightArrow := "  "

	if alwaysShowArrows {
		dimArrow := styleWithForeground(colorLightGray)
		labelStyle = labelStyle.Bold(true)
		leftArrow = dimArrow.Render("<") + " "
		rightArrow = " " + dimArrow.Render(">")
		if isFocused {
			valueStyle = styleBoldWithForeground(activeColor)
		} else {
			valueStyle = dimArrow
		}
	} else if isFocused {
		labelStyle = labelStyle.Foreground(activeColor).Bold(true)
		valueStyle = lipgloss.NewStyle().Foreground(activeColor).Bold(true)
		arrowStyle := lipgloss.NewStyle().Foreground(activeColor)
		leftArrow = arrowStyle.Render("< ")
		rightArrow = arrowStyle.Render(" >")
	}

	displayVal := value
	if padValue {
		displayVal = fmt.Sprintf(" %s ", value)
	}
	return fmt.Sprintf("%s %s%s%s", labelStyle.Render(label), leftArrow, valueStyle.Render(displayVal), rightArrow)
}

func maxUpdateRepoWidth(packages []Package) int {
	maxW := 0
	for _, pkg := range packages {
		if w := len(pkg.Source) + 2; w > maxW {
			maxW = w
		}
	}
	return maxW
}

// formatUpdatePackageRow formats a single update row with aligned `[repo]` badge, name, and version.
func formatUpdatePackageRow(pkg Package, maxRepoWidth int, bulletPrefix string, boldName bool) string {
	sourceName := fmt.Sprintf("[%s]", pkg.Source)
	sourceBadge := sourceStyle(pkg.Source).Render(sourceName)
	paddedSourceBadge := sourceBadge + strings.Repeat(" ", max(0, maxRepoWidth-len(sourceName)))
	nameStyle := lipgloss.NewStyle().Foreground(currentTheme.TextColor)
	if boldName {
		nameStyle = nameStyle.Bold(true)
	}
	versionStyle := lipgloss.NewStyle().Foreground(currentTheme.DimText)
	return fmt.Sprintf("%s%s %s %s", bulletPrefix, paddedSourceBadge, nameStyle.Render(pkg.Name), versionStyle.Render(pkg.Version))
}
