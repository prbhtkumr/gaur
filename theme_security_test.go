package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
)

func TestTomlInjectionPrevention(t *testing.T) {
	useTrueColor(t)
	maliciousInputs := []struct {
		name  string
		input string
	}{
		{
			name:  "shell command in color",
			input: "border = \"$(rm -rf /)\"\nselected = \"#cba6f7\"",
		},
		{
			name:  "backtick injection",
			input: "border = \"`whoami`\"\nselected = \"#cba6f7\"",
		},
		{
			name:  "newline injection",
			input: "border = \"#6c7086\\nexec(evil)\"\nselected = \"#cba6f7\"",
		},
		{
			name:  "large input",
			input: "border = \"" + strings.Repeat("A", 10000) + "\"\nselected = \"#cba6f7\"",
		},
		{
			name:  "null bytes",
			input: "border = \"#6c7086\\x00evil\"\nselected = \"#cba6f7\"",
		},
	}

	for _, tt := range maliciousInputs {
		t.Run(tt.name, func(t *testing.T) {
			tl := &ThemeLoader{themes: make(map[string]Theme)}
			theme, err := tl.parseTheme([]byte(tt.input), "test.toml")

			if err != nil {
				t.Fatal(err)
			}
			if theme.BorderColor != "#ffffff" || theme.SelectedColor != "#cba6f7" {
				t.Fatalf("unexpected colors: %q %q", theme.BorderColor, theme.SelectedColor)
			}
			if got := lipgloss.NewStyle().Foreground(theme.BorderColor).Render("test"); stripSGR(got) != "test" || got == "test" {
				t.Errorf("unexpected render: %q", got)
			}
		})
	}
}

func TestTomlInvalidSyntax(t *testing.T) {
	tl := &ThemeLoader{}
	for _, tc := range []struct {
		name, input string
		valid       bool
	}{
		{"unclosed string", "border = \"#6c7086", false}, {"invalid toml", "[[[[", false},
		{"numeric key", "123border = \"#6c7086\"", true}, {"empty file", "", true}, {"random binary", "\x00\x01\x02\x03", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			theme, err := tl.parseTheme([]byte(tc.input), "test.toml")
			if (err == nil) != tc.valid {
				t.Fatalf("valid = %v, parse error = %v", tc.valid, err)
			}
			if tc.valid && theme.BorderColor != getFallbackDefaults("test.toml").BorderColor {
				t.Error("missing default border")
			}
		})
	}
}

func TestThemeLoaderPathTraversalPrevention(t *testing.T) {
	tmpDir := t.TempDir()
	themedDir := filepath.Join(tmpDir, "themes")

	if err := os.MkdirAll(themedDir, 0755); err != nil {
		t.Fatal(err)
	}

	safeContent := "border = \"#6c7086\"\nselected = \"#cba6f7\"\ntext = \"#cdd6f4\""

	if err := os.WriteFile(filepath.Join(themedDir, "safe.toml"), []byte(safeContent), 0644); err != nil {
		t.Fatal(err)
	}

	tl := &ThemeLoader{
		themes:        make(map[string]Theme),
		userThemesDir: themedDir,
	}

	outside := filepath.Join(tmpDir, "outside.toml")
	if err := os.WriteFile(outside, []byte(safeContent), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(themedDir, "escape.toml")); err != nil {
		t.Fatal(err)
	}
	tl.loadUserThemes()
	if len(tl.themes) != 1 || tl.themes["Safe"].BorderColor != "#6c7086" {
		t.Fatalf("expected only safe theme, got %v", tl.ListThemes())
	}

	for name := range tl.themes {
		if strings.Contains(name, "..") {
			t.Errorf("Path traversal detected in theme name: %s", name)
		}
		if strings.HasPrefix(name, "/") {
			t.Errorf("Absolute path in theme name: %s", name)
		}
	}
}

func TestThemeExportPathSafety(t *testing.T) {
	tl := newTestThemeLoader()

	destDir := filepath.Join(t.TempDir(), "exported-themes")
	if err := tl.ExportDefaults(destDir); err != nil {
		t.Fatalf("ExportDefaults(%q) failed: %v", destDir, err)
	}

	entries, err := os.ReadDir(destDir)
	if err != nil {
		t.Fatalf("ReadDir(%q) failed: %v", destDir, err)
	}
	if len(entries) == 0 {
		t.Fatal("expected exported theme files")
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".toml") {
			continue
		}
		info, err := os.Lstat(filepath.Join(destDir, entry.Name()))
		if err != nil {
			t.Fatalf("Lstat(%s): %v", entry.Name(), err)
		}
		if info.Mode().Perm() != 0600 {
			t.Errorf("theme %s mode = %o, want 0600", entry.Name(), info.Mode().Perm())
		}
	}

	if err := tl.ExportDefaults(""); err == nil {
		t.Error("expected error for empty destination directory")
	}
}

