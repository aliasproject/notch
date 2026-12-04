package quickadd

import "testing"

func TestParse(t *testing.T) {
	for in, want := range map[string]Text{
		"Logo explorations @Fieldnote Studio/Brand refresh":  {"Logo explorations", "Fieldnote Studio", "Brand refresh"},
		"Logo explorations @Fieldnote Studio":                {"Logo explorations", "Fieldnote Studio", ""},
		"  Pricing page  @ Harbor & Pine / Website rebuild ": {"Pricing page  @ Harbor & Pine / Website rebuild", "", ""},
		"Pricing page @Harbor & Pine / Website rebuild ":     {"Pricing page", "Harbor & Pine", "Website rebuild"},
		"@Acme/Web":                   {"", "Acme", "Web"},
		"Email bob@example.com":       {"Email bob@example.com", "", ""},
		"Email bob@example.com @Acme": {"Email bob@example.com", "Acme", ""},
		"Ask @sam then @Acme/Web":     {"Ask @sam then", "Acme", "Web"},
		"Meet @ 3pm":                  {"Meet @ 3pm", "", ""},
		"Trailing @":                  {"Trailing @", "", ""},
		"No client @/Web":             {"No client @/Web", "", ""},
		"Paths @Acme/Web/v2":          {"Paths", "Acme", "Web/v2"},
		"Tab\t@Acme":                  {"Tab", "Acme", ""},
		"Unicode café @Société/Café":  {"Unicode café", "Société", "Café"},
		"Empty project @Acme/":        {"Empty project", "Acme", ""},
		"Double slash @Acme//Web":     {"Double slash", "Acme", "Web"},
		"Only slashes @Acme/ /":       {"Only slashes", "Acme", ""},
		"":                            {"", "", ""},
		"Plain task":                  {"Plain task", "", ""},
	} {
		if got := Parse(in); got != want {
			t.Errorf("Parse(%q) = %+v, want %+v", in, got, want)
		}
		if got := Parse(in); got.Placed() != (want.Client != "") {
			t.Errorf("Parse(%q).Placed() = %v", in, got.Placed())
		}
	}
}
