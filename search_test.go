package main

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

func TestSearchProgressIndicator(t *testing.T) {
	// Initialize model in install mode
	m := testModel(t, modeInstall, DefaultConfig())

	// Initially no search
	if m.searchingAUR {
		t.Error("Initially searchingAUR should be false")
	}
	if m.searchStatus != "" {
		t.Errorf("Initially searchStatus should be empty, got %q", m.searchStatus)
	}

	// 1. Simulate user typing a search query
	// The minSearchQueryLen is 2
	m.textInput.SetValue("vim")
	m.performFiltering()

	if !m.searchingAUR {
		t.Error("After typing query >= minSearchQueryLen, searchingAUR should be true")
	}
	if !strings.Contains(m.searchStatus, "Searching AUR for \"vim\"") {
		t.Errorf("Unexpected search status: %q", m.searchStatus)
	}

	// 2. Verify that while searchingAUR is true, typing more doesn't trigger new search immediately
	// but updates the searchStatus text (the searchTerm)
	m.textInput.SetValue("vim-git")
	m.performFiltering()

	if !strings.Contains(m.searchStatus, "Searching AUR for \"vim-git\"") {
		t.Errorf("Search status should update to new query: %q", m.searchStatus)
	}

	// Set it back to "vim" to test completion for the current query
	m.textInput.SetValue("vim")
	m.performFiltering()

	// 3. Simulate AUR search results arriving for the query "vim"
	// Ensure we match what's in m.lastAURQuery
	msg := aurSearchMsg{
		packages: []Package{
			{Source: "aur", Name: "vim-git", Version: "1.0"},
		},
		query:     "vim",
		timeTaken: 1200 * time.Millisecond,
		err:       nil,
	}

	resModel, _ := m.Update(msg)
	m = resModel.(*model)

	if m.searchingAUR {
		t.Error("After aurSearchMsg with matching query, searchingAUR should be false")
	}
	if !strings.Contains(m.searchStatus, "AUR search complete") {
		t.Errorf("Status should indicate completion: %q", m.searchStatus)
	}
	if !strings.Contains(m.searchStatus, "1.20 seconds") {
		t.Errorf("Status should include time taken: %q", m.searchStatus)
	}

	// 4. Test search error state
	m.searchingAUR = true // manually set to simulate start
	// Actually msg.err is an error interface
	msgErr := aurSearchMsg{
		err:   &mockError{msg: "network error"},
		query: "vim",
	}

	resModel, _ = m.Update(msgErr)
	m = resModel.(*model)

	if m.searchingAUR {
		t.Error("After error, searchingAUR should be false")
	}
	if !m.searchError {
		t.Error("searchError should be true after error")
	}
	if !strings.Contains(m.searchStatus, "AUR search failed") {
		t.Errorf("Status should indicate failure: %q", m.searchStatus)
	}
}

type mockError struct {
	msg string
}

func (e *mockError) Error() string {
	return e.msg
}

func TestSearchStateIsolationOnModeSwitch(t *testing.T) {
	m := testModel(t, modeInstall, DefaultConfig())
	m.textInput.SetValue("vim")
	m.performFiltering()

	if !m.searchingAUR {
		t.Fatal("Should be searching AUR")
	}

	// 1. Simulate switching to Remove mode via key press
	// Use 'r' which is the default RemoveMode key (not 'u' which is UpdateMode)
	msgRemove := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")}

	resModel, _ := m.Update(msgRemove)
	m = resModel.(*model)

	if m.mode != modeRemove {
		t.Fatalf("Expected modeRemove, got %v", m.mode)
	}
	if m.searchingAUR {
		t.Error("searchingAUR should be false after mode switch")
	}
	if m.searchStatus != "" {
		t.Errorf("searchStatus should be empty after mode switch, got %q", m.searchStatus)
	}

	// 2. Switch back to Install mode
	msgInstall := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("i")}

	resModel, _ = m.Update(msgInstall)
	m = resModel.(*model)

	if m.mode != modeInstall {
		t.Fatalf("Expected modeInstall, got %v", m.mode)
	}
	if m.searchingAUR {
		t.Error("searchingAUR should still be false until filtering is performed")
	}
}

