package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gaur/internal/term"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/lipgloss"
)

// Thin re-export wrappers for internal/term so callers and tests in package main remain unchanged.
type PaginatedListConfig = term.PaginatedListConfig

func isUnsafeControlOrBidi(r rune) bool              { return term.IsUnsafeControlOrBidi(r) }
func sanitizeUntrusted(s string) string              { return term.SanitizeUntrusted(s) }
func stripNonSGREscapes(s string) string             { return term.StripNonSGREscapes(s) }
func fitToBox(s string, width, height int) string    { return term.FitToBox(s, width, height) }
func truncateWithAnsi(s string, maxWidth int) string { return term.TruncateWithAnsi(s, maxWidth) }
func truncateHeight(s string, maxHeight int) string  { return term.TruncateHeight(s, maxHeight) }
func substringAnsi(s string, skipWidth int) string   { return term.SubstringAnsi(s, skipWidth) }
func renderCenteredFooter(content string, width int) string {
	return term.RenderCenteredFooter(content, width)
}
func overlayAt(base, overlay string, baseWidth, baseHeight, startRow, startCol int) string {
	return term.OverlayAt(base, overlay, baseWidth, baseHeight, startRow, startCol)
}
func overlayOnBase(base, overlay string, baseWidth, baseHeight int) string {
	return term.OverlayOnBase(base, overlay, baseWidth, baseHeight)
}
func getKeyDisplay(b key.Binding) string { return term.GetKeyDisplay(b) }
func renderKeyHint(label string, b key.Binding, style lipgloss.Style) string {
	return term.RenderKeyHint(label, b, style)
}
func maintainBackground(s string, bgColor lipgloss.Color) string {
	return term.MaintainBackground(s, bgColor)
}
func renderScrollbar(total, offset, visibleHeight int, activeColor lipgloss.Color, reversed bool) string {
	return term.RenderScrollbar(total, offset, visibleHeight, activeColor, reversed)
}
func RenderPaginatedList(cfg PaginatedListConfig) string { return term.RenderPaginatedList(cfg) }
func SafeJoinVertical(width, height int, header string, panels []string, footer string) string {
	return term.SafeJoinVertical(width, height, header, panels, footer)
}

// isValidPackageName checks if a package name contains only safe characters.
// Valid package names must begin with an alphanumeric character or '@', and can contain
// alphanumeric, @, ., _, +, and - characters. Package names starting with '-' or '.'
// (and standalone '.', '..', '-') are rejected to prevent option injection and path traversal.
func isValidPackageName(name string) bool {
	if name == "" || name == "." || name == ".." || name == "-" {
		return false
	}
	first := name[0]
	if first == '-' || first == '.' {
		return false
	}
	for _, r := range name {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '@' || r == '.' ||
			r == '_' || r == '+' || r == '-') {
			return false
		}
	}
	return true
}

func isValidRepoName(name string) bool {
	return isValidPackageName(name) && !strings.Contains(name, "@")
}

func isValidInstallTarget(target string) bool {
	repo, name, qualified := strings.Cut(target, "/")
	if !qualified {
		return isValidPackageName(target)
	}
	return isValidRepoName(repo) && isValidPackageName(name)
}

// sanitizePackageNames filters a list of package names to only include valid ones.
// Returns the filtered list and a boolean indicating if all names were valid.
func sanitizePackageNames(names []string) ([]string, bool) {
	var valid []string
	allValid := true
	for _, name := range names {
		if isValidPackageName(name) {
			valid = append(valid, name)
		} else {
			allValid = false
		}
	}
	return valid, allValid
}

// parseCacheTarballName extracts the base package name from a pacman cache archive filename.
func parseCacheTarballName(name string) (string, bool) {
	if !strings.HasSuffix(name, ".pkg.tar.zst") && !strings.HasSuffix(name, ".pkg.tar.xz") {
		return "", false
	}
	parts := strings.Split(name, "-")
	if len(parts) <= 3 {
		return "", false
	}
	return strings.Join(parts[:len(parts)-3], "-"), true
}

// cacheHogsToPackages converts PackageSize entries into Package structs for list filtering.
func cacheHogsToPackages(hogs []PackageSize) []Package {
	if len(hogs) == 0 {
		return []Package{}
	}
	pkgs := make([]Package, len(hogs))
	for i, h := range hogs {
		pkgs[i] = Package{Name: h.Name, Size: h.Size, SizeBytes: h.SizeBytes}
	}
	return pkgs
}

