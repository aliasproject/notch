package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/aliasproject/notch/internal/db"
	"github.com/aliasproject/notch/internal/model"
	"github.com/aliasproject/notch/internal/theme"
	"github.com/aliasproject/notch/internal/ui/views"
	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Tab indices
const (
	TabTimers   = 0
	TabProjects = 1
	TabClients  = 2
	TabReports  = 3
)

var tabNames = []string{"Timers", "Projects", "Clients", "Reports"}

// palette mirrors views/common.go's theme.Colors — kept as its own copy since
// app.go's bars are self-contained (see renderTopBar and renderBottomBar,
// which rebuild their lipgloss.Styles from these vars on
// every render call, unlike views' cached Style* vars). refreshAppTheme keeps
// this copy in sync with theme.Colors — called at init and again whenever
// theme.CheckReload reports a change (see the TickMsg handler below).
var (
	appColorPrimary   lipgloss.Color
	appColorGreen     lipgloss.Color
	appColorDanger    lipgloss.Color
	appColorDim       lipgloss.Color
	appColorSubtle    lipgloss.Color
	appColorText      lipgloss.Color
	appColorBg        lipgloss.Color
	appColorBgAlt     lipgloss.Color
	appColorBorder    lipgloss.Color
	appColorHighlight lipgloss.Color
)

func init() { refreshAppTheme() }

func refreshAppTheme() {
	appColorPrimary = theme.Colors.Primary
	appColorGreen = theme.Colors.Success
	appColorDanger = theme.Colors.Danger
	appColorDim = theme.Colors.Dim
	appColorSubtle = theme.Colors.Subtle
	appColorText = theme.Colors.Text
	appColorBg = theme.Colors.Bg
	appColorBgAlt = theme.Colors.BgAlt
	appColorBorder = theme.Colors.Border
	appColorHighlight = theme.Colors.Highlight
}

// TickMsg is sent every second to update the running timer display.
type TickMsg time.Time

func tickCmd() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg {
		return TickMsg(t)
	})
}

// themeWatch fires whenever the OS theme or notch's theme.conf changes on
// disk, so a theme switch is reflected within milliseconds rather than
// waiting for TickMsg's once-a-second poll. Started once at package init;
// nil if the filesystem watcher couldn't be set up, in which case TickMsg's
// poll (still run every tick regardless) remains the only path.
var themeWatch = theme.Watch()

// themeWatchMsg is sent when themeWatch fires.
type themeWatchMsg struct{}

// watchThemeCmd waits on themeWatch and reports it as a themeWatchMsg.
// Returns nil if there's no watcher to wait on.
func watchThemeCmd() tea.Cmd {
	if themeWatch == nil {
		return nil
	}
	return func() tea.Msg {
		if _, ok := <-themeWatch; !ok {
			return nil
		}
		return themeWatchMsg{}
	}
}

// dbWatchMsg is sent when m.dbWatch fires -- an external write to the
// database (see db.Watch). Unlike themeWatch, this can't be a package-level
// var: it needs the DB's own path, which isn't known until New() opens it.
type dbWatchMsg struct{}

// watchDbCmd waits on m.dbWatch and reports it as a dbWatchMsg. Returns nil
// if there's no watcher to wait on (db.Watch failed to start), in which
// case TickMsg's own slower fallback reload remains the only path.
func (m AppModel) watchDbCmd() tea.Cmd {
	if m.dbWatch == nil {
		return nil
	}
	ch := m.dbWatch
	return func() tea.Msg {
		if _, ok := <-ch; !ok {
			return nil
		}
		return dbWatchMsg{}
	}
}

// AppModel is the root Bubble Tea model.
type AppModel struct {
	db        *db.DB
	width     int
	height    int
	activeTab int
	running   *model.Entry
	err       string
	statusMsg string

	// dbWatch fires shortly after an external write to the database (see
	// db.Watch) -- the fast path for picking up an entry added/edited by
	// another process (another notch invocation, or the aliasOS/Omarchy
	// bar-widget plugin) without waiting on tickFallbackTicks below.
	dbWatch <-chan struct{}
	// Counts TickMsg firings (once/second) so the Timers tab's entry list
	// only gets a *full* reload every tickFallbackInterval ticks as a
	// fallback, not every single tick -- dbWatch is the fast path; this
	// just guards against a watch that failed to start or missed an event.
	tickCount int

	// showKeys is the ? keys sheet, open over the active tab; keysOffset
	// scrolls it on a terminal too short for all of it.
	showKeys   bool
	keysOffset int

	timers   views.TimersModel
	projects views.ProjectsModel
	clients  views.ClientsModel
	reports  views.ReportsModel
}

