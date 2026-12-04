// Command build writes notch's generated design code from design/tokens.json,
// the one source for its colours, sizes and glyphs.
//
//	go run ./design/build          # rewrite the generated files
//	go run ./design/build -check   # fail if they're stale, a contrast pair
//	                               # fails, or a colour is hard-coded elsewhere
//
// Run it from the repository root. It writes:
//
//   - internal/theme/tokens_gen.go: the TUI's Default palette, glyphs and gutter
//   - internal/ui/layout_gen.go: the TUI's layout constants
//   - landing/tokens.js and landing/tokens.css: the landing page's colours
//   - the theme.conf samples between design/build markers in README.md and
//     landing/index.html
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/format"
	"go/scanner"
	"go/token"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const tokensPath = "design/tokens.json"

// Token is one {name, value, usage} entry. Value is a string or a number.
type Token struct {
	Name  string `json:"name"`
	Value any    `json:"value"`
	Usage string `json:"usage"`
}

// Family is the list shape every token family but type uses.
type Family struct {
	Tokens []Token `json:"tokens"`
}

// Pair is a text/background pair that must reach Min contrast.
type Pair struct {
	FG    string  `json:"fg"`
	BG    string  `json:"bg"`
	Min   float64 `json:"min"`
	Usage string  `json:"usage"`
}

// Tokens is design/tokens.json.
type Tokens struct {
	Name    string `json:"name"`
	Color   Family `json:"color"`
	Spacing Family `json:"spacing"`
	Size    Family `json:"size"`
	Radius  Family `json:"radius"`
	Shadow  Family `json:"shadow"`
	Opacity Family `json:"opacity"`
	Glyph   Family `json:"glyph"`
	Type    struct {
		Families map[string]string `json:"families"`
	} `json:"type"`
	Contrast struct {
		Pairs []Pair `json:"pairs"`
	} `json:"contrast"`
}

// paletteFields maps the palette's colour tokens to theme.Palette's fields,
// in the struct's order. Every one must be in tokens.json.
var paletteFields = []struct{ token, field string }{
	{"primary", "Primary"}, {"accent", "Accent"}, {"success", "Success"},
	{"warning", "Warning"}, {"danger", "Danger"}, {"text", "Text"},
	{"dim", "Dim"}, {"subtle", "Subtle"}, {"bg", "Bg"}, {"bg_alt", "BgAlt"},
	{"border", "Border"}, {"highlight", "Highlight"}, {"backdrop", "Backdrop"},
}

// tailwindNames renames tokens whose name clashes with a Tailwind utility
// (text-text, border-border) or isn't a valid bare key.
var tailwindNames = map[string]string{"text": "ink", "border": "line", "bg_alt": "bgalt", "code_bg": "codebg", "kbd_fill": "kbdfill"}

// swatchOrder is the landing page's palette grid, accents first.
var swatchOrder = []string{"primary", "accent", "success", "warning", "danger", "highlight", "text", "dim", "subtle", "bg", "bg_alt", "border"}

// landingSample is the landing page's short theme.conf example.
var landingSample = []string{"primary", "accent", "success", "warning", "danger", "bg"}

func main() {
	check := flag.Bool("check", false, "report stale generated files, failing contrast pairs and hard-coded colours; write nothing")
	flag.Parse()

	t, err := load(tokensPath)
	if err != nil {
		fail(err)
	}
	outputs, err := render(t)
	if err != nil {
		fail(err)
	}

	var problems []string
	paths := make([]string, 0, len(outputs))
	for p := range outputs {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		want := outputs[p]
		have, _ := os.ReadFile(p)
		if bytes.Equal(have, want) {
			continue
		}
		if *check {
			problems = append(problems, fmt.Sprintf("%s is out of date: run `go run ./design/build`", p))
			continue
		}
		if err := os.WriteFile(p, want, 0o644); err != nil {
			fail(err)
		}
		fmt.Println("wrote", p)
	}
	if *check {
		problems = append(problems, contrastProblems(t)...)
		problems = append(problems, hardCoded(outputs)...)
		if len(problems) > 0 {
			for _, p := range problems {
				fmt.Fprintln(os.Stderr, p)
			}
			os.Exit(1)
		}
		fmt.Printf("design tokens: %d generated files current, %d contrast pairs pass, no hard-coded colours\n", len(outputs), len(t.Contrast.Pairs))
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "design/build:", err)
	os.Exit(1)
}