// parsePackageRepoMap parses pacman -Sl output into a map of pkgName -> repoName.
func parsePackageRepoMap(out []byte) map[string]string {
	repoMap := make(map[string]string)
	for _, line := range strings.Split(string(out), "\n") {
		parts := strings.Fields(line)
		if len(parts) >= 2 && repoMap[parts[1]] == "" {
			repoMap[parts[1]] = parts[0]
		}
	}
	return repoMap
}

// queryPackageRepoMap runs pacman -Sl and returns a map of pkgName -> repoName.
func queryPackageRepoMap(ctx context.Context, runner CommandRunner) (map[string]string, error) {
	out, err := runner.RunContext(ctx, "pacman", "-Sl")
	if err != nil {
		return nil, err
	}
	return parsePackageRepoMap(out), nil
}

// parsePackageNameSet parses lines from pacman command output into a map[string]bool set.
func parsePackageNameSet(out []byte) map[string]bool {
	set := make(map[string]bool)
	for _, line := range strings.Split(string(out), "\n") {
		parts := strings.Fields(line)
		if len(parts) >= 1 {
			set[parts[0]] = true
		}
	}
	return set
}

// queryPackageSet runs a pacman query command and returns the package names as a set.
func queryPackageSet(ctx context.Context, runner CommandRunner, args ...string) (map[string]bool, error) {
	out, err := runner.RunContext(ctx, "pacman", args...)
	if err != nil {
		return nil, err
	}
	return parsePackageNameSet(out), nil
}

// fuzzyFilter filters packages using fzf for fuzzy matching.
// Returns filtered packages sorted by fzf's relevance ranking.
func fuzzyFilter(packages []Package, query string, r ...CommandRunner) []Package {
	if query == "" || len(packages) == 0 {
		return packages
	}

	var input strings.Builder
	for i, pkg := range packages {
		input.WriteString(fmt.Sprintf("%d\t%s\n", i, pkg.Name))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	stdout, _ := getActiveRunner(r...).RunWithInputContext(ctx, input.String(), "fzf", "--filter", query, "-d", "\t", "-n2", "--tiebreak=begin,length")

	var result []Package
	lines := strings.Split(strings.TrimSpace(string(stdout)), "\n")
	for _, line := range lines {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) >= 1 {
			var idx int
			if _, err := fmt.Sscanf(parts[0], "%d", &idx); err == nil && idx >= 0 && idx < len(packages) {
				result = append(result, packages[idx])
			}
		}
	}

	if len(result) == 0 {
		queryLower := strings.ToLower(query)
		for _, pkg := range packages {
			if strings.Contains(strings.ToLower(pkg.Name), queryLower) {
				result = append(result, pkg)
			}
		}
	}

	return result
}

// computeMatchIndices finds the character indices in the package string (source/name)
// that match the query using case-insensitive fuzzy matching.
func computeMatchIndices(pkg Package, query string) []int {
	if query == "" {
		return nil
	}

	offset := 0
	if pkg.Source != "" {
		offset = len(pkg.Source) + 1
	}
	pkgLower := strings.ToLower(pkg.Name)
	queryLower := strings.ToLower(query)

	var indices []int

	if idx := strings.Index(pkgLower, queryLower); idx != -1 {
		for i := 0; i < len(queryLower); i++ {
			indices = append(indices, offset+idx+i)
		}
		return indices
	}

	pkgRunes := []rune(pkgLower)
	currentPkgIdx := 0
	for _, qr := range queryLower {
		found := false
		for currentPkgIdx < len(pkgRunes) {
			if pkgRunes[currentPkgIdx] == qr {
				indices = append(indices, offset+currentPkgIdx)
				currentPkgIdx++
				found = true
				break
			}
			currentPkgIdx++
		}
		if !found {
			return nil
		}
	}

	return indices
}

// computeAllMatchIndices computes match indices for all packages in the filtered list.
func computeAllMatchIndices(packages []Package, query string) map[int][]int {
	if query == "" || len(packages) == 0 {
		return nil
	}

	result := make(map[int][]int, len(packages))
	for i, pkg := range packages {
		indices := computeMatchIndices(pkg, query)
		if len(indices) > 0 {
			result[i] = indices
		}
	}
	return result
}

type matchTokenKind int

const (
	matchTokenNormal matchTokenKind = iota
	matchTokenSource
	matchTokenHighlight
)

