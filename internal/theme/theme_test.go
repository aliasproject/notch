package theme

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
)

// saveGlobalState snapshots the package vars CheckReload mutates and restores
// them after the test, so tests can freely set up "as if we already loaded
// from this file" state without bleeding into other tests. It also blanks
// lastOSThemePath so tests run in isolation from whatever aliasos theme file
// (if any) happens to exist on the machine running the tests; tests that
// specifically exercise OS-theme behavior set it back explicitly.
func saveGlobalState(t *testing.T) {
	t.Helper()
	path, mtime, have, colors := lastLoadedPath, lastLoadedMTime, haveFile, Colors
	osPath, osMtime, haveOS := lastOSThemePath, lastOSThemeMTime, haveOSThemeFile
	candidates := themeCandidates
	t.Cleanup(func() {
		lastLoadedPath, lastLoadedMTime, haveFile, Colors = path, mtime, have, colors
		lastOSThemePath, lastOSThemeMTime, haveOSThemeFile = osPath, osMtime, haveOS
		themeCandidates = candidates
	})
	lastOSThemePath, lastOSThemeMTime, haveOSThemeFile = "", time.Time{}, false
	themeCandidates = func() []string { return nil }
}

func writeConfig(t *testing.T, dir, content string) string {
	t.Helper()
	path := filepath.Join(dir, "theme.conf")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return path
}

// ── LoadFrom ─────────────────────────────────────────────────────────────────

func TestLoadFrom_AppliesValidOverrides(t *testing.T) {
	dir := t.TempDir()
	path := writeConfig(t, dir, "primary = #FF0000\n# a comment\n\naccent=#00FF00\n")

	p := LoadFrom(path)
	if p.Primary != "#FF0000" {
		t.Errorf("Primary = %v, want #FF0000", p.Primary)
	}
	if p.Accent != "#00FF00" {
		t.Errorf("Accent = %v, want #00FF00", p.Accent)
	}
	// Fields not mentioned in the file keep their default value.
	if p.Success != Default.Success {
		t.Errorf("Success = %v, want unchanged default %v", p.Success, Default.Success)
	}
}

func TestLoadFrom_MissingFileReturnsDefault(t *testing.T) {
	p := LoadFrom(filepath.Join(t.TempDir(), "does-not-exist.conf"))
	if p != Default {
		t.Errorf("LoadFrom(missing file) = %+v, want Default", p)
	}
}

func TestLoadFrom_MalformedLinesAreSkippedIndividually(t *testing.T) {
	dir := t.TempDir()
	path := writeConfig(t, dir, ""+
		"primary = not-a-hex\n"+ // invalid hex, skipped
		"no-equals-sign-here\n"+ // no '=', skipped
		"unknown_key = #123456\n"+ // unrecognized key, skipped
		"bg = #0f172a\n") // valid, applied

	p := LoadFrom(path)
	if p.Primary != Default.Primary {
		t.Errorf("Primary = %v, want default %v (invalid hex should be ignored)", p.Primary, Default.Primary)
	}
	if p.Bg != "#0f172a" {
		t.Errorf("Bg = %v, want #0f172a (valid override should still apply despite other bad lines)", p.Bg)
	}
}

func TestLoadFrom_AllKnownKeys(t *testing.T) {
	dir := t.TempDir()
	path := writeConfig(t, dir, ""+
		"primary=#111111\n"+
		"accent=#222222\n"+
		"success=#333333\n"+
		"warning=#444444\n"+
		"danger=#555555\n"+
		"text=#666666\n"+
		"dim=#777777\n"+
		"subtle=#888888\n"+
		"bg=#999999\n"+
		"bg_alt=#aaaaaa\n"+
		"border=#bbbbbb\n"+
		"highlight=#cccccc\n"+
		"backdrop=#dddddd\n")

	p := LoadFrom(path)
	want := Palette{
		Primary: "#111111", Accent: "#222222", Success: "#333333",
		Warning: "#444444", Danger: "#555555", Text: "#666666",
		Dim: "#777777", Subtle: "#888888", Bg: "#999999",
		BgAlt: "#aaaaaa", Border: "#bbbbbb", Highlight: "#cccccc",
		Backdrop: "#dddddd",
	}
	if p != want {
		t.Errorf("LoadFrom = %+v, want %+v", p, want)
	}
}

