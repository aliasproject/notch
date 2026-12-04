package views

// CSV export from the Reports tab (ALI-2618): e writes the range's entries
// with report.WriteCSV, the same rows as "notch report --csv", to a new
// file in the downloads folder, and the status line says where.

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/aliasproject/notch/internal/model"
	"github.com/aliasproject/notch/internal/report"
	tea "github.com/charmbracelet/bubbletea"
)

// exportCmd writes the range's finished entries to a new CSV file.
func (m ReportsModel) exportCmd() tea.Cmd {
	entries := report.Entries(m.all, m.rng)
	rng := m.rng
	return func() tea.Msg {
		path, err := exportCSV(entries, rng)
		if errors.Is(err, errNoEntries) {
			return ErrMsg("Nothing to export: no finished entries in this range")
		}
		if err != nil {
			return ErrMsg("Export failed: " + err.Error())
		}
		return StatusMsg(fmt.Sprintf("Exported %d %s to %s", len(entries), plural(len(entries), "entry", "entries"), tildePath(path)))
	}
}

// errNoEntries is exportCSV's answer for a range with nothing in it.
var errNoEntries = errors.New("no finished entries in this range")

// exportCSV writes entries to a new file named for the range in the
// first export folder it can write to, and returns its path. It never
// overwrites: when the name is taken it adds " (2)", " (3)"… before the
// extension. The file is private to the user (0600): it holds clients'
// earnings and notes.
func exportCSV(entries []*model.Entry, r report.Range) (string, error) {
	if len(entries) == 0 {
		return "", errNoEntries
	}
	dirs, err := exportDirs()
	if err != nil {
		return "", err
	}
	var firstErr error
	for _, dir := range dirs {
		path, err := exportTo(dir, exportName(r), entries)
		if err == nil {
			return path, nil
		}
		if firstErr == nil {
			firstErr = err
		}
		// A folder we can't write to (or a read-only disk): try the next.
		if !errors.Is(err, fs.ErrPermission) && !errors.Is(err, syscall.EROFS) {
			return "", err
		}
	}
	return "", firstErr
}

// exportTo writes entries to a new file base.csv in dir, or base (2).csv
// and so on when that's taken.
func exportTo(dir, base string, entries []*model.Entry) (string, error) {
	for n := 1; n < 1000; n++ {
		name := base + ".csv"
		if n > 1 {
			name = base + " (" + strconv.Itoa(n) + ").csv"
		}
		path := filepath.Join(dir, name)
		// O_EXCL: fail rather than overwrite, even if another process
		// makes the file between the check and the write.
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if err := report.WriteCSV(f, entries); err != nil {
			f.Close()
			os.Remove(path)
			return "", err
		}
		if err := f.Close(); err != nil {
			os.Remove(path)
			return "", err
		}
		return path, nil
	}
	return "", fmt.Errorf("%s already has 999 exports named %s", tildePath(dir), base)
}

// exportName is the file name for a range, without its extension:
// notch-2026-11-30-to-2026-12-03, notch-2026-12-03 for one day,
// notch-from-2026-11-30 or notch-to-2026-12-03 for an open side, and
// notch-all-time.
func exportName(r report.Range) string {
	switch {
	case r.From == "" && r.To == "":
		return "notch-all-time"
	case r.From == "":
		return "notch-to-" + r.To
	case r.To == "":
		return "notch-from-" + r.From
	case r.From == r.To:
		return "notch-" + r.From
	}
	return "notch-" + r.From + "-to-" + r.To
}

// exportDirs is where exports can go, in order: the XDG download folder
// ($XDG_DOWNLOAD_DIR, or XDG_DOWNLOAD_DIR in user-dirs.dirs), then
// ~/Downloads, then the home folder; each only if it exists.
func exportDirs() ([]string, error) {
	home, homeErr := os.UserHomeDir()
	var candidates []string
	if d := os.Getenv("XDG_DOWNLOAD_DIR"); d != "" {
		candidates = append(candidates, expandHome(d, home))
	}
	if d := userDirsDownload(home); d != "" {
		candidates = append(candidates, d)
	}
	if homeErr == nil {
		candidates = append(candidates, filepath.Join(home, "Downloads"), home)
	}
	var out []string
	seen := map[string]bool{}
	for _, d := range candidates {
		if !filepath.IsAbs(d) || seen[d] {
			continue
		}
		seen[d] = true
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			out = append(out, d)
		}
	}
	if len(out) == 0 {
		if homeErr != nil {
			return nil, homeErr
		}
		return nil, fmt.Errorf("no downloads or home folder to save to")
	}
	return out, nil
}

// userDirsDownload reads XDG_DOWNLOAD_DIR from user-dirs.dirs in the XDG
// config folder, or "" if it isn't set there. The file is shell syntax:
// comment lines, an optional export, and a value in double quotes, single
// quotes or none, maybe followed by a comment.
func userDirsDownload(home string) string {
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if cfg == "" || !filepath.IsAbs(cfg) {
		if home == "" {
			return ""
		}
		cfg = filepath.Join(home, ".config")
	}
	f, err := os.Open(filepath.Join(cfg, "user-dirs.dirs"))
	if err != nil {
		return ""
	}
	defer f.Close()
	found := ""
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(k) != "XDG_DOWNLOAD_DIR" {
			continue
		}
		found = expandHome(shellWord(strings.TrimSpace(v)), home) // the last one wins, as in a shell
	}
	return found
}

// shellWord is the first word of v: the text inside its quotes when it
// starts with " or ', else up to a space or #.
func shellWord(v string) string {
	if v != "" && (v[0] == '"' || v[0] == '\'') {
		if end := strings.IndexByte(v[1:], v[0]); end >= 0 {
			return v[1 : 1+end]
		}
		return v[1:]
	}
	if i := strings.IndexAny(v, " \t#"); i >= 0 {
		return v[:i]
	}
	return v
}

// expandHome replaces a leading $HOME or ~ with home.
func expandHome(p, home string) string {
	if home == "" {
		return p
	}
	for _, prefix := range []string{"$HOME", "${HOME}", "~"} {
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return home + strings.TrimPrefix(p, prefix)
		}
	}
	return p
}

// tildePath shortens a path under the home folder to ~/….
func tildePath(p string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	if rel, err := filepath.Rel(home, p); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
		if rel == "." {
			return "~"
		}
		return "~/" + rel
	}
	return p
}
