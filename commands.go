package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

const defaultPacmanCachePath = "/var/cache/pacman/pkg"

// debouncePackageDetails returns a command that waits for the debounce duration
// then sends a tick message to trigger the actual fetch
func debouncePackageDetails(m *model, pkgName string) tea.Cmd {
	duration := time.Duration(m.config.Advanced.DebounceMs) * time.Millisecond
	return tea.Tick(duration, func(t time.Time) tea.Msg {
		return debounceTickMsg{packageName: pkgName}
	})
}

// BuildAURCommand constructs the full command slice for the configured AUR helper.
// It defensively clamps install/remove flags even if the caller did not run ValidateConfig.
func BuildAURCommand(c *Config, action string, args ...string) []string {
	var helper, installFlags, removeFlags string
	if c != nil {
		helper = c.Commands.AurHelper
		installFlags = c.Commands.InstallFlags
		removeFlags = c.Commands.RemoveFlags
	}
	driver := GetAurDriver(helper)
	flags := ""
	if action == "install" {
		flags = validateInstallFlags(installFlags)
	} else if action == "remove" {
		flags = validateRemoveFlags(removeFlags)
	}
	return driver.BuildCommand(action, flags, args...)
}

func getPackageDetails(m *model, pkg Package) tea.Cmd {
	// Snapshot config, context, and runner on the Update goroutine to avoid data races.
	cfg := m.config
	parentCtx := m.getContext()
	activeRunner := m.getRunner()
	driver := GetAurDriver(cfg.Commands.AurHelper)
	helperName := driver.Name()
	target := m.packageKey(pkg)
	install := m.mode == modeInstall

	return func() tea.Msg {
		if !isValidPackageName(pkg.Name) || (install && pkg.Source != "" && !isValidRepoName(pkg.Source)) {
			return packageDetailsMsg{details: "Invalid package name", packageName: target, err: fmt.Errorf("invalid package name: %s", pkg.Name)}
		}

		// Use -Qi for purely local lookup if we explicitly want installed version dash.
		// However, for updates/installs, we want -Si (remote dash).
		// We execute this with a timeout to prevent UI freezes on slow networks during rapid scrolling.
		arg := "-Si"
		if !install && pkg.Installed && pkg.Source == "unknown" {
			// Only fallback to Qi if it's an orphaned/unknown local package
			arg = "-Qi"
		}

		args := []string{"--noconfirm", arg, "--", target}
		ctx, cancel := context.WithTimeout(parentCtx, 5*time.Second)
		defer cancel()
		out, err := activeRunner.RunContext(ctx, helperName, args...)
		if err != nil {
			return packageDetailsMsg{details: "Failed to get package details", packageName: target, err: err}
		}

		return packageDetailsMsg{details: sanitizeUntrusted(string(out)), packageName: target}
	}
}

// checkDependencies verifies that all required external commands are available
func checkDependencies() error {
	requiredCommands := []struct {
		name     string
		desc     string
		required bool
	}{
		{"pacman", "system package manager", true},
		{"fzf", "fuzzy finder", true},
		{"paccache", "cache management tool (pacman-contrib)", true},
	}

	var missing []string
	for _, cmd := range requiredCommands {
		if _, err := exec.LookPath(cmd.name); err != nil {
			if cmd.required {
				missing = append(missing, fmt.Sprintf("%s (%s)", cmd.name, cmd.desc))
			}
		}
	}

	// We don't check for aur_helper here yet because config is not loaded,
	// main.go handles it by checking standard ones or we can check later.
	// For now, let's keep it simple.

	if len(missing) > 0 {
		return fmt.Errorf("missing required dependencies:\n  %s", strings.Join(missing, "\n  "))
	}
	return nil
}