func load(path string) (*Tokens, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var t Tokens
	if err := json.Unmarshal(b, &t); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	seen := map[string]bool{}
	for _, f := range []Family{t.Color, t.Spacing, t.Size, t.Radius, t.Shadow, t.Opacity, t.Glyph} {
		for _, tok := range f.Tokens {
			if seen[tok.Name] {
				return nil, fmt.Errorf("%s: token %q is defined twice", path, tok.Name)
			}
			seen[tok.Name] = true
			if strings.TrimSpace(tok.Usage) == "" {
				return nil, fmt.Errorf("%s: token %q has no usage note", path, tok.Name)
			}
		}
	}
	for _, p := range t.Contrast.Pairs {
		if p.Min < 1 {
			return nil, fmt.Errorf("%s: contrast pair %s on %s needs a min ratio (4.5 for text, 3 for borders)", path, p.FG, p.BG)
		}
	}
	return &t, nil
}

// ── Lookups ──────────────────────────────────────────────────────────────────

func find(f Family, name string) (Token, bool) {
	for _, t := range f.Tokens {
		if t.Name == name {
			return t, true
		}
	}
	return Token{}, false
}

func str(f Family, name string) (string, error) {
	t, ok := find(f, name)
	if !ok {
		return "", fmt.Errorf("token %q is missing", name)
	}
	switch v := t.Value.(type) {
	case string:
		return v, nil
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), nil
	}
	return "", fmt.Errorf("token %q has a value that's neither a string nor a number", name)
}

func integer(f Family, name string) (int, error) {
	t, ok := find(f, name)
	if !ok {
		return 0, fmt.Errorf("token %q is missing", name)
	}
	v, ok := t.Value.(float64)
	if !ok || v != math.Trunc(v) {
		return 0, fmt.Errorf("token %q must be a whole number", name)
	}
	return int(v), nil
}

var hex6 = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

func hexColor(t *Tokens, name string) (string, error) {
	v, err := str(t.Color, name)
	if err != nil {
		return "", err
	}
	if !hex6.MatchString(v) {
		return "", fmt.Errorf("colour %q must be #RRGGBB, got %q", name, v)
	}
	return v, nil
}

func usage(f Family, name string) string {
	t, _ := find(f, name)
	return t.Usage
}

// ── Rendering ────────────────────────────────────────────────────────────────

const goHeader = "// Code generated by design/build from design/tokens.json; DO NOT EDIT.\n\n"
const textHeader = "Generated by design/build from design/tokens.json. Do not edit; change the token file and run `go run ./design/build`."

func render(t *Tokens) (map[string][]byte, error) {
	out := map[string][]byte{}
	steps := []struct {
		path string
		fn   func(*Tokens) ([]byte, error)
	}{
		{"internal/theme/tokens_gen.go", renderPalette},
		{"internal/ui/layout_gen.go", renderLayout},
		{"landing/tokens.js", renderJS},
		{"landing/tokens.css", renderCSS},
	}
	for _, s := range steps {
		b, err := s.fn(t)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s.path, err)
		}
		out[s.path] = b
	}

	readme, err := os.ReadFile("README.md")
	if err != nil {
		return nil, err
	}
	sample, err := readmeSample(t)
	if err != nil {
		return nil, err
	}
	if out["README.md"], err = replaceRegion(readme, "<!-- design/build:theme-conf (generated from design/tokens.json; do not edit) -->", "<!-- /design/build:theme-conf -->", sample); err != nil {
		return nil, fmt.Errorf("README.md: %w", err)
	}

	page, err := os.ReadFile("landing/index.html")
	if err != nil {
		return nil, err
	}
	if sample, err = landingSampleHTML(t); err != nil {
		return nil, err
	}
	if out["landing/index.html"], err = replaceRegion(page, "<!-- design/build:theme-sample (generated from design/tokens.json; do not edit) -->", "<!-- /design/build:theme-sample -->", sample); err != nil {
		return nil, fmt.Errorf("landing/index.html: %w", err)
	}
	return out, nil
}