// ── CheckReload ──────────────────────────────────────────────────────────────

func TestCheckReload_NoopWhenUnchanged(t *testing.T) {
	saveGlobalState(t)
	dir := t.TempDir()
	path := writeConfig(t, dir, "primary = #111111\n")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	lastLoadedPath = path
	lastLoadedMTime = info.ModTime()
	haveFile = true
	Colors = LoadFrom(path)

	if CheckReload() {
		t.Error("CheckReload() should be a no-op when the file hasn't changed since the last load")
	}
}

func TestCheckReload_ReloadsOnNewerMTime(t *testing.T) {
	saveGlobalState(t)
	dir := t.TempDir()
	path := writeConfig(t, dir, "primary = #111111\n")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	lastLoadedPath = path
	lastLoadedMTime = info.ModTime()
	haveFile = true
	Colors = LoadFrom(path)

	writeConfig(t, dir, "primary = #222222\n")
	// Force the mtime forward explicitly so this doesn't flake on filesystems
	// with coarse timestamp granularity.
	future := time.Now().Add(time.Minute)
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatal(err)
	}

	if !CheckReload() {
		t.Fatal("CheckReload() should report a change after the file is rewritten with a newer mtime")
	}
	if Colors.Primary != "#222222" {
		t.Errorf("Colors.Primary = %v, want #222222", Colors.Primary)
	}
}

func TestCheckReload_RevertsToDefaultOnDeletion(t *testing.T) {
	saveGlobalState(t)
	dir := t.TempDir()
	path := writeConfig(t, dir, "primary = #333333\n")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	lastLoadedPath = path
	lastLoadedMTime = info.ModTime()
	haveFile = true
	Colors = LoadFrom(path)

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	if !CheckReload() {
		t.Fatal("CheckReload() should report a change when the config file is removed")
	}
	if Colors != Default {
		t.Errorf("Colors after deletion = %+v, want Default", Colors)
	}

	// A second check with the file still gone should now be a no-op — not
	// re-report "changed" forever.
	if CheckReload() {
		t.Error("CheckReload() should stop reporting changes once already reverted to Default")
	}
}

func TestCheckReload_NoopWithNoConfiguredPath(t *testing.T) {
	saveGlobalState(t)
	lastLoadedPath = ""

	if CheckReload() {
		t.Error("CheckReload() should be a no-op when no config path was resolved")
	}
}

// ── OS theme (aliasos) ───────────────────────────────────────────────────────

