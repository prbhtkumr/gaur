package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

var pacmanLogPath = "/var/log/pacman.log"

const (
	pacmanLogBlockSize   = 32 * 1024 // 32 KiB
	pacmanLogMaxLineSize = 64 * 1024 // 64 KiB
)

// parsePacmanInstallLine parses a single "[timestamp] [ALPM] installed <pkg> (<ver>)" line.
func parsePacmanInstallLine(line []byte) (RecentPackage, bool) {
	line = bytes.TrimSuffix(line, []byte{'\r'})
	if len(line) == 0 {
		return RecentPackage{}, false
	}
	parts := strings.Fields(string(line))
	if len(parts) < 5 {
		return RecentPackage{}, false
	}
	rawTS, scope, action, rawPkg, rawVer := parts[0], parts[1], parts[2], parts[3], parts[4]
	if !strings.HasPrefix(rawTS, "[") || !strings.HasSuffix(rawTS, "]") {
		return RecentPackage{}, false
	}
	if scope != "[ALPM]" || action != "installed" {
		return RecentPackage{}, false
	}
	if !strings.HasPrefix(rawVer, "(") || !strings.HasSuffix(rawVer, ")") || len(rawVer) <= 2 {
		return RecentPackage{}, false
	}
	pkg := sanitizeUntrusted(rawPkg)
	if pkg == "" {
		return RecentPackage{}, false
	}
	ts := rawTS
	if len(ts) >= 17 && ts[0] == '[' && ts[11] == 'T' {
		ts = ts[1:11] + " " + ts[12:17]
	} else {
		ts = strings.TrimSuffix(strings.TrimPrefix(ts, "["), "]")
	}
	return RecentPackage{
		Name:      pkg,
		Timestamp: sanitizeUntrusted(ts),
	}, true
}

// readRecentPacmanInstalls scans r backward in fixed-size blocks and returns up to
// limit distinct most-recent "[ALPM] installed <pkg> (<ver>)" entries.
// Lines exceeding pacmanLogMaxLineSize are discarded safely to bound memory.
func readRecentPacmanInstalls(ctx context.Context, r io.ReaderAt, size int64, limit int) ([]RecentPackage, error) {
	if r == nil || size <= 0 || limit <= 0 {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	buf := make([]byte, pacmanLogBlockSize)
	var carry []byte
	discarding := false
	offset := size
	seen := make(map[string]bool, limit)
	recent := make([]RecentPackage, 0, limit)

	handleCompleteLine := func(line []byte) bool {
		if len(line) == 0 {
			return false
		}
		entry, ok := parsePacmanInstallLine(line)
		if !ok || seen[entry.Name] {
			return false
		}
		seen[entry.Name] = true
		recent = append(recent, entry)
		return len(recent) >= limit
	}

	for offset > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		readSize := int64(pacmanLogBlockSize)
		if offset < readSize {
			readSize = offset
		}
		offset -= readSize

		n, err := r.ReadAt(buf[:readSize], offset)
		if err != nil && err != io.EOF {
			return nil, err
		}
		chunk := buf[:n]

		end := len(chunk)
		for end > 0 {
			nl := bytes.LastIndexByte(chunk[:end], '\n')
			if nl == -1 {
				segment := chunk[:end]
				if !discarding {
					if len(segment)+len(carry) > pacmanLogMaxLineSize {
						discarding = true
						carry = nil
					} else {
						newCarry := make([]byte, len(segment)+len(carry))
						copy(newCarry, segment)
						copy(newCarry[len(segment):], carry)
						carry = newCarry
					}
				}
				break
			}

			segment := chunk[nl+1 : end]
			if discarding {
				discarding = false
				carry = nil
			} else if len(segment)+len(carry) > pacmanLogMaxLineSize {
				carry = nil
			} else {
				var line []byte
				if len(carry) == 0 {
					line = segment
				} else {
					line = make([]byte, len(segment)+len(carry))
					copy(line, segment)
					copy(line[len(segment):], carry)
					carry = nil
				}
				if handleCompleteLine(line) {
					return recent, nil
				}
			}
			end = nl
		}
	}

	if !discarding && len(carry) > 0 {
		handleCompleteLine(carry)
	}
	return recent, nil
}

// readRecentPacmanInstallsFromFile validates that path is a regular file (without
// following symlinks) and reads up to limit recent installs backward.
func readRecentPacmanInstallsFromFile(ctx context.Context, path string, limit int) ([]RecentPackage, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("pacman log path is not a regular file: %s", path)
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0) // #nosec G304 - path is pacmanLogPath (defaults to /var/log/pacman.log)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	finfo, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !finfo.Mode().IsRegular() {
		return nil, fmt.Errorf("pacman log file descriptor is not a regular file: %s", path)
	}
	return readRecentPacmanInstalls(ctx, f, finfo.Size(), limit)
}

// pacman -Sl marks every provider of an installed name. Prefer an exact
// version match, retaining repository priority among equally good matches.
func installedRepoDistribution(out []byte) map[string]int {
	type provider struct {
		repo  string
		exact bool
	}
	selected := make(map[string]provider)
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || (fields[3] != "[installed]" && fields[3] != "[installed:") {
			continue
		}
		exact := fields[3] == "[installed]"
		if prev, ok := selected[fields[1]]; !ok || (exact && !prev.exact) {
			selected[fields[1]] = provider{fields[0], exact}
		}
	}
	dist := make(map[string]int)
	for _, pkg := range selected {
		dist[pkg.repo]++
	}
	return dist
}

