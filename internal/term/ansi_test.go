package term

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
)

func TestSanitizeUntrusted(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"plain ascii and utf8", "hello 世界", "hello 世界"},
		{"preserves newline and tab", "line1\n\tline2", "line1\n\tline2"},
		{"strips C0 and DEL", "a\x00b\rc\x07d\x7fe", "abcde"},
		{"strips C1 controls", "a\u0085b\u009bc", "abc"},
		{"strips line and paragraph separators", "a\u2028b\u2029c", "abc"},
		{"strips bidi controls", "a\u202eb\u2066c\u2069d\u200ee\u200ff\u061cg", "abcdefg"},
		{"strips CSI including SGR", "\x1b[31mred\x1b[0m\x1b[2J\x1b[?25l", "red"},
		{"strips OSC BEL terminated", "pre\x1b]0;evil title\x07post", "prepost"},
		{"strips OSC ST terminated", "pre\x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\post", "prelinkpost"},
		{"strips DCS APC PM", "a\x1bPfoo\x1b\\b\x1b_bar\x07c\x1b^baz\x1b\\d", "abcd"},
		{"strips unterminated CSI", "a\x1b[31", "a"},
		{"strips unterminated OSC", "a\x1b]0;title", "a"},
		{"strips lone trailing ESC", "abc\x1b", "abc"},
		{"strips invalid utf8 byte", "a\xffb", "ab"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := SanitizeUntrusted(tc.in); got != tc.want {
				t.Errorf("SanitizeUntrusted(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestStripNonSGREscapes(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"preserves strict SGR", "\x1b[1;32mok\x1b[0m \x1b[38;5;196mhot\x1b[m", "\x1b[1;32mok\x1b[0m \x1b[38;5;196mhot\x1b[m"},
		{"rejects non-strict SGR params", "a\x1b[?1m\x1b[1:2mb\x1b[31;>mc", "abc"},
		{"strips non-SGR CSI", "\x1b[2J\x1b[10;1Hhi\x1b[?25h", "hi"},
		{"strips unterminated CSI", "keep\x1b[31;9", "keep"},
		{"strips OSC DCS APC PM", "x\x1b]0;t\x07\x1bPd\x1b\\\x1b_a\x07\x1b^p\x1b\\y", "xy"},
		{"strips C0 C1 bidi preserves newline tab", "\x1b[32ma\r\x07\u0085\u202e\u2066\n\tb\x1b[0m", "\x1b[32ma\n\tb\x1b[0m"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := StripNonSGREscapes(tc.in); got != tc.want {
				t.Errorf("StripNonSGREscapes(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestTruncateWithAnsi(t *testing.T) {
	t.Run("zero or negative width returns reset", func(t *testing.T) {
		if got := TruncateWithAnsi("hello", 0); got != "\x1b[0m" {
			t.Errorf("got %q, want %q", got, "\x1b[0m")
		}
		if got := TruncateWithAnsi("hello", -3); got != "\x1b[0m" {
			t.Errorf("got %q, want %q", got, "\x1b[0m")
		}
	})

	t.Run("truncates ascii and preserves ansi", func(t *testing.T) {
		in := "\x1b[31mhello world\x1b[0m"
		got := TruncateWithAnsi(in, 5)
		if !strings.HasPrefix(got, "\x1b[31m") || !strings.HasSuffix(got, "\x1b[0m") {
			t.Errorf("expected ANSI prefix and reset suffix, got %q", got)
		}
		if w := lipgloss.Width(got); w != 5 {
			t.Errorf("lipgloss.Width(%q) = %d, want 5", got, w)
		}
		if SanitizeUntrusted(got) != "hello" {
			t.Errorf("visible text = %q, want %q", SanitizeUntrusted(got), "hello")
		}
	})

	t.Run("handles wide characters without overflowing width", func(t *testing.T) {
		in := "界界界" // each rune has width 2
		got := TruncateWithAnsi(in, 5)
		if w := lipgloss.Width(got); w != 4 {
			t.Errorf("lipgloss.Width(%q) = %d, want 4", got, w)
		}
		if SanitizeUntrusted(got) != "界界" {
			t.Errorf("visible text = %q, want %q", SanitizeUntrusted(got), "界界")
		}
	})
}

func TestSubstringAnsi(t *testing.T) {
	in := "\x1b[32mabcdef\x1b[0m"

	if got := SubstringAnsi(in, 0); got != in {
		t.Errorf("skip 0: got %q, want %q", got, in)
	}
	if got := SubstringAnsi(in, 2); got != "\x1b[32mcdef\x1b[0m" {
		t.Errorf("skip 2: got %q, want %q", got, "\x1b[32mcdef\x1b[0m")
	}
	if got := SubstringAnsi(in, 10); SanitizeUntrusted(got) != "" {
		t.Errorf("skip past end: visible = %q, want empty", SanitizeUntrusted(got))
	}
	if got := SubstringAnsi("界ab", 2); got != "ab" {
		t.Errorf("wide char skip 2: got %q, want %q", got, "ab")
	}
}
