package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/charmbracelet/bubbles/key"
	"github.com/pelletier/go-toml/v2"
)

const (
	defaultConfigDir      = "gaur"
	defaultConfigFile     = "config.toml"
	textInputCharLimit    = 100
	textInputDefaultWidth = 50
	maxConfigFileSize     = 1 << 20 // 1 MiB
	maxDebounceMs         = 5000
)

// DefaultConfig returns the fallback configuration
func DefaultConfig() Config {
	return Config{
		Startup: StartupConfig{
			DefaultMode: "install",
		},
		UI: UIConfig{
			Theme:      "catppuccin-mocha",
			BorderType: "rounded",
		},
		Commands: CommandConfig{
			AurHelper:    "paru",
			InstallFlags: "",
			RemoveFlags:  "-Rns",
			CacheTool:    "paccache",
		},
		Advanced: AdvancedConfig{
			DebounceMs: 150,
			CacheDir:   "",
		},
		Keys: KeyConfig{
			Quit:          []string{"q", "ctrl+c"},
			InstallMode:   []string{"i", "alt+2"},
			RemoveMode:    []string{"r", "alt+4"},
			UpdateMode:    []string{"u", "alt+3"},
			DashboardMode: []string{"d", "alt+1"},
			Search:        "/",
			Mark:          "tab",
			Selective:     "s",
			Settings:      ",",
			Confirm:       "enter",
			Cancel:        "esc",
		},
		Logging: LogConfig{
			Level: "info",
		},
	}
}

// LoadConfig resolves the config path, ensures it exists, and parses it
func LoadConfig() (Config, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return DefaultConfig(), err
	}

	fullDir := filepath.Join(configDir, defaultConfigDir)
	configPath := filepath.Join(fullDir, defaultConfigFile)

	// Validate that the path is within the expected config directory (prevent path traversal)
	cleanPath := filepath.Clean(configPath)
	if !filepath.IsAbs(cleanPath) {
		return DefaultConfig(), fmt.Errorf("config path must be absolute")
	}

	// Ensure directory exists with restrictive permissions (0700)
	if _, err := os.Stat(fullDir); os.IsNotExist(err) {
		if err := os.MkdirAll(fullDir, 0700); err != nil {
			return DefaultConfig(), err
		}
	}

	// Ensure config file exists, if not write default (use Lstat so symlinks are not overwritten)
	lfi, err := os.Lstat(cleanPath)
	if os.IsNotExist(err) {
		cfg := DefaultConfig()
		if err := saveConfig(cleanPath, cfg); err != nil {
			return cfg, nil // Return default even if save fails
		}
		return cfg, nil
	}
	if err != nil {
		return DefaultConfig(), err
	}
	if !lfi.Mode().IsRegular() {
		return DefaultConfig(), fmt.Errorf("config file must be a regular file")
	}

	// Read and parse using the cleaned path, rejecting symlinks, non-regular files, and oversized files
	f, err := os.OpenFile(cleanPath, os.O_RDONLY|syscall.O_NOFOLLOW, 0) // #nosec G304 - path is constructed from trusted os.UserConfigDir()
	if err != nil {
		return DefaultConfig(), err
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		return DefaultConfig(), err
	}
	if !fi.Mode().IsRegular() {
		return DefaultConfig(), fmt.Errorf("config file must be a regular file")
	}
	if fi.Size() > maxConfigFileSize {
		return DefaultConfig(), fmt.Errorf("config file exceeds maximum allowed size (%d bytes)", maxConfigFileSize)
	}

	data, err := io.ReadAll(io.LimitReader(f, maxConfigFileSize+1))
	if err != nil {
		return DefaultConfig(), err
	}
	if len(data) > maxConfigFileSize {
		return DefaultConfig(), fmt.Errorf("config file exceeds maximum allowed size (%d bytes)", maxConfigFileSize)
	}

	cfg := DefaultConfig()
	if err := toml.Unmarshal(data, &cfg); err != nil {
		// Log to file if possible (logger may not be initialized yet)
		LogError("CONFIG", "Failed to parse config file: %v", err)
		return DefaultConfig(), fmt.Errorf("failed to parse config file: %w", err)
	}

	ValidateConfig(&cfg)
	LogDebug("CONFIG", "Configuration loaded from %s", cleanPath)
	return cfg, nil
}

