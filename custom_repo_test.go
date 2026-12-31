package main

import (
	"maps"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestInstallProviderIdentity(t *testing.T) {
	for _, helper := range []string{"paru", "yay"} {
		t.Run(helper, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.Commands.AurHelper = helper
			m := testModel(t, modeInstall, cfg)
			r := &MockCommandRunner{RunFunc: func(_ string, args ...string) ([]byte, error) { return []byte(args[len(args)-1]), nil }}
			m.runner = r
			m.repoPackages = []Package{{Source: "extra", Name: "demo", Version: "1"}, {Source: "my-custom.repo_1", Name: "demo", Version: "2"}}
			m.filtered = m.repoPackages
			targets := []string{"extra/demo", "my-custom.repo_1/demo"}
			var responses []tea.Msg
			for i, target := range targets {
				m.selectedIndex = i
				m.handleMarking()
				if !m.markedPackages[target] {
					t.Fatalf("missing mark %s", target)
				}
				m.ensureDetailsLoaded(m.selectedPackage())
				_, cmd := m.Update(debounceTickMsg{packageName: target})
				if cmd == nil {
					t.Fatalf("no details command for %s", target)
				}
				responses = append(responses, cmd())
				if got := r.CapturedArgs(); !slices.Equal(got, []string{helper, "--noconfirm", "-Si", "--", target}) {
					t.Fatal(got)
				}
			}
			m.Update(responses[1])
			m.Update(responses[0])
			if m.packageDetails != targets[1] {
				t.Fatalf("stale details: %s", m.packageDetails)
			}
			for i, target := range targets {
				if m.ensureDetailsLoaded(&m.filtered[i]) != nil || m.packageDetails != target {
					t.Fatalf("cache: %v", m.detailsCache)
				}
			}
			m.filtered = nil
			m.handleActionTrigger()
			if !slices.Equal(m.confirmPackages, targets) {
				t.Fatal(m.confirmPackages)
			}
			dialog := stripAnsi(m.renderConfirmationDialog(100, 30, "7"))
			for _, target := range targets {
				if !strings.Contains(dialog, target) {
					t.Fatal(dialog)
				}
			}
			m.handleConfirmationKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
			if got := r.CapturedArgs(); !slices.Equal(got, append([]string{helper, "-S", "--"}, targets...)) {
				t.Fatal(got)
			}
		})
	}
}

func TestInstallTargetValidation(t *testing.T) {
	m := testModel(t, modeInstall, DefaultConfig())
	r := &MockCommandRunner{}
	m.runner = r
	for _, bad := range []string{"-bad", "a/b", "a b", "a\tb", "a\x1b", "..", "bad@"} {
		if isValidRepoName(bad) || isValidInstallTarget(bad+"/demo") {
			t.Errorf("accepted %q", bad)
		}
		if msg := getPackageDetails(m, Package{Source: bad, Name: "demo"})().(packageDetailsMsg); msg.err == nil {
			t.Errorf("looked up %q", bad)
		}
	}
	if len(r.CapturedCalls()) != 0 {
		t.Fatal(r.CapturedCalls())
	}
	executeInstallInTerminal(m, []string{"repo+1/demo", "aur/demo", "extra/-arg", "a/b/c", "/demo", "-arg/demo", "extra/"})
	if got := r.CapturedArgs(); !slices.Equal(got, []string{"paru", "-S", "--", "repo+1/demo", "aur/demo"}) {
		t.Fatal(got)
	}
	executeRemoveInTerminal(m, []string{"demo", "extra/demo"})
	if got := r.CapturedArgs(); !slices.Equal(got, []string{"paru", "-Rns", "--", "demo"}) {
		t.Fatal(got)
	}
}

func TestExactCustomRepoFilter(t *testing.T) {
	for _, input := range []string{"chaotic-aur:demo", "my-custom-repo:demo", "repo:-bad:demo", "repo:a/b:demo"} {
		if filters, q := parseRepoFilter(input); len(filters) != 0 || q != input {
			t.Fatalf("%s: %v %s", input, filters, q)
		}
	}
	m := testModel(t, modeInstall, DefaultConfig())
	m.runner = &MockCommandRunner{}
	m.repoPackages = []Package{{Source: "chaotic-aur", Name: "demo"}, {Source: "chaotic-aur", Name: "other"}, {Source: "extra", Name: "demo"}}
	m.textInput.SetValue("demo")
	m.performFiltering()
	if !m.searchingAUR {
		t.Fatal("expected global search")
	}
	m.textInput.SetValue("repo:chaotic")
	m.performFiltering()
	if m.searchingAUR {
		t.Fatal("AUR search still active while typing repo name")
	}
	m.aurPackages = []Package{{Source: "aur", Name: "demo"}}
	m.textInput.SetValue("repo:chaotic-aur:demo")
	cmd := m.performFiltering()
	if m.searchingAUR || m.lastAURQuery != "" || len(m.aurPackages) > 0 {
		t.Fatal("unexpected AUR search")
	}
	m.Update(cmd())
	if len(m.filtered) != 1 || m.filtered[0].String() != "chaotic-aur/demo" {
		t.Fatal(m.filtered)
	}
	m.filterAllPackages("repo:chaotic-aur:")
	if !slices.Equal(m.filtered, m.repoPackages[:2]) {
		t.Fatal(m.filtered)
	}
	m.handleActionTrigger()
	if !slices.Equal(m.confirmPackages, []string{"chaotic-aur/demo"}) {
		t.Fatal(m.confirmPackages)
	}
	for query, want := range map[string][]int{"aur": {12, 13, 14}, "ar": {12, 14}} {
		if got := computeMatchIndices(Package{Source: "chaotic-aur", Name: "aurtool"}, query); !slices.Equal(got, want) {
			t.Fatal(query, got)
		}
	}
}

func TestCustomRepoPriorityAndDistribution(t *testing.T) {
	rows := []byte(`extra demo 1 [installed: 2]
my-custom.repo_1 demo 2 [installed]
chaotic-aur tie 2 [installed]
extra tie 2 [installed]
core old 3 [installed: 1]
extra old 4 [installed: 1]
extra single 1 [installed]
extra unused 1
`)
	if got := parsePackageRepoMap(rows); got["demo"] != "extra" || got["tie"] != "chaotic-aur" || got["old"] != "core" {
		t.Fatal(got)
	}
	if got := installedRepoDistribution(rows); !maps.Equal(got, map[string]int{"my-custom.repo_1": 1, "chaotic-aur": 1, "core": 1, "extra": 1}) {
		t.Fatal(got)
	}
}
