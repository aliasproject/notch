// Package quickadd reads the placement typed at the end of a new timer's
// task: "Logo explorations @Fieldnote Studio/Brand refresh" is the task
// "Logo explorations" for the client "Fieldnote Studio" and its project
// "Brand refresh". `notch start --task` uses it; the TUI's quick add is to
// use it too (ALI-2616), so the two read text the same way.
package quickadd

import (
	"strings"
	"unicode"
)

// Text is quick-add text split into the task and where it goes. Client
// and Project are empty when the text names no placement; Project is
// empty for "@client" alone.
type Text struct {
	Task    string
	Client  string
	Project string
}

// Placed reports whether the text named a client.
func (t Text) Placed() bool { return t.Client != "" }

// Parse splits s at its last placement marker: an "@" at the start or
// after a space, followed by a client name. Everything after the marker
// is the placement, split into client and project at the first "/" (with
// spaces and stray slashes trimmed from the project's ends). So
// the placement goes last, an "@" inside a word ("bob@example.com") is
// part of the task, and a client whose name holds a "/" can't be named
// this way. Text with no marker is all task.
func Parse(s string) Text {
	at := marker(s)
	if at < 0 {
		return Text{Task: strings.TrimSpace(s)}
	}
	client, project, _ := strings.Cut(s[at+1:], "/")
	return Text{
		Task:    strings.TrimSpace(s[:at]),
		Client:  strings.TrimSpace(client),
		Project: strings.Trim(project, " /"),
	}
}

// marker returns the byte index of the last "@" that starts s or follows
// whitespace and is followed by a client name: not whitespace, not "/",
// not the end. It returns -1 if there is none.
func marker(s string) int {
	for i := strings.LastIndexByte(s, '@'); i >= 0; i = strings.LastIndexByte(s[:i], '@') {
		before, after := s[:i], s[i+1:]
		r, _ := firstRune(after)
		startsWord := before == "" || unicode.IsSpace(lastRune(before))
		if startsWord && after != "" && r != '/' && !unicode.IsSpace(r) {
			return i
		}
	}
	return -1
}

func firstRune(s string) (rune, bool) {
	for _, r := range s {
		return r, true
	}
	return 0, false
}

func lastRune(s string) rune {
	r := []rune(s)
	return r[len(r)-1]
}
