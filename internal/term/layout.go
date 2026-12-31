package term

import (
	"strings"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/lipgloss"
)

// RenderCenteredFooter creates a footer line centered within the given width.
func RenderCenteredFooter(content string, width int) string {
	contentWidth := lipgloss.Width(content)
	padding := (width - contentWidth) / 2
	if padding < 0 {
		padding = 0
	}
	footer := strings.Repeat(" ", padding) + content
	if lipgloss.Width(footer) > width {
		footer = TruncateWithAnsi(footer, width)
	}
	return footer
}

// OverlayAt renders an overlay onto a base string at the given row and column.
// If startRow is negative, the overlay is vertically centered.
// If startCol is negative, the overlay is horizontally centered.
func OverlayAt(base, overlay string, baseWidth, baseHeight, startRow, startCol int) string {
	baseLines := strings.Split(base, "\n")
	overlayLines := strings.Split(overlay, "\n")

	overlayHeight := len(overlayLines)
	if overlayHeight == 0 {
		return base
	}

	overlayWidth := lipgloss.Width(overlayLines[0])
	for _, ol := range overlayLines {
		if w := lipgloss.Width(ol); w > overlayWidth {
			overlayWidth = w
		}
	}

	for len(baseLines) < baseHeight {
		baseLines = append(baseLines, strings.Repeat(" ", baseWidth))
	}

	startY := startRow
	if startY < 0 {
		startY = (baseHeight - overlayHeight) / 2
	}
	if startY < 0 {
		startY = 0
	}

	startX := startCol
	if startX < 0 {
		startX = (baseWidth - overlayWidth) / 2
	}
	if startX < 0 {
		startX = 0
	}

	result := make([]string, len(baseLines))
	copy(result, baseLines)

	for y := 0; y < overlayHeight; y++ {
		targetY := startY + y
		if targetY >= 0 && targetY < len(result) {
			bgLine := result[targetY]

			bgWidth := lipgloss.Width(bgLine)
			if bgWidth < baseWidth {
				bgLine += strings.Repeat(" ", baseWidth-bgWidth)
			}

			ovLine := overlayLines[y]
			ow := lipgloss.Width(ovLine)
			if ow < overlayWidth {
				ovLine += strings.Repeat(" ", overlayWidth-ow)
			} else if ow > overlayWidth {
				ovLine = TruncateWithAnsi(ovLine, overlayWidth)
			}

			left := ""
			if startX > 0 {
				left = TruncateWithAnsi(bgLine, startX)
				leftWidth := lipgloss.Width(left)
				if leftWidth < startX {
					left += strings.Repeat(" ", startX-leftWidth)
				}
			}

			right := ""
			rightStart := startX + overlayWidth
			rightPartWidth := baseWidth - rightStart
			if rightPartWidth > 0 {
				right = SubstringAnsi(bgLine, rightStart)
				right = TruncateWithAnsi(right, rightPartWidth)
				rw := lipgloss.Width(right)
				if rw < rightPartWidth {
					right += strings.Repeat(" ", rightPartWidth-rw)
				}
			}

			result[targetY] = left + ovLine + right
		}
	}

	return strings.Join(result, "\n")
}

// OverlayOnBase renders an overlay centered on top of a base string.
func OverlayOnBase(base, overlay string, baseWidth, baseHeight int) string {
	return OverlayAt(base, overlay, baseWidth, baseHeight, -1, -1)
}

// GetKeyDisplay returns a string representing the primary key for a binding.
func GetKeyDisplay(b key.Binding) string {
	keys := b.Keys()
	if len(keys) == 0 {
		return ""
	}
	k := keys[0]
	if strings.HasPrefix(k, "ctrl+") && len(k) == 6 {
		return "^" + string(k[5])
	}
	switch k {
	case "enter":
		return "enter"
	case "esc":
		return "esc"
	case "tab":
		return "tab"
	case " ":
		return "space"
	}
	return k
}

// RenderKeyHint formats a label with a keybinding hint.
// If the key exists in the label, it highlights it in [].
// Otherwise, it prepends the key in [].
func RenderKeyHint(label string, b key.Binding, style lipgloss.Style) string {
	k := GetKeyDisplay(b)
	if k == "" {
		return style.Render(label)
	}

	segStyle := style.UnsetWidth().UnsetAlign().Padding(0, 0)

	if len(k) == 1 {
		idx := strings.Index(strings.ToLower(label), strings.ToLower(k))
		if idx != -1 {
			before := label[:idx]
			letter := label[idx : idx+1]
			after := label[idx+1:]

			var result string
			if before != "" {
				result += segStyle.Render(before)
			}
			result += segStyle.Render("[" + letter + "]")
			if after != "" {
				result += segStyle.Render(after)
			}
			return result
		}
	}

	return segStyle.Render("["+k+"]") + segStyle.Render(":") + segStyle.Render(label)
}

