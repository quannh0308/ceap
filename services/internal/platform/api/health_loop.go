package api

import (
	"context"
	"fmt"
	"strings"

	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/models/health"
	"github.com/quannh0308/ceap/services/internal/models/registry"
	"github.com/quannh0308/ceap/services/internal/models/remedy"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/prove/portfolio"
)

type loopView struct {
	steps                           []gen.StepCard
	attention, next, role, measured string
	champion, previous              int
}

// loopTwo draws the five loop 2 cards with the slice error analysis and the remedy ladder, and the next step.
func (s *Server) loopTwo(ctx context.Context, ref string, r *health.Record, m *brain.Model) (loopView, error) {
	f, _, err := s.remedyFacts(ctx, ref)
	if err != nil {
		return loopView{}, err
	}
	v := loopView{attention: s.attentionFor(ctx, f, m), role: challengerRole(f, r), champion: championOf(f, m), previous: f.Previous}
	v.measured = measuredNote(r, v.champion)
	f.Attention = v.attention
	d := remedy.Decide(remedy.InputOf(f, false))
	rows := remedy.Rows(f, remedy.EvidenceOf(f))
	v.next = remedy.Next(f, d, rows)
	cards := health.Cards(r, v.champion, v.role)
	cards[2] = gapsCard(ref, f.Gaps, r)
	cards[3] = remedyCard(ref, d, v.next, r)
	v.steps = convertHealthCards(cards)
	return v, nil
}

// championOf is the one champion every page names: the champion pointer, else the brain state's champion.
func championOf(f remedy.Facts, m *brain.Model) int {
	switch {
	case f.Champion > 0:
		return f.Champion
	case m != nil && m.State == "champion":
		return m.Version
	}
	return 0
}

// measuredNote says why the check measured another version than the champion: a replayed data version is checked with a version learned on replayed data.
func measuredNote(r *health.Record, champion int) string {
	switch {
	case r == nil || champion == 0 || r.ModelVersion == 0 || r.ModelVersion == champion:
		return ""
	case r.Replay != "":
		return fmt.Sprintf("This check measured version %d, not the champion, version %d. Data version %d is replayed, so the monitor measures the newest version that learned on replayed data before it; version %d learned on the full data, which already holds these months.", r.ModelVersion, champion, r.DataVersion, champion)
	}
	return fmt.Sprintf("This check measured version %d; version %d became the champion after it. The next monitor run measures version %d.", r.ModelVersion, champion, champion)
}

func challengerRole(f remedy.Facts, r *health.Record) string {
	switch {
	case r == nil || r.Shadow.Challenger == nil:
		return ""
	case f.Previous > 0 && *r.Shadow.Challenger == f.Previous:
		return "the version kept for roll back"
	case f.Proposal != nil && f.Proposal.Version == *r.Shadow.Challenger:
		return "the retrain proposal"
	}
	return "the newest other version that passed the label checks"
}

func gapsCard(ref string, g *remedy.Gaps, r *health.Record) health.Card {
	c := health.Card{Number: 3, Name: "Gap analysis", Does: "where the error comes from, by slice and feature", Link: "/models/" + ref + "/gaps", State: "not_run"}
	switch {
	case g == nil && r != nil && len(r.Flags) == 0:
		c.Text = "Not needed: the monitor flagged no drift on the newest data version."
	case g == nil:
		c.Text = "No slice error analysis has run yet: it runs when the monitor flags drift."
	default:
		state, verdict := gapsVerdict(g)
		c.Text, c.State = verdict, map[string]string{"found": "attention", "none": "done", "not_run": "not_run"}[state]
		if state == "not_run" {
			c.Text += " " + emptyReason(g)
		}
	}
	return c
}

func remedyCard(ref string, d remedy.Decision, next string, r *health.Record) health.Card {
	c := health.Card{Number: 4, Name: "Remedy ladder", Does: "the cheapest repair whose trigger holds", Link: "/models/" + ref + "/remedy", Text: next}
	switch {
	case r == nil:
		c.State = "not_run"
	case d.Rung == remedy.None:
		c.State = "done"
	default:
		c.State = "attention"
		c.Next = fmt.Sprintf("Rung %d, %s.", d.Rung, strings.ToLower(remedy.Names[d.Rung]))
	}
	return c
}

func gateText(r *health.Record) string {
	text := "The bar is the top-10% gain over the rule: a model must find at least 10% more positives than the rule among the top 10% of records, with calibration error at most 0.05. AUC ranks all records, so a version can beat the rule on AUC and still miss the bar."
	if r != nil && r.Decider == brain.DeciderRule {
		return text + " Here no version met the bar, so the rule decides; the shadow table compares the challenger with the rule's band rates."
	}
	return text
}

// barGainAtTop is the champion bar's top-10% gain over the rule, as the learn job judges it (MIN_GAIN_AT_TOP in brain/judge.py).
const barGainAtTop = 0.10

// barText says what the champion bar measured on the newest version's own test set; the shadow rows are other records and do not decide it.
func barText(m *brain.Model) string {
	if m == nil || m.GainAtTop == nil || m.Calibration == nil {
		return ""
	}
	verdict := "so it passes the bar"
	switch {
	case *m.GainAtTop < barGainAtTop:
		verdict = "under the 10% bar"
	case *m.Calibration > remedy.MaxCalibError:
		verdict = "but its calibration error is above 0.05"
	}
	return fmt.Sprintf("The gate reads the test set, not these rows: on its own test set, version %d finds %+.1f%% positives against the rule in the top 10%%, with calibration error %.3f, %s. The shadow rows are newly labelled open records.", m.Version, 100**m.GainAtTop, *m.Calibration, verdict)
}

// plantedNote says why a planted data version shows its state, from the drift of the planted feature.
func plantedNote(h *health.Record) string {
	if !strings.HasPrefix(h.Replay, "planted") {
		return ""
	}
	for i := range h.Drift.Features {
		f := &h.Drift.Features[i]
		if f.Feature != "days_to_delivery" {
			continue
		}
		if f.State == "stable" {
			return fmt.Sprintf("The planted shift reached PSI %.3f on days from purchase to delivery, under the 0.1 watch line (noise gives up to %.3f): the shifted orders are too small a share of all records to move the whole distribution.", f.PSI, f.NullPSI)
		}
		return fmt.Sprintf("The planted shift reached PSI %.3f on days from purchase to delivery (noise gives up to %.3f), so the monitor flagged it.", f.PSI, f.NullPSI)
	}
	return ""
}

// programAttention names the failed label checks of a response model's newest version, with the fix.
func (s *Server) programAttention(ctx context.Context, name string) string {
	if s.deps.Models.Registry == nil {
		return ""
	}
	view, err := registry.DescribeModel(ctx, s.deps.Models.Registry, name)
	if err != nil || len(view.Versions) == 0 {
		return ""
	}
	newest := &view.Versions[0]
	for i := range view.Versions {
		if view.Versions[i].Version > newest.Version {
			newest = &view.Versions[i]
		}
	}
	failed := portfolio.FailedChecks([]byte(newest.Trust))
	if len(failed) == 0 {
		return ""
	}
	return fmt.Sprintf("Fix the label checks first: version %d failed them (%s). Train again on real answers, with at least 10 negatives in the train split and 10 in the test set.", newest.Version, strings.Join(failed, "; "))
}
