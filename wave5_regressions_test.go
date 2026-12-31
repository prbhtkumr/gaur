package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func TestWave5_RefreshAllPerDomainLoading(t *testing.T) {
	m := testModel(t, modeInstall, DefaultConfig())
	cmd := m.refreshAll()
	if cmd == nil {
		t.Fatal("expected refreshAll to return batch command")
	}
	if !m.loading || !m.loadingDashboard || !m.loadingRepo || !m.loadingInstalled || !m.loadingUpdates {
		t.Fatalf("expected all domain loading flags true after refreshAll, got loading=%v dash=%v repo=%v inst=%v upd=%v",
			m.loading, m.loadingDashboard, m.loadingRepo, m.loadingInstalled, m.loadingUpdates)
	}

	// Non-active domain completions must not drop the spinner for modeInstall.
	for _, msg := range []tea.Msg{
		dashboardMsg{data: DashboardData{}},
		installedPackagesMsg{packages: []Package{}},
		updateCheckMsg{packages: []Package{}},
	} {
		res, _ := m.Update(msg)
		m = res.(*model)
		if !m.loading {
			t.Fatalf("expected m.loading to stay true after %T while repo packages still loading", msg)
		}
	}

	// Active domain completion drops m.loading.
	res, _ := m.Update(repoPackagesMsg{packages: []Package{}})
	m = res.(*model)
	if m.loading {
		t.Fatal("expected m.loading to become false once repoPackagesMsg completes in modeInstall")
	}

	// Verify active-mode tracking across switchToMode when only one domain is still loading.
	m.loadingDashboard = false
	m.loadingRepo = false
	m.loadingInstalled = true
	m.loadingUpdates = false
	m.mode = modeDashboard
	m.syncLoadingState()
	if m.loading {
		t.Fatal("expected dashboard loading=false when only installed is loading")
	}
	m.mode = modeRemove
	m.syncLoadingState()
	if !m.loading {
		t.Fatal("expected remove loading=true when installed is still loading")
	}
}

func TestWave5_AsyncSelectiveFilteringAndStaleID(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode viewMode
	}{
		{name: "modeUpdateSelective", mode: modeUpdateSelective},
		{name: "modeCacheSelective", mode: modeCacheSelective},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := testModel(t, tc.mode, DefaultConfig())
			m.runner = &MockCommandRunner{
				RunWithInputContextFunc: func(ctx context.Context, input, name string, args ...string) ([]byte, error) {
					time.Sleep(150 * time.Millisecond)
					return []byte("0\tpkg-a\n"), nil
				},
			}
			if tc.mode == modeUpdateSelective {
				m.updatableAll = []Package{{Name: "pkg-a", Source: "extra"}, {Name: "pkg-b", Source: "core"}}
			} else {
				m.dashboard.AllCacheHogs = []PackageSize{{Name: "pkg-a", SizeBytes: 10}, {Name: "pkg-b", SizeBytes: 20}}
			}
			m.filtered = []Package{{Name: "pkg-a"}, {Name: "pkg-b"}}
			m.selectedIndex = 1
			m.textInput.SetValue("pkg")

			start := time.Now()
			cmd := m.performFiltering()
			if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
				t.Fatalf("performFiltering blocked for %s; expected async tea.Cmd", elapsed)
			}
			if cmd == nil {
				t.Fatal("expected async filter cmd")
			}

			// Issue a newer request for the exact same query; older result must be dropped.
			staleCmd := cmd
			freshCmd := m.performFiltering()
			if freshCmd == nil {
				t.Fatal("expected second async filter cmd")
			}

			staleMsg := staleCmd().(filterResultMsg)
			if staleMsg.id == 0 {
				t.Fatal("expected non-zero filter request ID")
			}
			m.filtered = []Package{{Name: "keep-me"}}
			res, _ := m.Update(staleMsg)
			m = res.(*model)
			if len(m.filtered) != 1 || m.filtered[0].Name != "keep-me" {
				t.Fatalf("stale same-query filterResultMsg overwrote state: %+v", m.filtered)
			}

			// Delivering the fresh result updates filtered and clamps selectedIndex cleanly.
			m.selectedIndex = 5
			freshMsg := freshCmd().(filterResultMsg)
			res, _ = m.Update(freshMsg)
			m = res.(*model)
			if len(m.filtered) != 1 || m.filtered[0].Name != "pkg-a" {
				t.Fatalf("expected fresh result [pkg-a], got %+v", m.filtered)
			}
			if m.selectedIndex != 0 {
				t.Fatalf("expected selectedIndex clamped to 0, got %d", m.selectedIndex)
			}
		})
	}
}