// executePackageOperationInTerminal runs the AUR helper interactively for a package operation.
func executePackageOperationInTerminal(m *model, op confirmationType, action string, packages []string) tea.Cmd {
	validate := isValidPackageName
	if op == confirmInstall {
		validate = isValidInstallTarget
	}
	var validNames []string
	for _, target := range packages {
		if validate(target) {
			validNames = append(validNames, target)
		}
	}
	LogCommand(action, validNames)

	if len(validNames) == 0 {
		LogError("CMD", "%s operation aborted: no valid package names from %v", action, packages)
		return func() tea.Msg {
			return execCompleteMsg{operation: op, packages: packages, err: fmt.Errorf("no valid package names")}
		}
	}

	args := BuildAURCommand(&m.config, action, validNames...)
	LogDebug("CMD", "Executing: %s", strings.Join(args, " "))

	return m.getRunner().Interactive(func(err error) tea.Msg {
		LogCommandResult(action, err == nil, err)
		return execCompleteMsg{operation: op, packages: validNames, err: err}
	}, args[0], args[1:]...)
}

// executeInstallInTerminal runs the AUR helper interactively using tea.ExecProcess
func executeInstallInTerminal(m *model, packages []string) tea.Cmd {
	return executePackageOperationInTerminal(m, confirmInstall, "install", packages)
}

// executeRemoveInTerminal runs the AUR helper interactively using tea.ExecProcess
func executeRemoveInTerminal(m *model, packages []string) tea.Cmd {
	return executePackageOperationInTerminal(m, confirmRemove, "remove", packages)
}

// executeUpdateInTerminal runs the AUR helper interactively using tea.ExecProcess
func executeUpdateInTerminal(m *model) tea.Cmd {
	LogInfo("CMD", "Starting full system update")
	args := BuildAURCommand(&m.config, "full-update")
	LogDebug("CMD", "Executing: %s", strings.Join(args, " "))

	return m.getRunner().Interactive(func(err error) tea.Msg {
		LogCommandResult("full-update", err == nil, err)
		return execCompleteMsg{operation: confirmUpdate, err: err}
	}, args[0], args[1:]...)
}

// executeCleanCache cleans both pacman and AUR helper caches.
// It executes commands directly instead of using a shell string to prevent injection.
func executeCleanCache(m *model, op confirmationType, keep int, removed bool) tea.Cmd {
	if keep < 0 {
		keep = 0
	}
	LogCacheOperation(fmt.Sprintf("keep=%d, removed=%v", keep, removed), "calculating")

	// Self-defend: always enforce paccache regardless of config state.
	const cacheTool = "paccache"

	cfg := m.config
	activeRunner := m.getRunner()
	aurCache, err := GetAURCacheDir(&cfg)
	if err != nil {
		LogWarn("CACHE", "Failed to resolve AUR cache directory: %v", err)
	}

	var args []string
	if removed {
		args = append(args, "-u")
	}
	args = append(args, "-k", fmt.Sprintf("%d", keep))

	// System cache cleaning command
	sysArgs := append([]string{"-r"}, args...)

	return activeRunner.Interactive(func(err error) tea.Msg {
		if err != nil {
			return execCompleteMsg{operation: op, err: err}
		}

		var aurErrs []error
		// If system cache cleaning succeeded, try to clean AUR cache if it exists
		if aurCache != "" {
			if _, statErr := os.Stat(aurCache); statErr == nil {
				// We need to clean each subdirectory in AUR cache (e.g. ~/.cache/paru/clone/pkgname)
				entries, readErr := os.ReadDir(aurCache)
				if readErr != nil {
					aurErrs = append(aurErrs, fmt.Errorf("read AUR cache %s: %w", aurCache, readErr))
				} else {
					for _, entry := range entries {
						if entry.IsDir() {
							pkgPath := filepath.Join(aurCache, entry.Name())
							cleanArgs := append([]string{"-q", "-r", "-c", pkgPath}, args...)
							if out, runErr := activeRunner.Run(cacheTool, cleanArgs...); runErr != nil {
								msg := strings.TrimSpace(string(out))
								if msg != "" {
									aurErrs = append(aurErrs, fmt.Errorf("clean AUR cache %s: %w (%s)", entry.Name(), runErr, msg))
								} else {
									aurErrs = append(aurErrs, fmt.Errorf("clean AUR cache %s: %w", entry.Name(), runErr))
								}
							}
						}
					}
				}
			} else if !os.IsNotExist(statErr) {
				aurErrs = append(aurErrs, fmt.Errorf("stat AUR cache %s: %w", aurCache, statErr))
			}
		}

		return execCompleteMsg{operation: op, err: errors.Join(aurErrs...)}
	}, "sudo", append([]string{cacheTool}, sysArgs...)...)
}

