package api

import (
	"fmt"

	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

// surfaceLeaks lists, one line each, the raw forms CEAP's page check finds in the lines a page shows: a raw name, a
// rule expression, a metric code or a phrase said twice. where names the part of the page the line shows in.
func surfaceLeaks(where string, lines ...string) []string {
	var out []string
	for _, line := range lines {
		for _, l := range plain.PageLeaks(line) {
			out = append(out, fmt.Sprintf("%s shows a %s, %q.", where, l.Kind, l.Text))
		}
	}
	return out
}

// actionLeaks are the raw forms left in the titles and reasons the Actions page shows.
func actionLeaks(actions []gen.SuggestedAction) []string {
	var out []string
	for i := range actions {
		a := &actions[i]
		out = append(out, surfaceLeaks(fmt.Sprintf("The action %q", a.Title), a.Title, a.Why, derefText(a.Blocked), derefText(a.Note))...)
	}
	return out
}

// homeLeaks are the raw forms left in the lines the Summary shows: its sentence, headline, notes and actions.
func homeLeaks(h *gen.DataHome) []string {
	out := surfaceLeaks("The Summary sentence", h.Sentence)
	for _, hl := range h.Headline {
		out = append(out, surfaceLeaks(fmt.Sprintf("The Summary number %q", hl.Label), hl.Label, derefText(hl.Note))...)
	}
	if h.Notes != nil {
		out = append(out, surfaceLeaks("A Summary note", *h.Notes...)...)
	}
	return append(out, actionLeaks(h.Actions)...)
}