func TestWave5_DashboardMsgCacheSelectiveAsyncFilter(t *testing.T) {
	m := testModel(t, modeCacheSelective, DefaultConfig())
	m.textInput.SetValue("pkg")
	m.runner = &MockCommandRunner{
		RunWithInputContextFunc: func(ctx context.Context, input, name string, args ...string) ([]byte, error) {
			time.Sleep(150 * time.Millisecond)
			return []byte("0\tpkg-one\n"), nil
		},
	}

	start := time.Now()
	res, cmd := m.Update(dashboardMsg{data: DashboardData{
		AllCacheHogs: []PackageSize{{Name: "pkg-one", SizeBytes: 100}},
	}})
	m = res.(*model)
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("dashboardMsg blocked for %s; expected async filter cmd", elapsed)
	}
	if cmd == nil {
		t.Fatal("expected async filter cmd from dashboardMsg in modeCacheSelective")
	}
	res, _ = m.Update(cmd())
	m = res.(*model)
	if len(m.filtered) != 1 || m.filtered[0].Name != "pkg-one" {
		t.Fatalf("expected filtered=[pkg-one], got %+v", m.filtered)
	}
}

func TestWave5_ParseInstalledPackagesContextCancelAndWarn(t *testing.T) {
	output := "Name: demo\nVersion: 1.0\nDescription: test\n\n"

	for _, flag := range []string{"-Qm", "-Qe", "-Qdt"} {
		t.Run("cancel_"+flag, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			mock := &MockCommandRunner{
				RunContextFunc: func(_ context.Context, name string, args ...string) ([]byte, error) {
					if len(args) > 0 && args[0] == "-Sl" {
						return []byte("extra demo 1.0 [installed]\n"), nil
					}
					if len(args) > 0 && args[0] == flag {
						cancel()
						return nil, context.Canceled
					}
					return nil, nil
				},
			}
			pkgs, err := parseInstalledPackagesWithContext(ctx, output, mock)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("flag %s: expected context.Canceled, got pkgs=%+v err=%v", flag, pkgs, err)
			}
		})
	}

	t.Run("non_cancel_error_preserves_packages", func(t *testing.T) {
		mock := &MockCommandRunner{
			RunContextFunc: func(_ context.Context, name string, args ...string) ([]byte, error) {
				if len(args) > 0 && args[0] == "-Sl" {
					return []byte("extra demo 1.0 [installed]\n"), nil
				}
				return nil, errors.New("temporary failure")
			},
		}
		pkgs, err := parseInstalledPackagesWithContext(context.Background(), output, mock)
		if err != nil {
			t.Fatalf("unexpected error on non-cancel failure: %v", err)
		}
		if len(pkgs) != 1 || pkgs[0].Name != "demo" {
			t.Fatalf("expected parsed package demo, got %+v", pkgs)
		}
	})
}

func TestWave5_SelectiveCleanErrorClearsSelectionAndRefreshes(t *testing.T) {
	m := testModel(t, modeCacheSelective, DefaultConfig())
	m.loading = false
	m.loadingDashboard = false
	m.loadingRepo = false
	m.loadingInstalled = false
	m.loadingUpdates = false
	m.markedPackages = map[string]bool{"pkg1": true}
	m.selectionPanelFocused = true
	m.selectionPanelIndex = 0
	m.cacheToFree = 4096

	res, cmd := m.Update(execCompleteMsg{
		operation: confirmCleanSelective,
		err:       errors.New("partial AUR clean failure"),
	})
	m = res.(*model)

	if !m.showErrorOverlay {
		t.Fatal("expected error overlay to remain visible on selective clean failure")
	}
	if len(m.markedPackages) != 0 {
		t.Fatalf("expected markedPackages cleared, got %v", m.markedPackages)
	}
	if m.cacheToFree != 0 {
		t.Fatalf("expected cacheToFree reset to 0, got %d", m.cacheToFree)
	}
	if m.selectionPanelFocused {
		t.Fatal("expected selectionPanelFocused reset")
	}
	if !m.loading || cmd == nil {
		t.Fatalf("expected refreshAll triggered after selective clean error, loading=%v cmd=%v", m.loading, cmd)
	}
}