func writeOSTheme(t *testing.T, dir, content string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	path := filepath.Join(dir, "colors.toml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return path
}

func TestPaletteFromOSTheme_RichFormatUsesNamedShades(t *testing.T) {
	kv := map[string]string{
		"background": "#0d171f", "foreground": "#b7d2e5", "accent": "#91b0de",
		"light_fg": "#c2d9e9", "dark_fg": "#899eac", "muted": "#5f6468",
		"lighter_bg": "#252e35", "green": "#99c2ed", "yellow": "#a4cbf7",
		"red": "#c79ea9", "cyan": "#9dc6e9", "bright_blue": "#afcfff",
	}

	p, ok := paletteFromOSTheme(kv)
	if !ok {
		t.Fatal("paletteFromOSTheme() ok = false, want true")
	}
	want := Palette{
		Bg: "#0d171f", Primary: "#91b0de", Text: "#c2d9e9", Dim: "#899eac",
		// muted (#5f6468) is 3.03:1 on this background: fine for Border,
		// too faint for Subtle's hint text, so it's lifted to 4.5:1 on
		// both Bg and BgAlt.
		Subtle: "#8a9aa6", Border: "#5f6468", BgAlt: "#252e35",
		Success: "#99c2ed", Warning: "#a4cbf7", Danger: "#c79ea9",
		Accent: "#9dc6e9", Highlight: "#afcfff",
		// No backdrop key: border mixed 60% over bg, about Default's
		// #3E464C.
		Backdrop: "#3e454a",
	}
	if p != want {
		t.Errorf("paletteFromOSTheme = %+v, want %+v", p, want)
	}
}

func TestPaletteFromOSTheme_MinimalFormatDerivesMissingShades(t *testing.T) {
	// Only the base trio a theme is guaranteed to define — no muted, no
	// lighter_bg, no named hues.
	kv := map[string]string{
		"background": "#000000",
		"foreground": "#ffffff",
		"accent":     "#6aa0e0",
	}

	p, ok := paletteFromOSTheme(kv)
	if !ok {
		t.Fatal("paletteFromOSTheme() ok = false, want true")
	}
	if p.Bg != "#000000" || p.Primary != "#6aa0e0" || p.Text != "#ffffff" {
		t.Fatalf("base fields wrong: %+v", p)
	}
	// Derived grays should sit strictly between Bg and Text, in order.
	toInt := func(c lipgloss.Color) int {
		r, g, b, _ := hexChannels(string(c))
		return r + g + b
	}
	bg, border, bgAlt, subtle, dim, text := toInt(p.Bg), toInt(p.Border), toInt(p.BgAlt), toInt(p.Subtle), toInt(p.Dim), toInt(p.Text)
	if !(bg < bgAlt && bgAlt < border && border < subtle && subtle < dim && dim < text) {
		t.Errorf("derived ramp not monotonic: bg=%d bgAlt=%d border=%d subtle=%d dim=%d text=%d", bg, bgAlt, border, subtle, dim, text)
	}
	// No named hues, so semantic colors fall back to the accent.
	if p.Success != p.Primary || p.Warning != p.Primary || p.Danger != p.Primary || p.Accent != p.Primary || p.Highlight != p.Primary {
		t.Errorf("semantic colors should fall back to Primary when unnamed: %+v", p)
	}
}

func TestPaletteFromOSTheme_MissingBackgroundOrForegroundFails(t *testing.T) {
	if _, ok := paletteFromOSTheme(map[string]string{"foreground": "#ffffff"}); ok {
		t.Error("paletteFromOSTheme() ok = true without background, want false")
	}
	if _, ok := paletteFromOSTheme(map[string]string{"background": "#000000"}); ok {
		t.Error("paletteFromOSTheme() ok = true without foreground, want false")
	}
}

func TestCheckReload_PicksUpOSThemeChange(t *testing.T) {
	saveGlobalState(t)
	dir := t.TempDir()
	path := writeOSTheme(t, dir, "background = \"#000000\"\nforeground = \"#ffffff\"\naccent = \"#4080c0\"\n")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	lastOSThemePath = path
	lastOSThemeMTime = info.ModTime()
	haveOSThemeFile = true
	Colors = Default

	writeOSTheme(t, dir, "background = \"#000000\"\nforeground = \"#ffffff\"\naccent = \"#60a0e0\"\n")
	future := time.Now().Add(time.Minute)
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatal(err)
	}

	if !CheckReload() {
		t.Fatal("CheckReload() should report a change after the OS theme file is rewritten with a newer mtime")
	}
	if Colors.Primary != "#60a0e0" {
		t.Errorf("Colors.Primary = %v, want #60a0e0", Colors.Primary)
	}
}

func TestCheckReload_NotchOverrideAppliesOnTopOfOSTheme(t *testing.T) {
	saveGlobalState(t)
	osDir, confDir := t.TempDir(), t.TempDir()

	osPath := writeOSTheme(t, osDir, "background = \"#000000\"\nforeground = \"#ffffff\"\naccent = \"#4080c0\"\n")
	osInfo, err := os.Stat(osPath)
	if err != nil {
		t.Fatal(err)
	}
	lastOSThemePath = osPath
	lastOSThemeMTime = osInfo.ModTime()
	haveOSThemeFile = true

	confPath := writeConfig(t, confDir, "primary = #ff00ff\n")
	confInfo, err := os.Stat(confPath)
	if err != nil {
		t.Fatal(err)
	}
	lastLoadedPath = confPath
	lastLoadedMTime = confInfo.ModTime()
	haveFile = true

	Colors = Default

	// Touch the OS theme file (unchanged content, newer mtime) to trigger a
	// reload that must re-layer the still-present notch override on top.
	future := time.Now().Add(time.Minute)
	if err := os.Chtimes(osPath, future, future); err != nil {
		t.Fatal(err)
	}

	if !CheckReload() {
		t.Fatal("CheckReload() should report a change")
	}
	if Colors.Bg != "#000000" {
		t.Errorf("Colors.Bg = %v, want #000000 (from OS theme)", Colors.Bg)
	}
	if Colors.Primary != "#ff00ff" {
		t.Errorf("Colors.Primary = %v, want #ff00ff (notch override should win over OS theme)", Colors.Primary)
	}
}