// ValidateConfig ensures the configuration values are supported and safe.
func ValidateConfig(c *Config) {
	def := DefaultConfig()

	helper := strings.ToLower(strings.TrimSpace(c.Commands.AurHelper))
	if !IsSupportedAurHelper(helper) {
		LogWarn("CONFIG", "Unsupported AUR helper '%s'. Resetting to 'paru'.", c.Commands.AurHelper)
		c.Commands.AurHelper = "paru"
	} else {
		c.Commands.AurHelper = helper
	}

	// Validate CacheTool - only allow known safe tools
	tool := strings.TrimSpace(c.Commands.CacheTool)
	if tool != "paccache" {
		if tool != "" {
			LogWarn("CONFIG", "Unsupported cache tool '%s'. Resetting to 'paccache'.", c.Commands.CacheTool)
		}
		c.Commands.CacheTool = "paccache"
	} else {
		c.Commands.CacheTool = tool
	}

	// Validate install and remove flags against allowlist (S-04)
	c.Commands.InstallFlags = validateInstallFlags(c.Commands.InstallFlags)
	c.Commands.RemoveFlags = validateRemoveFlags(c.Commands.RemoveFlags)

	// Validate Startup.DefaultMode
	defaultMode := strings.ToLower(strings.TrimSpace(c.Startup.DefaultMode))
	switch defaultMode {
	case "dashboard", "install", "remove", "update":
		c.Startup.DefaultMode = defaultMode
	case "dash":
		c.Startup.DefaultMode = "dashboard"
	default:
		if defaultMode != "" {
			LogWarn("CONFIG", "Unsupported default mode '%s'. Resetting to 'install'.", c.Startup.DefaultMode)
		}
		c.Startup.DefaultMode = "install"
	}

	// Validate UI.BorderType
	borderType := strings.ToLower(strings.TrimSpace(c.UI.BorderType))
	switch borderType {
	case "rounded", "normal", "thick", "double":
		c.UI.BorderType = borderType
	default:
		if borderType != "" {
			LogWarn("CONFIG", "Unsupported border type '%s'. Resetting to 'rounded'.", c.UI.BorderType)
		}
		c.UI.BorderType = "rounded"
	}

	// Guard DebounceMs
	if c.Advanced.DebounceMs <= 0 {
		c.Advanced.DebounceMs = 150
	} else if c.Advanced.DebounceMs > maxDebounceMs {
		LogWarn("CONFIG", "DebounceMs %d exceeds maximum (%d). Clamping.", c.Advanced.DebounceMs, maxDebounceMs)
		c.Advanced.DebounceMs = maxDebounceMs
	}

	// Clean and validate CacheDir if provided (S-08)
	if c.Advanced.CacheDir != "" {
		resolved, ok := resolveAllowedCacheDir(c.Advanced.CacheDir)
		if !ok {
			LogWarn("CONFIG", "Cache directory '%s' is not in allowed cache roots. Resetting to default.", c.Advanced.CacheDir)
			c.Advanced.CacheDir = ""
		} else {
			c.Advanced.CacheDir = resolved
		}
	}

	// Validate log level
	validLevels := map[string]bool{"off": true, "error": true, "warn": true, "info": true, "debug": true, "verbose": true}
	level := strings.ToLower(strings.TrimSpace(c.Logging.Level))
	if level == "" {
		c.Logging.Level = "info"
	} else if !validLevels[level] {
		LogWarn("CONFIG", "Unknown log level '%s'. Resetting to 'info'.", c.Logging.Level)
		c.Logging.Level = "info"
	} else {
		c.Logging.Level = level
	}

	// Ensure critical keybindings are present
	if len(c.Keys.Quit) == 0 {
		c.Keys.Quit = def.Keys.Quit
	}
	if len(c.Keys.Cancel) == 0 {
		c.Keys.Cancel = def.Keys.Cancel
	}
	if len(c.Keys.Confirm) == 0 {
		c.Keys.Confirm = def.Keys.Confirm
	}
	if len(c.Keys.Search) == 0 {
		c.Keys.Search = def.Keys.Search
	}
}

// isBroadSystemDir reports whether cleanPath is root or an overly broad system/home directory.
func isBroadSystemDir(cleanPath string) bool {
	switch cleanPath {
	case "/", "/var", "/var/cache", "/etc", "/usr", "/bin", "/sbin", "/lib", "/lib64",
		"/opt", "/home", "/root", "/tmp", "/dev", "/proc", "/sys", "/run", "/boot", "/srv", "/mnt":
		return true
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" && cleanPath == filepath.Clean(home) {
		return true
	}
	return false
}

