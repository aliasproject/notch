package views

// Fitting amounts to a column without cutting them. These are the same
// functions, rules and output as the Clients tab's in ALI-2617 (#16), so
// both tabs show amounts the same way. When both PRs are on main, keep one
// copy: delete this file in favour of clients.go's, or the other way round.

import (
	"fmt"
	"math"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// fitMoney is x as money in at most w cells, never cut: "$123,456.78",
// then without the cents, "$123,457", then compact, "$123k" or "$1.2M".
func fitMoney(x float64, w int) string {
	for _, s := range []string{formatMoney(x), wholeMoney(x)} {
		if lipgloss.Width(s) <= w {
			return s
		}
	}
	return compactMoney(x)
}

// fitRate is an hourly rate in at most w cells, shortened like fitMoney.
func fitRate(r float64, w int) string {
	for _, s := range []string{formatRate(r), wholeMoney(r) + "/h"} {
		if lipgloss.Width(s) <= w {
			return s
		}
	}
	return compactMoney(r) + "/h"
}

// wholeMoney is x rounded to whole dollars: "$123,457".
func wholeMoney(x float64) string {
	return strings.TrimSuffix(formatMoney(math.Round(x)), ".00")
}

// compactMoney is x in thousands or millions: "$950", "$124k", "$1.2M".
func compactMoney(x float64) string {
	sign := ""
	if x < 0 {
		sign, x = "-", -x
	}
	switch {
	case math.Round(x) < 1000:
		return sign + fmt.Sprintf("$%.0f", x)
	case math.Round(x/1000) < 1000:
		return sign + fmt.Sprintf("$%.0fk", x/1000)
	case x < 9.95e6:
		return sign + strings.Replace(fmt.Sprintf("$%.1fM", x/1e6), ".0M", "M", 1)
	default:
		return sign + fmt.Sprintf("$%.0fM", x/1e6)
	}
}