func TestSpinnerIntegration(t *testing.T) {
	m := testModel(t, modeInstall, DefaultConfig())
	m.searchingAUR = true
	m.searchStatus = "Searching..."

	// Test that spinner tick updates the model's spinner
	tick := spinner.TickMsg{Time: time.Now()}
	_, cmd := m.Update(tick)

	if cmd == nil {
		t.Error("Spinner tick should return a new tick command")
	}
}

func TestInstallRepoFilters(t *testing.T) {
	// Setup mock packages
	repos := []Package{
		{Source: "core", Name: "linux", Version: "6.6.1"},
		{Source: "extra", Name: "vim", Version: "9.0.1"},
		{Source: "extra", Name: "neovim", Version: "0.9.4"},
		{Source: "multilib", Name: "lib32-gcc-libs", Version: "13.2.1"},
	}
	aur := []Package{
		{Source: "aur", Name: "visual-studio-code-bin", Version: "1.84.2"},
		{Source: "aur", Name: "yay-git", Version: "12.2.0"},
	}

	m := testModel(t, modeInstall, DefaultConfig())
	m.repoPackages = repos
	m.aurPackages = aur
	m.textInput = textinput.New()

	tests := []struct {
		name          string
		query         string
		expectedCount int
		checkSources  []string
	}{
		{
			name:          "Core filter",
			query:         "c:",
			expectedCount: 1,
			checkSources:  []string{"core"},
		},
		{
			name:          "Extra filter",
			query:         "e:",
			expectedCount: 2,
			checkSources:  []string{"extra"},
		},
		{
			name:          "AUR filter",
			query:         "a:",
			expectedCount: 2,
			checkSources:  []string{"aur"},
		},
		{
			name:          "Combined filter (AUR + Extra)",
			query:         "ae:",
			expectedCount: 4,
			checkSources:  []string{"aur", "extra"},
		},
		{
			name:          "Filter + Search (Extra/vim)",
			query:         "e:vim",
			expectedCount: 2, // vim and neovim both contain "vim"
			checkSources:  []string{"extra"},
		},
		{
			name:          "Filter + Search (AUR/yay)",
			query:         "a:yay",
			expectedCount: 1,
			checkSources:  []string{"aur"},
		},
		{
			name:          "Empty query",
			query:         "",
			expectedCount: 0,
		},
		{
			name:          "No matching filter",
			query:         "m:linux",
			expectedCount: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m.textInput.SetValue(tt.query)
			m.filtered = []Package{{Name: "stale"}}
			m.Update(m.filterAllPackagesCmd(tt.query)())

			if len(m.filtered) != tt.expectedCount {
				t.Errorf("expected %d packages, got %d for query %q", tt.expectedCount, len(m.filtered), tt.query)
			}

			// Verify all returned packages belong to the filtered sources
			if len(tt.checkSources) > 0 {
				for _, pkg := range m.filtered {
					found := false
					for _, src := range tt.checkSources {
						if pkg.Source == src {
							found = true
							break
						}
					}
					if !found {
						t.Errorf("package %s with source %s should not be in results for query %q", pkg.Name, pkg.Source, tt.query)
					}
				}
			}
		})
	}
}

