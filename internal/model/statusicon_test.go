package model

import "testing"

func TestTrimStatusIcon(t *testing.T) {
	cases := []struct {
		title string
		want  string
	}{
		{"✳ refactor the parser", "refactor the parser"},
		{"◐ refactor the parser", "refactor the parser"},
		{"⠂ Claude Code", "Claude Code"},
		{"⠋ codex", "codex"},
		{"api", "api"},
		{"🎮 Cmux", "🎮 Cmux"},
		{"✊ Lanzarote", "✊ Lanzarote"},

		// Without the space it is part of the name, and an icon on its own is
		// all the title there is.
		{"✳notes", "✳notes"},
		{"✳ ", "✳ "},
		{"", ""},
	}

	for _, tc := range cases {
		if got := TrimStatusIcon(tc.title); got != tc.want {
			t.Errorf("TrimStatusIcon(%q) = %q, want %q", tc.title, got, tc.want)
		}
	}
}