func TestEmbeddedThemesIntegrity(t *testing.T) {
	entries, err := embeddedThemes.ReadDir("themes")
	if err != nil {
		t.Fatalf("Failed to read embedded themes: %v", err)
	}

	if len(entries) == 0 {
		t.Fatal("No embedded themes found")
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		name := entry.Name()
		if filepath.Ext(name) != ".toml" {
			t.Errorf("Unexpected file in embedded themes: %s", name)
			continue
		}

		data, err := embeddedThemes.ReadFile("themes/" + name)
		if err != nil {
			t.Errorf("Failed to read embedded theme %s: %v", name, err)
			continue
		}

		if len(data) == 0 {
			t.Errorf("Empty theme file: %s", name)
		}

		if !strings.Contains(string(data), "border") {
			t.Errorf("Theme %s missing required 'border' field", name)
		}
	}
}

func TestThemeColorValidation(t *testing.T) {
	useTrueColor(t)
	colorFormats := []struct {
		name    string
		color   string
		isValid bool
	}{
		{"valid hex 6", "#6c7086", true},
		{"valid hex 3", "#fff", true},
		{"valid ANSI", "196", true},
		{"valid ANSI 256", "255", true},
		{"empty", "", false},
		{"invalid hex", "#gggggg", false},
		{"invalid format", "notacolor", false},
	}

	for _, tt := range colorFormats {
		t.Run(tt.name, func(t *testing.T) {
			valid := isValidColor(tt.color)
			if valid != tt.isValid {
				t.Errorf("isValidColor(%q) = %v, expected %v", tt.color, valid, tt.isValid)
			}

			sanitized := sanitizeColor(tt.color)
			if tt.isValid {
				if sanitized != tt.color {
					t.Errorf("sanitizeColor(%q) = %q, expected unchanged", tt.color, sanitized)
				}
			} else {
				if sanitized != "#ffffff" {
					t.Errorf("sanitizeColor(%q) = %q, expected fallback #ffffff", tt.color, sanitized)
				}
			}
			theme, err := (&ThemeLoader{}).parseTheme([]byte(fmt.Sprintf("border = %q", tt.color)), "test.toml")
			if err != nil {
				t.Fatal(err)
			}
			want := lipgloss.Color(sanitized)
			if tt.color == "" {
				want = getFallbackDefaults("test.toml").BorderColor
			}
			if theme.BorderColor != want {
				t.Errorf("parsed border = %q, want %q", theme.BorderColor, want)
			}
			got := lipgloss.NewStyle().Foreground(theme.BorderColor).Render("test")
			if stripSGR(got) != "test" || got == "test" {
				t.Errorf("invalid color output %q", got)
			}
		})
	}
}

func TestThemeLoaderEmptyDirectory(t *testing.T) {
	tmpDir := t.TempDir()
	emptyDir := filepath.Join(tmpDir, "themes")

	if err := os.MkdirAll(emptyDir, 0755); err != nil {
		t.Fatal(err)
	}

	tl := &ThemeLoader{
		themes:        make(map[string]Theme),
		userThemesDir: emptyDir,
	}

	if err := tl.loadEmbedded(); err != nil {
		t.Fatalf("loadEmbedded failed: %v", err)
	}

	tl.loadUserThemes()

	if len(tl.themes) == 0 {
		t.Error("ThemeLoader should have embedded themes even with empty user directory")
	}
}

func TestThemeLoaderNonexistentDirectory(t *testing.T) {
	tl := &ThemeLoader{
		themes:        make(map[string]Theme),
		userThemesDir: "/nonexistent/path/that/does/not/exist",
	}

	if err := tl.loadEmbedded(); err != nil {
		t.Fatalf("loadEmbedded failed: %v", err)
	}

	tl.loadUserThemes()

	if len(tl.themes) == 0 {
		t.Error("ThemeLoader should have embedded themes even with nonexistent user directory")
	}
}

func TestThemeLoaderUserOverrideEmbedded(t *testing.T) {
	tmpDir := t.TempDir()
	themedDir := filepath.Join(tmpDir, "themes")

	if err := os.MkdirAll(themedDir, 0755); err != nil {
		t.Fatal(err)
	}

	userThemeContent := "border = \"#ff0000\"\nselected = \"#cba6f7\"\ntext = \"#cdd6f4\"\nsubtle = \"#6c7086\"\ntitle = \"#f9e2af\""

	userThemeName := "catppuccin_mocha.toml"
	if err := os.WriteFile(filepath.Join(themedDir, userThemeName), []byte(userThemeContent), 0644); err != nil {
		t.Fatal(err)
	}

	tl := &ThemeLoader{
		themes:        make(map[string]Theme),
		userThemesDir: themedDir,
	}

	if err := tl.loadEmbedded(); err != nil {
		t.Fatalf("loadEmbedded failed: %v", err)
	}

	tl.loadUserThemes()

	theme, ok := tl.GetThemeByConfigName("catppuccin-mocha")
	if !ok {
		t.Fatal("Expected to find Catppuccin Mocha theme")
	}

	if theme.BorderColor != "#ff0000" {
		t.Errorf("user override border = %q", theme.BorderColor)
	}
}