func getDashboardDataWithContext(ctx context.Context, c *Config, r ...CommandRunner) tea.Cmd {
	// Snapshot config on the caller goroutine to prevent data races.
	var cfg Config
	if c != nil {
		cfg = *c
	}
	return func() tea.Msg {
		c := &cfg
		activeRunner := getActiveRunner(r...)
		var data DashboardData
		var errs []error
		var dataMu sync.Mutex

		addErr := func(msg string, err error) {
			dataMu.Lock()
			defer dataMu.Unlock()
			errs = append(errs, fmt.Errorf("%s: %w", msg, err))
		}

		var wg sync.WaitGroup

		installedReady := make(chan struct{})
		installedNames := make(map[string]bool)

		// Total Packages
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer close(installedReady)
			args := BuildAURCommand(c, "query-all", "-Qq") // Using a generic query
			out, err := activeRunner.RunContext(ctx, args[0], args[1:]...)
			if err == nil {
				lines := strings.Split(strings.TrimSpace(string(out)), "\n")
				dataMu.Lock()
				data.TotalPackages = len(lines)
				dataMu.Unlock()

				for _, line := range lines {
					if name := strings.TrimSpace(line); name != "" {
						installedNames[name] = true
					}
				}
			} else {
				addErr("total packages", err)
			}
		}()

		// Explicitly Installed
		wg.Add(1)
		go func() {
			defer wg.Done()
			args := BuildAURCommand(c, "query-explicit", "-Qe")
			out, err := activeRunner.RunContext(ctx, args[0], args[1:]...)
			if err == nil {
				val := countLines(string(out))
				dataMu.Lock()
				data.ExplicitlyInstalled = val
				dataMu.Unlock()
			} else {
				addErr("explicitly installed", err)
			}
		}()

		// Foreign Packages
		wg.Add(1)
		go func() {
			defer wg.Done()
			args := BuildAURCommand(c, "query-foreign", "-Qm")
			out, err := activeRunner.RunContext(ctx, args[0], args[1:]...)
			if err == nil {
				val := countLines(string(out))
				dataMu.Lock()
				data.ForeignPackages = val
				dataMu.Unlock()
			} else {
				addErr("foreign packages", err)
			}
		}()

		// Orphans (with ExitCode 1 fix)
		wg.Add(1)
		go func() {
			defer wg.Done()
			args := BuildAURCommand(c, "query-orphans", "-Qdt")
			out, err := activeRunner.RunContext(ctx, args[0], args[1:]...)
			if err == nil {
				val := countLines(string(out))
				dataMu.Lock()
				data.Orphans = val
				dataMu.Unlock()
			} else {
				if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 && len(out) == 0 {
					dataMu.Lock()
					data.Orphans = 0
					dataMu.Unlock()
				} else {
					addErr("orphans", err)
				}
			}
		}()

		// Repository Distribution
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := activeRunner.RunContext(ctx, "pacman", "-Sl")
			if err == nil {
				dist := installedRepoDistribution(out)
				dataMu.Lock()
				data.RepoDistribution = dist
				dataMu.Unlock()
			}
		}()

		// Package Statistics
		wg.Add(1)
		go func() {
			defer wg.Done()
			driver := GetAurDriver(c.Commands.AurHelper)
			statsArgs := driver.StatsArgs()
			out, err := activeRunner.RunContext(ctx, driver.Name(), statsArgs...)
			if err == nil {
				ts, tsb, miss, top := parseParuStats(string(out))
				dataMu.Lock()
				data.TotalSize = ts
				data.TotalSizeBytes = tsb
				data.MissingFromAUR = miss
				data.TopPackages = top
				dataMu.Unlock()
			} else {
				addErr("package statistics", err)
			}
		}()

		// Recently Installed
		wg.Add(1)
		go func() {
			defer wg.Done()
			recent, err := readRecentPacmanInstallsFromFile(ctx, pacmanLogPath, 5)
			if err == nil {
				dataMu.Lock()
				data.RecentlyInstalled = recent
				dataMu.Unlock()
			}
		}()

		// Caches
		wg.Add(1)
		go func() {
			defer wg.Done()
			pacmanCachePath := "/var/cache/pacman/pkg"
			var pacmanSize int64
			pacmanHogs := make(map[string]int64)
			_ = filepath.WalkDir(pacmanCachePath, func(_ string, entry os.DirEntry, err error) error {
				if err != nil || entry.IsDir() {
					return nil
				}
				info, err := entry.Info()
				if err != nil {
					return nil
				}
				size := info.Size()
				pacmanSize += size

				if rawName, ok := parseCacheTarballName(entry.Name()); ok {
					baseName := sanitizeUntrusted(rawName)
					pacmanHogs[baseName] += size
				}
				return nil
			})

			aurClonePath, err := GetAURCacheDir(c)
			if err != nil {
				addErr("AUR cache path", err)
				return
			}
			driver := GetAurDriver(c.Commands.AurHelper)
			cacheDir, _ := os.UserCacheDir()
			aurBase := driver.ResolveBaseCacheDir(cacheDir, c.Advanced.CacheDir)

			// Reuse installedNames populated by the Total Packages goroutine.
			<-installedReady
			installed := installedNames

			type aurCacheFile struct {
				path    string
				size    int64
				modTime time.Time
			}
			aurFiles := make(map[string][]aurCacheFile)

			_ = filepath.WalkDir(aurClonePath, func(path string, d os.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return nil
				}
				rawName, ok := parseCacheTarballName(d.Name())
				if !ok {
					return nil
				}
				baseName := sanitizeUntrusted(rawName)
				if info, err := d.Info(); err == nil {
					aurFiles[baseName] = append(aurFiles[baseName], aurCacheFile{
						path:    path,
						size:    info.Size(),
						modTime: info.ModTime(),
					})
				}
				return nil
			})

			aurHogs := make(map[string]int64)
			var aurOrphanSaved, aurKeep1Saved, aurKeep3Saved int64
			var aurOrphanCount, aurKeep1Count, aurKeep3Count int
			var aurPackagesSize int64

			for name, files := range aurFiles {
				// Sum for total hogs
				var totalSize int64
				for _, f := range files {
					totalSize += f.size
					aurPackagesSize += f.size
				}
				aurHogs[name] = totalSize

				// Calculate savings
				sort.Slice(files, func(i, j int) bool {
					return files[i].modTime.After(files[j].modTime)
				})

				// Orphans
				if !installed[name] {
					aurOrphanSaved += totalSize
					aurOrphanCount += len(files)
				}

				// Keep N logic
				if len(files) > 1 {
					for i := 1; i < len(files); i++ {
						aurKeep1Saved += files[i].size
						aurKeep1Count++
					}
				}
				if len(files) > 3 {
					for i := 3; i < len(files); i++ {
						aurKeep3Saved += files[i].size
						aurKeep3Count++
					}
				}
			}

			// Combine for AllCacheHogs
			combinedHogs := make(map[string]int64)
			for k, v := range pacmanHogs {
				combinedHogs[k] += v
			}
			for k, v := range aurHogs {
				combinedHogs[k] += v
			}

			type cacheEntry struct {
				name string
				size int64
			}
			sortEntries := func(m map[string]int64) []cacheEntry {
				var entries []cacheEntry
				for k, v := range m {
					entries = append(entries, cacheEntry{k, v})
				}
				sort.Slice(entries, func(i, j int) bool {
					return entries[i].size > entries[j].size
				})
				return entries
			}

			toPkgSize := func(entries []cacheEntry) []PackageSize {
				var res []PackageSize
				for _, e := range entries {
					res = append(res, PackageSize{
						Name:      e.name,
						Size:      formatBytes(e.size),
						SizeBytes: e.size,
					})
				}
				return res
			}

			allSorted := sortEntries(combinedHogs)

			// Filter removed packages from cache
			removedPacman := make(map[string]int64)
			for k, v := range pacmanHogs {
				if !installed[k] {
					removedPacman[k] = v
				}
			}
			removedAur := make(map[string]int64)
			for k, v := range aurHogs {
				if !installed[k] {
					removedAur[k] = v
				}
			}

			var topHogs []PackageSize
			for i := 0; i < 5 && i < len(allSorted); i++ {
				topHogs = append(topHogs, PackageSize{
					Name:      allSorted[i].name,
					Size:      formatBytes(allSorted[i].size),
					SizeBytes: allSorted[i].size,
				})
			}

			aurBaseSize := calculateDirSize(aurBase)
			totalCache := pacmanSize + aurBaseSize

			// Estimates for paccache (summing system and manual paru calculation)
			estimatesPacman := make(map[confirmationType]string)
			estimatesAur := make(map[confirmationType]string)
			estimatesTotal := make(map[confirmationType]string)

			fetchDetailedEstimate := func(ct confirmationType, aurCount int, aurSaved int64, args ...string) {
				out, _ := activeRunner.RunContext(ctx, "paccache", append([]string{"-d", "-c", pacmanCachePath}, args...)...)
				pacmanCount, pacmanSavedStr := parsePaccacheDryRunDetailed(string(out))
				pacmanSavedBytes := parseSizeToBytes(pacmanSavedStr)

				if pacmanCount > 0 {
					estimatesPacman[ct] = fmt.Sprintf("%d pkgs (%s)", pacmanCount, pacmanSavedStr)
				} else {
					estimatesPacman[ct] = "0 B"
				}

				if aurCount > 0 {
					estimatesAur[ct] = fmt.Sprintf("%d pkgs (%s)", aurCount, formatBytes(aurSaved))
				} else {
					estimatesAur[ct] = "0 B"
				}

				totalBytes := pacmanSavedBytes + aurSaved
				if totalBytes > 0 {
					estimatesTotal[ct] = formatBytes(totalBytes)
				} else {
					estimatesTotal[ct] = "0 B"
				}
			}

			fetchDetailedEstimate(confirmCleanKeep3, aurKeep3Count, aurKeep3Saved, "-k3")
			fetchDetailedEstimate(confirmCleanKeep1, aurKeep1Count, aurKeep1Saved, "-k1")
			fetchDetailedEstimate(confirmCleanRemoved, aurOrphanCount, aurOrphanSaved, "-uk0")

			estimatesPacman[confirmCleanNuke] = formatBytes(pacmanSize)
			estimatesAur[confirmCleanNuke] = formatBytes(aurBaseSize)
			estimatesTotal[confirmCleanNuke] = formatBytes(pacmanSize + aurBaseSize)

			dataMu.Lock()
			data.TopCacheHogs = topHogs
			data.AllCacheHogs = toPkgSize(allSorted)
			data.RemovedPacmanCache = toPkgSize(sortEntries(removedPacman))
			data.RemovedAurCache = toPkgSize(sortEntries(removedAur))
			data.CacheFreedPacman = estimatesPacman
			data.CacheFreedAur = estimatesAur
			data.CacheFreedEstimates = estimatesTotal
			data.PacmanCachePath = pacmanCachePath
			data.PacmanCacheSizeBytes = pacmanSize
			data.PacmanCacheSize = formatBytes(pacmanSize)
			data.AurCachePath = aurBase
			data.AurCacheSizeBytes = aurBaseSize
			data.AurCacheSize = formatBytes(aurBaseSize)
			data.CleanerSizeBytes = totalCache
			data.CleanerSize = formatBytes(totalCache)
			dataMu.Unlock()
		}()
		// Disk Usage
		wg.Add(1)
		go func() {
			defer wg.Done()
			var stat syscall.Statfs_t
			if err := syscall.Statfs("/", &stat); err == nil {
				// Safe conversion: Bsize is int64, we need to handle it safely for uint64 multiplication
				// On Linux, Bsize is always positive, so this is safe
				var bsize uint64
				if stat.Bsize > 0 {
					bsize = uint64(stat.Bsize) // #nosec G115 - Bsize is always positive on Linux
				}
				total := stat.Blocks * bsize
				free := stat.Bfree * bsize
				used := total - free

				// Safe conversion for formatBytes: cap at max int64 to prevent overflow
				const maxInt64 = uint64(1<<63 - 1)
				safeTotal := total
				if safeTotal > maxInt64 {
					safeTotal = maxInt64
				}
				safeFree := free
				if safeFree > maxInt64 {
					safeFree = maxInt64
				}
				safeUsed := used
				if safeUsed > maxInt64 {
					safeUsed = maxInt64
				}

				dataMu.Lock()
				data.DiskTotal = formatBytes(int64(safeTotal)) // #nosec G115 - capped at maxInt64
				data.DiskFree = formatBytes(int64(safeFree))   // #nosec G115 - capped at maxInt64
				data.DiskUsed = formatBytes(int64(safeUsed))   // #nosec G115 - capped at maxInt64
				if total > 0 {
					data.DiskUsedPercent = float64(used) / float64(total)
				}
				dataMu.Unlock()
			}
		}()

		wg.Wait()

		dataMu.Lock()
		defer dataMu.Unlock()
		if len(errs) > 0 {
			return dashboardMsg{data: data, err: fmt.Errorf("errors loading dashboard: %v", errs)}
		}
		return dashboardMsg{data: data}
	}
}