// tickFallbackTicks is how many once-a-second TickMsgs pass between the
// Timers tab's own fallback entry-list reloads, when dbWatch doesn't cover
// it. 10s is generous slack for "external change dbWatch somehow missed",
// not the primary way changes are picked up.
const tickFallbackTicks = 10

type appKeyMap struct {
	Tab1 key.Binding
	Tab2 key.Binding
	Tab3 key.Binding
	Tab4 key.Binding
	Quit key.Binding
}

var appKeys = appKeyMap{
	Tab1: key.NewBinding(key.WithKeys("1")),
	Tab2: key.NewBinding(key.WithKeys("2")),
	Tab3: key.NewBinding(key.WithKeys("3")),
	Tab4: key.NewBinding(key.WithKeys("4")),
	Quit: key.NewBinding(key.WithKeys("q", "ctrl+c")),
}

func New(database *db.DB) (AppModel, error) {
	running, err := database.GetRunningEntry()
	if err != nil {
		return AppModel{}, fmt.Errorf("get running entry: %w", err)
	}

	return AppModel{
		db:        database,
		activeTab: TabTimers,
		running:   running,
		dbWatch:   db.Watch(database),
		timers:    views.NewTimers(database),
		projects:  views.NewProjects(database),
		clients:   views.NewClients(database),
		reports:   views.NewReports(database),
	}, nil
}

func (m AppModel) Init() tea.Cmd {
	return tea.Batch(
		tickCmd(),
		watchThemeCmd(),
		m.watchDbCmd(),
		m.timers.Init(),
		m.projects.Init(),
		m.clients.Init(),
		m.reports.Init(),
	)
}

