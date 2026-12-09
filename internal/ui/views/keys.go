package views

// The ? keys sheet (ALI-2616), drawn from the design canvas's Keys board:
// every key, grouped by tab, in a modal over the dimmed screen. The hotkey
// line then only needs the keys used most.

import (
	"strings"

	"github.com/aliasproject/notch/internal/theme"
)

// KeyGroup is one titled group of the keys sheet.
type KeyGroup struct {
	Title string
	Keys  []SheetKey
}

// SheetKey is one key on the sheet. CLI names the notch command that does
// the same thing (ALI-2992), so an agent never needs the TUI: one or more
// commands separated by "; ", each written as its words and the flags that
// matter ("edit --id --invoiced"), or NavOnly for a key that only moves
// around the TUI (tabs, focus, forms). cli_coverage_test.go runs each
// command's -h and fails if it's missing, has no -json, or lacks a flag
// named here.
type SheetKey struct {
	Key   string
	Label string
	CLI   string
}

// NavOnly is SheetKey.CLI for a key with no command-line equivalent.
const NavOnly = "-"

// KeyGroups lists every key by where it works, with its CLI command.
func KeyGroups() []KeyGroup {
	return []KeyGroup{
		{"Everywhere", []SheetKey{
			{"1 2 3", "switch tab", NavOnly}, {"?", "this help", NavOnly}, {"q", "quit", NavOnly},
		}},
		{"Timers", []SheetKey{
			{"n", "new timer", "start"},
			{"space", "start / stop", "start --project --task; stop"},
			{"r", "resume entry", "start --project --task"},
			{"e", "edit", "edit --id"},
			{"i", "toggle invoiced", "edit --id --invoiced"},
			{"p", "toggle paid", "edit --id --paid"},
			{"d", "delete", "delete --id"},
			{"enter", "details", "entries --project --task"},
		}},
		{"Ranges", []SheetKey{
			{"t", "today", "entries --from --to"},
			{"y", "yesterday", "entries --from --to"},
			{"w", "this week", "entries --from --to"},
			{"m", "this month", "entries --from --to"},
			{"a", "all time", "entries"},
			{"f", "custom range", "entries --from --to"},
		}},
		{"Clients", []SheetKey{
			{"n", "new client", "clients add"},
			{"a", "add project", "projects add --client"},
			{"e", "edit", "clients edit --id; projects edit --id"},
			{"d", "delete", "clients delete --id; projects delete --id"},
			{"→ enter", "projects", "projects"},
			{"← esc", "back to clients", NavOnly},
		}},
		{"Reports", []SheetKey{
			{"t w m y a", "today … all time", "report --range"},
			{"f", "custom range", "report --from --to"},
			{"e", "export CSV", "report --csv"},
			{"enter", "show entries", "entries --project --from --to"},
			{"e", "edit, in entries", "edit --id"},
		}},
		{"Forms", []SheetKey{
			{"tab", "next field", NavOnly}, {"shift+tab", "previous field", NavOnly},
			{"↑ ↓", "suggestions", NavOnly}, {"space", "toggle", NavOnly},
			{"enter", "save", NavOnly}, {"esc", "cancel", NavOnly},
		}},
	}
}

// keySheetColumns lays the groups out in cols columns, in order, each
// column as close to an even share of the rows as whole groups allow.
func keySheetColumns(cols int) [][]string {
	groups := KeyGroups()
	rendered := make([][]string, len(groups))
	total := 0
	for i, g := range groups {
		lines := []string{renderSegs(cBg, seg{s: fit(strings.ToUpper(g.Title), theme.KeysCol), fg: cAccent, bold: true})}
		for _, k := range g.Keys {
			cap := " " + k.Key + " "
			lines = append(lines, renderSegs(cBg,
				seg{s: cap, bg: cBgAlt, bold: true},
				seg{s: strings.Repeat(" ", max(1, theme.KeysCap+1-len([]rune(cap))))},
				seg{s: fit(k.Label, max(0, theme.KeysCol-theme.KeysCap-1)), fg: cDim},
			))
		}
		rendered[i] = lines
		total += len(lines) + 1
	}
	target := (total + cols - 1) / cols
	out := make([][]string, 1, cols)
	for _, lines := range rendered {
		cur := &out[len(out)-1]
		if len(*cur) > 0 && len(*cur)+1+len(lines) > target && len(out) < cols {
			out = append(out, nil)
			cur = &out[len(out)-1]
		}
		if len(*cur) > 0 {
			*cur = append(*cur, blankLine(theme.KeysCol))
		}
		*cur = append(*cur, lines...)
	}
	return out
}

// keySheetRows is the sheet's content for a body w wide: rows inner cells
// wide, as many columns as fit (up to tui-keys-cols).
func keySheetRows(w int) (rows []string, inner int) {
	cols := theme.KeysCols
	width := func(c int) int { return 2*theme.ModalIndent + c*theme.KeysCol + (c-1)*theme.KeysGap }
	for cols > 1 && width(cols)+2 > w {
		cols--
	}
	inner = min(width(cols), w-2)
	columns := keySheetColumns(cols)
	n := 0
	for _, c := range columns {
		n = max(n, len(c))
	}
	for i := 0; i < n; i++ {
		line := blankLine(theme.ModalIndent)
		for j, c := range columns {
			if j > 0 {
				line += blankLine(theme.KeysGap)
			}
			if i < len(c) {
				line += padTo(c[i], theme.KeysCol)
			} else {
				line += blankLine(theme.KeysCol)
			}
		}
		rows = append(rows, padTo(line, inner))
	}
	return rows, inner
}

// KeySheetRows is how many rows the sheet's keys take in a body w wide,
// so the app can tell how far it scrolls.
func KeySheetRows(w int) int {
	rows, _ := keySheetRows(w)
	return len(rows)
}

// WithKeySheet draws the keys sheet over body, dimmed to w×h. When the
// sheet is taller than the body it starts offset rows down, and its last
// row says there's more.
func WithKeySheet(body string, w, h, offset int) string {
	rows, inner := keySheetRows(w)
	room := max(1, h-2)
	var box []boxRow
	if len(rows) <= room {
		box = append(box, boxRow{blankLine(inner), dropMargin})
		for _, r := range rows {
			box = append(box, boxRow{r, dropKeep})
		}
		box = append(box, boxRow{blankLine(inner), dropMargin})
	} else {
		offset = max(0, min(offset, len(rows)-(room-1)))
		for _, r := range rows[offset:min(len(rows), offset+room-1)] {
			box = append(box, boxRow{r, dropKeep})
		}
		more := "↑↓ scroll"
		box = append(box, boxRow{padTo(blankLine(theme.ModalIndent)+renderSegs(cBg, seg{s: more, fg: cSubtle}), inner), dropKeep})
	}
	return modalOver(body, w, h, modalFrame("Keys", cText, cPrimary, inner, fitRows(box, room)))
}
