package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// Commands
// loadRepoPackages loads all packages from local pacman database using background context
func loadRepoPackages(r ...CommandRunner) tea.Cmd {
	return loadRepoPackagesWithContext(context.Background(), r...)
}

// loadRepoPackagesWithContext loads all packages from local pacman database with context cancellation support
func loadRepoPackagesWithContext(ctx context.Context, r ...CommandRunner) tea.Cmd {
	return func() tea.Msg {
		activeRunner := getActiveRunner(r...)
		stdout, err := activeRunner.RunContext(ctx, "pacman", "-Sl")
		if err != nil {
			return repoPackagesMsg{err: err}
		}

		installedSet, err := queryPackageSet(ctx, activeRunner, "-Qq")
		if err != nil {
			return repoPackagesMsg{err: fmt.Errorf("failed to get installed packages list: %w", err)}
		}

		// Parse "repo name version [installed]" format
		var packages []Package
		for _, line := range strings.Split(string(stdout), "\n") {
			parts := strings.Fields(line)
			if len(parts) < 3 {
				continue
			}
			if !isValidRepoName(parts[0]) || !isValidPackageName(parts[1]) {
				continue
			}
			pkg := Package{
				Source:    parts[0],
				Name:      parts[1],
				Version:   sanitizeUntrusted(parts[2]),
				Installed: installedSet[parts[1]] || (len(parts) > 3 && parts[3] == "[installed]"),
			}
			packages = append(packages, pkg)
		}

		return repoPackagesMsg{packages: packages}
	}
}

// computeFilterAllPackages processes repo filters and packages for a query.
func (m *model) computeFilterAllPackages(query string) ([]Package, map[int][]int) {
	if query == "" {
		return []Package{}, nil
	}

	repoFilters, searchQuery := parseRepoFilter(query)
	shouldIncludeAUR := len(repoFilters) == 0 || repoFilters["aur"]

	allPackages := make([]Package, 0, len(m.repoPackages)+len(m.aurPackages))
	allPackages = append(allPackages, m.repoPackages...)
	if shouldIncludeAUR {
		allPackages = append(allPackages, m.aurPackages...)
	}

	if len(repoFilters) > 0 {
		var filtered []Package
		for _, pkg := range allPackages {
			if repoFilters[pkg.Source] {
				filtered = append(filtered, pkg)
			}
		}
		allPackages = filtered
	}

	if len(allPackages) == 0 {
		return []Package{}, nil
	}

	if searchQuery == "" {
		return allPackages, nil
	}

	filtered := fuzzyFilter(allPackages, searchQuery, m.getRunner())
	matchIndices := computeAllMatchIndices(filtered, searchQuery)
	return filtered, matchIndices
}

// filterAllPackages combines repo and AUR packages, then fuzzy filters together
// This ensures fzf ranks all packages by relevance to the query
// Supports repo filtering with prefixes: c (core), e (extra), m (multilib), a (aur)
// Filters can be combined: ae:, cem:, aem: etc.
func (m *model) filterAllPackages(query string) {
	pkgs, indices := m.computeFilterAllPackages(query)
	m.filtered = pkgs
	m.matchIndices = indices
}

// filterAllPackagesCmd executes fuzzy filtering asynchronously in a tea.Cmd to keep UI responsive.
func (m *model) filterAllPackagesCmd(query string) tea.Cmd {
	repoFilters, searchQuery := parseRepoFilter(query)
	shouldIncludeAUR := len(repoFilters) == 0 || repoFilters["aur"]

	allPackages := make([]Package, 0, len(m.repoPackages)+len(m.aurPackages))
	allPackages = append(allPackages, m.repoPackages...)
	if shouldIncludeAUR {
		allPackages = append(allPackages, m.aurPackages...)
	}

	if len(repoFilters) > 0 {
		var filtered []Package
		for _, pkg := range allPackages {
			if repoFilters[pkg.Source] {
				filtered = append(filtered, pkg)
			}
		}
		allPackages = filtered
	}

	runner := m.getRunner()

	return func() tea.Msg {
		if len(allPackages) == 0 {
			return filterResultMsg{
				query:        query,
				mode:         modeInstall,
				packages:     []Package{},
				matchIndices: nil,
			}
		}

		if searchQuery == "" {
			return filterResultMsg{
				query:        query,
				mode:         modeInstall,
				packages:     allPackages,
				matchIndices: nil,
			}
		}

		filtered := fuzzyFilter(allPackages, searchQuery, runner)
		matchIndices := computeAllMatchIndices(filtered, searchQuery)
		return filterResultMsg{
			query:        query,
			mode:         modeInstall,
			packages:     filtered,
			matchIndices: matchIndices,
		}
	}
}

func searchAUR(c *Config, query string, r ...CommandRunner) tea.Cmd {
	return searchAURWithContext(context.Background(), c, query, r...)
}

func searchAURWithContext(ctx context.Context, c *Config, query string, r ...CommandRunner) tea.Cmd {
	// Snapshot config on the caller goroutine to prevent data races.
	var cfg Config
	if c != nil {
		cfg = *c
	}
	return func() tea.Msg {
		if query == "" {
			return aurSearchMsg{packages: []Package{}, query: query}
		}

		start := time.Now()

		// Sanitize search query
		var sanitized strings.Builder
		for _, r := range query {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
				(r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
				sanitized.WriteRune(r)
			} else if r == ' ' {
				sanitized.WriteRune('-')
			}
		}
		searchQuery := sanitized.String()
		if searchQuery == "" {
			return aurSearchMsg{packages: []Package{}, query: query}
		}

		args := BuildAURCommand(&cfg, "search", searchQuery)
		stdout, err := getActiveRunner(r...).RunContext(ctx, args[0], args[1:]...)
		duration := time.Since(start)
		if ctx.Err() != nil {
			return aurSearchMsg{packages: []Package{}, query: query, timeTaken: duration}
		}
		if err != nil {
			// Some helpers return exit 1 when no packages are found.
			// If output is empty, treat it as "no results" rather than an error.
			if len(stdout) == 0 {
				return aurSearchMsg{packages: []Package{}, query: query, timeTaken: duration}
			}

			// Include the output (stdout+stderr) in the error message for better diagnostics
			errMsg := strings.TrimSpace(string(stdout))
			if errMsg == "" {
				errMsg = err.Error()
			}

			// Clean up redundant prefixes often found in AUR helper output
			errMsg = strings.TrimPrefix(errMsg, "error: ")
			errMsg = strings.TrimPrefix(errMsg, "aur search failed: ")
			errMsg = strings.TrimSpace(errMsg)

			return aurSearchMsg{packages: nil, query: query, timeTaken: duration, err: fmt.Errorf("%s", simplifyErrorMessage(errMsg))}
		}
		if len(stdout) == 0 {
			return aurSearchMsg{packages: []Package{}, query: query, timeTaken: duration}
		}

		packages := parseAUROutput(string(stdout))
		return aurSearchMsg{packages: packages, query: query, timeTaken: duration}
	}
}