// matchesSelectedPackageArchive checks whether filename is a package archive whose base name is in toDelete.
func matchesSelectedPackageArchive(name string, toDelete map[string]bool) bool {
	if !strings.HasSuffix(name, ".pkg.tar.zst") && !strings.HasSuffix(name, ".pkg.tar.xz") {
		return false
	}
	parts := strings.Split(name, "-")
	if len(parts) <= 3 {
		return false
	}
	baseName := strings.Join(parts[:len(parts)-3], "-")
	return toDelete[baseName]
}

// removeAURCacheFiles deletes verified regular files under aurRoot using os.OpenRoot so symlinks cannot escape.
func removeAURCacheFiles(aurRoot string, relFiles []string) error {
	if len(relFiles) == 0 {
		return nil
	}
	root, err := os.OpenRoot(aurRoot)
	if err != nil {
		return fmt.Errorf("open AUR cache root %s: %w", aurRoot, err)
	}
	defer root.Close()

	var errs []error
	for _, rel := range relFiles {
		fi, err := root.Lstat(rel)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			errs = append(errs, fmt.Errorf("stat AUR cache file %s: %w", rel, err))
			continue
		}
		if !fi.Mode().IsRegular() {
			errs = append(errs, fmt.Errorf("refusing to remove non-regular AUR cache path %s", rel))
			continue
		}
		if err := root.Remove(rel); err != nil && !os.IsNotExist(err) {
			errs = append(errs, fmt.Errorf("remove AUR cache file %s: %w", rel, err))
		}
	}
	return errors.Join(errs...)
}

// executeSelectiveClean specifically deletes selected cache files.
// AUR cache files are deleted unprivileged via os.OpenRoot/root.Remove so user-writable paths
// are never passed to sudo. Only verified regular files directly under /var/cache/pacman/pkg/
// are passed to `sudo rm -f --`.
func executeSelectiveClean(m *model, packages []string, pacmanCachePath string, aurCachePath string) tea.Cmd {
	return executeSelectiveCleanWithRoot(m, packages, pacmanCachePath, defaultPacmanCachePath, aurCachePath)
}