func (m AppModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd

	switch msg := msg.(type) {

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		cw, ch := m.contentDims()
		m.timers.SetSize(cw, ch)
		m.projects.SetSize(cw, ch)
		m.clients.SetSize(cw, ch)
		m.reports.SetSize(cw, ch)
		return m, nil

	case TickMsg:
		cmds = append(cmds, tickCmd())
		m.running, _ = m.db.GetRunningEntry()
		// Fallback only: dbWatch (see the dbWatchMsg case below) is the
		// fast, primary path for picking up an entry added/edited from
		// outside this process (another notch invocation, or the
		// aliasOS/Omarchy bar-widget plugin) -- reloading the full entry
		// list every single tick regardless of whether anything changed
		// was wasteful. This just guards against dbWatch having failed to
		// start or missed an event, so a full reload still happens
		// eventually (every tickFallbackTicks seconds) rather than never.
		m.tickCount++
		if m.tickCount >= tickFallbackTicks {
			m.tickCount = 0
			cmds = append(cmds, m.timers.Init(), m.reports.Init())
		}
		if theme.CheckReload() {
			refreshAppTheme()
			views.RefreshTheme()
		}

	case dbWatchMsg:
		cmds = append(cmds, m.watchDbCmd())
		m.tickCount = 0
		m.running, _ = m.db.GetRunningEntry()
		// Reloads the Timers tab's own entry list -- not just the
		// top-level "is anything running" flag above -- since
		// TimersModel.entries is a cached snapshot only otherwise
		// reloaded on its own actions or Init(). Reusing Init() (already
		// public, already what the tab-switch keybinding calls) rather
		// than reaching into views' own unexported loadTimerEntriesCmd.
		// Its timerEntriesMsg result only clamps TimersModel's
		// cursor/offset into bounds -- it doesn't reset them -- so this
		// doesn't disrupt scrolling/selection while browsing. Broadcast
		// to every tab regardless of which is active (same as TickMsg's
		// own unconditional theme-reload check): the other three tabs
		// simply have no case for timerEntriesMsg and ignore it.
		cmds = append(cmds, m.timers.Init())
		// The Reports tab's report too, so a stopped timer or a CLI edit
		// shows there, and e exports what's in the database now.
		cmds = append(cmds, m.reports.Init())

	case themeWatchMsg:
		cmds = append(cmds, watchThemeCmd())
		if theme.CheckReload() {
			refreshAppTheme()
			views.RefreshTheme()
		}

	case tea.KeyMsg:
		if m.showKeys {
			return m.updateKeySheet(msg)
		}
		if !m.activeViewBusy() && msg.String() == "?" {
			m.showKeys, m.keysOffset = true, 0
			return m, nil
		}
		if !m.activeViewBusy() {
			switch {
			case key.Matches(msg, appKeys.Quit):
				return m, tea.Quit
			case key.Matches(msg, appKeys.Tab1):
				m.activeTab = TabTimers
				m.timers = m.timers.CloseDetail()
				return m, m.timers.Init()
			case key.Matches(msg, appKeys.Tab2):
				m.activeTab = TabProjects
				m.timers = m.timers.CloseDetail()
				return m, m.projects.Init()
			case key.Matches(msg, appKeys.Tab3):
				m.activeTab = TabClients
				m.timers = m.timers.CloseDetail()
				return m, m.clients.Init()
			case key.Matches(msg, appKeys.Tab4):
				m.activeTab = TabReports
				m.timers = m.timers.CloseDetail()
				return m, m.reports.Init()
			}
		}
		// In a form or modal q is typing: only ctrl+c quits there.
		if msg.Type == tea.KeyCtrlC {
			return m, tea.Quit
		}

	case views.StatusMsg:
		m.statusMsg = string(msg)
		m.err = ""
		return m, nil

	case views.ErrMsg:
		m.err = string(msg)
		m.statusMsg = ""
		return m, nil

	case views.RunningChangedMsg:
		m.running, _ = m.db.GetRunningEntry()
	}

	// Key events → active tab only. Everything else → all tabs.
	if _, isKey := msg.(tea.KeyMsg); isKey {
		switch m.activeTab {
		case TabTimers:
			u, c := m.timers.Update(msg)
			m.timers = u
			cmds = append(cmds, c)
		case TabProjects:
			u, c := m.projects.Update(msg)
			m.projects = u
			cmds = append(cmds, c)
		case TabClients:
			u, c := m.clients.Update(msg)
			m.clients = u
			cmds = append(cmds, c)
		case TabReports:
			u, c := m.reports.Update(msg)
			m.reports = u
			cmds = append(cmds, c)
		}
	} else {
		u1, c1 := m.timers.Update(msg)
		m.timers = u1
		cmds = append(cmds, c1)

		u2, c2 := m.projects.Update(msg)
		m.projects = u2
		cmds = append(cmds, c2)

		u3, c3 := m.clients.Update(msg)
		m.clients = u3
		cmds = append(cmds, c3)

		u4, c4 := m.reports.Update(msg)
		m.reports = u4
		cmds = append(cmds, c4)
	}

	return m, tea.Batch(cmds...)
}

// updateKeySheet handles a key while the keys sheet is open: esc or ?
// closes it, the arrows scroll it, q quits, and the rest do nothing.
func (m AppModel) updateKeySheet(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "?":
		m.showKeys = false
	case "up", "k":
		m.keysOffset = max(0, m.keysOffset-1)
	case "down", "j":
		cw, ch := m.contentDims()
		m.keysOffset = min(m.keysOffset+1, max(0, views.KeySheetRows(cw-2*theme.Margin)-(ch-5)))
	case "q", "ctrl+c":
		return m, tea.Quit
	}
	return m, nil
}

// ── View ──────────────────────────────────────────────────────────────────────

func (m AppModel) View() string {
	if m.width == 0 {
		return ""
	}
	if m.width < MinWidth || m.height < MinHeight {
		return m.viewTooSmall()
	}

	return lipgloss.JoinVertical(lipgloss.Left,
		m.renderTopBar(),
		m.renderBody(),
		m.renderBottomBar(),
	)
}