// parseParuStats extracts total installed size, missing AUR package count,
// and top 10 biggest packages from paru -Ps output.
func parseParuStats(output string) (totalSize string, totalSizeBytes int64, missingAUR int, topPackages []PackageSize) {
	lines := strings.Split(output, "\n")
	inTopPackages := false

	for _, line := range lines {
		line = strings.TrimSpace(line)

		if strings.Contains(line, "biggest packages") {
			inTopPackages = true
			continue
		}

		if inTopPackages && line == "" {
			inTopPackages = false
			continue
		}

		if inTopPackages && strings.HasPrefix(line, "===") {
			continue
		}

		if inTopPackages {
			if len(topPackages) >= 10 {
				inTopPackages = false
				continue
			}
			parts := strings.SplitN(line, ":", 2)
			if len(parts) == 2 {
				name := sanitizeUntrusted(strings.TrimSpace(parts[0]))
				sizeStr := sanitizeUntrusted(strings.TrimSpace(parts[1]))
				if name != "" {
					sb := parseSizeToBytes(sizeStr)
					topPackages = append(topPackages, PackageSize{
						Name:      name,
						Size:      formatBytes(sb),
						SizeBytes: sb,
					})
				}
			}
			continue
		}

		if strings.Contains(line, "Total Size occupied") || strings.Contains(line, "Total Installed Size") {
			parts := strings.SplitN(line, ":", 2)
			if len(parts) == 2 {
				ts := strings.TrimSpace(parts[1])
				totalSizeBytes = parseSizeToBytes(ts)
				totalSize = formatBytes(totalSizeBytes)
			}
		}
		if strings.Contains(line, "Missing") && strings.Contains(line, "AUR") {

			parts := strings.SplitN(line, ":", 2)
			if len(parts) == 2 {
				_, _ = fmt.Sscanf(strings.TrimSpace(parts[1]), "%d", &missingAUR)
			}
		}
	}
	return
}