func executeSelectiveCleanWithRoot(m *model, packages []string, pacmanCachePath string, allowedPacmanRoot string, aurCachePath string) tea.Cmd {
	if len(packages) == 0 {
		return func() tea.Msg {
			return execCompleteMsg{operation: confirmCleanSelective, err: fmt.Errorf("no packages selected")}
		}
	}

	toDelete := make(map[string]bool)
	for _, p := range packages {
		if isValidPackageName(p) {
			toDelete[p] = true
		}
	}
	if len(toDelete) == 0 {
		return func() tea.Msg {
			return execCompleteMsg{operation: confirmCleanSelective, err: fmt.Errorf("no valid package names selected")}
		}
	}

	var pacmanFiles []string
	var aurRelFiles []string
	var resolvedAurRoot string

	// 1. Re-validate pacmanCachePath and collect regular files directly under allowedPacmanRoot.
	cleanAllowedPacman := filepath.Clean(allowedPacmanRoot)
	if pacmanCachePath != "" && filepath.IsAbs(cleanAllowedPacman) {
		cleanPacman := filepath.Clean(pacmanCachePath)
		if filepath.IsAbs(cleanPacman) {
			if resolvedPacman, hasSymlink, err := evalPathWithFallback(cleanPacman); err == nil && !hasSymlink && resolvedPacman == cleanAllowedPacman {
				if entries, err := os.ReadDir(resolvedPacman); err == nil {
					for _, entry := range entries {
						if entry.IsDir() || !entry.Type().IsRegular() {
							continue
						}
						name := entry.Name()
						if !matchesSelectedPackageArchive(name, toDelete) {
							continue
						}
						fullPath := filepath.Clean(filepath.Join(resolvedPacman, name))
						if filepath.Dir(fullPath) != cleanAllowedPacman {
							continue
						}
						if fi, err := os.Lstat(fullPath); err == nil && fi.Mode().IsRegular() {
							pacmanFiles = append(pacmanFiles, fullPath)
						}
					}
				}
			}
		}
	}

	// 2. Re-validate aurCachePath (must be within allowed user cache roots, never system pacman cache)
	// and collect regular file paths relative to resolvedAurRoot.
	if aurCachePath != "" {
		if resolved, ok := resolveAllowedUserCacheDir(aurCachePath); ok {
			resolvedAurRoot = resolved
			_ = filepath.WalkDir(resolvedAurRoot, func(path string, d os.DirEntry, err error) error {
				if err != nil || d.IsDir() || !d.Type().IsRegular() {
					return nil
				}
				if !matchesSelectedPackageArchive(d.Name(), toDelete) {
					return nil
				}
				fi, err := os.Lstat(path)
				if err != nil || !fi.Mode().IsRegular() {
					return nil
				}
				rel, err := filepath.Rel(resolvedAurRoot, path)
				if err != nil || rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." {
					return nil
				}
				aurRelFiles = append(aurRelFiles, rel)
				return nil
			})
		}
	}

	if len(pacmanFiles) == 0 && len(aurRelFiles) == 0 {
		return func() tea.Msg {
			return execCompleteMsg{operation: confirmCleanSelective, err: fmt.Errorf("no matching cache files found")}
		}
	}

	// 3. If only AUR files matched, remove them unprivileged without invoking sudo.
	if len(pacmanFiles) == 0 {
		return func() tea.Msg {
			return execCompleteMsg{operation: confirmCleanSelective, err: removeAURCacheFiles(resolvedAurRoot, aurRelFiles)}
		}
	}

	// 4. For pacman files, invoke sudo ONLY for verified pacman files, then remove AUR files unprivileged.
	execArgs := append([]string{"rm", "-f", "--"}, pacmanFiles...)
	return m.getRunner().Interactive(func(err error) tea.Msg {
		if err != nil {
			return execCompleteMsg{operation: confirmCleanSelective, err: err}
		}
		return execCompleteMsg{operation: confirmCleanSelective, err: removeAURCacheFiles(resolvedAurRoot, aurRelFiles)}
	}, "sudo", execArgs...)
}

// executeRemoveOrphansInTerminal runs the AUR helper interactively using tea.ExecProcess
func executeRemoveOrphansInTerminal(m *model, orphans []string) tea.Cmd {
	return executePackageOperationInTerminal(m, confirmRemoveOrphans, "remove", orphans)
}

// executeSelectiveUpdateInTerminal runs the AUR helper interactively using tea.ExecProcess
func executeSelectiveUpdateInTerminal(m *model, packages []string) tea.Cmd {
	return executePackageOperationInTerminal(m, confirmSelectiveUpdate, "install", packages)
}

// syncRepositoriesInTerminal runs the AUR helper interactively to sync databases
func syncRepositoriesInTerminal(m *model) tea.Cmd {
	LogInfo("CMD", "Syncing package databases")
	args := BuildAURCommand(&m.config, "sync")
	LogDebug("CMD", "Executing: %s", strings.Join(args, " "))

	return m.getRunner().Interactive(func(err error) tea.Msg {
		LogCommandResult("sync", err == nil, err)
		return syncRepositoriesMsg{err: err}
	}, args[0], args[1:]...)
}