// viewTooSmall fills the terminal with a centred note of the size notch
// needs, instead of a layout that would wrap and overlap below it.
func (m AppModel) viewTooSmall() string {
	msg := truncateStr("Terminal too small", m.width) + "\n" +
		truncateStr(fmt.Sprintf("need at least %d×%d", MinWidth, MinHeight), m.width)
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center,
		lipgloss.NewStyle().Foreground(appColorText).Background(appColorBg).Align(lipgloss.Center).Render(msg),
		lipgloss.WithWhitespaceBackground(appColorBg))
}

// paint renders s in fg on bg, bold or not. Every fragment of a bar carries
// its own background: each Render ends with an SGR reset, so an unstyled
// gap would show the terminal's default background instead of the bar's.
func paint(s string, fg, bg lipgloss.Color, bold bool) string {
	return lipgloss.NewStyle().Foreground(fg).Background(bg).Bold(bold).Render(s)
}

// tabLabel is one tab in the tab bar: " 1 Timers ".
func tabLabel(i int) string { return fmt.Sprintf(" %d %s ", i+1, tabNames[i]) }

func wordmark() string { return theme.GlyphWordmark + " notch" }

// tabStrip is the tab bar's left side at one level of compression: 0 is the
// full wordmark and tab names; 1 keeps only the active tab's name; 2 also
// shortens the wordmark to its mark. under is the active tab's columns, for
// the underline in the rule below.
type tabStrip struct {
	s                  string
	width              int
	underFrom, underTo int
}

func (m AppModel) tabStrip(level int) tabStrip {
	bg := appColorBgAlt
	mark, gap := wordmark(), strings.Repeat(" ", theme.WordmarkGap)
	if level >= 2 {
		mark, gap = theme.GlyphWordmark, strings.Repeat(" ", theme.TabGap)
	}
	st := tabStrip{s: paint(strings.Repeat(" ", theme.Margin), appColorText, bg, false) +
		paint(mark, appColorHighlight, bg, true) + paint(gap, appColorText, bg, false)}
	col := theme.Margin + lipgloss.Width(mark) + len(gap)
	for i := range tabNames {
		if i > 0 {
			st.s += paint(strings.Repeat(" ", theme.TabGap), appColorText, bg, false)
			col += theme.TabGap
		}
		num, name, _ := strings.Cut(strings.TrimSpace(tabLabel(i)), " ")
		nameFg, bold := appColorDim, false
		if i == m.activeTab {
			nameFg, bold = appColorText, true
		} else if level >= 1 {
			name = ""
		}
		label := " " + num + " "
		st.s += paint(" ", appColorText, bg, false) + paint(num, appColorSubtle, bg, false)
		if name != "" {
			label += name + " "
			st.s += paint(" ", appColorText, bg, false) + paint(name, nameFg, bg, bold)
		}
		st.s += paint(" ", appColorText, bg, false)
		if i == m.activeTab {
			st.underFrom, st.underTo = col, col+lipgloss.Width(label)
		}
		col += lipgloss.Width(label)
	}
	st.width = col
	return st
}

// renderTopBar renders the tab bar and the rule under it: the wordmark, the
// numbered tabs, and the running timer (or idle) on the right; the rule
// carries a primary underline under the active tab. The running pill comes
// first: when the bar is short, the task name goes, then the inactive tabs'
// names, then the wordmark's name.
func (m AppModel) renderTopBar() string {
	bg := appColorBgAlt
	margin := paint(strings.Repeat(" ", theme.Margin), appColorText, bg, false)
	var pill string
	if r := m.running; r != nil {
		// Whole seconds, cut rather than rounded, like the Timers view's
		// hero and rows, so the pill never runs a second ahead of them.
		elapsed := max(0, time.Since(r.StartTime).Truncate(time.Second))
		pill = paint(" "+theme.GlyphLive+" "+model.FormatDuration(elapsed)+" ", appColorBg, appColorGreen, true)
	} else {
		pill = paint(theme.GlyphLive+" idle", appColorSubtle, bg, false)
	}
	pillW := lipgloss.Width(pill) + theme.Margin

	st := m.tabStrip(0)
	for level := 1; level <= 2 && st.width+1+pillW > m.width; level++ {
		st = m.tabStrip(level)
	}

	right := pill + margin
	if r := m.running; r != nil {
		if room := m.width - st.width - pillW - 3; room >= 4 {
			right = paint(truncateStr(r.Task, room)+" ", appColorText, bg, false) + right
		}
	}
	gap := max(1, m.width-st.width-lipgloss.Width(right))
	line := st.s + paint(strings.Repeat(" ", gap), appColorText, bg, false) + right
	line = lipgloss.NewStyle().MaxWidth(m.width).Render(line)

	underFrom, underTo := min(st.underFrom, m.width), min(st.underTo, m.width)
	ruleLine := paint(strings.Repeat("─", underFrom), appColorBorder, appColorBg, false) +
		paint(strings.Repeat("━", underTo-underFrom), appColorPrimary, appColorBg, false) +
		paint(strings.Repeat("─", max(0, m.width-underTo)), appColorBorder, appColorBg, false)
	return line + "\n" + ruleLine
}