func TestRemoveFilters(t *testing.T) {
	installed := []Package{
		{Source: "core", Name: "linux", Explicit: true, Orphan: false},
		{Source: "extra", Name: "vim", Explicit: true, Orphan: false},
		{Source: "aur", Name: "google-chrome", Explicit: true, Orphan: false},
		{Source: "extra", Name: "libpng", Explicit: false, Orphan: false},
		{Source: "aur", Name: "yay-git", Explicit: false, Orphan: true},
	}

	m := testModel(t, modeRemove, DefaultConfig())
	m.installed = installed

	tests := []struct {
		name          string
		query         string
		expectedCount int
	}{
		{
			name:          "Orphan filter",
			query:         "o:",
			expectedCount: 1,
		},
		{
			name:          "Foreign/AUR filter (f:)",
			query:         "f:",
			expectedCount: 2,
		},
		{
			name:          "Foreign/AUR filter (a:)",
			query:         "a:",
			expectedCount: 2,
		},
		{
			name:          "Explicit filter (e:)",
			query:         "e:",
			expectedCount: 3,
		},
		{
			name:          "Explicit filter (l:)",
			query:         "l:",
			expectedCount: 3,
		},
		{
			name:          "Combined Orphan Foreign",
			query:         "of:",
			expectedCount: 2,
		},
		{
			name:          "Filter + Search",
			query:         "e:linux",
			expectedCount: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m.textInput.SetValue(tt.query)
			m.filteredInstalled = nil
			m.Update(m.filterInstalledPackagesCmd(tt.query)())
			if len(m.filteredInstalled) != tt.expectedCount {
				t.Errorf("expected %d packages, got %d for query %q", tt.expectedCount, len(m.filteredInstalled), tt.query)
			}
		})
	}
}

func TestHighlightingLogic(t *testing.T) {
	// Test case 1: Verify that performFiltering asynchronously populates matchIndices in UpdateSelective mode
	t.Run("UpdateSelective populates matchIndices", func(t *testing.T) {
		m := testModel(t, modeUpdateSelective, DefaultConfig())
		m.updatableAll = []Package{
			{Source: "extra", Name: "vim", Version: "9.0"},
			{Source: "extra", Name: "neovim", Version: "0.9"},
		}
		m.textInput.SetValue("vim")

		cmd := m.performFiltering()
		if cmd == nil {
			t.Fatal("expected async filter cmd for UpdateSelective")
		}
		msg := cmd()
		res, _ := m.Update(msg)
		m = res.(*model)

		if len(m.filtered) == 0 {
			t.Errorf("Filtered list is empty, expected matches for 'vim'")
		}
		if m.matchIndices == nil {
			t.Errorf("matchIndices is nil, expected it to be populated")
		}
		if len(m.matchIndices) != len(m.filtered) {
			t.Errorf("matchIndices size (%d) does not match filtered size (%d)", len(m.matchIndices), len(m.filtered))
		}
	})

	// Test case 2: Verify that performFiltering asynchronously populates matchIndices in CacheSelective mode
	t.Run("CacheSelective populates matchIndices", func(t *testing.T) {
		m := testModel(t, modeCacheSelective, DefaultConfig())
		m.dashboard.AllCacheHogs = []PackageSize{
			{Name: "vim", Size: "10MB", SizeBytes: 1000000},
			{Name: "neovim", Size: "20MB", SizeBytes: 2000000},
		}
		m.textInput.SetValue("vim")

		cmd := m.performFiltering()
		if cmd == nil {
			t.Fatal("expected async filter cmd for CacheSelective")
		}
		msg := cmd()
		res, _ := m.Update(msg)
		m = res.(*model)

		if len(m.filtered) == 0 {
			t.Errorf("Filtered list is empty, expected matches for 'vim'")
		}
		if m.matchIndices == nil {
			t.Errorf("matchIndices is nil, expected it to be populated")
		}
	})

	// Test case 3: Verify highlightMatchesWithSourceColor handles indices correctly
	t.Run("highlightMatchesWithSourceColor logic", func(t *testing.T) {
		useTrueColor(t)
		testModel(t, modeInstall, DefaultConfig())
		pkg := Package{Source: "extra", Name: "vim"}
		indices := []int{6, 7, 8} // "extra/vim" -> v is at 6, i at 7, m at 8

		result := highlightMatchesWithSourceColor(pkg, indices)

		want := matchHighlightStyle.Render("vim")
		if want == "vim" || !strings.HasSuffix(result, "/"+want) || stripSGR(result) != "extra/vim" {
			t.Errorf("incorrect highlight: %q", result)
		}
	})
}