// ── Watch ────────────────────────────────────────────────────────────────────

func TestWatchDirs_ReturnsOnlyExistingDirectories(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	t.Setenv("XDG_STATE_HOME", filepath.Join(tmp, "state"))

	if got := watchDirs(); len(got) != 0 {
		t.Fatalf("watchDirs() = %v, want empty when neither directory exists", got)
	}

	notchDir := filepath.Join(tmp, "notch")
	if err := os.MkdirAll(notchDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := watchDirs(); len(got) != 1 || got[0] != notchDir {
		t.Fatalf("watchDirs() = %v, want [%v]", got, notchDir)
	}

	aliasosCurrentDir := filepath.Join(tmp, "aliasos", "current")
	if err := os.MkdirAll(aliasosCurrentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := watchDirs(); len(got) != 2 {
		t.Fatalf("watchDirs() = %v, want 2 entries", got)
	}
}

func TestWatch_ReturnsNilWhenNoWatchableDirectoryExists(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	t.Setenv("XDG_STATE_HOME", filepath.Join(tmp, "state"))

	if ch := Watch(); ch != nil {
		t.Error("Watch() should return nil when no watchable directory exists")
	}
}

func TestWatch_FiresOnOSThemeDirectorySwap(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	t.Setenv("XDG_STATE_HOME", filepath.Join(tmp, "state"))

	current := filepath.Join(tmp, "aliasos", "current")
	if err := os.MkdirAll(filepath.Join(current, "theme"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(current, "theme", "colors.toml"), []byte("background = \"#000000\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ch := Watch()
	if ch == nil {
		t.Fatal("Watch() = nil, want a channel (aliasos/current exists)")
	}

	select {
	case <-ch:
		t.Fatal("Watch() fired before any filesystem change")
	case <-time.After(200 * time.Millisecond):
	}

	// Simulate aliasos-theme-apply's actual swap mechanism: stage the new
	// theme alongside the old one, rm -rf the old, then rename the new one
	// into place — rather than editing colors.toml in place.
	next := filepath.Join(current, "next-theme")
	if err := os.MkdirAll(next, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(next, "colors.toml"), []byte("background = \"#111111\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(current, "theme")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, filepath.Join(current, "theme")); err != nil {
		t.Fatal(err)
	}

	select {
	case _, ok := <-ch:
		if !ok {
			t.Fatal("Watch() channel closed unexpectedly")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Watch() did not fire within 2s of the theme directory being swapped")
	}
}

func TestCheckReload_OSThemeDeletionFallsBackToDefault(t *testing.T) {
	saveGlobalState(t)
	dir := t.TempDir()
	path := writeOSTheme(t, dir, "background = \"#000000\"\nforeground = \"#ffffff\"\naccent = \"#4080c0\"\n")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	lastOSThemePath = path
	lastOSThemeMTime = info.ModTime()
	haveOSThemeFile = true
	Colors, _ = paletteFromOSTheme(map[string]string{"background": "#000000", "foreground": "#ffffff", "accent": "#4080c0"})

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	if !CheckReload() {
		t.Fatal("CheckReload() should report a change when the OS theme file is removed")
	}
	if Colors != Default {
		t.Errorf("Colors after OS theme deletion = %+v, want Default", Colors)
	}
}

// ── aliasOS theme location ───────────────────────────────────────────────────

func TestAliasosThemePaths_StateDirFirstThenConfig(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(tmp, "state"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "config"))

	got := aliasosThemePaths()
	want := []string{
		filepath.Join(tmp, "state", "aliasos", "current", "theme", "colors.toml"),
		filepath.Join(tmp, "config", "aliasos", "current", "theme", "colors.toml"),
	}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("aliasosThemePaths() = %v, want %v", got, want)
	}
}

func TestAliasosThemePaths_RelativeStateHomeFallsBackToHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", "relative/state")

	got := aliasosThemePaths()
	want := filepath.Join(home, ".local", "state", "aliasos", "current", "theme", "colors.toml")
	if len(got) == 0 || got[0] != want {
		t.Fatalf("aliasosThemePaths()[0] = %v, want %v", got, want)
	}
}

func TestAliasosThemePath_PicksFirstExistingCandidate(t *testing.T) {
	saveGlobalState(t)
	dir := t.TempDir()
	newer := filepath.Join(dir, "state", "colors.toml")
	older := filepath.Join(dir, "config", "colors.toml")
	themeCandidates = func() []string { return []string{newer, older} }

	if got, _ := aliasosThemePath(); got != newer {
		t.Errorf("with neither file present, aliasosThemePath() = %v, want the newest layout %v", got, newer)
	}
	writeOSTheme(t, filepath.Join(dir, "config"), "background = \"#000000\"\nforeground = \"#ffffff\"\n")
	if got, _ := aliasosThemePath(); got != older {
		t.Errorf("with only the old file present, aliasosThemePath() = %v, want %v", got, older)
	}
	writeOSTheme(t, filepath.Join(dir, "state"), "background = \"#000000\"\nforeground = \"#ffffff\"\n")
	if got, _ := aliasosThemePath(); got != newer {
		t.Errorf("with both present, aliasosThemePath() = %v, want %v", got, newer)
	}
}

func TestCheckReload_FollowsThemeMovedToStateDir(t *testing.T) {
	saveGlobalState(t)
	dir := t.TempDir()
	oldDir, newDir := filepath.Join(dir, "config"), filepath.Join(dir, "state")
	oldPath := writeOSTheme(t, oldDir, "background = \"#000000\"\nforeground = \"#ffffff\"\naccent = \"#4080c0\"\n")
	newPath := filepath.Join(newDir, "colors.toml")
	themeCandidates = func() []string { return []string{newPath, oldPath} }

	info, err := os.Stat(oldPath)
	if err != nil {
		t.Fatal(err)
	}
	lastOSThemePath, lastOSThemeMTime, haveOSThemeFile = oldPath, info.ModTime(), true

	// An aliasOS update moves the theme: the old file goes, the new one appears.
	if err := os.Remove(oldPath); err != nil {
		t.Fatal(err)
	}
	writeOSTheme(t, newDir, "background = \"#000000\"\nforeground = \"#ffffff\"\naccent = \"#60a0e0\"\n")

	if !CheckReload() {
		t.Fatal("CheckReload() should report a change when the theme moves to the state directory")
	}
	if lastOSThemePath != newPath {
		t.Errorf("lastOSThemePath = %v, want %v", lastOSThemePath, newPath)
	}
	if Colors.Primary != "#60a0e0" {
		t.Errorf("Colors.Primary = %v, want #60a0e0 from the moved theme", Colors.Primary)
	}
}

// ── Legibility ───────────────────────────────────────────────────────────────

func TestPaletteFromOSTheme_LiftsIllegibleShades(t *testing.T) {
	// Night City's keys: no light_fg/dark_fg/muted, ANSI colors only. Its
	// color8 is 3.4:1 on the background, so it must not become Dim.
	kv := map[string]string{
		"background": "#0A0C10", "foreground": "#D4E2E4", "accent": "#E8CF45",
		"color1": "#E8505B", "color2": "#63C98B", "color3": "#E8CF45", "color6": "#4FD6DE",
		"color8": "#5F6B75", "color12": "#74B8F0",
	}
	p, ok := paletteFromOSTheme(kv)
	if !ok {
		t.Fatal("paletteFromOSTheme() ok = false, want true")
	}
	text := map[string]lipgloss.Color{"Text": p.Text, "Dim": p.Dim, "Subtle": p.Subtle, "Primary": p.Primary,
		"Accent": p.Accent, "Success": p.Success, "Warning": p.Warning, "Danger": p.Danger, "Highlight": p.Highlight}
	for name, c := range text {
		for _, bg := range []lipgloss.Color{p.Bg, p.BgAlt} {
			if r := contrastRatio(string(c), string(bg)); r < 4.5 {
				t.Errorf("%s %v is %.2f:1 on %v, want at least 4.5", name, c, r, bg)
			}
		}
	}
	toSum := func(c lipgloss.Color) int {
		r, g, b, _ := hexChannels(string(c))
		return r + g + b
	}
	if !(toSum(p.Text) > toSum(p.Dim) && toSum(p.Dim) > toSum(p.Subtle)) {
		t.Errorf("text > dim > subtle broken: Text=%v Dim=%v Subtle=%v", p.Text, p.Dim, p.Subtle)
	}
	if r := contrastRatio(string(p.Border), string(p.Bg)); r < 3 {
		t.Errorf("Border %v is %.2f:1, want at least 3", p.Border, r)
	}
	// Shades that already pass are left exactly as the theme set them.
	if p.Success != "#63C98B" {
		t.Errorf("legible shade was changed: Success=%v", p.Success)
	}
	// Danger passes on Bg (5.0:1) but not on the selected-row BgAlt, so it
	// must be lifted.
	if p.Danger == "#E8505B" {
		t.Errorf("Danger %v was left at %.2f:1 on BgAlt %v", p.Danger, contrastRatio("#E8505B", string(p.BgAlt)), p.BgAlt)
	}
}

func TestContrastRatio_KnownValues(t *testing.T) {
	if r := contrastRatio("#000000", "#ffffff"); r < 20.99 || r > 21.01 {
		t.Errorf("black on white = %.3f, want 21", r)
	}
	if r := contrastRatio("#C2D9E9", "#899EAC"); r < 1.90 || r > 1.92 {
		t.Errorf("text on subtle = %.3f, want 1.91", r)
	}
}

func TestCheckReload_ReturnsToStateDirAfterSwapWindow(t *testing.T) {
	saveGlobalState(t)
	dir := t.TempDir()
	stateDir, configDir := filepath.Join(dir, "state"), filepath.Join(dir, "config")
	statePath := filepath.Join(stateDir, "colors.toml")
	// A leftover old-layout theme from before an aliasOS update.
	configPath := writeOSTheme(t, configDir, "background = \"#000000\"\nforeground = \"#ffffff\"\naccent = \"#4080c0\"\n")
	themeCandidates = func() []string { return []string{statePath, configPath} }

	// A check lands mid-swap, while the state theme is briefly missing, so
	// notch falls back to the leftover file.
	lastOSThemePath = statePath
	CheckReload()
	if lastOSThemePath != configPath {
		t.Fatalf("mid-swap lastOSThemePath = %v, want the leftover %v", lastOSThemePath, configPath)
	}

	// The swap finishes: the next check must go back to the state theme.
	writeOSTheme(t, stateDir, "background = \"#000000\"\nforeground = \"#ffffff\"\naccent = \"#60a0e0\"\n")
	if !CheckReload() {
		t.Fatal("CheckReload() should report a change once the state theme is back")
	}
	if lastOSThemePath != statePath {
		t.Errorf("lastOSThemePath = %v, want %v", lastOSThemePath, statePath)
	}
	if Colors.Primary != "#60a0e0" {
		t.Errorf("Colors.Primary = %v, want #60a0e0 from the state theme", Colors.Primary)
	}
}

// A theme.conf that changes bg (or border) without a backdrop gets one
// mixed from them, like every other theme, not the default's: a light bg
// mustn't keep a backdrop meant for a dark one. It's the rule aliasOS
// themes use.
func TestLoadFrom_BackdropFollowsBg(t *testing.T) {
	dir := t.TempDir()
	p := LoadFrom(writeConfig(t, dir, "bg=#ffffff\n"))
	if want := blend("#ffffff", string(Default.Border), 0.6); p.Backdrop != want {
		t.Errorf("backdrop = %v, want %v mixed from the new bg", p.Backdrop, want)
	}
	if r := contrastRatio(string(p.Backdrop), string(p.Bg)); r < 1.5 || r > 4.5 {
		t.Errorf("backdrop on bg = %.2f:1, want it dim but visible (inactive text is exempt)", r)
	}
	p = LoadFrom(writeConfig(t, dir, "bg=#ffffff\nbackdrop=#aaaaaa\n"))
	if p.Backdrop != "#aaaaaa" {
		t.Errorf("an explicit backdrop = %v, want #aaaaaa kept", p.Backdrop)
	}
}