// renderMatchChunks groups adjacent runes with the same token kind and renders each chunk once.
func renderMatchChunks(s string, matchedIndices []int, slashIdx int, hasSourceColor bool, sourceStyle lipgloss.Style) string {
	matchSet := make(map[int]struct{}, len(matchedIndices))
	for _, idx := range matchedIndices {
		matchSet[idx] = struct{}{}
	}

	kindAt := func(i int) matchTokenKind {
		if _, ok := matchSet[i]; ok {
			return matchTokenHighlight
		}
		if hasSourceColor && i < slashIdx {
			return matchTokenSource
		}
		return matchTokenNormal
	}

	var result strings.Builder
	result.Grow(len(s) * 2)
	runes := []rune(s)

	start := 0
	for start < len(runes) {
		k := kindAt(start)
		end := start + 1
		for end < len(runes) && kindAt(end) == k {
			end++
		}
		chunk := string(runes[start:end])
		switch k {
		case matchTokenHighlight:
			result.WriteString(matchHighlightStyle.Render(chunk))
		case matchTokenSource:
			result.WriteString(sourceStyle.Render(chunk))
		default:
			result.WriteString(chunk)
		}
		start = end
	}
	return result.String()
}

// highlightMatches renders a string with matched character indices highlighted.
func highlightMatches(s string, matchedIndices []int) string {
	if len(matchedIndices) == 0 {
		return s
	}
	return renderMatchChunks(s, matchedIndices, 0, false, lipgloss.Style{})
}

// highlightMatchesWithSourceColor renders a package string (source/name) with:
// - Source portion colored by repository
// - Matched characters highlighted with matchHighlightStyle
// - Non-matched characters in normal text color
func highlightMatchesWithSourceColor(pkg Package, matchedIndices []int) string {
	pkgStr := pkg.Source + "/" + pkg.Name
	sourceColor, hasSourceColor := sourceColors[pkg.Source]

	if len(matchedIndices) == 0 {
		if hasSourceColor {
			return lipgloss.NewStyle().Foreground(sourceColor).Render(pkg.Source) + "/" + pkg.Name
		}
		return pkgStr
	}

	var sourceStyle lipgloss.Style
	if hasSourceColor {
		sourceStyle = lipgloss.NewStyle().Foreground(sourceColor)
	}
	return renderMatchChunks(pkgStr, matchedIndices, len(pkg.Source), hasSourceColor, sourceStyle)
}

var repoFilterChars = map[rune]string{
	'c': "core",
	'e': "extra",
	'm': "multilib",
	'a': "aur",
}

var removeFilterChars = map[rune]string{
	't': "total",
	'e': "explicit",
	'l': "explicit",
	'f': "foreign",
	'a': "foreign",
	'o': "orphan",
}

// parseRepoFilter extracts repo filters and search query from input.
func parseRepoFilter(input string) (map[string]bool, string) {
	input = strings.TrimSpace(input)

	colonIdx := strings.Index(input, ":")
	if colonIdx == -1 {
		return nil, input
	}

	prefix := strings.ToLower(input[:colonIdx])
	searchQuery := strings.TrimSpace(input[colonIdx+1:])

	if prefix == "repo" {
		repo, query, ok := strings.Cut(input[colonIdx+1:], ":")
		if !ok || !isValidRepoName(repo) {
			return nil, input
		}
		return map[string]bool{repo: true}, strings.TrimSpace(query)
	}

	repoFilters := make(map[string]bool)
	for _, ch := range prefix {
		repo, ok := repoFilterChars[ch]
		if !ok {
			return nil, input
		}
		repoFilters[repo] = true
	}

	if len(repoFilters) == 0 {
		return nil, input
	}

	return repoFilters, searchQuery
}

// parseRemoveFilter extracts source filters and search query from input for remove mode.
func parseRemoveFilter(input string) (map[string]bool, string) {
	input = strings.TrimSpace(input)

	colonIdx := strings.Index(input, ":")
	if colonIdx == -1 {
		return nil, input
	}

	prefix := strings.ToLower(input[:colonIdx])
	searchQuery := strings.TrimSpace(input[colonIdx+1:])

	sourceFilters := make(map[string]bool)
	for _, ch := range prefix {
		if source, ok := removeFilterChars[ch]; ok {
			sourceFilters[source] = true
		}
	}

	if len(sourceFilters) == 0 {
		return nil, input
	}

	return sourceFilters, searchQuery
}

