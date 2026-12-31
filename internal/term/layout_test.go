package term

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/lipgloss"
)

func TestRenderPaginatedList(t *testing.T) {
	renderItem := func(idx, width int) string {
		return fmt.Sprintf("item-%d(w=%d)", idx, width)
	}

	t.Run("empty or invalid config", func(t *testing.T) {
		if got := RenderPaginatedList(PaginatedListConfig{TotalCount: 0, ViewportHeight: 3, ContentWidth: 20, RenderItem: renderItem}); got != "" {
			t.Errorf("expected empty for TotalCount=0, got %q", got)
		}
		if got := RenderPaginatedList(PaginatedListConfig{TotalCount: 3, ViewportHeight: 0, ContentWidth: 20, RenderItem: renderItem}); got != "" {
			t.Errorf("expected empty for ViewportHeight=0, got %q", got)
		}
		if got := RenderPaginatedList(PaginatedListConfig{TotalCount: 3, ViewportHeight: 3, ContentWidth: 20, RenderItem: nil}); got != "" {
			t.Errorf("expected empty for nil RenderItem, got %q", got)
		}
	})

	t.Run("fits in viewport without scrollbar", func(t *testing.T) {
		got := RenderPaginatedList(PaginatedListConfig{
			TotalCount:     3,
			SelectedIndex:  1,
			ViewportHeight: 5,
			ContentWidth:   20,
			ActiveColor:    lipgloss.Color("42"),
			RenderItem:     renderItem,
		})
		want := "item-0(w=20)\nitem-1(w=20)\nitem-2(w=20)"
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("scrolls and attaches scrollbar when exceeding viewport", func(t *testing.T) {
		got := RenderPaginatedList(PaginatedListConfig{
			TotalCount:     6,
			SelectedIndex:  4,
			ViewportHeight: 3,
			ContentWidth:   20,
			ActiveColor:    lipgloss.Color("42"),
			RenderItem:     renderItem,
		})
		lines := strings.Split(got, "\n")
		if len(lines) != 3 {
			t.Fatalf("expected 3 lines, got %d: %q", len(lines), got)
		}
		// Window should be [2, 3, 4] with width reduced by 2 for scrollbar spacing.
		for i, wantIdx := range []int{2, 3, 4} {
			wantSub := fmt.Sprintf("item-%d(w=18)", wantIdx)
			if !strings.Contains(lines[i], wantSub) {
				t.Errorf("line %d = %q, expected substring %q", i, lines[i], wantSub)
			}
			if !strings.ContainsAny(lines[i], "┃│") {
				t.Errorf("line %d = %q, expected scrollbar glyph", i, lines[i])
			}
		}
	})

	t.Run("reversed order flips visible lines", func(t *testing.T) {
		got := RenderPaginatedList(PaginatedListConfig{
			TotalCount:     3,
			SelectedIndex:  0,
			ViewportHeight: 3,
			ContentWidth:   20,
			Reversed:       true,
			RenderItem:     renderItem,
		})
		want := "item-2(w=20)\nitem-1(w=20)\nitem-0(w=20)"
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})
}

func TestRenderScrollbar(t *testing.T) {
	color := lipgloss.Color("39")

	if got := RenderScrollbar(5, 0, 5, color, false); got != "" {
		t.Errorf("expected empty when total == visibleHeight, got %q", got)
	}
	if got := RenderScrollbar(5, 0, 0, color, false); got != "" {
		t.Errorf("expected empty when visibleHeight == 0, got %q", got)
	}

	top := strings.Split(SanitizeUntrusted(RenderScrollbar(10, 0, 4, color, false)), "\n")
	if len(top) != 4 {
		t.Fatalf("expected 4 scrollbar rows, got %d", len(top))
	}
	if top[0] != "┃" || top[3] != "│" {
		t.Errorf("expected thumb at top and track at bottom, got %v", top)
	}

	// Out-of-range offset clamps to bottom.
	bottom := strings.Split(SanitizeUntrusted(RenderScrollbar(10, 999, 4, color, false)), "\n")
	if bottom[0] != "│" || bottom[3] != "┃" {
		t.Errorf("expected thumb clamped to bottom, got %v", bottom)
	}

	// Reversed offset=0 places thumb at the bottom.
	revTop := strings.Split(SanitizeUntrusted(RenderScrollbar(10, 0, 4, color, true)), "\n")
	if revTop[0] != "│" || revTop[3] != "┃" {
		t.Errorf("expected reversed thumb at bottom for offset 0, got %v", revTop)
	}
}

func TestRenderKeyHint(t *testing.T) {
	style := lipgloss.NewStyle()

	tests := []struct {
		name    string
		label   string
		binding key.Binding
		want    string
	}{
		{"empty binding", "Quit", key.NewBinding(), "Quit"},
		{"single char in label", "Install", key.NewBinding(key.WithKeys("i")), "[I]nstall"},
		{"single char absent from label", "Confirm", key.NewBinding(key.WithKeys("y")), "[y]:Confirm"},
		{"ctrl key", "Quit", key.NewBinding(key.WithKeys("ctrl+q")), "[^q]:Quit"},
		{"enter key", "Open", key.NewBinding(key.WithKeys("enter")), "[enter]:Open"},
		{"space key", "Mark", key.NewBinding(key.WithKeys(" ")), "[space]:Mark"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := SanitizeUntrusted(RenderKeyHint(tc.label, tc.binding, style))
			if got != tc.want {
				t.Errorf("RenderKeyHint(%q) = %q, want %q", tc.label, got, tc.want)
			}
		})
	}
}
