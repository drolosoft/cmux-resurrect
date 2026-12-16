package model

import (
	"strings"
	"unicode/utf8"
)

// statusIcons are the marks Claude Code and similar tools put in front of the
// terminal title while they work or wait. They change every few seconds, so
// two titles that differ only in the icon are the same title. The braille
// spinners are not here because they are a whole Unicode block.
const statusIcons = "✳✶✻✽✢◐◓◑◒"

// TrimStatusIcon returns title without the status icon of an AI tool. Any
// other leading symbol stays, because people use emoji in their own titles.
func TrimStatusIcon(title string) string {
	icon, size := utf8.DecodeRuneInString(title)
	isBraille := icon >= '⠀' && icon <= '⣿'
	if !isBraille && !strings.ContainsRune(statusIcons, icon) {
		return title
	}

	// The tools always write a space after the icon. Without it, or with
	// nothing after it, the symbol is the title the user gave.
	rest, hasSpace := strings.CutPrefix(title[size:], " ")
	if !hasSpace || rest == "" {
		return title
	}

	return rest
}
