package views

// The ? keys sheet (ALI-2616), drawn from the design canvas's Keys board:
// every key, grouped by tab, in a modal over the dimmed screen. The hotkey
// line then only needs the keys used most.

import (
	"strings"

	"github.com/aliasproject/notch/internal/theme"
)

type keyGroup struct {
	title string
	keys  []Hotkey
}

// keyGroups lists every key by where it works.
func keyGroups() []keyGroup {
	return []keyGroup{
		{"Everywhere", []Hotkey{{"1 2 3", "switch tab"}, {"?", "this help"}, {"q", "quit"}}},
		{"Timers", []Hotkey{
			{"n", "new timer"}, {"space", "start / stop"}, {"r", "resume entry"},
			{"e", "edit"}, {"i", "toggle invoiced"}, {"p", "toggle paid"},
			{"d", "delete"}, {"enter", "details"},
		}},
		{"Ranges", []Hotkey{
			{"t", "today"}, {"y", "yesterday"}, {"w", "this week"},
			{"m", "this month"}, {"a", "all time"}, {"f", "custom range"},
		}},
		{"Clients", []Hotkey{
			{"n", "new client"}, {"a", "add project"}, {"e", "edit"},
			{"d", "delete"}, {"→ enter", "projects"}, {"← esc", "back to clients"},
		}},
		{"Reports", []Hotkey{
			{"t w m y a", "today … all time"}, {"f", "custom range"},
			{"e", "export CSV"},
			{"enter", "show entries"}, {"e", "edit, in entries"},
		}},
		{"Forms", []Hotkey{
			{"tab", "next field"}, {"shift+tab", "previous field"}, {"↑ ↓", "suggestions"},
			{"space", "toggle"}, {"enter", "save"}, {"esc", "cancel"},
		}},
	}
}

// keySheetColumns lays the groups out in cols columns, in order, each
// column as close to an even share of the rows as whole groups allow.
func keySheetColumns(cols int) [][]string {
	groups := keyGroups()
	rendered := make([][]string, len(groups))
	total := 0
	for i, g := range groups {
		lines := []string{renderSegs(cBg, seg{s: fit(strings.ToUpper(g.title), theme.KeysCol), fg: cAccent, bold: true})}
		for _, k := range g.keys {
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
