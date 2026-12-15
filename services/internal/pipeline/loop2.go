package pipeline

import (
	"time"

	"github.com/quannh0308/ceap/services/internal/brain"
)

const relearnWindow = 8 * 24 * time.Hour

func (r *reader) monitor(s Step) Card {
	return card(s, NotRun, "No drift check has run on these models yet.", "")
}

func (r *reader) shadow(s Step) Card {
	return card(s, NotRun, "No challenger scores new data yet.", "")
}

func (r *reader) gaps(s Step) Card {
	return card(s, NotRun, "No slice error analysis has run yet.", "")
}

func (r *reader) remedy(s Step) Card {
	at, err := time.Parse(time.RFC3339, r.in.Brain.LearnedAt)
	if !r.in.Learned || err != nil {
		return card(s, NotRun, "No model to repair yet.", "")
	}
	if r.in.Now.Sub(at) > relearnWindow {
		return card(s, Attention, "The weekly relearn has not run since "+at.Format("2 Jan 2006")+".", "Press Learn again on What CEAP learned.")
	}
	return card(s, NotRun, "No remedy rung is picked from a trigger yet. The weekly relearn ran on "+at.Format("2 Jan 2006")+".", "")
}

func (r *reader) gate(s Step) Card {
	if !r.in.Learned {
		return card(s, NotRun, "No model has met the bar yet.", "")
	}
	champions := r.models(func(m *brain.Model) bool { return m.State == stateChampion })
	n := r.brainCount("models that passed the champion bar", "champions", len(champions))
	return card(s, Done, plural(len(champions), "model passed", "models passed")+" the champion bar before any action used it.", "", n)
}
