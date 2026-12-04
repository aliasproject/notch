package views

// Modals (ALI-2616), drawn from the design canvas's "Redesign · TUI"
// boards (New timer, Edit entry, Delete, Keys): a box centred over the
// screen it came from, with that screen redrawn behind it as plain text in
// backdrop, so it reads as inactive.
//
// A form modal puts each field on a bg_alt strip after its label. The
// focused field's label turns primary and a primary ▌ (theme.GlyphCursor)
// sits before its strip; a field with an error has a danger label and
// "✕ message" under it, and the app's status line counts them. Buttons are
// primary (bg on primary) or secondary (text on bg_alt), and the focused
// one has the same ▌ before it, so focus never rests on colour alone.

import (
	"fmt"
	"strings"

	"github.com/aliasproject/notch/internal/theme"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// fieldErrors maps a form's field (its index) to what's wrong with it.
type fieldErrors map[int]string

// FixingText is the status line's count of a form's field errors.
func FixingText(n int) string {
	if n == 1 {
		return "1 field needs fixing"
	}
	return fmt.Sprintf("%d fields need fixing", n)
}

// ── Backdrop ──────────────────────────────────────────────────────────────────

// dimBackdrop redraws body as plain text in backdrop on bg, exactly w×h
// cells: lines past h are dropped, short ones padded.
func dimBackdrop(body string, w, h int) string {
	lines := strings.Split(body, "\n")
	st := lipgloss.NewStyle().Foreground(cBackdrop).Background(cBg)
	out := make([]string, max(0, h))
	for i := range out {
		var plain string
		if i < len(lines) {
			plain = ansi.Truncate(ansi.Strip(lines[i]), w, "")
		}
		out[i] = st.Render(plain + strings.Repeat(" ", max(0, w-ansi.StringWidth(plain))))
	}
	return strings.Join(out, "\n")
}

// modalOver draws box centred over body, dimmed to w×h.
func modalOver(body string, w, h int, box []string) string {
	return centerOverlay(dimBackdrop(body, w, h), strings.Join(box, "\n"))
}

// padTo pads a styled line with bg to w cells. It doesn't cut.
func padTo(s string, w int) string {
	return s + blankLine(w-ansi.StringWidth(s))
}

// ── Frame ─────────────────────────────────────────────────────────────────────

// modalFrame wraps rows, each inner cells wide, in a rounded border in edge
// with title (bold, in titleFg) set into its top edge.
func modalFrame(title string, titleFg, edge lipgloss.Color, inner int, rows []string) []string {
	title = truncate(title, max(1, inner-4))
	out := []string{renderSegs(cBg,
		seg{s: "╭─", fg: edge},
		seg{s: " " + title + " ", fg: titleFg, bold: true},
		seg{s: strings.Repeat("─", max(0, inner-ansi.StringWidth(title)-3)) + "╮", fg: edge},
	)}
	side := renderSegs(cBg, seg{s: "│", fg: edge})
	for _, r := range rows {
		out = append(out, side+r+side)
	}
	return append(out, renderSegs(cBg, seg{s: "╰" + strings.Repeat("─", inner) + "╯", fg: edge}))
}

// fitRows drops rows, highest rank first and the last of a rank first,
// until no more than n are left or only rank-0 rows remain.
func fitRows(rows []boxRow, n int) []string {
	keep := fitIndexes(rows, n)
	out := make([]string, len(keep))
	for i, k := range keep {
		out[i] = rows[k].s
	}
	return out
}

// fitIndexes is fitRows's choice: the indexes of the rows it keeps.
func fitIndexes(rows []boxRow, n int) []int {
	keep := make([]int, len(rows))
	for i := range keep {
		keep[i] = i
	}
	for len(keep) > n {
		at := -1
		for i, k := range keep {
			if d := rows[k].drop; d > 0 && (at < 0 || d >= rows[keep[at]].drop) {
				at = i
			}
		}
		if at < 0 {
			break
		}
		keep = append(keep[:at], keep[at+1:]...)
	}
	return keep
}

// Drop ranks for modal rows, highest first: the blank rows at the top and
// bottom, then field hints, then the blank rows between fields.
const (
	dropKeep   = 0
	dropGap    = 1
	dropHint   = 2
	dropMargin = 3
)

// ── Buttons ───────────────────────────────────────────────────────────────────

type buttonKind int

const (
	buttonPrimary      buttonKind = iota // bg on primary
	buttonSecondary                      // text on bg_alt
	buttonDanger                         // danger on bg_alt
	buttonDangerFilled                   // bg on danger
)

type modalButton struct {
	label   string
	kind    buttonKind
	focused bool
}

// focusMark is the cell before a focused field or button: the cursor glyph
// in primary, or a blank.
func focusMark(on bool) seg {
	if on {
		return seg{s: theme.GlyphCursor, fg: cPrimary}
	}
	return seg{s: " "}
}

// segs is the button with its focus mark before it.
func (b modalButton) segs() []seg {
	fg, bg := cBg, cPrimary
	switch b.kind {
	case buttonSecondary:
		fg, bg = cText, cBgAlt
	case buttonDanger:
		fg, bg = cRed, cBgAlt
	case buttonDangerFilled:
		fg, bg = cBg, cRed
	}
	return []seg{focusMark(b.focused), {s: "  " + b.label + "  ", fg: fg, bg: bg, bold: true}}
}

// buttonRow lays out left from the modal's indent, each button after a
// one-cell gap and its focus mark, and right (buttons, or a hint in subtle)
// against the right indent.
func buttonRow(inner int, left, right []modalButton, hint string) string {
	var l []seg
	l = append(l, seg{s: strings.Repeat(" ", theme.ModalIndent-2)})
	for _, b := range left {
		l = append(l, seg{s: " "})
		l = append(l, b.segs()...)
	}
	var r []seg
	for _, b := range right {
		r = append(r, b.segs()...)
	}
	if hint != "" && segsWidth(l)+segsWidth(r)+len(hint)+2 <= inner-theme.ModalIndent {
		r = append(r, seg{s: hint, fg: cSubtle})
	}
	r = append(r, seg{s: strings.Repeat(" ", theme.ModalIndent)})
	return spread(inner, cBg, l, r)
}

// ── Form modal ────────────────────────────────────────────────────────────────

// modalField is one row of a form modal.
type modalField struct {
	label   string
	focused bool   // the label turns primary
	mark    bool   // a ▌ before the field (focused, and not a row of toggles)
	value   string // styled; sits on a bg_alt strip when strip is set
	strip   bool
	err     string // "✕ err" under the field, in danger
	hint    string // a hint under the field, in subtle
	// suggests marks a field that can open suggestions: the modal keeps
	// room under it for them, open or not. suggest, when set, draws the
	// open box in at most n rows.
	suggests bool
	suggest  func(n int) []string
}

type formModal struct {
	title  string
	width  int // borders included; 0 is tui-modal-width
	fields []modalField
	left   []modalButton
	right  []modalButton
	hint   string // subtle, at the right end of the button row
	err    string // a problem with the whole form, above the buttons
}

// modalInner is a modal's width inside its border, for a body w wide.
func modalInner(want, w int) int {
	return max(theme.ModalMinWidth, min(want, w)) - 2
}

// fieldCol is where a form modal's fields start: after the indent, the
// label column and the focus mark.
func fieldCol() int { return theme.ModalIndent + theme.ModalLabel + 1 }

// stripWidth is the width of a field's bg_alt strip in a modal inner wide.
func stripWidth(inner int) int {
	return max(theme.StripMin, inner-fieldCol()-theme.ModalIndent)
}

// render draws the modal for a body w×h: as wide as its width (or
// tui-modal-width) allows, with spacing dropped until it fits in h rows
// where it can.
//
// Suggestions float over the rows under their field, down to the button
// row, rather than pushing them down: the box keeps its size and place
// while they open and close, and the buttons and border always show.
func (fm formModal) render(w, h int) []string {
	want := theme.ModalWidth
	if fm.width > 0 {
		want = fm.width
	}
	inner := modalInner(want, w)
	sw := stripWidth(inner)
	indent := blankLine(theme.ModalIndent)
	textCol := blankLine(fieldCol() + 1)

	rows := []boxRow{{blankLine(inner), dropMargin}}
	suggestAt, buttonsAt, roomFrom := -1, -1, -1
	var suggest func(int) []string
	for i, f := range fm.fields {
		if i > 0 {
			rows = append(rows, boxRow{blankLine(inner), dropGap})
		}
		labelFg := cAccent
		switch {
		case f.err != "":
			labelFg = cRed
		case f.focused:
			labelFg = cPrimary
		}
		label := renderSegs(cBg, seg{s: fit(f.label, theme.ModalLabel), fg: labelFg, bold: true}, focusMark(f.mark))
		value := f.value
		if f.strip {
			value = padStrip(value, sw)
		}
		if f.suggest != nil {
			suggestAt, suggest = len(rows), f.suggest
		}
		if f.suggests {
			roomFrom = len(rows) + 1
		}
		rows = append(rows, boxRow{padTo(indent+label+value, inner), dropKeep})
		if f.err != "" {
			// An error wraps rather than cuts: it's the one thing on the
			// row that has to be read whole.
			for i, l := range wrapWords(f.err, inner-fieldCol()-3-theme.ModalIndent) {
				mark := "✕ "
				if i > 0 {
					mark = "  "
				}
				rows = append(rows, boxRow{padTo(textCol+renderSegs(cBg, seg{s: mark + l, fg: cRed}), inner), dropKeep})
			}
		}
		if f.hint != "" {
			hint := truncate(f.hint, inner-fieldCol()-1-theme.ModalIndent)
			rows = append(rows, boxRow{padTo(textCol+renderSegs(cBg, seg{s: hint, fg: cSubtle}), inner), dropHint})
		}
	}
	// Room for a full suggestions box under the last field that has one,
	// so it never needs to cover the buttons.
	if roomFrom >= 0 {
		for n := len(rows) + 1 - roomFrom; n < theme.SuggestRows+3; n++ {
			rows = append(rows, boxRow{blankLine(inner), dropGap})
		}
	}
	rows = append(rows, boxRow{blankLine(inner), dropGap})
	if fm.err != "" {
		for i, l := range wrapWords(fm.err, inner-2*theme.ModalIndent-2) {
			mark := "✕ "
			if i > 0 {
				mark = "  "
			}
			rows = append(rows, boxRow{padTo(indent+renderSegs(cBg, seg{s: mark + l, fg: cRed}), inner), dropKeep})
		}
	}
	buttonsAt = len(rows)
	rows = append(rows,
		boxRow{buttonRow(inner, fm.left, fm.right, fm.hint), dropKeep},
		boxRow{blankLine(inner), dropMargin},
	)
	keep := fitIndexes(rows, h-2)
	out := make([]string, len(keep))
	from, to := -1, -1
	for i, k := range keep {
		out[i] = rows[k].s
		switch k {
		case suggestAt:
			from = i + 1
		case buttonsAt:
			to = i
		}
	}
	if suggest != nil && from > 0 && to > from {
		box := suggest(to - from)
		body := overlay(strings.Join(out, "\n"), strings.Join(box, "\n"), fieldCol(), from)
		out = strings.Split(body, "\n")
	}
	return modalFrame(fm.title, cText, cPrimary, inner, out)
}

// padStrip sets a field's styled value on a bg_alt strip w cells wide,
// one cell in.
func padStrip(value string, w int) string {
	pad := lipgloss.NewStyle().Background(cBgAlt)
	return pad.Render(" ") + value + pad.Render(strings.Repeat(" ", max(0, w-1-ansi.StringWidth(value))))
}

// stripInput renders a text input for a strip w cells wide: on bg_alt, its
// placeholder in subtle, scrolled so the cursor stays inside the strip.
func stripInput(ti textinput.Model, w int) string {
	ti.PromptStyle = lipgloss.NewStyle().Background(cBgAlt)
	ti.TextStyle = lipgloss.NewStyle().Foreground(cText).Background(cBgAlt)
	ti.PlaceholderStyle = lipgloss.NewStyle().Foreground(cSubtle).Background(cBgAlt)
	ti.Cursor.Style = lipgloss.NewStyle().Foreground(cText).Background(cBgAlt)
	ti.Cursor.TextStyle = lipgloss.NewStyle().Foreground(cText).Background(cBgAlt)
	// textinput draws Width cells plus one for a cursor at the end, and the
	// strip keeps a cell of padding on its left.
	//
	// The width is only known here, but the input scrolled by the width it
	// had when typed into, so its window may not hold the cursor at this
	// one. Recompute it, on this copy: a window ending at the text's end,
	// or, when the cursor is left of that, one starting a quarter of the
	// strip before the cursor, so there's text to read on both sides.
	pos := ti.Position()
	ti.Width = 0
	ti.CursorEnd()
	ti.Width = max(1, w-3)
	ti.CursorEnd()
	ti.SetCursor(max(0, pos-ti.Width/4))
	ti.SetCursor(pos)
	v := trimTrailingUnstyledPad(ti.View())
	if ansi.StringWidth(v) > w-1 {
		v = ansi.Truncate(v, w-1, "")
	}
	return v
}

// toggle renders a checkbox, its focus mark before it.
func toggle(label string, on, focused bool) string {
	box := "[ ] "
	if on {
		box = "[x] "
	}
	return renderSegs(cBg, focusMark(focused), seg{s: box + label})
}

// suggestions draws the box under a Client or Project field in at most
// maxRows rows: the items (the selected one in bg on primary), and how to
// choose. It shows at most tui-suggest-rows items, fewer when maxRows is
// short (the hint goes first), scrolled to keep the selection in view.
func suggestions(items []dropdownItem, sel, fieldW, maxRows int) []string {
	if maxRows < 3 || len(items) == 0 {
		return nil
	}
	w := min(theme.SuggestWidth, fieldW)
	inner := w - 2
	n := min(theme.SuggestRows, len(items))
	hint := maxRows-3 >= 1
	if hint {
		n = min(n, maxRows-3)
	} else {
		n = min(n, maxRows-2)
	}
	start := max(0, min(sel-n/2, len(items)-n))
	end := min(len(items), start+n)
	edge := seg{s: "│", fg: cBorder}
	out := []string{renderSegs(cBg, seg{s: "╭" + strings.Repeat("─", inner) + "╮", fg: cBorder})}
	for i := start; i < end; i++ {
		item := seg{s: fit("  "+items[i].label, inner), fg: cDim}
		if i == sel {
			// The glyph marks it too, so the selection isn't colour alone.
			item = seg{s: fit(theme.GlyphCursor+" "+items[i].label, inner), fg: cBg, bg: cPrimary, bold: true}
		}
		out = append(out, renderSegs(cBg, edge, item, edge))
	}
	if hint {
		out = append(out, renderSegs(cBg, edge, seg{s: fit("  ↑↓ choose · enter pick", inner), fg: cSubtle}, edge))
	}
	return append(out, renderSegs(cBg, seg{s: "╰" + strings.Repeat("─", inner) + "╯", fg: cBorder}))
}

// ── Delete confirm ────────────────────────────────────────────────────────────

// confirmModal is a delete confirm: a danger border and title, what goes
// (name in bold, detail in dim), what else goes with it, and Delete and
// Keep it. y deletes and esc keeps, whichever button has focus.
type confirmModal struct {
	title, name, detail, warning string
	deleteFocused                bool
}

func (c confirmModal) render(w, h int) []string {
	inner := modalInner(theme.ConfirmWidth, w)
	text := func(s string, fg lipgloss.Color, bold bool) string {
		return padTo(blankLine(theme.ModalIndent)+renderSegs(cBg, seg{s: truncate(s, inner-2*theme.ModalIndent), fg: fg, bold: bold}), inner)
	}
	rows := []boxRow{
		{blankLine(inner), dropMargin},
		{text("“"+c.name+"”", cText, true), dropKeep},
	}
	if c.detail != "" {
		rows = append(rows, boxRow{text(c.detail, cDim, false), dropKeep})
	}
	rows = append(rows,
		boxRow{blankLine(inner), dropGap},
	)
	for _, l := range wrapWords(c.warning, inner-2*theme.ModalIndent) {
		rows = append(rows, boxRow{text(l, cSubtle, false), dropKeep})
	}
	rows = append(rows,
		boxRow{blankLine(inner), dropGap},
		boxRow{buttonRow(inner, []modalButton{
			{label: "Delete", kind: buttonDangerFilled, focused: c.deleteFocused},
			{label: "Keep it", kind: buttonSecondary, focused: !c.deleteFocused},
		}, nil, "y / esc"), dropKeep},
		boxRow{blankLine(inner), dropMargin},
	)
	return modalFrame(c.title, cRed, cRed, inner, fitRows(rows, h-2))
}