func TestWave5_LoadConfigRejectsNonRegularFilesWithoutBlocking(t *testing.T) {
	for _, kind := range []string{"fifo", "dir"} {
		t.Run(kind, func(t *testing.T) {
			xdg := t.TempDir()
			t.Setenv("XDG_CONFIG_HOME", xdg)
			gaurDir := filepath.Join(xdg, defaultConfigDir)
			if err := os.MkdirAll(gaurDir, 0o700); err != nil {
				t.Fatal(err)
			}
			cfgPath := filepath.Join(gaurDir, defaultConfigFile)
			if kind == "fifo" {
				if err := syscall.Mkfifo(cfgPath, 0o600); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Mkdir(cfgPath, 0o700); err != nil {
					t.Fatal(err)
				}
			}

			done := make(chan error, 1)
			go func() {
				_, err := LoadConfig()
				done <- err
			}()

			select {
			case err := <-done:
				if err == nil || !strings.Contains(err.Error(), "regular file") {
					t.Fatalf("expected regular-file error for %s, got %v", kind, err)
				}
			case <-time.After(2 * time.Second):
				t.Fatalf("LoadConfig hung on %s", kind)
			}
		})
	}
}

func TestWave5_WriteFileAtomicInRootConcurrent(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	const workers = 16
	const iters = 10
	errCh := make(chan error, workers*iters)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				payload := []byte(fmt.Sprintf("worker=%d iter=%d\n", id, i))
				if err := writeFileAtomicInRoot(root, "theme.toml", payload, 0o600); err != nil {
					errCh <- err
				}
			}
		}(w)
	}
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatalf("concurrent writeFileAtomicInRoot failed: %v", err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "theme.toml" {
		t.Fatalf("expected only theme.toml with no leftover temp files, got %v", entries)
	}
	info, err := os.Lstat(filepath.Join(dir, "theme.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected mode 0600, got %o", info.Mode().Perm())
	}
}

func TestWave5_AURSearchMsgIgnoresRepoPrefix(t *testing.T) {
	m := testModel(t, modeInstall, DefaultConfig())
	m.textInput.SetValue("repo:extra")
	m.searchingAUR = true
	m.aurSearchID = 1

	res, _ := m.Update(aurSearchMsg{
		id:       1,
		query:    "repo:extra",
		packages: []Package{{Source: "aur", Name: "vim-aur"}},
	})
	m = res.(*model)
	if len(m.aurPackages) != 0 {
		t.Fatalf("expected repo: prefix to suppress AUR search results, got %+v", m.aurPackages)
	}
	if m.searchStatus != "" {
		t.Fatalf("expected empty searchStatus for repo: prefix, got %q", m.searchStatus)
	}
}

func TestWave5_FilterPendingBlocksStaleSelectiveActions(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode viewMode
	}{
		{name: "modeUpdateSelective", mode: modeUpdateSelective},
		{name: "modeCacheSelective", mode: modeCacheSelective},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := testModel(t, tc.mode, DefaultConfig())
			m.runner = &MockCommandRunner{
				RunWithInputContextFunc: func(ctx context.Context, input, name string, args ...string) ([]byte, error) {
					return []byte("0\tnew-pkg\n"), nil
				},
			}
			stalePkg := Package{Name: "stale-pkg", Source: "extra", SizeBytes: 512}
			newPkg := Package{Name: "new-pkg", Source: "extra", SizeBytes: 1024}
			if tc.mode == modeUpdateSelective {
				m.updatableAll = []Package{newPkg}
			} else {
				m.dashboard.AllCacheHogs = []PackageSize{{Name: "new-pkg", SizeBytes: 1024}}
			}
			m.filtered = []Package{stalePkg}
			m.selectedIndex = 0
			m.textInput.Focus()
			m.textInput.SetValue("new")

			filterCmd := m.performFiltering()
			if filterCmd == nil {
				t.Fatal("expected async filter cmd")
			}
			if !m.filterPending {
				t.Fatal("expected filterPending=true while async filter is in flight")
			}

			// While filter is in flight, Tab and Enter must not mark or confirm stale rows.
			res, _ := m.Update(tea.KeyMsg{Type: tea.KeyTab})
			m = res.(*model)
			if len(m.markedPackages) != 0 {
				t.Fatalf("expected no stale package marked while filterPending, got %v", m.markedPackages)
			}
			res, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
			m = res.(*model)
			if m.showConfirmation {
				t.Fatalf("expected confirmation not opened on stale rows while filterPending (pkgs=%v)", m.confirmPackages)
			}

			// Once filterResultMsg arrives, filterPending clears and Tab/Enter act on new-pkg.
			res, _ = m.Update(filterCmd())
			m = res.(*model)
			if m.filterPending {
				t.Fatal("expected filterPending=false after matching filterResultMsg")
			}
			res, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
			m = res.(*model)
			if !m.markedPackages["new-pkg"] || m.markedPackages["stale-pkg"] {
				t.Fatalf("expected only new-pkg marked after filter resolved, got %v", m.markedPackages)
			}
			res, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
			m = res.(*model)
			if !m.showConfirmation || len(m.confirmPackages) != 1 || m.confirmPackages[0] != "new-pkg" {
				t.Fatalf("expected confirmation for [new-pkg], got show=%v pkgs=%v", m.showConfirmation, m.confirmPackages)
			}
		})
	}
}

