package ui

// ── Layout constants ──────────────────────────────────────────────────────────

// MaxContentWidth and ChromeRows are generated from design/tokens.json into
// layout_gen.go.

// ContentWidth returns the actual content width clamped to MaxContentWidth.
func ContentWidth(termWidth int) int {
	if termWidth < MaxContentWidth {
		return termWidth
	}
	return MaxContentWidth
}

// ContentPad returns the left-padding needed to center MaxContentWidth within termWidth.
func ContentPad(termWidth int) int {
	if termWidth <= MaxContentWidth {
		return 0
	}
	return (termWidth - MaxContentWidth) / 2
}