// hotkeySep separates hotkey chips in the hotkey line.
var hotkeySep = strings.Repeat(" ", theme.KeyGap)

// renderHotkeyChip renders one key: its cap (the key on bg_alt) and label.
func renderHotkeyChip(h views.Hotkey) string {
	return paint(" "+h.Key+" ", appColorText, appColorBgAlt, true) +
		paint(" "+h.Label, appColorSubtle, appColorBg, false)
}

func hotkeyChipWidth(h views.Hotkey) int {
	return lipgloss.Width(h.Key) + 2 + 1 + lipgloss.Width(h.Label)
}

// renderBottomBar renders a rule, then one line: the active view's keys
// on the left and the latest status or error on the right. The message
// comes first: it takes the room it needs (cut only past the whole line),
// and the keys get what's left, dropped whole from the end, never cut
// mid-chip.
func (m AppModel) renderBottomBar() string {
	bg := appColorBg
	inner := max(10, m.width-2*theme.Margin)

	var msg string
	switch {
	case m.activeViewFieldErrors() > 0:
		// An open form's errors sit under their fields; this counts them.
		msg = paint(truncateStr("✕ "+views.FixingText(m.activeViewFieldErrors()), inner), appColorDanger, bg, true)
	case m.err != "":
		msg = paint(truncateStr("✕ "+m.err, inner), appColorDanger, bg, true)
	case m.statusMsg != "":
		msg = paint(truncateStr("✓ "+m.statusMsg, inner), appColorGreen, bg, false)
	}
	room := inner
	if msg != "" {
		room -= lipgloss.Width(msg) + theme.KeyGap
	}

	// q quit comes last, so it's the first key dropped when the line is
	// short.
	keys, w := "", 0
	quit := views.Hotkey{Key: "q", Label: "quit"}
	if m.activeViewBusy() && !m.showKeys {
		quit.Key = "ctrl+c"
	}
	for i, h := range append(m.activeViewHelp(), quit) {
		cw := hotkeyChipWidth(h)
		if i > 0 {
			cw += len(hotkeySep)
		}
		if w+cw > room {
			break
		}
		if i > 0 {
			keys += paint(hotkeySep, appColorSubtle, bg, false)
		}
		keys += renderHotkeyChip(h)
		w += cw
	}

	// With no message, the right end says where every key is, when the
	// keys leave room for it (not in a form, where ? types).
	if msg == "" && !m.showKeys && !m.activeViewBusy() {
		if hint := "? all keys"; inner-w >= len(hint)+theme.KeyGap {
			msg = paint(hint, appColorSubtle, bg, false)
		}
	}
	margin := paint(strings.Repeat(" ", theme.Margin), appColorText, bg, false)
	gap := max(0, inner-w-lipgloss.Width(msg))
	line := margin + keys + paint(strings.Repeat(" ", gap), appColorText, bg, false) + msg + margin
	ruleLine := paint(strings.Repeat("─", m.width), appColorBorder, bg, false)
	return ruleLine + "\n" + lipgloss.NewStyle().MaxWidth(m.width).Render(line)
}