// comment turns a usage note into Go comment lines at the given indent.
func comment(indent, s string) string {
	var b strings.Builder
	line := indent + "//"
	for _, w := range strings.Fields(s) {
		if len(line)+1+len(w) > 78 && line != indent+"//" {
			b.WriteString(line + "\n")
			line = indent + "//"
		}
		line += " " + w
	}
	b.WriteString(line + "\n")
	return b.String()
}

func renderPalette(t *Tokens) ([]byte, error) {
	var b strings.Builder
	b.WriteString(goHeader + "package theme\n\n")
	b.WriteString("// Default is the fallback palette: used as-is on a machine with no aliasOS\n")
	b.WriteString("// theme file, and as the base for any field an aliasOS theme doesn't define.\n")
	b.WriteString("// It's aliasOS's Aether theme: pastel blues, with dusty rose kept for danger.\n")
	b.WriteString("var Default = Palette{\n")
	for _, f := range paletteFields {
		v, err := hexColor(t, f.token)
		if err != nil {
			return nil, err
		}
		b.WriteString(comment("\t", usage(t.Color, f.token)))
		fmt.Fprintf(&b, "\t%s: %q,\n", f.field, v)
	}
	b.WriteString("}\n\n// Status and brand glyphs.\nconst (\n")
	for _, tok := range t.Glyph.Tokens {
		v, err := str(t.Glyph, tok.Name)
		if err != nil {
			return nil, err
		}
		b.WriteString(comment("\t", tok.Usage))
		fmt.Fprintf(&b, "\t%s = %q\n", goName(tok.Name), v)
	}
	b.WriteString(")\n\n")
	for _, c := range []struct{ token, name string }{
		{"tui-gutter", "Gutter"},
		{"tui-margin", "Margin"},
		{"tui-wide", "WideMin"},
		{"tui-detail-width", "DetailWidth"},
		{"tui-detail-label", "DetailLabel"},
		{"tui-detail-note-rows", "DetailNoteRows"},
		{"tui-pane-gap", "PaneGap"},
		{"tui-col-trail", "ColTrail"},
		{"tui-wordmark-gap", "WordmarkGap"},
		{"tui-tab-gap", "TabGap"},
		{"tui-key-gap", "KeyGap"},
		{"tui-col-duration", "ColDuration"},
		{"tui-col-gap", "ColGap"},
		{"tui-col-status", "ColStatus"},
		{"tui-col-earned", "ColEarned"},
		{"tui-hero-rows", "HeroRows"},
		{"tui-hero-rows-compact", "HeroRowsCompact"},
		{"tui-modal-width", "ModalWidth"},
		{"tui-modal-width-narrow", "ModalWidthNarrow"},
		{"tui-modal-indent", "ModalIndent"},
		{"tui-modal-label", "ModalLabel"},
		{"tui-suggest-width", "SuggestWidth"},
		{"tui-suggest-rows", "SuggestRows"},
		{"tui-confirm-width", "ConfirmWidth"},
		{"tui-keys-col", "KeysCol"},
		{"tui-keys-cap", "KeysCap"},
		{"tui-keys-gap", "KeysGap"},
		{"tui-keys-cols", "KeysCols"},
		{"tui-modal-min-width", "ModalMinWidth"},
		{"tui-strip-min", "StripMin"},
		{"tui-field-width", "FieldWidth"},
		{"tui-card-gap", "CardGap"},
		{"tui-bar-width", "BarWidth"},
		{"tui-bar-gap", "BarGap"},
		{"tui-bar-rows", "BarRows"},
		{"tui-bar-rows-compact", "BarRowsCompact"},
		{"tui-report-col-hours", "ReportColHours"},
		{"tui-report-col-count", "ReportColCount"},
		{"tui-report-col-earned", "ReportColEarned"},
		{"tui-report-trail", "ReportTrail"},
		{"tui-report-indent", "ReportIndent"},
		{"tui-card-pad", "CardPad"},
		{"tui-report-min-rows", "ReportMinRows"},
		{"tui-client-name-min", "ClientNameMin"},
		{"tui-client-col-rate", "ClientColRate"},
		{"tui-client-col-hours", "ClientColHours"},
		{"tui-client-col-earned", "ClientColEarned"},
		{"tui-client-col-unbilled", "ClientColUnbilled"},
		{"tui-client-pane-earned", "ClientPaneEarned"},
		{"tui-client-pane-label", "ClientPaneLabel"},
		{"tui-client-pane-gap", "ClientPaneGap"},
	} {
		v, err := integer(t.Spacing, c.token)
		if err != nil {
			return nil, err
		}
		b.WriteString(comment("", c.name+" ("+c.token+"). "+usage(t.Spacing, c.token)))
		fmt.Fprintf(&b, "const %s = %d\n\n", c.name, v)
	}
	return format.Source([]byte(strings.TrimRight(b.String(), "\n") + "\n"))
}