// isPathWithinRoot reports whether target is equal to root or nested strictly inside root.
func isPathWithinRoot(target, root string) bool {
	cleanTarget := filepath.Clean(target)
	cleanRoot := filepath.Clean(root)
	if !filepath.IsAbs(cleanTarget) || !filepath.IsAbs(cleanRoot) {
		return false
	}
	if cleanTarget == cleanRoot {
		return true
	}
	return strings.HasPrefix(cleanTarget, cleanRoot+string(filepath.Separator))
}

// evalPathWithFallback resolves symlinks for path. If path does not yet exist, it resolves
// the nearest existing ancestor and appends the missing tail. If path itself is a symlink,
// or an existing path resolves to a different location, it returns (resolved, false, nil)
// so callers can reject symlink escapes.
func evalPathWithFallback(cleaned string) (string, bool, error) {
	if fi, err := os.Lstat(cleaned); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			return "", true, nil
		}
		resolved, err := filepath.EvalSymlinks(cleaned)
		if err != nil {
			return "", false, err
		}
		return resolved, resolved != cleaned, nil
	} else if !os.IsNotExist(err) {
		return "", false, err
	}

	// Walk up to the nearest existing ancestor
	cur := cleaned
	var tail []string
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return cleaned, false, nil
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
		fi, err := os.Lstat(cur)
		if err == nil {
			if fi.Mode()&os.ModeSymlink != 0 {
				return "", true, nil
			}
			resolvedAncestor, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return "", false, err
			}
			hasSymlink := resolvedAncestor != cur
			joined := filepath.Join(append([]string{resolvedAncestor}, tail...)...)
			return joined, hasSymlink, nil
		}
		if !os.IsNotExist(err) {
			return "", false, err
		}
	}
}

// isAllowedXDGCache checks that XDG_CACHE_HOME is absolute and not overly broad.
func isAllowedXDGCache(xdgCache string) (string, bool) {
	if xdgCache == "" {
		return "", false
	}
	cleanXDG := filepath.Clean(xdgCache)
	if !filepath.IsAbs(cleanXDG) || isBroadSystemDir(cleanXDG) {
		return "", false
	}
	resolved, _, err := evalPathWithFallback(cleanXDG)
	if err != nil || isBroadSystemDir(resolved) {
		return "", false
	}
	return resolved, true
}

// resolveAllowedCacheDir validates that raw is an absolute, non-symlink path within allowed cache roots.
func resolveAllowedCacheDir(raw string) (string, bool) {
	if raw == "" {
		return "", false
	}
	cleaned := filepath.Clean(raw)
	if !filepath.IsAbs(cleaned) || isBroadSystemDir(cleaned) {
		return "", false
	}

	resolved, hasSymlink, err := evalPathWithFallback(cleaned)
	if err != nil || hasSymlink || isBroadSystemDir(resolved) {
		return "", false
	}

	// 1. System pacman cache root
	if isPathWithinRoot(resolved, "/var/cache/pacman/pkg") {
		return resolved, true
	}

	// 2. User XDG cache root (validated to be absolute and not overly broad)
	if xdgResolved, ok := isAllowedXDGCache(os.Getenv("XDG_CACHE_HOME")); ok {
		if isPathWithinRoot(resolved, xdgResolved) {
			return resolved, true
		}
	}

	// 3. User ~/.cache root
	if home, err := os.UserHomeDir(); err == nil && home != "" && filepath.IsAbs(home) {
		dotCache := filepath.Join(home, ".cache")
		dotCacheResolved, _, err := evalPathWithFallback(dotCache)
		if err == nil && !isBroadSystemDir(dotCacheResolved) && isPathWithinRoot(resolved, dotCacheResolved) {
			return resolved, true
		}
	}

	return "", false
}

// resolveAllowedUserCacheDir validates that raw is an absolute, non-symlink path within allowed
// user-writable cache roots (XDG_CACHE_HOME or ~/.cache), excluding the system pacman cache.
func resolveAllowedUserCacheDir(raw string) (string, bool) {
	resolved, ok := resolveAllowedCacheDir(raw)
	if !ok {
		return "", false
	}
	if isPathWithinRoot(resolved, "/var/cache/pacman/pkg") {
		return "", false
	}
	return resolved, true
}