// parsePackageOutput parses package search output from pacman/paru/yay.
func parsePackageOutput(output string) []Package {
	var packages []Package
	lines := strings.Split(output, "\n")

	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if line == "" || strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			continue
		}

		trimmedLine := strings.TrimSpace(line)
		fields := strings.Fields(trimmedLine)
		if len(fields) == 0 {
			continue
		}

		pkgField := ""
		pkgFieldIdx := 0
		for idx, f := range fields {
			if strings.Contains(f, "/") {
				pkgField = f
				pkgFieldIdx = idx
				break
			}
		}

		if pkgField == "" {
			continue
		}

		parts := strings.SplitN(pkgField, "/", 2)
		if len(parts) != 2 {
			continue
		}

		source, name := parts[0], parts[1]
		if !isValidRepoName(source) || !isValidPackageName(name) {
			continue
		}

		version := ""
		if pkgFieldIdx+1 < len(fields) {
			version = sanitizeUntrusted(fields[pkgFieldIdx+1])
		}

		installed := strings.Contains(strings.ToLower(line), "[installed")

		description := ""
		if i+1 < len(lines) {
			nextLine := lines[i+1]
			if strings.HasPrefix(nextLine, " ") || strings.HasPrefix(nextLine, "\t") {
				description = sanitizeUntrusted(strings.TrimSpace(nextLine))
			}
		}

		packages = append(packages, Package{
			Source:      source,
			Name:        name,
			Version:     version,
			Description: description,
			Installed:   installed,
		})
	}

	return packages
}

// parseAUROutput parses paru/yay -Ss output for AUR packages.
// Deprecated: Use parsePackageOutput instead.
func parseAUROutput(output string) []Package {
	return parsePackageOutput(output)
}

func countLines(output string) int {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return 0
	}
	return len(lines)
}

// parseSizeToBytes converts a human-readable size (e.g., "10.5 GiB", "500 M") to bytes.
func parseSizeToBytes(size string) int64 {
	size = strings.TrimSpace(size)
	var value float64
	var unit string
	_, _ = fmt.Sscanf(size, "%f %s", &value, &unit)

	unit = strings.ToLower(unit)
	switch {
	case strings.HasPrefix(unit, "t"):
		return int64(value * 1024 * 1024 * 1024 * 1024)
	case strings.HasPrefix(unit, "g"):
		return int64(value * 1024 * 1024 * 1024)
	case strings.HasPrefix(unit, "m"):
		return int64(value * 1024 * 1024)
	case strings.HasPrefix(unit, "k"):
		return int64(value * 1024)
	default:
		return int64(value)
	}
}

// calculateDirSize walks a directory and returns the total size of all files in bytes.
func calculateDirSize(path string) int64 {
	var size int64
	err := filepath.WalkDir(path, func(_ string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			info, err := d.Info()
			if err == nil {
				size += info.Size()
			}
		}
		return nil
	})

	if err != nil {
		return 0
	}
	return size
}

// formatBytes converts bytes to human-readable format.
func formatBytes(bytes int64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	div, exp := int64(unit), 0
	for n := bytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.2f %ciB", float64(bytes)/float64(div), "KMGTPE"[exp])
}

// GetAURCacheDir resolves the AUR build/clone directory based on the helper or override.
func GetAURCacheDir(c *Config) (string, error) {
	if c.Advanced.CacheDir != "" {
		return c.Advanced.CacheDir, nil
	}

	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("failed to get user cache directory: %w", err)
	}

	driver := GetAurDriver(c.Commands.AurHelper)
	return driver.ResolveCacheDir(cacheDir, c.Advanced.CacheDir), nil
}

// simplifyErrorMessage deduplicates repeating segments in an error message.
func simplifyErrorMessage(msg string) string {
	if msg == "" {
		return ""
	}

	parts := strings.Split(msg, ": ")
	seen := make(map[string]bool)
	var uniqueParts []string

	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !seen[part] {
			uniqueParts = append(uniqueParts, part)
			seen[part] = true
		}
	}

	return strings.Join(uniqueParts, ": ")
}

// mapSlice transforms each element of the items slice using fn and returns the mapped slice.
func mapSlice[T any, R any](items []T, fn func(T) R) []R {
	if items == nil {
		return nil
	}
	result := make([]R, len(items))
	for i, item := range items {
		result[i] = fn(item)
	}
	return result
}
