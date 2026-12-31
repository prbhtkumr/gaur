package main

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// renderSimpleUpdateView renders the simple overview page for pending updates.
func (m *model) renderSimpleUpdateView(helpText string, innerWidth, innerHeight int, activeColor lipgloss.Color) string {
	borderStyle := baseBorderStyle.BorderForeground(activeColor)

	footerLine := renderCenteredFooter(helpText, innerWidth)
	footerHeight := 0
	if footerLine != "" {
		footerHeight = 1
	}

	panelHeight := innerHeight - footerHeight
	if panelHeight < 5 {
		panelHeight = 5
	}

	var mirrorButton string
	if !m.loading {
		buttonStylePurple := lipgloss.NewStyle().
			Background(currentTheme.SelectedColor).
			Foreground(currentTheme.ButtonFg).
			Padding(0, 1).
			Bold(true)
		mirrorButton = buttonStylePurple.Render("[m]irrors")
	}

	var content strings.Builder

	if m.loading || m.pendingUpdates == nil {
		content.WriteString("\n  Checking for updates...")
	} else if len(m.pendingUpdates) == 0 {
		content.WriteString("\n  System is up to date!")
	} else {
		countStyle := lipgloss.NewStyle().Foreground(currentTheme.WarningColor).Bold(true)
		content.WriteString(fmt.Sprintf("  The following %s system updates are available:\n\n", countStyle.Render(fmt.Sprintf("%d", len(m.pendingUpdates)))))

		maxRepoWidth := maxUpdateRepoWidth(m.pendingUpdates)

		availableLinesForList := (panelHeight - 2) - 1 - 1 - 2
		if availableLinesForList < 1 {
			availableLinesForList = 1
		}

		displayCount := availableLinesForList
		if displayCount > len(m.pendingUpdates) {
			displayCount = len(m.pendingUpdates)
		}

		m.maxUpdateScroll = len(m.pendingUpdates) - displayCount
		if m.maxUpdateScroll < 0 {
			m.maxUpdateScroll = 0
		}

		if m.updateScrollOffset < 0 {
			m.updateScrollOffset = 0
		}
		if m.updateScrollOffset > m.maxUpdateScroll {
			m.updateScrollOffset = m.maxUpdateScroll
		}

		var listBuilder strings.Builder
		for i := 0; i < displayCount; i++ {
			pkgIndex := i + m.updateScrollOffset
			if pkgIndex >= len(m.pendingUpdates) {
				break
			}
			line := formatUpdatePackageRow(m.pendingUpdates[pkgIndex], maxRepoWidth, "    • ", false)
			if lipgloss.Width(line) > innerWidth-8 {
				line = truncateWithAnsi(line, innerWidth-11) + "..."
			}
			listBuilder.WriteString(line + "\n")
		}

		listStr := strings.TrimSuffix(listBuilder.String(), "\n")
		if len(m.pendingUpdates) > displayCount {
			scrollbar := renderScrollbar(len(m.pendingUpdates), m.updateScrollOffset, displayCount, activeColor, false)
			listStr = lipgloss.JoinHorizontal(lipgloss.Top,
				lipgloss.NewStyle().Width(innerWidth-8).Render(listStr),
				lipgloss.NewStyle().MarginLeft(1).Render(scrollbar))
		}
		content.WriteString(listStr)
	}

	listContent := content.String()

	var buttonsContent string
	if !m.loading && len(m.pendingUpdates) > 0 {
		buttonStyle := lipgloss.NewStyle().
			Background(currentTheme.ButtonBg).
			Foreground(currentTheme.ButtonFg).
			Padding(0, 1).
			Bold(true)

		buttonStyleRed := lipgloss.NewStyle().
			Background(currentTheme.ButtonDangerBg).
			Foreground(currentTheme.ButtonFg).
			Padding(0, 1).
			Bold(true)

		btnUpdate := buttonStyle.Render(renderKeyHint("update", m.keys.Confirm, buttonStyle))
		btnSelective := buttonStyleRed.Render(renderKeyHint("select", m.keys.Selective, buttonStyleRed))
		buttons := btnUpdate + "   " + btnSelective
		buttonsContent = lipgloss.PlaceHorizontal(innerWidth-4, lipgloss.Right, buttons)
	}

	innerHeightOfPanel := panelHeight - 2
	mirrorLineHeight := 0
	if mirrorButton != "" {
		mirrorLineHeight = 1
	}
	buttonsHeight := 0
	if buttonsContent != "" {
		buttonsHeight = 1
	}

	listHeight := innerHeightOfPanel - mirrorLineHeight - buttonsHeight
	if listHeight < 1 {
		listHeight = 1
	}

	mirrorLine := ""
	if mirrorButton != "" {
		mirrorLine = lipgloss.PlaceHorizontal(innerWidth-4, lipgloss.Right, mirrorButton)
	}

	listContainer := lipgloss.NewStyle().
		Height(listHeight).
		Render(truncateHeight(listContent, listHeight))

	innerPanelContent := lipgloss.JoinVertical(lipgloss.Left,
		mirrorLine,
		listContainer,
		buttonsContent,
	)

	mainPanel := borderStyle.
		Width(innerWidth-2).
		Height(max(0, panelHeight-2)).
		Padding(0, 1).
		Align(lipgloss.Left, lipgloss.Top).
		Render(truncateHeight(innerPanelContent, max(0, panelHeight-2)))

	return SafeJoinVertical(innerWidth, innerHeight, "", []string{mainPanel}, footerLine)
}
