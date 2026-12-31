package main

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

func TestParseParuStats(t *testing.T) {
	sampleOutput := `
Total Installed Size : 15.4 GiB
Missing AUR Packages : 2
Top 10 biggest packages:
========================
linux: 450.0 MiB
firefox: 250.0 MiB

`
	totalSize, totalSizeBytes, missingAUR, topPackages := parseParuStats(sampleOutput)

	if totalSize != "15.40 GiB" {
		t.Errorf("totalSize = %q, want 15.40 GiB", totalSize)
	}

	if totalSizeBytes <= 0 {
		t.Errorf("totalSizeBytes = %d, want > 0", totalSizeBytes)
	}
	// 15.4 GiB is 16,535,614,259 bytes approximately
	if totalSizeBytes < 15*1024*1024*1024 || totalSizeBytes > 16*1024*1024*1024 {
		t.Errorf("totalSizeBytes %d is outside expected range for 15.40 GiB", totalSizeBytes)
	}

	if missingAUR != 2 {
		t.Errorf("missingAUR = %d, want 2", missingAUR)
	}

	if len(topPackages) != 2 {
		t.Errorf("len(topPackages) = %d, want 2", len(topPackages))
	}

	if len(topPackages) > 0 && topPackages[0].Name != "linux" {
		t.Errorf("topPackages[0].Name = %q, want linux", topPackages[0].Name)
	}
	if len(topPackages) > 0 && topPackages[0].Size != "450.00 MiB" {
		t.Errorf("topPackages[0].Size = %q, want 450.00 MiB", topPackages[0].Size)
	}
}

func TestParseParuStats_WithForeignMessage(t *testing.T) {
	sampleOutput := `
Total Installed Size : 15.4 GiB
Missing AUR Packages : 2
Top 10 biggest packages:
========================
linux: 450.0 MiB
firefox: 250.0 MiB
: packages not in the AUR: paru-debug
`
	_, _, _, topPackages := parseParuStats(sampleOutput)

	if len(topPackages) != 2 {
		t.Errorf("len(topPackages) = %d, want 2 (should skip the foreign message line)", len(topPackages))
	}

	for _, pkg := range topPackages {
		if pkg.Name == "" {
			t.Errorf("found package with empty name in topPackages: %+v", pkg)
		}
	}
}

func TestDashboardLoadingDimensions(t *testing.T) {
	m_init := testModel(t, modeDashboard, DefaultConfig())
	m_init.width = 80
	m_init.height = 24
	m_init.loading = true

	// Crucial: Initialize layout constants via Update and use the result
	new_m, _ := m_init.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m := new_m.(*model)

	view := m.View()
	lines := strings.Split(view, "\n")

	if len(lines) != 24 {
		t.Errorf("Expected loading height 24, got %d", len(lines))
	}

	for i, line := range lines {
		if lipgloss.Width(line) != 80 {
			t.Errorf("Line %d width mismatch: expected 80, got %d", i, lipgloss.Width(line))
		}
	}
}

func TestDashboardRendering(t *testing.T) {
	m_init := testModel(t, modeDashboard, DefaultConfig())

	// Crucial: Initialize layout constants via Update and use the result
	new_m, _ := m_init.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m := new_m.(*model)
	m.loading = false

	// Mock Dashboard Data
	m.dashboard = DashboardData{
		TotalPackages:       1000,
		ExplicitlyInstalled: 200,
		ForeignPackages:     50,
		RepoDistribution: map[string]int{
			"core":     100,
			"extra":    800,
			"multilib": 50,
		},
		TotalSize:        "40.0 GiB",
		TotalSizeBytes:   40 * 1024 * 1024 * 1024,
		CleanerSize:      "20.0 GiB",
		CleanerSizeBytes: 20 * 1024 * 1024 * 1024,
		DiskTotal:        "100 GiB",
		DiskUsed:         "40 GiB",
		DiskFree:         "60 GiB",
		DiskUsedPercent:  0.4,
		RecentlyInstalled: []RecentPackage{
			{Name: "pkg1", Timestamp: "2024-03-12 10:00"},
			{Name: "pkg2", Timestamp: "2024-03-12 09:00"},
		},
		TopPackages: []PackageSize{
			{Name: "huge-pkg", Size: "2.5 GiB"}, // Should be red
			{Name: "big-pkg", Size: "750 MiB"},  // Should be orange
			{Name: "small-pkg", Size: "10 MiB"}, // Should be cyan
		},
	}

	view := m.renderDashboard("help text", m.width, m.height)

	// 1. Verify all major sections exist
	sections := []string{
		"\U000f03d7  Package Counts",
		"Disk Space (/:40%)",
		"\ueb9c  Repository Distribution",
		"\ueddf  Top by Weight",
		"\uf0c7  Top Cache Hogs",
		"\uf1da  Recently Installed",
	}

	for _, section := range sections {
		if !strings.Contains(view, section) {
			t.Errorf("Dashboard missing section: %s", section)
		}
	}

	// 2. Verify Disk Space components exist
	lines := strings.Split(view, "\n")
	components := []string{"total", "packages", "ache", "other", "free"}
	foundComponents := make(map[string]bool)
	for _, line := range lines {
		for _, comp := range components {
			if strings.Contains(line, comp) {
				foundComponents[comp] = true
			}
		}
	}
	for _, comp := range components {
		if !foundComponents[comp] {
			t.Errorf("Disk space component not found: %s", comp)
		}
	}

	// 3. Verify Repo Distribution Legend exists
	foundRepoLabels := false
	foundRepoCounts := false
	for _, line := range lines {
		if strings.Contains(line, "Core") && strings.Contains(line, "Extra") && strings.Contains(line, "Foreign") {
			foundRepoLabels = true
		}
		if strings.Contains(line, "100") && strings.Contains(line, "800") && strings.Contains(line, "50") {
			foundRepoCounts = true
		}
	}
	if !foundRepoLabels || !foundRepoCounts {
		t.Error("Repository distribution labels or counts not found in view")
	}
}