func renderLayout(t *Tokens) ([]byte, error) {
	var b strings.Builder
	b.WriteString(goHeader + "package ui\n\n")
	for _, c := range []struct{ token, name string }{
		{"tui-max-width", "MaxContentWidth"},
		{"tui-chrome-rows", "ChromeRows"},
		{"tui-min-width", "MinWidth"},
		{"tui-min-height", "MinHeight"},
	} {
		v, err := integer(t.Spacing, c.token)
		if err != nil {
			return nil, err
		}
		b.WriteString(comment("", c.name+" ("+c.token+"). "+usage(t.Spacing, c.token)))
		fmt.Fprintf(&b, "const %s = %d\n\n", c.name, v)
	}
	return format.Source([]byte(strings.TrimRight(b.String(), "\n") + "\n"))
}

// goName turns "glyph-unbilled" into "GlyphUnbilled".
func goName(s string) string {
	var b strings.Builder
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == '-' || r == '_' }) {
		b.WriteString(strings.ToUpper(part[:1]) + part[1:])
	}
	return b.String()
}

func tailwindName(token string) string {
	if n, ok := tailwindNames[token]; ok {
		return n
	}
	return token
}

// displayName turns "bg_alt" into "Bg Alt".
func displayName(token string) string {
	parts := strings.Split(token, "_")
	for i, p := range parts {
		parts[i] = strings.ToUpper(p[:1]) + p[1:]
	}
	return strings.Join(parts, " ")
}

func renderJS(t *Tokens) ([]byte, error) {
	var b strings.Builder
	b.WriteString("// " + textHeader + "\n")
	b.WriteString("window.notchTokens = {\n  // Tailwind colours, by utility name (text-ink, border-line, bg-bgalt).\n  tailwind: {\n")
	for _, tok := range t.Color.Tokens {
		v, err := str(t.Color, tok.Name)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&b, "    %s: '%s',\n", tailwindName(tok.Name), v)
	}
	b.WriteString("  },\n  // The palette swatches on the Theming section, in order.\n  palette: [\n")
	for _, name := range swatchOrder {
		v, err := hexColor(t, name)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&b, "    { name: '%s', hex: '%s' },\n", displayName(name), v)
	}
	b.WriteString("  ],\n  // Tailwind font stacks.\n  fontFamily: {\n")
	for _, name := range []string{"sans", "serif", "mono"} {
		v, ok := t.Type.Families[name]
		if !ok {
			return nil, fmt.Errorf("type family %q is missing", name)
		}
		fmt.Fprintf(&b, "    %s: %q,\n", name, v)
	}
	b.WriteString("  },\n};\n")
	return []byte(b.String()), nil
}

func cssName(token string) string { return strings.ReplaceAll(token, "_", "-") }

