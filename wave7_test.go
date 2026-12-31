package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type countingReaderAt struct {
	data  []byte
	reads atomic.Int64
	bytes atomic.Int64
}

func (c *countingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	c.reads.Add(1)
	if off < 0 || off >= int64(len(c.data)) {
		return 0, os.ErrInvalid
	}
	n := copy(p, c.data[off:])
	c.bytes.Add(int64(n))
	return n, nil
}

func TestReadRecentPacmanInstalls_ParsingAndDedup(t *testing.T) {
	content := strings.Join([]string{
		"[2026-01-01T01:00:00+0000] [ALPM] installed alpha (1.0-1)",
		"[2026-01-01T02:00:00+0000] [ALPM] upgraded alpha (1.0-1 -> 1.1-1)",
		"[2026-01-01T03:00:00+0000] [ALPM] removed beta (1.0-1)",
		"[2026-01-01T04:00:00+0000] [ALPM-SCRIPTLET] installed fake-pkg (1.0-1)",
		"[2026-01-01T05:00:00+0000] [PACMAN] Running 'pacman -S installed foo'",
		"[2026-01-01T06:00:00+0000] [ALPM] installed missing-ver",
		"malformed garbage line",
		"[2026-01-01T07:00:00+0000] [ALPM] installed beta (2.0-1)",
		"[2026-01-01T08:00:00+0000] [ALPM] installed alpha (1.2-1)",
		"[2026-01-01T09:00:00+0000] [ALPM] installed gamma\x1b[31m (3.0-1)",
		"[2026-01-01T10:00:00+0000] [ALPM] installed delta (4.0-1)",
		"[2026-01-01T11:00:00+0000] [ALPM] installed epsilon (5.0-1)",
	}, "\n") // intentionally no trailing newline

	r := bytes.NewReader([]byte(content))
	got, err := readRecentPacmanInstalls(t.Context(), r, int64(len(content)), 5)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := []RecentPackage{
		{Name: "epsilon", Timestamp: "2026-01-01 11:00"},
		{Name: "delta", Timestamp: "2026-01-01 10:00"},
		{Name: "gamma", Timestamp: "2026-01-01 09:00"},
		{Name: "alpha", Timestamp: "2026-01-01 08:00"},
		{Name: "beta", Timestamp: "2026-01-01 07:00"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestReadRecentPacmanInstalls_BlockBoundaryAndEarlyStop(t *testing.T) {
	var b strings.Builder
	// Pad with many older install lines across multiple 32 KiB blocks.
	for i := 0; i < 4000; i++ {
		fmt.Fprintf(&b, "[2025-01-01T00:00:00+0000] [ALPM] installed old-pkg-%04d (1.0-1)\n", i)
	}
	// Place one line spanning cleanly across the last block boundary.
	targetPrefix := "[2026-05-01T12:34:56+0000] [ALPM] installed boundary-pkg (1.0-1)\n"
	padLen := pacmanLogBlockSize - len(targetPrefix) + 12
	b.WriteString(strings.Repeat("#", padLen))
	b.WriteByte('\n')
	b.WriteString(targetPrefix)
	for i := 1; i <= 4; i++ {
		fmt.Fprintf(&b, "[2026-05-01T13:0%d:00+0000] [ALPM] installed recent-%d (1.0-1)\n", i, i)
	}

	cr := &countingReaderAt{data: []byte(b.String())}
	got, err := readRecentPacmanInstalls(t.Context(), cr, int64(len(cr.data)), 5)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 5 {
		t.Fatalf("expected 5 entries, got %d: %+v", len(got), got)
	}
	if got[0].Name != "recent-4" || got[4].Name != "boundary-pkg" {
		t.Fatalf("unexpected entries across block boundary: %+v", got)
	}
	if cr.reads.Load() > 2 {
		t.Fatalf("expected early stop within 2 block reads, performed %d reads (%d bytes of %d)", cr.reads.Load(), cr.bytes.Load(), len(cr.data))
	}
	if cr.bytes.Load() >= int64(len(cr.data)) {
		t.Fatalf("expected bounded reverse read, read entire file (%d/%d)", cr.bytes.Load(), len(cr.data))
	}
}

func TestReadRecentPacmanInstalls_OversizedLineCap(t *testing.T) {
	var b strings.Builder
	b.WriteString("[2026-02-01T08:00:00+0000] [ALPM] installed before-giant (1.0-1)\n")
	// Giant malformed line exceeding pacmanLogMaxLineSize (64 KiB) spanning multiple blocks.
	b.WriteString(strings.Repeat("X", pacmanLogMaxLineSize*2+1234))
	b.WriteByte('\n')
	b.WriteString("[2026-02-01T09:00:00+0000] [ALPM] installed after-giant (2.0-1)\n")

	r := bytes.NewReader([]byte(b.String()))
	got, err := readRecentPacmanInstalls(t.Context(), r, int64(b.Len()), 5)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []RecentPackage{
		{Name: "after-giant", Timestamp: "2026-02-01 09:00"},
		{Name: "before-giant", Timestamp: "2026-02-01 08:00"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestReadRecentPacmanInstalls_ContextCanceled(t *testing.T) {
	data := []byte(strings.Repeat("[2026-01-01T00:00:00+0000] [ALPM] upgraded foo (1-1 -> 2-1)\n", 2000))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	cr := &countingReaderAt{data: data}
	_, err := readRecentPacmanInstalls(ctx, cr, int64(len(data)), 5)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if cr.reads.Load() != 0 {
		t.Fatalf("expected 0 reads after pre-canceled context, got %d", cr.reads.Load())
	}
}

func TestReadRecentPacmanInstallsFromFile_MissingAndSymlink(t *testing.T) {
	dir := t.TempDir()

	missing := filepath.Join(dir, "does-not-exist.log")
	if got, err := readRecentPacmanInstallsFromFile(t.Context(), missing, 5); err == nil || len(got) != 0 {
		t.Fatalf("expected error and empty result for missing file, got %+v, %v", got, err)
	}

	target := filepath.Join(dir, "real.log")
	if err := os.WriteFile(target, []byte("[2026-01-01T00:00:00+0000] [ALPM] installed demo (1.0-1)\n"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.log")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readRecentPacmanInstallsFromFile(t.Context(), link, 5); err == nil {
		t.Fatal("expected symlink to be rejected by Lstat/IsRegular check")
	}

	if _, err := readRecentPacmanInstallsFromFile(t.Context(), dir, 5); err == nil {
		t.Fatal("expected directory to be rejected by Lstat/IsRegular check")
	}
}

func TestDashboardRepoDistribution_CustomBreakoutAndConservation(t *testing.T) {
	dist := map[string]int{
		"core":        100,
		"extra":       500,
		"multilib":    50,
		"aur":         10, // excluded from custom breakout, folded into Other for conservation
		"zeta-repo":   30, // tie at 30 with alpha-repo; alpha-repo must win
		"alpha-repo":  30,
		"small-repo":  15,
		"tiny-repo":   5,
		"empty-repo":  0,
	}
	foreign := 40
	totalInput := 0
	for _, c := range dist {
		totalInput += c
	}
	totalInput += foreign

	stats := buildRepoDistributionStats(dist, foreign, 2)
	sum := 0
	var names []string
	for _, s := range stats {
		sum += s.count
		names = append(names, fmt.Sprintf("%s=%d", s.name, s.count))
	}
	if sum != totalInput {
		t.Fatalf("count conservation failed: sum=%d, want=%d (%v)", sum, totalInput, names)
	}
	wantNames := []string{"Core=100", "Extra=500", "Multilib=50", "Foreign=40", "alpha-repo=30", "zeta-repo=30", "Other=30"}
	if !slices.Equal(names, wantNames) {
		t.Fatalf("got buckets %v, want %v", names, wantNames)
	}

	// Render on wide terminal: Foreign label and top-2 custom repos visible, no "AUR" legend label.
	m := testModel(t, modeDashboard, DefaultConfig())
	m.width = 140
	m.height = 40
	m.loading = false
	m.dashboard = DashboardData{
		TotalPackages:    totalInput,
		ForeignPackages:  foreign,
		RepoDistribution: dist,
	}
	wideView := stripSGR(m.renderDashboard("help", m.width, m.height))
	for _, want := range []string{"Foreign", "alpha-repo", "zeta-repo", "Other"} {
		if !strings.Contains(wideView, want) {
			t.Errorf("wide dashboard missing %q", want)
		}
	}
	for _, line := range strings.Split(wideView, "\n") {
		if strings.Contains(line, "Core") && strings.Contains(line, "Foreign") && strings.Contains(line, "AUR") {
			t.Errorf("legend line still contains legacy AUR label: %q", line)
		}
	}

	// Render on narrow terminal: custom repos collapse cleanly into Other without overflow.
	m.width = 66
	m.height = 30
	narrowView := stripSGR(m.renderDashboard("help", m.width, m.height))
	if strings.Contains(narrowView, "alpha-repo") || strings.Contains(narrowView, "zeta-repo") {
		t.Errorf("expected custom repos to fall back to Other on narrow terminal, got:\n%s", narrowView)
	}
	if !strings.Contains(narrowView, "Foreign") || !strings.Contains(narrowView, "Other") {
		t.Errorf("narrow dashboard missing Foreign or Other fallback:\n%s", narrowView)
	}
	narrowStats := buildRepoDistributionStats(dist, foreign, 0)
	narrowSum := 0
	for _, s := range narrowStats {
		narrowSum += s.count
	}
	if narrowSum != totalInput {
		t.Fatalf("narrow fallback count conservation failed: %d != %d", narrowSum, totalInput)
	}
}

func TestInstallDynamicRepoHints(t *testing.T) {
	m := testModel(t, modeInstall, DefaultConfig())
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	m.loading = false

	// 1. No custom repos: only base hints shown.
	m.Update(repoPackagesMsg{
		packages: []Package{
			{Source: "core", Name: "linux"},
			{Source: "extra", Name: "vim"},
			{Source: "multilib", Name: "steam"},
			{Source: "aur", Name: "yay"},
		},
	})
	if len(m.customRepos) != 0 {
		t.Fatalf("expected no custom repos, got %v", m.customRepos)
	}
	view := stripSGR(m.View())
	if strings.Contains(view, "repo:") {
		t.Fatalf("unexpected repo: hint when no custom repos exist")
	}

	// 2. Multiple custom repos with mixed case and duplicates: sorted, unique, case preserved.
	m.Update(repoPackagesMsg{
		packages: []Package{
			{Source: "core", Name: "linux"},
			{Source: "MyRepo", Name: "pkg-b"},
			{Source: "chaotic-aur", Name: "pkg-a"},
			{Source: "MyRepo", Name: "pkg-c"},
			{Source: "aur", Name: "yay"},
		},
	})
	if !slices.Equal(m.customRepos, []string{"MyRepo", "chaotic-aur"}) {
		t.Fatalf("customRepos = %v, want [MyRepo chaotic-aur]", m.customRepos)
	}
	wideView := stripSGR(m.View())
	if !strings.Contains(wideView, "c: e: m: a: repo:MyRepo: repo:chaotic-aur:") {
		t.Fatalf("expected dynamic hints in wide view, got:\n%s", wideView)
	}
	for i, line := range strings.Split(wideView, "\n") {
		if lipgloss.Width(line) != 120 {
			t.Fatalf("wide view line %d width = %d, want 120", i, lipgloss.Width(line))
		}
	}

	// 3. Narrow terminal: never truncate mid-token and never shrink/break textInput width.
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 24})
	if m.textInput.Width != 40 {
		t.Fatalf("narrow terminal textInput.Width = %d, want 40 (unchanged)", m.textInput.Width)
	}
	narrowView := stripSGR(m.View())
	if strings.Contains(narrowView, "repo:") {
		t.Fatalf("expected custom repo hints omitted on narrow terminal, got:\n%s", narrowView)
	}
	for i, line := range strings.Split(narrowView, "\n") {
		if lipgloss.Width(line) != 60 {
			t.Fatalf("narrow view line %d width = %d, want 60", i, lipgloss.Width(line))
		}
	}

	// 4. Reload updates/clears custom repos.
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	m.Update(repoPackagesMsg{
		packages: []Package{{Source: "extra", Name: "vim"}},
	})
	if len(m.customRepos) != 0 {
		t.Fatalf("expected customRepos cleared on reload, got %v", m.customRepos)
	}
	reloadedView := stripSGR(m.View())
	if strings.Contains(reloadedView, "repo:") {
		t.Fatalf("stale repo: hint still rendered after reload")
	}
}