func TestDashboardRefreshLogic(t *testing.T) {
	m := testModel(t, modeDashboard, DefaultConfig())
	m.textInput.Blur()

	// Test 'd' key
	msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("d")}
	_, cmd := m.Update(msg)

	if cmd == nil {
		t.Fatal("Pressing 'd' in dashboard mode did not return a command")
	}

	// Test 'ctrl+r'
	msg = tea.KeyMsg{Type: tea.KeyCtrlR}
	_, cmd = m.Update(msg)

	if cmd == nil {
		t.Fatal("Pressing 'ctrl+r' in dashboard mode did not return a command")
	}
}

func TestSizeColorCodingLogic(t *testing.T) {
	useTrueColor(t)
	m := testModel(t, modeDashboard, DefaultConfig())
	m.width = 100
	m.height = 30
	m.loading = false
	m.dashboard = DashboardData{
		TopPackages: []PackageSize{
			{Name: "huge", Size: "2.0 GiB"},   // Red (Color 196)
			{Name: "medium", Size: "600 MiB"}, // Orange (Color 208)
			{Name: "small", Size: "10 MiB"},   // Cyan (Color 51)
		},
	}

	view := m.renderDashboard("help", m.width, m.height)

	for _, tc := range []struct {
		name, size string
		color      lipgloss.Color
	}{
		{"huge", "   2.0 GiB", colorRed},
		{"medium", "   600 MiB", colorOrange},
		{"small", "    10 MiB", colorCyan},
	} {
		want := lipgloss.NewStyle().Foreground(tc.color).Render(tc.size)
		found := false
		for _, row := range strings.Split(view, "\n") {
			if strings.Contains(row, tc.name) && strings.Contains(row, want) {
				found = true
			}
		}
		if !found || want == tc.size {
			t.Errorf("missing %s size with color %q", tc.name, tc.color)
		}
	}
}

func TestDashboardMetricAndTableRendering(t *testing.T) {
	m := testModel(t, modeDashboard, DefaultConfig())
	m.width = 120
	m.height = 40
	m.loading = false
	m.dashboard = DashboardData{
		TotalPackages: 500,
		Orphans:       12,
		TopPackages: []PackageSize{
			{Name: "linux-kernel", Size: "1.2 GiB"},
		},
		TopCacheHogs: []PackageSize{
			{Name: "gcc", Size: "250 MiB"},
		},
		RecentlyInstalled: []RecentPackage{
			{Name: "ripgrep", Timestamp: "2026-10-08 09:00"},
		},
	}

	view := m.renderDashboard("help", m.width, m.height)

	if !strings.Contains(view, "[o]rphans") || !strings.Contains(view, "12") {
		t.Errorf("Dashboard view missing orphan count or label")
	}

	if !strings.Contains(view, "gcc") || !strings.Contains(view, "250 MiB") {
		t.Errorf("Dashboard view missing cache hog")
	}

	if !strings.Contains(view, "ripgrep") || !strings.Contains(view, "2026-10-08 09:00") {
		t.Errorf("Dashboard view missing recently installed package")
	}
}

func TestDashboardLayoutWidth(t *testing.T) {
	m := testModel(t, modeDashboard, DefaultConfig())
	m.width, m.height, m.loading = 120, 40, false
	m.dashboard.TopPackages = []PackageSize{{Name: "compiler", Size: "508.17 MiB"}, {Name: "vim", Size: "3 MiB"}}
	lines := strings.Split(stripSGR(m.renderDashboard("help", m.width, m.height)), "\n")
	endColumn := func(name, size string) int {
		t.Helper()
		for _, row := range lines {
			if before, _, ok := strings.Cut(row, size); ok && strings.Contains(before, name) {
				return lipgloss.Width(before + size)
			}
		}
		t.Fatalf("missing %s size %q", name, size)
		return 0
	}
	if endColumn("compiler", "508.17 MiB") != endColumn("vim", "3 MiB") {
		t.Error("dashboard sizes are not right aligned")
	}
}
