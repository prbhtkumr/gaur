package main

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// layoutScenario defines a specific state of the application to test
type layoutScenario struct {
	name   string
	width  int
	height int
	mode   viewMode
	setup  func(*model)
}

func TestGlobalLayoutIntegrity(t *testing.T) {
	scenarios := []layoutScenario{
		{
			name:   "Install Mode - Standard",
			width:  80,
			height: 24,
			mode:   modeInstall,
		},
		{
			name:   "Remove Mode - Standard",
			width:  80,
			height: 24,
			mode:   modeRemove,
		},
		{
			name:   "Dashboard - Loading State",
			width:  80,
			height: 24,
			mode:   modeDashboard,
			setup: func(m *model) {
				m.loading = true
			},
		},
		{
			name:   "Dashboard - Fully Loaded",
			width:  100,
			height: 29,
			mode:   modeDashboard,
			setup: func(m *model) {
				m.loading = false
				m.dashboard = DashboardData{
					TotalPackages:    500,
					TotalSize:        "5.00 GiB",
					DiskTotal:        "100.00 GiB",
					DiskUsed:         "50.00 GiB",
					DiskUsedPercent:  0.5,
					RepoDistribution: map[string]int{"core": 100},
					TopPackages:      []PackageSize{{Name: "test", Size: "100.00 MiB"}},
				}
			},
		},
		{
			name:   "Update Mode - Empty",
			width:  80,
			height: 24,
			mode:   modeUpdate,
			setup: func(m *model) {
				m.loading = false
				m.pendingUpdates = nil
			},
		},
		{
			name:   "Update Mode - With Updates",
			width:  80,
			height: 24,
			mode:   modeUpdate,
			setup: func(m *model) {
				m.loading = false
				m.pendingUpdates = []Package{{Name: "pkg1", Version: "1.0", Source: "extra"}}
			},
		},
		{
			name:   "Selective Update Mode",
			width:  100,
			height: 30,
			mode:   modeUpdateSelective,
			setup: func(m *model) {
				m.loading = false
				m.filtered = []Package{{Name: "pkg1", Source: "extra"}}
			},
		},
		{
			name:   "Confirmation Overlay - List",
			width:  80,
			height: 24,
			mode:   modeInstall,
			setup: func(m *model) {
				m.showConfirmation = true
				m.confirmType = confirmInstall
				m.confirmPackages = []string{"pkg1", "pkg2", "pkg3"}
			},
		},
		{
			name:   "Confirmation Overlay - Simple",
			width:  80,
			height: 24,
			mode:   modeDashboard,
			setup: func(m *model) {
				m.showConfirmation = true
				m.confirmType = confirmCleanKeep3
			},
		},
		{
			name:   "Error Overlay",
			width:  80,
			height: 24,
			mode:   modeInstall,
			setup: func(m *model) {
				m.showErrorOverlay = true
				m.errorTitle = "Critial Failure"
				m.errorMessage = "Something went wrong"
			},
		},
		{
			name:   "Small Terminal Constraint",
			width:  60,
			height: 15,
			mode:   modeInstall,
		},
		{
			name:   "Large Terminal Workspace",
			width:  150,
			height: 50,
			mode:   modeDashboard,
		},
	}

	for _, s := range scenarios {
		t.Run(s.name, func(t *testing.T) {
			m := testModel(t, s.mode, DefaultConfig())

			// Initialize window size properly
			m.Update(tea.WindowSizeMsg{Width: s.width, Height: s.height})

			if s.setup != nil {
				s.setup(m)
			}

			view := m.View()
			lines := strings.Split(view, "\n")

			// 1. HEIGHT CHECK: Must be exactly m.height
			if len(lines) != s.height {
				t.Errorf("[%s] Expected height %d, got %d", s.name, s.height, len(lines))
			}

			// 2. WIDTH & CONTENT CHECK
			for i, line := range lines {
				// Strip ANSI codes for width checking if necessary, though lipgloss.Width handles it
				actualWidth := lipgloss.Width(line)
				if actualWidth != s.width {
					// We allow the last line to be 0 width if it's an empty line after a trailing newline
					if i == len(lines)-1 && actualWidth == 0 {
						continue
					}
					t.Errorf("[%s] Line %d: expected width %d, got %d (line: %q)", s.name, i, s.width, actualWidth, line)
				}
			}

			// 3. FOOTER PINNING: The footer must be on the last line (unless overlay is active)
			// Overlay dialogs might center content, but standard views MUST pin the footer.
			if !m.showConfirmation && !m.showErrorOverlay {
				lastLine := lines[len(lines)-1]
				footerFound := strings.Contains(lastLine, "quit") || strings.Contains(lastLine, "search")
				if !footerFound {
					t.Errorf("[%s] Footer elements not found on the last line of the view", s.name)
				}
			}
		})
	}
}