func renderCSS(t *Tokens) ([]byte, error) {
	var b strings.Builder
	b.WriteString("/* " + textHeader + " */\n:root {\n")
	for _, tok := range t.Color.Tokens {
		v, err := str(t.Color, tok.Name)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&b, "  --color-%s: %s;\n", cssName(tok.Name), v)
	}
	for _, tok := range t.Radius.Tokens {
		v, err := str(t.Radius, tok.Name)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&b, "  --%s: %s;\n", tok.Name, v)
	}
	for _, tok := range t.Shadow.Tokens {
		v, err := str(t.Shadow, tok.Name)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&b, "  --%s: %s;\n", tok.Name, v)
	}
	for _, tok := range t.Opacity.Tokens {
		v, ok := tok.Value.(float64)
		if !ok {
			return nil, fmt.Errorf("opacity %q must be a number", tok.Name)
		}
		fmt.Fprintf(&b, "  --alpha-%s: %s%%;\n", tok.Name, strconv.FormatFloat(math.Round(v*10000)/100, 'f', -1, 64))
	}
	for _, name := range []string{"sans", "serif", "mono"} {
		v, ok := t.Type.Families[name]
		if !ok {
			return nil, fmt.Errorf("type family %q is missing", name)
		}
		fmt.Fprintf(&b, "  --font-%s: %s;\n", name, v)
	}
	b.WriteString("}\n")
	return []byte(b.String()), nil
}

func readmeSample(t *Tokens) (string, error) {
	width := 0
	for _, f := range paletteFields {
		width = max(width, len(f.token))
	}
	var b strings.Builder
	b.WriteString("```\n# theme.conf — any line omitted keeps the built-in default\n")
	for _, f := range paletteFields {
		v, err := hexColor(t, f.token)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "%-*s = %s\n", width, f.token, v)
	}
	b.WriteString("```\n")
	return b.String(), nil
}

func landingSampleHTML(t *Tokens) (string, error) {
	var b strings.Builder
	for i, name := range landingSample {
		v, err := hexColor(t, name)
		if err != nil {
			return "", err
		}
		// bg would be invisible written in its own colour, so it's shown in
		// highlight instead.
		shown := name
		if name == "bg" {
			shown = "highlight"
		}
		fmt.Fprintf(&b, "              <div class=\"code-line\"><span class=\"ln\">%d</span><span class=\"lc\">%-9s <span class=\"text-subtle\">=</span> <span class=\"text-%s\">%s</span></span></div>\n",
			i+1, name, tailwindName(shown), v)
	}
	return b.String(), nil
}

// replaceRegion swaps the lines between start and end markers for body.
func replaceRegion(doc []byte, start, end, body string) ([]byte, error) {
	s := bytes.Index(doc, []byte(start))
	e := bytes.Index(doc, []byte(end))
	if s < 0 || e < 0 || e < s {
		return nil, fmt.Errorf("markers %s … %s not found", start, end)
	}
	afterStart := s + bytes.IndexByte(doc[s:], '\n') + 1
	lineStart := bytes.LastIndexByte(doc[:e], '\n') + 1
	var out bytes.Buffer
	out.Write(doc[:afterStart])
	out.WriteString(body)
	out.Write(doc[lineStart:])
	return out.Bytes(), nil
}

// ── Checks ───────────────────────────────────────────────────────────────────

func channels(hex string) (r, g, b float64, err error) {
	if !hex6.MatchString(hex) {
		return 0, 0, 0, fmt.Errorf("%q is not #RRGGBB", hex)
	}
	n, _ := strconv.ParseUint(hex[1:], 16, 32)
	return float64(n >> 16 & 0xff), float64(n >> 8 & 0xff), float64(n & 0xff), nil
}

func luminance(hex string) (float64, error) {
	r, g, b, err := channels(hex)
	if err != nil {
		return 0, err
	}
	lin := func(v float64) float64 {
		c := v / 255
		if c <= 0.04045 { // WCAG 2.2's threshold
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b), nil
}

// ratio is the WCAG 2.2 contrast ratio between two colours.
func ratio(a, b string) (float64, error) {
	la, err := luminance(a)
	if err != nil {
		return 0, err
	}
	lb, err := luminance(b)
	if err != nil {
		return 0, err
	}
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05), nil
}