func saveConfig(path string, cfg Config) error {
	data, err := toml.Marshal(cfg)
	if err != nil {
		return err
	}

	dir := filepath.Dir(path)
	tmpFile, err := os.CreateTemp(dir, "config-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmpFile.Name()
	defer func() {
		_ = os.Remove(tmpName)
	}()

	if err := tmpFile.Chmod(0600); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// NewKeyMap creates a KeyMap from the configuration
func NewKeyMap(k KeyConfig) KeyMap {
	return KeyMap{
		Quit:          newBinding("quit", k.Quit...),
		InstallMode:   newBinding("install mode", k.InstallMode...),
		RemoveMode:    newBinding("remove mode", k.RemoveMode...),
		UpdateMode:    newBinding("update mode", k.UpdateMode...),
		DashboardMode: newBinding("dashboard mode", k.DashboardMode...),
		Search:        newBinding("search", k.Search),
		Mark:          newBinding("mark", k.Mark),
		Selective:     newBinding("selective", k.Selective),
		Settings:      newBinding("settings", k.Settings),
		Confirm:       newBinding("confirm", k.Confirm),
		Cancel:        newBinding("cancel", k.Cancel),
	}
}

func newBinding(help string, keys ...string) key.Binding {
	return key.NewBinding(
		key.WithKeys(keys...),
		key.WithHelp("", help),
	)
}

// TokenizeFlags safely splits a flag string into a slice of strings
// Simple implementation using strings.Fields, could be improved with shlex if needed
func TokenizeFlags(flags string) []string {
	if strings.TrimSpace(flags) == "" {
		return nil
	}
	return strings.Fields(flags)
}

var allowedInstallFlags = map[string]bool{
	"--noconfirm":     true,
	"--needed":        true,
	"--asdeps":        true,
	"--asexplicit":    true,
	"--noprogressbar": true,
	"--quiet":         true,
	"-q":              true,
	"--debug":         true,
	"--clean":         true,
	"--rebuild":       true,
	"--redownload":    true,
	"--sudoloop":      true,
	"--nodiffmenu":    true,
	"--noeditmenu":    true,
	"--noupgrademenu": true,
	"--removemake":    true,
	"--topdown":       true,
	"--bottomup":      true,
}

var allowedRemoveFlags = map[string]bool{
	"--noconfirm":     true,
	"--nosave":        true,
	"-n":              true,
	"--recursive":     true,
	"-s":              true,
	"--unneeded":      true,
	"-u":              true,
	"--cascade":       true,
	"-c":              true,
	"--noprogressbar": true,
	"--quiet":         true,
	"-q":              true,
}

func isAllowedInstallFlag(token string) bool {
	return allowedInstallFlags[token]
}

func isAllowedRemoveFlag(token string) bool {
	if allowedRemoveFlags[token] {
		return true
	}
	if strings.HasPrefix(token, "-R") {
		rest := token[2:]
		if len(rest) == 0 {
			return true // bare -R
		}
		for _, r := range rest {
			if r != 'n' && r != 's' && r != 'c' && r != 'u' {
				return false
			}
		}
		return true
	}
	return false
}

func validateInstallFlags(raw string) string {
	tokens := TokenizeFlags(raw)
	if len(tokens) == 0 {
		return ""
	}
	var validTokens []string
	for _, tok := range tokens {
		if isAllowedInstallFlag(tok) {
			validTokens = append(validTokens, tok)
		} else {
			LogWarn("CONFIG", "Disallowed install flag '%s'. Stripping.", tok)
		}
	}
	return strings.Join(validTokens, " ")
}

func validateRemoveFlags(raw string) string {
	tokens := TokenizeFlags(raw)
	if len(tokens) == 0 {
		return "-Rns"
	}
	var validTokens []string
	for _, tok := range tokens {
		if isAllowedRemoveFlag(tok) {
			validTokens = append(validTokens, tok)
		} else {
			LogWarn("CONFIG", "Disallowed remove flag '%s'. Stripping.", tok)
		}
	}
	if len(validTokens) == 0 {
		return "-Rns"
	}
	hasAction := false
	for _, tok := range validTokens {
		if strings.HasPrefix(tok, "-R") {
			hasAction = true
			break
		}
	}
	if !hasAction {
		validTokens = append([]string{"-R"}, validTokens...)
	}
	return strings.Join(validTokens, " ")
}