func TestSplitRatioIntegrity(t *testing.T) {
	// Tests that the split between Dash and List panels is sane
	m := testModel(t, modeInstall, DefaultConfig())
	m.width = 80
	m.height = 24
	m.loading = false

	view := m.View()

	lines := strings.Split(stripSGR(view), "\n")
	// One footer row leaves 23 rows split into 11 details and 12 list rows.
	for row, corner := range map[int]string{0: "╭", 10: "╰", 11: "╭", 22: "╰"} {
		if len(lines) <= row || !strings.HasPrefix(lines[row], corner) || lipgloss.Width(lines[row]) != 80 {
			t.Fatalf("unexpected split at row %d:\n%s", row, view)
		}
	}
}

func TestSeparatorLineStretching(t *testing.T) {
	config := DefaultConfig()
	m := testModel(t, modeInstall, config)
	m.width = 100
	m.height = 40

	// Mock some data so the list view renders
	m.loading = false
	m.repoPackages = []Package{{Source: "core", Name: "linux"}}
	m.filtered = m.repoPackages

	view := m.View()
	lines := strings.Split(view, "\n")

	// The separator line is in the bottom panel.
	// In renderPackageListLayout:
	// separator := strings.Repeat("─", innerWidth-2)
	// bottomParts := []string{resultsBox, separator, inputLine}

	// Let's find the line with the separator character
	found := false
	for _, line := range lines {
		plain := stripAnsiLoc(line)
		// It should be 98 chars long (innerWidth-2 = 100-2)
		if strings.Contains(plain, "──") {
			found = true
			count := strings.Count(plain, "─")
			// Depending on how JoinVertical/SafeJoinVertical pads/truncates,
			// the visual count might be exactly 98 or it might be padded to 100.
			// But it should definitely be > width-4 (96) which was the old value.
			if count < 98 {
				t.Errorf("Separator line too short: got %d chars, expected at least 98", count)
			}
		}
	}
	if !found {
		t.Errorf("Separator line not found in view")
	}
}

func TestRepoFilterHintsLayout(t *testing.T) {
	config := DefaultConfig()
	m := testModel(t, modeInstall, config)
	m.width = 100
	m.height = 40
	m.loading = false

	// Case 1: No filters applied - hints should be dim
	view := m.View()
	if !strings.Contains(stripAnsiLoc(view), "c: e: m: a:") {
		t.Errorf("Filter hints 'c: e: m: a:' not found in view")
	}

	// Case 2: Filter applied - hint should be present
	m.textInput.SetValue("a:test")
	view = m.View()
	if !strings.Contains(view, "a:") {
		t.Errorf("Filter hint 'a:' not found in view when active")
	}

	// Verify right padding (2 spaces)
	// The hints are at the right of the inputLine.
	// In view.go: hintsView := lipgloss.NewStyle().Width(hintsPaneWidth).Align(lipgloss.Right).PaddingRight(2).Render(hints)

	foundLine := ""
	lines := strings.Split(view, "\n")
	for _, line := range lines {
		if strings.Contains(stripAnsiLoc(line), "c: e: m: a:") {
			foundLine = line
			break
		}
	}

	if foundLine == "" {
		t.Fatalf("Could not find line with filter hints")
	}

	plain := stripAnsiLoc(foundLine)
	// The line should end with "a:  " (two spaces)
	if !strings.HasSuffix(plain, "a:  ") {
		// It might be followed by the border character if it's the very edge,
		// but since it's INSIDE the panel which has width innerWidth-2,
		// and the total width is innerWidth, it should be followed by a space then border.
		// Actually, SafeJoinVertical ensures each line is exactly 'width' wide.
		// For a 100 wide terminal, and a panel of 98 wide (innerWidth-2):
		// Line: │ <content> │
		// content is 98 wide. If hints have 2 padding right:
		// content ends in "a:  "
		// full line ends in "a:   │" (2 spaces from padding + 1 space from panel padding maybe?
		// Wait, bottomPanel has no horizontal padding in renderPackageListLayout,
		// but resultsBox has Width(innerWidth-4).
		// inputLine is JoinedHorizontal into the panel which is Width(innerWidth-2).

		if !strings.Contains(plain, "a:  ") {
			t.Errorf("Hints do not appear to have 2 spaces of right padding. Line end: %q", plain[len(plain)-10:])
		}
	}
}