// RenderScrollbar generates a vertical scrollbar indicator.
func RenderScrollbar(total, offset, visibleHeight int, activeColor lipgloss.Color, reversed bool) string {
	if total <= visibleHeight || visibleHeight <= 0 {
		return ""
	}

	scrollbarHeight := visibleHeight
	trackStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("236"))
	thumbStyle := lipgloss.NewStyle().Foreground(activeColor)

	thumbHeight := int(float64(visibleHeight) * (float64(visibleHeight) / float64(total)))
	if thumbHeight < 1 {
		thumbHeight = 1
	}

	maxOffset := total - visibleHeight
	if maxOffset <= 0 {
		return ""
	}

	if offset > maxOffset {
		offset = maxOffset
	}
	if offset < 0 {
		offset = 0
	}

	thumbStart := int(float64(offset) / float64(maxOffset) * float64(visibleHeight-thumbHeight))
	if reversed {
		thumbStart = visibleHeight - thumbHeight - thumbStart
	}

	var scrollbar strings.Builder
	for i := 0; i < scrollbarHeight; i++ {
		if i >= thumbStart && i < thumbStart+thumbHeight {
			scrollbar.WriteString(thumbStyle.Render("┃"))
		} else {
			scrollbar.WriteString(trackStyle.Render("│"))
		}
		if i < scrollbarHeight-1 {
			scrollbar.WriteString("\n")
		}
	}

	return scrollbar.String()
}

// PaginatedListConfig defines parameters for rendering a scrollable, paginated list.
type PaginatedListConfig struct {
	TotalCount     int
	SelectedIndex  int
	ViewportHeight int
	ContentWidth   int
	ActiveColor    lipgloss.Color
	Reversed       bool
	RenderItem     func(index int, itemWidth int) string
}

// RenderPaginatedList renders a slice of items into a scrollable, paginated text block with optional scrollbar.
func RenderPaginatedList(cfg PaginatedListConfig) string {
	if cfg.ViewportHeight <= 0 || cfg.TotalCount <= 0 || cfg.RenderItem == nil {
		return ""
	}

	startIdx := 0
	if cfg.SelectedIndex >= cfg.ViewportHeight {
		startIdx = cfg.SelectedIndex - cfg.ViewportHeight + 1
	}
	endIdx := startIdx + cfg.ViewportHeight
	if endIdx > cfg.TotalCount {
		endIdx = cfg.TotalCount
	}

	itemWidth := cfg.ContentWidth
	if cfg.TotalCount > cfg.ViewportHeight {
		itemWidth = cfg.ContentWidth - 2
	}

	var lines []string
	for i := startIdx; i < endIdx; i++ {
		lines = append(lines, cfg.RenderItem(i, itemWidth))
	}

	var results strings.Builder
	if cfg.Reversed {
		for i := len(lines) - 1; i >= 0; i-- {
			results.WriteString(lines[i])
			if i > 0 {
				results.WriteString("\n")
			}
		}
	} else {
		for i := 0; i < len(lines); i++ {
			results.WriteString(lines[i])
			if i < len(lines)-1 {
				results.WriteString("\n")
			}
		}
	}

	resultsStr := results.String()
	if cfg.TotalCount > cfg.ViewportHeight {
		scrollbar := RenderScrollbar(cfg.TotalCount, startIdx, cfg.ViewportHeight, cfg.ActiveColor, cfg.Reversed)
		resultsStr = lipgloss.JoinHorizontal(lipgloss.Top,
			lipgloss.NewStyle().Width(cfg.ContentWidth-2).Render(resultsStr),
			lipgloss.NewStyle().MarginLeft(1).Render(scrollbar))
	}

	return resultsStr
}

// SafeJoinVertical joins multiple sections vertically, ensuring the result is exactly width x height.
func SafeJoinVertical(width, height int, header string, panels []string, footer string) string {
	if height <= 0 {
		return ""
	}

	var allLines []string

	split := func(s string) []string {
		if s == "" {
			return nil
		}
		return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	}

	headerLines := split(header)
	headerH := len(headerLines)

	footerLines := split(footer)
	footerH := len(footerLines)

	availableForPanels := height - headerH - footerH
	if availableForPanels < 0 {
		availableForPanels = 0
	}

	var middleLines []string
	for _, p := range panels {
		middleLines = append(middleLines, split(p)...)
	}

	if len(middleLines) > availableForPanels {
		middleLines = middleLines[:availableForPanels]
	}

	allLines = append(allLines, headerLines...)
	allLines = append(allLines, middleLines...)

	for len(allLines) < height-footerH {
		allLines = append(allLines, strings.Repeat(" ", width))
	}

	allLines = append(allLines, footerLines...)

	if len(allLines) > height {
		allLines = allLines[:height]
	}

	for i := range allLines {
		w := lipgloss.Width(allLines[i])
		if w < width {
			allLines[i] += strings.Repeat(" ", width-w)
		} else if w > width {
			allLines[i] = TruncateWithAnsi(allLines[i], width)
		}
	}

	return strings.Join(allLines, "\n")
}