func TestWave5_UpdateCheckMsgInvalidatesStaleFilterAndRebuilds(t *testing.T) {
	t.Run("non_empty_refresh_drops_stale_filter", func(t *testing.T) {
		m := testModel(t, modeUpdateSelective, DefaultConfig())
		m.runner = &MockCommandRunner{
			RunWithInputContextFunc: func(ctx context.Context, input, name string, args ...string) ([]byte, error) {
				if strings.Contains(input, "old-pkg") {
					return []byte("0\told-pkg\n"), nil
				}
				return []byte("0\tcurrent-pkg\n"), nil
			},
		}
		m.updatableAll = []Package{{Name: "old-pkg", Source: "extra"}}
		m.filtered = m.updatableAll
		m.textInput.SetValue("pkg")

		staleCmd := m.performFiltering()
		staleMsg := staleCmd().(filterResultMsg)

		// Deliver fresh updateCheckMsg containing only current-pkg.
		res, cmd := m.Update(updateCheckMsg{
			packages: []Package{{Name: "current-pkg", Source: "core"}},
		})
		m = res.(*model)
		if cmd == nil {
			t.Fatal("expected updateCheckMsg with active query to reschedule filtering")
		}

		// Stale filterResultMsg from before updateCheckMsg must be dropped.
		res, _ = m.Update(staleMsg)
		m = res.(*model)
		if !m.filterPending {
			t.Fatal("expected stale filterResultMsg not to clear active filterPending")
		}

		// Deliver fresh filterResultMsg; only current-pkg should be selectable.
		res, _ = m.Update(cmd())
		m = res.(*model)
		if len(m.filtered) != 1 || m.filtered[0].Name != "current-pkg" {
			t.Fatalf("expected only current-pkg selectable, got %+v", m.filtered)
		}
	})

	t.Run("empty_refresh_clears_selectable_updates_and_drops_stale_filter", func(t *testing.T) {
		m := testModel(t, modeUpdateSelective, DefaultConfig())
		m.runner = &MockCommandRunner{
			RunWithInputContextFunc: func(ctx context.Context, input, name string, args ...string) ([]byte, error) {
				return []byte("0\told-pkg\n"), nil
			},
		}
		m.updatableAll = []Package{{Name: "old-pkg", Source: "extra"}}
		m.filtered = m.updatableAll
		m.selectedIndex = 0
		m.textInput.SetValue("old")

		staleMsg := m.performFiltering()().(filterResultMsg)

		// Deliver empty updateCheckMsg.
		res, cmd := m.Update(updateCheckMsg{packages: nil})
		m = res.(*model)
		if cmd != nil {
			t.Fatalf("expected nil cmd on empty updateCheckMsg, got %v", cmd)
		}
		if len(m.filtered) != 0 || len(m.updatableAll) != 0 || m.filterPending {
			t.Fatalf("expected empty selectable updates and filterPending=false, got filtered=%+v updatableAll=%+v pending=%v",
				m.filtered, m.updatableAll, m.filterPending)
		}

		// Prior stale filterResultMsg must not repopulate m.filtered.
		res, _ = m.Update(staleMsg)
		m = res.(*model)
		if len(m.filtered) != 0 {
			t.Fatalf("expected stale filterResultMsg dropped after empty updateCheckMsg, got %+v", m.filtered)
		}
	})

	t.Run("refreshAll_clears_updatableAll", func(t *testing.T) {
		m := testModel(t, modeUpdateSelective, DefaultConfig())
		m.updatableAll = []Package{{Name: "old-pkg", Source: "extra"}}
		m.filtered = m.updatableAll
		m.filterPending = true
		m.selectedIndex = 2

		_ = m.refreshAll()
		if len(m.updatableAll) != 0 || len(m.filtered) != 0 || m.filterPending || m.selectedIndex != 0 {
			t.Fatalf("expected refreshAll to clear updatableAll/filtered/filterPending/selectedIndex, got updatableAll=%v filtered=%v pending=%v idx=%d",
				m.updatableAll, m.filtered, m.filterPending, m.selectedIndex)
		}
	})
}

