package pipeline

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/health"
	"github.com/quannh0308/ceap/services/internal/understand/brain"
)

const relearnWindow = 8 * 24 * time.Hour

func (r *reader) monitor(s Step) Card {
	checked, watch := r.healthBy(func(h *health.Record) bool { return h.State == health.Attention || h.State == health.Watch })
	switch {
	case checked == 0:
		return card(s, NotRun, "No drift check has run on these models yet.", "")
	case watch > 0:
		return card(s, Attention, fmt.Sprintf("%d of the %d models learned on this dataset are in watch or attention on the newest data version.", watch, checked), "Open Models to see which features moved.")
	}
	return card(s, Done, fmt.Sprintf("%d models checked on the newest data version; none moved beyond noise.", checked), "")
}

func (r *reader) shadow(s Step) Card {
	checked, scored := r.healthBy(func(h *health.Record) bool { return h.Shadow.Challenger != nil })
	if checked == 0 || scored == 0 {
		return card(s, NotRun, "No challenger scores new data yet.", "")
	}
	return card(s, Done, fmt.Sprintf("%d of %d models have a challenger that scored the newest data version. No action reads these scores.", scored, checked), "")
}

func (r *reader) healthBy(match func(*health.Record) bool) (checked, matched int) {
	for _, h := range r.in.Health {
		if h == nil {
			continue
		}
		checked++
		if match(h) {
			matched++
		}
	}
	return checked, matched
}

func (r *reader) gaps(s Step) Card {
	ran, found := r.healthBy(func(h *health.Record) bool { return h.Gaps != nil && h.Gaps.Confirmed > 0 })
	analysed, _ := r.healthBy(func(h *health.Record) bool { return h.Gaps != nil })
	switch {
	case ran == 0 || analysed == 0:
		return card(s, NotRun, "No slice error analysis has run yet: it runs when the monitor flags drift.", "")
	case found > 0:
		c := card(s, Attention, fmt.Sprintf("%d of %d models have a slice that holds more error than its base rate explains.", found, ran), "Open its Where the error comes from page.")
		c.Link = "/models/" + r.firstRef(func(h *health.Record) bool { return h.Gaps != nil && h.Gaps.Confirmed > 0 }) + "/gaps"
		return c
	}
	return card(s, Done, fmt.Sprintf("%d models checked: no slice holds more error than its base rate explains.", ran), "")
}

func (r *reader) remedy(s Step) Card {
	at, err := time.Parse(time.RFC3339, r.in.Brain.LearnedAt)
	if !r.in.Learned || err != nil {
		return card(s, NotRun, "No model to repair yet.", "")
	}
	if r.in.Now.Sub(at) > relearnWindow {
		return card(s, Attention, "The weekly relearn has not run since "+at.Format("2 Jan 2006")+".", "Press Learn again on What CEAP learned.")
	}
	if len(r.in.Waiting) > 0 {
		refs := slices.Sorted(maps.Keys(r.in.Waiting))
		names := make([]string, 0, len(refs))
		for _, ref := range refs {
			name, _, _ := strings.Cut(ref, "@")
			names = append(names, fmt.Sprintf("%s (rung %d)", name, r.in.Waiting[ref]))
		}
		c := card(s, Attention, fmt.Sprintf("%s for a person: %s. The weekly relearn, the retrain rung, ran on %s.", plural(len(refs), "model waits", "models wait"), strings.Join(names, ", "), at.Format("2 Jan 2006")), "Open its Remedies page.")
		c.Link = "/models/" + refs[0] + "/remedy"
		return c
	}
	return card(s, Done, "The weekly relearn, the retrain rung, ran on "+at.Format("2 Jan 2006")+". Each model's Remedies page shows the rung CEAP picks now.", "")
}

func (r *reader) firstRef(match func(*health.Record) bool) string {
	for _, ref := range slices.Sorted(maps.Keys(r.in.Health)) {
		if h := r.in.Health[ref]; h != nil && match(h) {
			return ref
		}
	}
	return ""
}

func (r *reader) gate(s Step) Card {
	if !r.in.Learned {
		return card(s, NotRun, "No model has met the bar yet.", "")
	}
	champions := r.models(func(m *brain.Model) bool { return m.State == stateChampion })
	n := r.brainCount("models that passed the champion bar", "champions", len(champions))
	return card(s, Done, plural(len(champions), "model passed", "models passed")+" the champion bar before any action used it.", "", n)
}