// parsePaccacheDryRunDetailed extracts both package count and disk space saved from paccache -d output
func parsePaccacheDryRunDetailed(output string) (int, string) {
	if strings.Contains(output, "no candidate packages found") {
		return 0, "0 B"
	}
	// Format: ==> finished dry run: 78 candidates (disk space saved: 782.43 MiB)
	var count int
	if idx := strings.Index(output, "finished dry run: "); idx != -1 {
		_, _ = fmt.Sscanf(output[idx+len("finished dry run: "):], "%d", &count)
	}

	parts := strings.Split(output, "disk space saved: ")
	if len(parts) > 1 {
		resParts := strings.Fields(parts[1])
		if len(resParts) >= 2 {
			sizeStr := resParts[0] + " " + strings.TrimSuffix(resParts[1], ")")
			return count, formatBytes(parseSizeToBytes(sizeStr))
		}
	}
	return count, "0 B"
}

type repoStat struct {
	name  string
	count int
	color lipgloss.Color
}

// buildRepoDistributionStats constructs repository distribution buckets with
// exact count conservation: Core, Extra, Multilib, Foreign (-Qm), up to maxCustom
// custom repositories (sorted by count desc, then name asc, excluding core, extra,
// multilib, and aur), and Other (aggregating remaining custom repos and any "aur"
// repository entry).
func buildRepoDistributionStats(dist map[string]int, foreignCount int, maxCustom int) []repoStat {
	type customEntry struct {
		name  string
		count int
	}

	var customRepos []customEntry
	otherCount := 0
	for repo, count := range dist {
		if count <= 0 {
			continue
		}
		if repo == "core" || repo == "extra" || repo == "multilib" {
			continue
		}
		if repo == "aur" {
			otherCount += count
			continue
		}
		customRepos = append(customRepos, customEntry{name: repo, count: count})
	}

	sort.Slice(customRepos, func(i, j int) bool {
		if customRepos[i].count != customRepos[j].count {
			return customRepos[i].count > customRepos[j].count
		}
		return customRepos[i].name < customRepos[j].name
	})

	allStats := []repoStat{
		{"Core", dist["core"], sourceColors["core"]},
		{"Extra", dist["extra"], sourceColors["extra"]},
		{"Multilib", dist["multilib"], sourceColors["multilib"]},
		{"Foreign", foreignCount, sourceColors["aur"]},
	}

	customPalette := []lipgloss.Color{currentTheme.SelectedColor, currentTheme.HighlightColor}
	limit := maxCustom
	if limit < 0 {
		limit = 0
	}
	if limit > len(customRepos) {
		limit = len(customRepos)
	}
	for i := 0; i < limit; i++ {
		color := customPalette[i%len(customPalette)]
		allStats = append(allStats, repoStat{
			name:  sanitizeUntrusted(customRepos[i].name),
			count: customRepos[i].count,
			color: color,
		})
	}
	for i := limit; i < len(customRepos); i++ {
		otherCount += customRepos[i].count
	}
	if otherCount > 0 {
		allStats = append(allStats, repoStat{"Other", otherCount, currentTheme.DimText})
	}
	return allStats
}