func TestWave5_ExitSettingsSyncsLoadingState(t *testing.T) {
	m := testModel(t, modeInstall, DefaultConfig())
	m.loadingRepo = false
	m.loadingDashboard = true
	m.loading = true
	m.previousMode = modeInstall
	m.mode = modeSettings
	m.originalHelper = m.config.Commands.AurHelper

	res, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = res.(*model)
	if cmd != nil {
		t.Fatalf("expected nil cmd when AUR helper unchanged, got %v", cmd)
	}
	if m.mode != modeInstall || m.loading {
		t.Fatalf("expected exiting settings to restore modeInstall and sync loading=false, got mode=%v loading=%v", m.mode, m.loading)
	}
}

func TestWave5_UpdateCheckDoesNotClearCacheFilterPending(t *testing.T) {
	m := testModel(t, modeCacheSelective, DefaultConfig())
	m.runner = &MockCommandRunner{
		RunWithInputContextFunc: func(ctx context.Context, input, name string, args ...string) ([]byte, error) {
			return []byte("0\tnew-cache\n"), nil
		},
	}
	m.dashboard.AllCacheHogs = []PackageSize{{Name: "new-cache", SizeBytes: 100}}
	m.filtered = []Package{{Name: "stale-cache", SizeBytes: 200}}
	m.selectedIndex = 0
	m.textInput.Focus()
	m.textInput.SetValue("new")

	filterCmd := m.performFiltering()
	if filterCmd == nil || !m.filterPending {
		t.Fatal("expected async filter cmd and filterPending=true in modeCacheSelective")
	}

	// Background updateCheckMsg must not clear filterPending or invalidate cache filterRequestID.
	res, _ := m.Update(updateCheckMsg{packages: []Package{{Name: "linux", Source: "core"}}})
	m = res.(*model)
	if !m.filterPending {
		t.Fatal("expected updateCheckMsg not to clear filterPending in modeCacheSelective")
	}

	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = res.(*model)
	if len(m.markedPackages) != 0 {
		t.Fatalf("expected Tab not to mark stale cache row after updateCheckMsg, got %v", m.markedPackages)
	}
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = res.(*model)
	if m.showConfirmation {
		t.Fatalf("expected Enter not to confirm stale cache row after updateCheckMsg, got %v", m.confirmPackages)
	}

	// The in-flight cache filter result must still be accepted (request ID untouched).
	res, _ = m.Update(filterCmd())
	m = res.(*model)
	if m.filterPending || len(m.filtered) != 1 || m.filtered[0].Name != "new-cache" {
		t.Fatalf("expected original cache filterResultMsg to apply cleanly, pending=%v filtered=%+v", m.filterPending, m.filtered)
	}
}

func TestWave5_UpdateCheckPrunesObsoleteMarkedUpdates(t *testing.T) {
	t.Run("non_empty_refresh_prunes_old_mark", func(t *testing.T) {
		m := testModel(t, modeUpdateSelective, DefaultConfig())
		m.updatableAll = []Package{{Name: "old", Source: "extra"}}
		m.filtered = m.updatableAll
		m.markedPackages = map[string]bool{"old": true}
		m.selectionPanelFocused = true
		m.selectionPanelIndex = 0

		res, _ := m.Update(updateCheckMsg{packages: []Package{{Name: "new", Source: "core"}}})
		m = res.(*model)
		if m.markedPackages["old"] || len(m.markedPackages) != 0 {
			t.Fatalf("expected obsolete mark 'old' pruned, got %v", m.markedPackages)
		}
		if m.selectionPanelFocused {
			t.Fatal("expected selection panel reset when all marks pruned")
		}

		res, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		m = res.(*model)
		if !m.showConfirmation || len(m.confirmPackages) != 1 || m.confirmPackages[0] != "new" {
			t.Fatalf("expected Enter to confirm only [new], got show=%v pkgs=%v", m.showConfirmation, m.confirmPackages)
		}
	})

	t.Run("empty_refresh_prunes_old_mark_and_blocks_confirm", func(t *testing.T) {
		m := testModel(t, modeUpdateSelective, DefaultConfig())
		m.updatableAll = []Package{{Name: "old", Source: "extra"}}
		m.filtered = m.updatableAll
		m.markedPackages = map[string]bool{"old": true}
		m.selectionPanelFocused = true
		m.selectionPanelIndex = 0

		res, _ := m.Update(updateCheckMsg{packages: nil})
		m = res.(*model)
		if len(m.markedPackages) != 0 || m.selectionPanelFocused {
			t.Fatalf("expected marks and selection panel cleared on empty updateCheckMsg, got marked=%v focused=%v",
				m.markedPackages, m.selectionPanelFocused)
		}

		res, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		m = res.(*model)
		if m.showConfirmation {
			t.Fatalf("expected Enter not to confirm anything after empty updateCheckMsg, got %v", m.confirmPackages)
		}
	})
}
