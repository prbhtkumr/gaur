package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestWave1_SelectiveCleanMixedSplitsPrivileges(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", tmpDir)

	pacmanCache := filepath.Join(tmpDir, "pacman-pkg")
	aurCache := filepath.Join(tmpDir, "aur")
	outsideDir := filepath.Join(tmpDir, "outside")
	for _, d := range []string{pacmanCache, aurCache, outsideDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	pacmanFile := filepath.Join(pacmanCache, "demo-1.0-1-x86_64.pkg.tar.zst")
	aurFile := filepath.Join(aurCache, "demo-1.0-1-x86_64.pkg.tar.zst")
	outsideTarget := filepath.Join(outsideDir, "secret.pkg.tar.zst")
	aurSymlink := filepath.Join(aurCache, "demo-2.0-1-x86_64.pkg.tar.zst")
	for _, f := range []string{pacmanFile, aurFile, outsideTarget} {
		if err := os.WriteFile(f, []byte("data"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outsideTarget, aurSymlink); err != nil {
		t.Fatal(err)
	}

	var capturedCmd string
	var capturedArgs []string
	mock := &MockCommandRunner{
		InteractiveFunc: func(onExit func(error) tea.Msg, name string, args ...string) tea.Cmd {
			capturedCmd = name
			capturedArgs = append([]string(nil), args...)
			return func() tea.Msg { return onExit(nil) }
		},
	}

	m := testModel(t, modeCacheSelective, DefaultConfig())
	m.runner = mock

	cmd := executeSelectiveCleanWithRoot(m, []string{"demo"}, pacmanCache, pacmanCache, aurCache)
	msg := cmd()
	ec, ok := msg.(execCompleteMsg)
	if !ok || ec.err != nil {
		t.Fatalf("expected clean execCompleteMsg, got %T %+v", msg, msg)
	}

	if capturedCmd != "sudo" {
		t.Fatalf("expected sudo for pacman file, got %q", capturedCmd)
	}
	expectedPrefix := []string{"rm", "-f", "--", pacmanFile}
	if len(capturedArgs) != len(expectedPrefix) {
		t.Fatalf("expected exact sudo args %v, got %v", expectedPrefix, capturedArgs)
	}
	for i := range expectedPrefix {
		if capturedArgs[i] != expectedPrefix[i] {
			t.Fatalf("sudo arg[%d] = %q, want %q (all: %v)", i, capturedArgs[i], expectedPrefix[i], capturedArgs)
		}
	}
	for _, a := range capturedArgs {
		if strings.Contains(a, aurCache) {
			t.Fatalf("AUR path leaked into sudo args: %v", capturedArgs)
		}
	}

	// Regular AUR file must be removed unprivileged; symlink target must remain untouched.
	if _, err := os.Lstat(aurFile); !os.IsNotExist(err) {
		t.Errorf("expected AUR regular file to be deleted, stat err=%v", err)
	}
	if _, err := os.Stat(outsideTarget); err != nil {
		t.Errorf("expected symlink target outside AUR cache to remain untouched, err=%v", err)
	}

	// Non-default pacman cache path must be rejected by executeSelectiveClean.
	sudoCalled := false
	m.runner = &MockCommandRunner{
		InteractiveFunc: func(onExit func(error) tea.Msg, name string, args ...string) tea.Cmd {
			sudoCalled = true
			return func() tea.Msg { return onExit(nil) }
		},
	}
	cmd2 := executeSelectiveClean(m, []string{"demo"}, pacmanCache, "")
	msg2 := cmd2()
	if sudoCalled {
		t.Errorf("executeSelectiveClean invoked sudo for non-/var/cache/pacman/pkg path")
	}
	if ec2, ok := msg2.(execCompleteMsg); !ok || ec2.err == nil {
		t.Errorf("expected error when no valid cache files match, got %T %+v", msg2, msg2)
	}
}

func TestWave1_SaveSettingsAtomicAndDirtyOnly(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	configPath := filepath.Join(xdg, "gaur", "config.toml")

	m := testModel(t, modeSettings, DefaultConfig())
	m.previousMode = modeInstall

	// Clean save should do nothing (file must not be created).
	m.saveSettingsToDisk()
	if _, err := os.Stat(configPath); !os.IsNotExist(err) {
		t.Fatalf("expected no config write when settingsDirty is false, stat err=%v", err)
	}

	// Setting the same value should not mark dirty.
	m.settingsIndex = 0 // commands.aur_helper (already "paru")
	m.updateConfigFromSettings()
	if m.settingsDirty {
		t.Fatal("expected settingsDirty to remain false when setting value did not change")
	}

	// Changing a value marks dirty and persists atomically with 0600.
	m.settingsItems[0].ActiveIndex = 1 // yay
	m.updateConfigFromSettings()
	if !m.settingsDirty {
		t.Fatal("expected settingsDirty to be true after value change")
	}
	m.saveSettingsToDisk()
	if m.settingsDirty {
		t.Fatal("expected settingsDirty to be cleared after successful save")
	}

	info, err := os.Stat(configPath)
	if err != nil {
		t.Fatalf("expected config file to be written: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("expected config file mode 0600, got %o", info.Mode().Perm())
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "aur_helper = 'yay'") && !strings.Contains(string(data), `aur_helper = "yay"`) {
		t.Errorf("expected saved config to contain yay, got:\n%s", string(data))
	}
}

func TestWave1_SanitizeAndStripNonSGRControls(t *testing.T) {
	input := strings.Join([]string{
		"ok",
		"\x1b[31mred\x1b[0m",       // valid SGR preserved
		"\x1b[38;2;1;2;3mrgb",      // valid SGR preserved
		"\x1b[?4mprivate",          // private-mode 'm' stripped
		"\x1b[>4;2mgt",             // private-mode 'm' stripped
		"\x00\x07\x0d\x7f",         // C0 + DEL stripped
		"\u0085\u009b2J",           // C1 controls stripped
		"\u202e\u2066\u200e\u061c", // bidi overrides/isolates/marks stripped
		"\t\n",                     // tab and newline preserved
		"\x1b[38;5",                // unterminated CSI dropped completely
	}, "")

	got := stripNonSGREscapes(input)
	if !strings.Contains(got, "\x1b[31mred\x1b[0m") {
		t.Errorf("valid SGR missing from %q", got)
	}
	if !strings.Contains(got, "\x1b[38;2;1;2;3mrgb") {
		t.Errorf("valid truecolor SGR missing from %q", got)
	}
	for _, forbidden := range []string{"\x1b[?4m", "\x1b[>4;2m", "\x00", "\x07", "\x0d", "\x7f", "\u0085", "\u009b", "\u202e", "\u2066", "\u200e", "\u061c", "[38;5"} {
		if strings.Contains(got, forbidden) {
			t.Errorf("stripNonSGREscapes leaked %q in %q", forbidden, got)
		}
	}
	if !strings.Contains(got, "\t\n") {
		t.Errorf("expected tab and newline preserved in %q", got)
	}

	untrusted := sanitizeUntrusted("a\u202eb\u2066c\u200fd\u061ce")
	if untrusted != "abcde" {
		t.Errorf("sanitizeUntrusted bidi = %q, want %q", untrusted, "abcde")
	}

	logged := sanitizeLogString("x\x7fy\u0085z\u2028w\u202e!")
	for _, bad := range []string{"\x7f", "\u0085", "\u2028", "\u202e"} {
		if strings.Contains(logged, bad) {
			t.Errorf("sanitizeLogString leaked %q in %q", bad, logged)
		}
	}
}

func TestWave1_UpdatePgDnEmptyNoPanicAndReset(t *testing.T) {
	m := testModel(t, modeUpdate, DefaultConfig())
	m.pendingUpdates = nil
	m.updateScrollOffset = 5

	res, _ := m.Update(tea.KeyMsg{Type: tea.KeyPgDown})
	m = res.(*model)
	if m.updateScrollOffset != 0 {
		t.Errorf("expected updateScrollOffset=0 on empty PgDn, got %d", m.updateScrollOffset)
	}

	m.updateScrollOffset = 7
	m.maxUpdateScroll = 10
	res, _ = m.Update(updateCheckMsg{packages: []Package{{Name: "linux", Source: "core", Version: "1 -> 2"}}})
	m = res.(*model)
	if m.updateScrollOffset != 0 || m.maxUpdateScroll != 0 {
		t.Errorf("expected updateCheckMsg to reset scroll offsets, got offset=%d max=%d", m.updateScrollOffset, m.maxUpdateScroll)
	}

	// Negative scroll offset must be clamped safely during rendering.
	m.width = 100
	m.height = 30
	m.loading = false
	m.updateScrollOffset = -3
	_ = m.View()
	if m.updateScrollOffset < 0 {
		t.Errorf("expected negative updateScrollOffset clamped to >=0, got %d", m.updateScrollOffset)
	}
}

func TestWave1_ModeCacheSelectiveNavAndSelectionPanelUnmark(t *testing.T) {
	m := testModel(t, modeCacheSelective, DefaultConfig())
	m.filtered = []Package{
		{Name: "pkg-a", SizeBytes: 100},
		{Name: "pkg-b", SizeBytes: 200},
		{Name: "pkg-c", SizeBytes: 300},
	}
	m.selectedIndex = 0
	m.textInput.Blur()

	// Bottom-up: pressing Up increases selectedIndex.
	res, _ := m.Update(tea.KeyMsg{Type: tea.KeyUp})
	m = res.(*model)
	if m.selectedIndex != 1 {
		t.Errorf("expected Up in modeCacheSelective to increment selectedIndex to 1, got %d", m.selectedIndex)
	}
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = res.(*model)
	if m.selectedIndex != 0 {
		t.Errorf("expected Down in modeCacheSelective to decrement selectedIndex to 0, got %d", m.selectedIndex)
	}

	// Selection panel unmark decrements cacheToFree and clamps selectionPanelIndex.
	m.markedPackages = map[string]bool{"pkg-a": true, "pkg-b": true}
	m.cacheToFree = 300
	m.selectionPanelFocused = true
	m.selectionPanelIndex = 1 // "pkg-b"

	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = res.(*model)
	if m.cacheToFree != 100 {
		t.Errorf("expected cacheToFree=100 after unmarking pkg-b, got %d", m.cacheToFree)
	}
	if m.selectionPanelIndex != 0 {
		t.Errorf("expected selectionPanelIndex clamped to 0, got %d", m.selectionPanelIndex)
	}
}

func TestWave1_OrphanRemovalAsyncErrorHandling(t *testing.T) {
	m := testModel(t, modeDashboard, DefaultConfig())
	m.loading = false
	m.dashboard.Orphans = 2
	m.runner = &MockCommandRunner{
		RunContextFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return nil, errors.New("pacman db locked")
		},
	}

	res, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("R")})
	m = res.(*model)
	if cmd == nil {
		t.Fatal("expected async cmd for R orphan removal")
	}
	if m.showConfirmation {
		t.Fatal("confirmation dialog must not open synchronously before orphan query returns")
	}

	msg := cmd()
	res, _ = m.Update(msg)
	m = res.(*model)
	if m.showConfirmation {
		t.Errorf("expected confirmation dialog not to open on orphan query error")
	}
	if !strings.Contains(m.statusMessage, "Failed to list orphans") {
		t.Errorf("expected statusMessage to report orphan error, got %q", m.statusMessage)
	}
}

func TestWave1_AURSearchIDDropsStaleResults(t *testing.T) {
	m := testModel(t, modeInstall, DefaultConfig())
	cancelled := false
	m.searchingAUR = true
	m.aurSearchID = 2
	m.aurCancelFunc = func() { cancelled = true }
	m.textInput.SetValue("ripgrep")
	m.lastAURQuery = "ripgrep"

	stale := aurSearchMsg{
		id:       1,
		query:    "vim",
		packages: []Package{{Source: "aur", Name: "vim-stale"}},
	}
	res, cmd := m.Update(stale)
	m = res.(*model)

	if !m.searchingAUR {
		t.Errorf("stale aurSearchMsg cleared active searchingAUR")
	}
	if m.aurCancelFunc == nil || cancelled {
		t.Errorf("stale aurSearchMsg cleared or invoked active aurCancelFunc")
	}
	if cmd != nil {
		t.Errorf("stale aurSearchMsg unexpectedly triggered a follow-up cmd")
	}
	if len(m.aurPackages) != 0 {
		t.Errorf("stale aurSearchMsg polluted aurPackages: %v", m.aurPackages)
	}
}

func TestWave1_QuitBlockedWhileMirrorUpdating(t *testing.T) {
	m := testModel(t, modeUpdate, DefaultConfig())
	m.mirrorUpdating = true
	m.textInput.Blur()

	res, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	m = res.(*model)
	if cmd != nil {
		t.Errorf("expected 'q' to be blocked while mirrorUpdating is true")
	}
	if !m.mirrorUpdating || m.mode != modeUpdate {
		t.Errorf("expected mirrorUpdating=true and mode=%v after blocked quit, got mirrorUpdating=%v mode=%v", modeUpdate, m.mirrorUpdating, m.mode)
	}
}

func TestWave1_ValidateConfigHardening(t *testing.T) {
	tmp := t.TempDir()
	realDir := filepath.Join(tmp, "real")
	linkDir := filepath.Join(tmp, "link")
	if err := os.MkdirAll(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}

	t.Setenv("XDG_CACHE_HOME", "/var")
	cfg := DefaultConfig()
	cfg.Advanced.CacheDir = "/var/tmp"
	cfg.Startup.DefaultMode = "bogus"
	cfg.UI.BorderType = "spiky"
	cfg.Advanced.DebounceMs = 99999
	ValidateConfig(&cfg)

	if cfg.Advanced.CacheDir != "" {
		t.Errorf("expected broad XDG_CACHE_HOME=/var rejected, got %q", cfg.Advanced.CacheDir)
	}
	if cfg.Startup.DefaultMode != "install" {
		t.Errorf("expected invalid DefaultMode reset to install, got %q", cfg.Startup.DefaultMode)
	}
	if cfg.UI.BorderType != "rounded" {
		t.Errorf("expected invalid BorderType reset to rounded, got %q", cfg.UI.BorderType)
	}
	if cfg.Advanced.DebounceMs != maxDebounceMs {
		t.Errorf("expected DebounceMs clamped to %d, got %d", maxDebounceMs, cfg.Advanced.DebounceMs)
	}

	t.Setenv("XDG_CACHE_HOME", tmp)
	cfg2 := DefaultConfig()
	cfg2.Advanced.CacheDir = linkDir
	ValidateConfig(&cfg2)
	if cfg2.Advanced.CacheDir != "" {
		t.Errorf("expected symlink CacheDir rejected, got %q", cfg2.Advanced.CacheDir)
	}

	// Non-existent child under a symlinked parent, dangling symlink, regular file, and symlinked XDG root must all be rejected.
	dangling := filepath.Join(tmp, "dangling")
	if err := os.Symlink(filepath.Join(tmp, "missing-target"), dangling); err != nil {
		t.Fatal(err)
	}
	regularFile := filepath.Join(tmp, "not-a-dir")
	if err := os.WriteFile(regularFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, candidate := range []string{
		filepath.Join(linkDir, "future-sub"),
		dangling,
		regularFile,
	} {
		c := DefaultConfig()
		c.Advanced.CacheDir = candidate
		ValidateConfig(&c)
		if c.Advanced.CacheDir != "" {
			t.Errorf("expected unsafe CacheDir %q rejected, got %q", candidate, c.Advanced.CacheDir)
		}
	}

	t.Setenv("XDG_CACHE_HOME", linkDir)
	cXDGLink := DefaultConfig()
	cXDGLink.Advanced.CacheDir = filepath.Join(linkDir, "sub")
	ValidateConfig(&cXDGLink)
	if cXDGLink.Advanced.CacheDir != "" {
		t.Errorf("expected CacheDir under symlinked XDG_CACHE_HOME rejected, got %q", cXDGLink.Advanced.CacheDir)
	}
}

func TestWave1_ParseThemeSanitizesColorPreservingDefaults(t *testing.T) {
	tl := &ThemeLoader{themes: make(map[string]Theme)}
	theme, err := tl.parseTheme([]byte(`border = "\x1b[2Jevil"`), "custom.toml")
	if err != nil {
		t.Fatalf("parseTheme: %v", err)
	}
	if string(theme.BorderColor) != "#ffffff" {
		t.Errorf("expected invalid border color sanitized to #ffffff, got %q", theme.BorderColor)
	}
	defaults := getFallbackDefaults("custom.toml")
	if theme.SelectedColor != defaults.SelectedColor {
		t.Errorf("expected omitted SelectedColor to keep default %q, got %q", defaults.SelectedColor, theme.SelectedColor)
	}
}

func TestWave1_CheckUpdatesExit1WithOutputIsError(t *testing.T) {
	// Produce a real *exec.ExitError with exit code 1.
	cmdErr := exec.Command("sh", "-c", "exit 1").Run()
	if cmdErr == nil {
		t.Fatal("expected exit 1 error")
	}
	cfg := DefaultConfig()
	mock := &MockCommandRunner{
		RunContextFunc: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "pacman" {
				return nil, nil
			}
			return []byte("error: failed to retrieve"), cmdErr
		},
	}

	msg := checkUpdatesWithContext(context.Background(), &cfg, mock)()
	uc, ok := msg.(updateCheckMsg)
	if !ok {
		t.Fatalf("expected updateCheckMsg, got %T", msg)
	}
	if uc.err == nil {
		t.Errorf("expected exit 1 with non-empty output to return error")
	}
}
