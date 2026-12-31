package term

import (
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
)

// IsUnsafeControlOrBidi reports whether r is a C1 control, line/paragraph separator,
// or Unicode bidirectional override/isolate/mark rune.
func IsUnsafeControlOrBidi(r rune) bool {
	return (r >= 0x80 && r <= 0x9f) ||
		r == 0x2028 || r == 0x2029 ||
		(r >= 0x202a && r <= 0x202e) ||
		(r >= 0x2066 && r <= 0x2069) ||
		r == 0x200e || r == 0x200f || r == 0x061c
}

// skipEscapeSequence advances past an escape sequence starting at s[i] == 0x1b.
// For CSI sequences, it returns the index just past the final byte (or end of string).
// For OSC/DCS/APC/PM sequences, it returns the index past BEL or ESC \.
func skipEscapeSequence(s string, i int) int {
	if i+1 >= len(s) {
		return i + 1
	}
	switch s[i+1] {
	case '[': // CSI
		j := i + 2
		for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
			j++
		}
		if j < len(s) {
			j++ // consume final byte
		}
		return j
	case ']', 'P', '_', '^': // OSC, DCS, APC, PM
		j := i + 2
		for j < len(s) {
			if s[j] == 0x07 {
				return j + 1
			}
			if s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\' {
				return j + 2
			}
			j++
		}
		return j
	default:
		return i + 2
	}
}

// isStrictSGRParams reports whether params contains only ASCII digits and semicolons.
func isStrictSGRParams(params string) bool {
	for i := 0; i < len(params); i++ {
		c := params[i]
		if (c < '0' || c > '9') && c != ';' {
			return false
		}
	}
	return true
}

// sanitizeWithEscapePolicy strips C0/C1 controls (except newline/tab), unsafe bidi/separator
// runes, and escape sequences; when keepStrictSGR is true, strict SGR styling (ESC[[0-9;]*m)
// is preserved.
func sanitizeWithEscapePolicy(s string, keepStrictSGR bool) string {
	var b strings.Builder
	b.Grow(len(s))
	i := 0
	for i < len(s) {
		c := s[i]
		if c == 0x1b {
			if keepStrictSGR && i+1 < len(s) && s[i+1] == '[' {
				j := i + 2
				for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
					j++
				}
				if j < len(s) {
					if s[j] == 'm' && isStrictSGRParams(s[i+2:j]) {
						b.WriteString(s[i : j+1])
					}
					i = j + 1
					continue
				}
				i = j
				continue
			}
			i = skipEscapeSequence(s, i)
			continue
		}
		if c < 0x20 {
			if c == '\n' || c == '\t' {
				b.WriteByte(c)
			}
			i++
			continue
		}
		if c == 0x7f {
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			i++
			continue
		}
		if IsUnsafeControlOrBidi(r) {
			i += size
			continue
		}
		b.WriteString(s[i : i+size])
		i += size
	}
	return b.String()
}

// SanitizeUntrusted strips terminal control sequences (C0/C1 codes except newline/tab,
// OSC, CSI, DCS, APC, PM escapes) and bidi override/isolate runes from untrusted external strings.
func SanitizeUntrusted(s string) string {
	return sanitizeWithEscapePolicy(s, false)
}

// StripNonSGREscapes ensures that the rendered view only contains strict SGR styling
// (ESC[[0-9;]*m) and never contains OSC, cursor movement, erase-screen, private-mode,
// C0/C1 controls (except newline/tab), bidi override/isolate runes, or other escape sequences.
func StripNonSGREscapes(s string) string {
	return sanitizeWithEscapePolicy(s, true)
}

// FitToBox truncates a string to fit within a specified width and height.
func FitToBox(s string, width, height int) string {
	return TruncateWithAnsi(TruncateHeight(s, height), width)
}

// TruncateWithAnsi truncates a string to a visual width, preserving ANSI codes.
// It uses lipgloss.Width to correctly account for multibyte and wide characters.
func TruncateWithAnsi(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return "\x1b[0m"
	}

	var result strings.Builder
	currentWidth := 0
	inEscape := false

	for _, r := range s {
		if r == '\x1b' {
			inEscape = true
			result.WriteRune(r)
			continue
		}
		if inEscape {
			result.WriteRune(r)
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				inEscape = false
			}
			continue
		}

		w := lipgloss.Width(string(r))
		if currentWidth+w > maxWidth {
			break
		}
		result.WriteRune(r)
		currentWidth += w
	}
	result.WriteString("\x1b[0m")
	return result.String()
}

// TruncateHeight truncates a string to a specified number of lines.
func TruncateHeight(s string, maxHeight int) string {
	if maxHeight <= 0 {
		return ""
	}
	lines := strings.Split(s, "\n")
	if len(lines) <= maxHeight {
		return s
	}
	return strings.Join(lines[:maxHeight], "\n")
}

// SubstringAnsi returns a substring of s that skips skipWidth visual characters,
// while preserving ANSI escape sequences correctly.
func SubstringAnsi(s string, skipWidth int) string {
	var result strings.Builder
	currentWidth := 0
	inEscape := false

	for _, r := range s {
		if r == '\x1b' {
			inEscape = true
			result.WriteRune(r)
			continue
		}
		if inEscape {
			result.WriteRune(r)
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				inEscape = false
			}
			continue
		}

		w := lipgloss.Width(string(r))
		if currentWidth >= skipWidth {
			result.WriteRune(r)
		}
		currentWidth += w
	}

	return result.String()
}

// MaintainBackground replaces ANSI reset codes with a sequence that resets but then re-applies the given background color.
func MaintainBackground(s string, bgColor lipgloss.Color) string {
	bgStyle := lipgloss.NewStyle().Background(bgColor)
	bgSeq := bgStyle.Render(" ")
	idx := strings.Index(bgSeq, " ")
	if idx == -1 {
		return s
	}
	bgSeq = bgSeq[:idx]

	return strings.ReplaceAll(s, "\x1b[0m", "\x1b[0m"+bgSeq)
}