// truncateStr cuts s to at most max terminal cells, ending in "…" when it
// cuts. Like views' truncate, it counts display width, not runes.
func truncateStr(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= max {
		return s
	}
	if max == 1 {
		return ansi.Truncate(s, 1, "")
	}
	return ansi.Truncate(s, max, "…")
}

// renderBody renders the centered content column.
func (m AppModel) renderBody() string {
	_, ch := m.contentDims()
	cw := ContentWidth(m.width)
	pad := ContentPad(m.width)

	var view string
	switch m.activeTab {
	case TabTimers:
		view = m.timers.View()
	case TabProjects:
		view = m.projects.View()
	case TabClients:
		view = m.clients.View()
	case TabReports:
		view = m.reports.View()
	}
	if m.showKeys {
		view = views.WithKeySheet(view, cw-2*theme.Margin, ch-2, m.keysOffset)
	}

	// Content column. Height is a minimum (pads short views to fill the
	// space); MaxHeight is the hard ceiling: on a very short terminal a
	// view's fixed lines can exceed ch, and without clipping the whole
	// frame grows past m.height and scrolls the top bar off-screen.
	column := lipgloss.NewStyle().
		Width(cw).
		Height(ch).
		MaxHeight(ch).
		Background(appColorBg).
		Padding(1, theme.Margin).
		Render(view)

	// Skip gutters only when the column truly fills the whole row (m.width
	// <= MaxContentWidth, so cw == m.width) — not just when pad == 0.
	// ContentPad truncates (m.width-cw)/2, so it can floor to 0 even past
	// MaxContentWidth (e.g. m.width=151, cw=150: a real 1-column leftover
	// that still needs a gutter). Returning `column` alone on pad==0 skipped
	// that leftover column entirely, same underlying mismatch as below but
	// via this early return instead of the split.
	if m.width == cw {
		return column
	}

	// Gutters match the body background — no color blocks. The right gutter
	// gets the true remainder (m.width - cw - pad), not `pad` again: reusing
	// the same truncated pad for both sides left the row 1 column short of
	// m.width whenever (m.width - cw) is odd — a mismatch against the top
	// bar/hotkey bar/footer, which all render at the full Width(m.width).
	leftGutter := lipgloss.NewStyle().
		Background(appColorBg).
		Width(pad).
		Height(ch).
		Render("")
	rightPad := m.width - cw - pad
	rightGutter := lipgloss.NewStyle().
		Background(appColorBg).
		Width(rightPad).
		Height(ch).
		Render("")

	return lipgloss.JoinHorizontal(lipgloss.Top, leftGutter, column, rightGutter)
}

// ── Helpers ───────────────────────────────────────────────────────────────────

func (m AppModel) activeViewBusy() bool {
	switch m.activeTab {
	case TabTimers:
		return m.timers.IsBusy()
	case TabProjects:
		return m.projects.IsBusy()
	case TabClients:
		return m.clients.IsBusy()
	case TabReports:
		return m.reports.IsBusy()
	}
	return false
}

// activeViewHelp returns the active view's contextual hotkeys for its
// current mode, mirroring the activeViewBusy() dispatch pattern.
func (m AppModel) activeViewHelp() []views.Hotkey {
	if m.showKeys {
		return []views.Hotkey{{Key: "esc", Label: "close"}, {Key: "?", Label: "close"}}
	}
	switch m.activeTab {
	case TabTimers:
		return m.timers.Help()
	case TabProjects:
		return m.projects.Help()
	case TabClients:
		return m.clients.Help()
	case TabReports:
		return m.reports.Help()
	}
	return nil
}

// activeViewFieldErrors is how many fields of the active tab's open form
// need fixing.
func (m AppModel) activeViewFieldErrors() int {
	switch m.activeTab {
	case TabTimers:
		return m.timers.FieldErrors()
	case TabProjects:
		return m.projects.FieldErrors()
	case TabClients:
		return m.clients.FieldErrors()
	case TabReports:
		return m.reports.FieldErrors()
	}
	return 0
}

// contentDims returns the width and height of the centered content column.
// The chrome (top bar + banner + footer) height is set in styles.go.
func (m AppModel) contentDims() (width, height int) {
	return ContentWidth(m.width), m.height - ChromeRows
}