func contrastProblems(t *Tokens) []string {
	var out []string
	if len(t.Contrast.Pairs) == 0 {
		return []string{"design/tokens.json lists no contrast pairs"}
	}
	for _, p := range t.Contrast.Pairs {
		fg, err1 := hexColor(t, p.FG)
		bg, err2 := hexColor(t, p.BG)
		if err := errors.Join(err1, err2); err != nil {
			out = append(out, fmt.Sprintf("contrast %s on %s: %v", p.FG, p.BG, err))
			continue
		}
		r, _ := ratio(fg, bg)
		// Round down to two places, as WCAG checkers report it, so 4.499
		// doesn't pass as 4.5.
		if math.Floor(r*100)/100 < p.Min {
			out = append(out, fmt.Sprintf("contrast %s (%s) on %s (%s) is %.2f:1, needs %.1f:1 (%s)", p.FG, fg, p.BG, bg, r, p.Min, p.Usage))
		}
	}
	return out
}

// literalColour matches a hex colour (#rgb, #rgba, #rrggbb, #rrggbbaa) or an
// rgb()/rgba()/hsl()/hsla() call. A match right after an href=" or id="
// attribute is a page anchor (#fee), not a colour.
var literalColour = regexp.MustCompile(`#(?:[0-9A-Fa-f]{8}|[0-9A-Fa-f]{6}|[0-9A-Fa-f]{3,4})\b|\b(?:rgba?|hsla?)\(`)

var anchorBefore = regexp.MustCompile(`(?:^|[\s<])(?:href|id)="$`)

// hardCoded reports colour literals outside the generated code: in the Go
// sources (tests aside) and in the landing page outside its generated region.
func hardCoded(outputs map[string][]byte) []string {
	var out []string
	report := func(path string, src []byte) {
		for i, line := range strings.Split(string(src), "\n") {
			for _, loc := range literalColour.FindAllStringIndex(line, -1) {
				if anchorBefore.MatchString(line[:loc[0]]) {
					continue
				}
				out = append(out, fmt.Sprintf("%s:%d: hard-coded colour %q; add a token to design/tokens.json instead", path, i+1, line[loc[0]:loc[1]]))
				break
			}
		}
	}
	// In Go, only string and rune literals can hold a colour; comments such
	// as "see PR #100" are skipped.
	reportGo := func(path string, src []byte) {
		fset := token.NewFileSet()
		file := fset.AddFile(path, -1, len(src))
		var sc scanner.Scanner
		sc.Init(file, src, nil, 0)
		for {
			pos, tok, lit := sc.Scan()
			if tok == token.EOF {
				return
			}
			if tok != token.STRING && tok != token.CHAR {
				continue
			}
			if m := literalColour.FindString(lit); m != "" {
				out = append(out, fmt.Sprintf("%s:%d: hard-coded colour %q; add a token to design/tokens.json instead", path, fset.Position(pos).Line, m))
			}
		}
	}
	_ = filepath.WalkDir(".", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == "design" || strings.HasPrefix(d.Name(), ".") && path != "." {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, "_gen.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		reportGo(path, src)
		return nil
	})
	// Every hand-written landing file; tokens.js and tokens.css are generated.
	entries, _ := os.ReadDir("landing")
	for _, e := range entries {
		name := e.Name()
		path := "landing/" + name
		ext := filepath.Ext(name)
		if e.IsDir() || path == "landing/index.html" || path == "landing/tokens.js" || path == "landing/tokens.css" ||
			(ext != ".html" && ext != ".css" && ext != ".js") {
			continue
		}
		if src, err := os.ReadFile(path); err == nil {
			report(path, src)
		}
	}
	page := outputs["landing/index.html"]
	s := bytes.Index(page, []byte("<!-- design/build:theme-sample (generated from design/tokens.json; do not edit) -->"))
	e := bytes.Index(page, []byte("<!-- /design/build:theme-sample -->"))
	if s >= 0 && e > s {
		// Blank the generated region but keep its lines, so line numbers hold.
		masked := append([]byte{}, page...)
		for i := s; i < e; i++ {
			if masked[i] != '\n' {
				masked[i] = ' '
			}
		}
		page = masked
	}
	report("landing/index.html", page)
	return out
}