func repoLegendWidth(stats []repoStat) int {
	total := 0
	for _, stat := range stats {
		if stat.count <= 0 {
			continue
		}
		cStr := fmt.Sprintf("%d", stat.count)
		w := lipgloss.Width(stat.name)
		if len(cStr) > w {
			w = len(cStr)
		}
		total += w + 4
	}
	return total
}

func (m *model) renderDashboard(helpText string, innerWidth, innerHeight int) string {

	activeColor := modeColors[m.mode]
	if activeColor == "" {
		activeColor = defaultBorderColor
	}
	borderStyle := baseBorderStyle.BorderForeground(activeColor)

	footerLine := renderCenteredFooter(helpText, innerWidth)

	if m.loading {
		// Total height is innerHeight. Footer is 1 line.
		// dashboardPanel Total Height = innerHeight - 1.
		panelTotalHeight := innerHeight - 1
		if panelTotalHeight < 3 {
			panelTotalHeight = 3
		}

		loadingBox := borderStyle.
			Width(innerWidth - 2).
			Height(max(0, panelTotalHeight-2)).
			Render(lipgloss.Place(innerWidth-2, max(0, panelTotalHeight-2), lipgloss.Center, lipgloss.Center, "Loading system statistics..."))
		return lipgloss.JoinVertical(lipgloss.Left, strings.TrimSuffix(loadingBox, "\n"), footerLine)
	}

	// ═══════════════════════════════════════════════════════
	// Bar Layout Constants - ensures all bars align perfectly
	// ═══════════════════════════════════════════════════════
	// contentWidth accounts for dashboardPanel borders (-2) and dashboardContent padding (-2)
	// plus lipgloss Width(innerWidth-4) sizing (-2).
	contentWidth := innerWidth - 6
	if contentWidth < 1 {
		contentWidth = 1
	}

	barStartCol := 0
	repoContentWidth := contentWidth
	availableBarWidth := repoContentWidth

	renderBarLine := func(bar string, suffix string) string {
		if suffix == "" {
			return bar
		}
		return bar + " " + suffix
	}

	var dashboard strings.Builder

	// Use centralized color constants
	greenColor := colorGreen
	redColor := colorRed
	yellowColor := colorYellow
	orangeColor := colorOrange
	cyanColor := colorCyan
	dimColor := colorLightGray

	boxTitleStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(currentTheme.TitleColor)

	topBoxWidth := (contentWidth - 2) / 2
	topSideBySide := topBoxWidth >= 34
	if !topSideBySide {
		topBoxWidth = contentWidth
	}

	renderBarMetricLine := func(char, label, valueStr string, value, total int64, color lipgloss.Color, currentBoxWidth int, colorWhenZero bool) string {
		prefix := ""
		if char != "" {
			prefix = fmt.Sprintf("[%s]", char)
		}
		sStyle := lipgloss.NewStyle().Bold(true)
		vStyle := lipgloss.NewStyle().Bold(true)

		if colorWhenZero || value > 0 {
			sStyle = sStyle.Foreground(color)
			vStyle = vStyle.Foreground(color)
		}

		fullLabel := prefix + label
		// Use Width(12) and Width(10) for symmetry between boxes
		labelPart := lipgloss.NewStyle().Width(12).Render(sStyle.Render(fullLabel))
		valuePart := lipgloss.NewStyle().Width(10).Render(vStyle.Render(valueStr))

		internalBoxWidth := currentBoxWidth - 4
		const textWidth = 28 // "  "(2) + label(12) + " │ "(3) + value(10) + " "(1)
		dynamicBarWidth := internalBoxWidth - textWidth
		if dynamicBarWidth < 0 {
			dynamicBarWidth = 0
		}

		bar := ""
		if dynamicBarWidth > 0 && value > 0 && total > 0 {
			filled := int(float64(value) / float64(total) * float64(dynamicBarWidth))
			if filled < 1 && value > 0 {
				filled = 1
			}
			if filled > dynamicBarWidth {
				filled = dynamicBarWidth
			}
			bar = lipgloss.NewStyle().Background(color).Render(strings.Repeat(" ", filled))
		}

		if dynamicBarWidth == 0 {
			return "  " + labelPart + " │ " + valuePart
		}
		return "  " + labelPart + " │ " + valuePart + " " + bar
	}

	renderCountLine := func(char, label string, count int, color lipgloss.Color, currentBoxWidth int) string {
		return renderBarMetricLine(char, label, fmt.Sprintf("%d", count), int64(count), int64(m.dashboard.TotalPackages), color, currentBoxWidth, false)
	}

	countsLines := []string{
		renderCountLine("t", "otal", m.dashboard.TotalPackages, cyanColor, topBoxWidth),
		renderCountLine("e", "xplicit", m.dashboard.ExplicitlyInstalled, greenColor, topBoxWidth),
		renderCountLine("f", "oreign", m.dashboard.ForeignPackages, yellowColor, topBoxWidth),
		renderCountLine("m", "issing", m.dashboard.MissingFromAUR, redColor, topBoxWidth),
		renderCountLine("o", "rphans", m.dashboard.Orphans, redColor, topBoxWidth),
	}

	// Calculate Disk Usage Breakdown for Disk Space Box
	totalDiskBytes := parseSizeToBytes(m.dashboard.DiskTotal)
	if totalDiskBytes == 0 {
		totalDiskBytes = 1
	}

	usedDiskBytes := parseSizeToBytes(m.dashboard.DiskUsed)
	otherUsedBytes := usedDiskBytes - m.dashboard.TotalSizeBytes - m.dashboard.CleanerSizeBytes
	if otherUsedBytes < 0 {
		otherUsedBytes = 0
	}

	freeBytes := totalDiskBytes - usedDiskBytes
	if freeBytes < 0 {
		freeBytes = 0
	}

	otherColor := currentTheme.SelectedColor

	renderDiskLine := func(char, label, size string, bytes int64, color lipgloss.Color, currentBoxWidth int) string {
		return renderBarMetricLine(char, label, size, bytes, totalDiskBytes, color, currentBoxWidth, true)
	}

	storageLines := []string{
		renderDiskLine("", "total", m.dashboard.DiskTotal, totalDiskBytes, currentTheme.TitleColor, topBoxWidth),
		renderDiskLine("", "packages", m.dashboard.TotalSize, m.dashboard.TotalSizeBytes, cyanColor, topBoxWidth),
		renderDiskLine("c", "ache", m.dashboard.CleanerSize, m.dashboard.CleanerSizeBytes, orangeColor, topBoxWidth),
		renderDiskLine("", "other", formatBytes(otherUsedBytes), otherUsedBytes, otherColor, topBoxWidth),
		renderDiskLine("", "free", formatBytes(freeBytes), freeBytes, currentTheme.DimText, topBoxWidth),
	}

	borderColor := lipgloss.NewStyle().Foreground(activeColor)

	renderBox := func(title string, lines []string, width int) string {
		var b strings.Builder

		boxInner := width - 4
		if boxInner < 1 {
			boxInner = 1
		}

		if lipgloss.Width(title) > boxInner {
			title = truncateWithAnsi(title, boxInner)
		}
		titleLen := lipgloss.Width(title)
		topLeft := borderColor.Render("╭─")
		topRight := borderColor.Render("─╮")
		topPadding := boxInner - titleLen
		if topPadding < 0 {
			topPadding = 0
		}
		b.WriteString(topLeft + title + borderColor.Render(strings.Repeat("─", topPadding)) + topRight + "\n")

		leftBorder := borderColor.Render("│ ")
		rightBorder := borderColor.Render(" │")
		for _, line := range lines {
			// Ensure no internal newlines break the box formatting
			cleanLine := strings.ReplaceAll(line, "\n", " ")
			lineWidth := lipgloss.Width(cleanLine)
			padding := boxInner - lineWidth
			if padding < 0 {
				cleanLine = truncateWithAnsi(cleanLine, boxInner)
				padding = 0
			}
			b.WriteString(leftBorder + cleanLine + strings.Repeat(" ", padding) + rightBorder + "\n")
		}

		b.WriteString(borderColor.Render("╰" + strings.Repeat("─", boxInner+2) + "╯"))

		return b.String()
	}

	// ═══════════════════════════════════════════════════════
	// Top Row: Package Counts & Disk Space
	// ═══════════════════════════════════════════════════════
	countsBox := renderBox(boxTitleStyle.Render(" \U000f03d7  Package Counts "), countsLines, topBoxWidth)
	diskSpaceTitle := fmt.Sprintf(" \uf0c7  Disk Space (/:%.0f%%) ", m.dashboard.DiskUsedPercent*100)
	storageBox := renderBox(boxTitleStyle.Render(diskSpaceTitle), storageLines, topBoxWidth)

	var topRow string
	if topSideBySide {
		topRow = lipgloss.JoinHorizontal(lipgloss.Top, countsBox, "  ", storageBox)
	} else {
		topRow = lipgloss.JoinVertical(lipgloss.Left, countsBox, storageBox)
	}
	dashboard.WriteString(topRow + "\n\n")

	// Repo Distribution Bar
	repoTitle := lipgloss.NewStyle().Bold(true).Foreground(currentTheme.TitleColor).
		Render("\ueb9c  Repository Distribution")
	dashboard.WriteString(repoTitle + "\n")

	if m.dashboard.TotalPackages > 0 {
		var repoBar strings.Builder

		// Show up to 2 largest custom repos; fall back cleanly to "Other" on narrow terminals.
		var allStats []repoStat
		for maxCustom := 2; maxCustom >= 0; maxCustom-- {
			candidate := buildRepoDistributionStats(m.dashboard.RepoDistribution, m.dashboard.ForeignPackages, maxCustom)
			allStats = candidate
			if repoLegendWidth(candidate) <= availableBarWidth {
				break
			}
		}

		// Calculate initial widths using floor
		widths := make([]int, len(allStats))
		totalWUsed := 0
		maxWIdx := 0
		for i, stat := range allStats {
			if stat.count > 0 {
				w := int(float64(stat.count) / float64(m.dashboard.TotalPackages) * float64(availableBarWidth))
				if w < 1 {
					w = 1
				}
				widths[i] = w
				totalWUsed += w
				if widths[i] > widths[maxWIdx] {
					maxWIdx = i
				}
			}
		}

		// Distribute remainder to the largest segment to fill bar perfectly
		if totalWUsed < availableBarWidth {
			widths[maxWIdx] += (availableBarWidth - totalWUsed)
		} else if totalWUsed > availableBarWidth {
			// This could happen due to the "at least 1 cell" rule
			widths[maxWIdx] -= (totalWUsed - availableBarWidth)
			if widths[maxWIdx] < 1 {
				widths[maxWIdx] = 1
			}
		}

		// Build the bar
		for i, stat := range allStats {
			if widths[i] > 0 {
				repoBar.WriteString(lipgloss.NewStyle().Background(stat.color).Render(strings.Repeat(" ", widths[i])))
			}
		}

		dashboard.WriteString(renderBarLine(repoBar.String(), "") + "\n\n")

		// Legend blocks below bar
		renderBlock := func(label string, count int, color lipgloss.Color) string {
			cStr := fmt.Sprintf("%d", count)
			labelW := lipgloss.Width(label)
			if labelW%2 != len(cStr)%2 {
				cStr = " " + cStr
			}
			w := labelW
			if len(cStr) > w {
				w = len(cStr)
			}
			w += 4
			style := lipgloss.NewStyle().Background(color).Foreground(currentTheme.ScrollbarTrack).Bold(true).Width(w).Align(lipgloss.Center)
			return lipgloss.JoinVertical(lipgloss.Center, style.Render(label), style.Render(cStr))
		}

		var legendBlocks []string
		for _, stat := range allStats {
			if stat.count > 0 {
				legendBlocks = append(legendBlocks, renderBlock(stat.name, stat.count, stat.color))
			}
		}

		repoLegend := lipgloss.JoinHorizontal(lipgloss.Top, legendBlocks...)
		repoLegendWidth := lipgloss.Width(repoLegend)
		repoPadding := (availableBarWidth - repoLegendWidth) / 2
		if repoPadding < 0 {
			repoPadding = 0
		}

		legendLines := strings.Split(repoLegend, "\n")
		for _, line := range legendLines {
			dashboard.WriteString(fmt.Sprintf("%*s%*s%s\n", barStartCol, "", repoPadding, "", line))
		}
		dashboard.WriteString("\n")
	}

	// ═══════════════════════════════════════════════════════
	// Bottom Row: Top by Weight, Cache Hogs & Recently Installed
	// ═══════════════════════════════════════════════════════
	const minBottomBoxWidth = 30
	threeUpWidth := (contentWidth - 4) / 3 // 2 spaces between 3 boxes
	twoUpWidth := (contentWidth - 2) / 2   // 2 spaces between 2 boxes

	var topWeightW, cacheHogsW, recentW int
	var bottomLayout int // 3 = side-by-side, 2 = 2+1, 1 = stacked
	switch {
	case threeUpWidth >= minBottomBoxWidth:
		bottomLayout = 3
		topWeightW, cacheHogsW, recentW = threeUpWidth, threeUpWidth, threeUpWidth
	case twoUpWidth >= minBottomBoxWidth:
		bottomLayout = 2
		topWeightW, cacheHogsW, recentW = twoUpWidth, twoUpWidth, contentWidth
	default:
		bottomLayout = 1
		topWeightW, cacheHogsW, recentW = contentWidth, contentWidth, contentWidth
	}

	innerBoxWidth := func(w int) int {
		iw := w - 4
		if iw < 1 {
			return 1
		}
		return iw
	}

	formatTableRow := func(rank int, name string, nameW int, nameColor lipgloss.Color, valStr string, valStyle lipgloss.Style) string {
		rankStyle := lipgloss.NewStyle().Foreground(currentTheme.DimText)
		nameStyle := lipgloss.NewStyle().Foreground(nameColor)
		return fmt.Sprintf("%s %s %s",
			rankStyle.Render(fmt.Sprintf("%2d.", rank)),
			lipgloss.NewStyle().Width(nameW).Render(nameStyle.Render(truncateWithAnsi(name, nameW))),
			valStyle.Render(valStr))
	}

	var topWeightLines []string
	if len(m.dashboard.TopPackages) > 0 {
		count := len(m.dashboard.TopPackages)
		if count > 5 {
			count = 5
		} // Cut down to 5

		nameW := innerBoxWidth(topWeightW) - 15 // rank(3) + space(1) + space(1) + size(~10)
		if nameW < 5 {
			nameW = 5
		}

		for i := 0; i < count; i++ {
			pkg := m.dashboard.TopPackages[i]
			pkgSizeBytes := parseSizeToBytes(pkg.Size)
			sizeColor := cyanColor
			if pkgSizeBytes > 1024*1024*1024 {
				sizeColor = redColor
			} else if pkgSizeBytes > 500*1024*1024 {
				sizeColor = orangeColor
			}

			topWeightLines = append(topWeightLines, formatTableRow(i+1, pkg.Name, nameW, cyanColor, fmt.Sprintf("%10s", pkg.Size), lipgloss.NewStyle().Foreground(sizeColor)))
		}
	}
	topWeightBox := renderBox(boxTitleStyle.Render(" \ueddf  Top by Weight "), topWeightLines, topWeightW)

	var topCacheLines []string
	if len(m.dashboard.TopCacheHogs) > 0 {
		count := len(m.dashboard.TopCacheHogs)
		if count > 5 {
			count = 5
		}

		nameW := innerBoxWidth(cacheHogsW) - 15 // rank(3) + space(1) + space(1) + size(~10)
		if nameW < 5 {
			nameW = 5
		}

		for i := 0; i < count; i++ {
			pkg := m.dashboard.TopCacheHogs[i]
			topCacheLines = append(topCacheLines, formatTableRow(i+1, pkg.Name, nameW, orangeColor, fmt.Sprintf("%10s", pkg.Size), lipgloss.NewStyle().Foreground(yellowColor)))
		}
	}
	cacheHogsBox := renderBox(boxTitleStyle.Render(" \uf0c7  Top Cache Hogs "), topCacheLines, cacheHogsW)

	var recentLines []string
	for i, pkg := range m.dashboard.RecentlyInstalled {
		nameW := innerBoxWidth(recentW) - 22 // rank(3) + space(1) + time(16) + space(1) + extra
		if nameW < 5 {
			nameW = 5
		}

		recentLines = append(recentLines, formatTableRow(i+1, pkg.Name, nameW, greenColor, pkg.Timestamp, lipgloss.NewStyle().Foreground(dimColor)))
	}
	recentBox := renderBox(boxTitleStyle.Render(" \uf1da  Recently Installed "), recentLines, recentW)

	var bottomRow string
	switch bottomLayout {
	case 3:
		bottomRow = lipgloss.JoinHorizontal(lipgloss.Top, topWeightBox, "  ", cacheHogsBox, "  ", recentBox)
	case 2:
		pairRow := lipgloss.JoinHorizontal(lipgloss.Top, topWeightBox, "  ", cacheHogsBox)
		bottomRow = lipgloss.JoinVertical(lipgloss.Left, pairRow, recentBox)
	default:
		bottomRow = lipgloss.JoinVertical(lipgloss.Left, topWeightBox, cacheHogsBox, recentBox)
	}
	dashboard.WriteString(bottomRow)

	// Total height = innerHeight. Footer = 1 line.
	// dashboardPanel Total Height = innerHeight - 1.
	panelTotalHeight := innerHeight - 1
	if panelTotalHeight < 5 {
		panelTotalHeight = 5
	}
	panelInnerHeight := panelTotalHeight - 2

	dashboardContent := lipgloss.NewStyle().
		Width(innerWidth-4). // account for Padding(0, 1)
		Padding(0, 1).
		Render(truncateHeight(dashboard.String(), panelInnerHeight))

	dashboardPanel := borderStyle.
		Width(innerWidth - 2).
		Height(max(0, panelTotalHeight-2)).
		Render(dashboardContent)

	return SafeJoinVertical(innerWidth, innerHeight, "", []string{dashboardPanel}, footerLine)
}
