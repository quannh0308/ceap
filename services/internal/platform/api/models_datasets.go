package api

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/health"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/prove/portfolio"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const datasetModelReaders = 6

// listDatasetModelRows adds the models of the dataset pages (a label the owner accepted, a first run that passed or
// failed) for every family the brain index does not list, so the portfolio shows each model a dataset page calls in
// use. A family that cannot be read adds nothing.
func (s *Server) listDatasetModelRows(ctx context.Context, reach access.Reach, listed map[string]bool) ([]portfolio.Row, error) {
	if s.deps.Catalog == nil || s.deps.Home.Blobs == nil {
		return nil, nil
	}
	datasets, err := s.deps.Catalog.ListDatasets(ctx, reach)
	if err != nil {
		return nil, err
	}
	places, err := s.placeTables(ctx, reach, datasets)
	if err != nil {
		return nil, err
	}
	mains := familyMains(datasets, places, listed)
	rows := make([][]portfolio.Row, len(mains))
	limit := make(chan struct{}, datasetModelReaders)
	var wg sync.WaitGroup
	for i, id := range mains {
		wg.Add(1)
		limit <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-limit }()
			rows[i] = s.familyModelRows(ctx, id)
		}()
	}
	wg.Wait()
	out := []portfolio.Row{}
	for _, r := range rows {
		out = append(out, r...)
	}
	return out, nil
}

// familyMains are the main tables of the ready, confirmed families, each once, without the families already listed.
func familyMains(datasets []dataset.Dataset, places map[string]home.Placement, listed map[string]bool) []string {
	seen := map[string]bool{}
	out := []string{}
	for i := range datasets {
		d := &datasets[i]
		if d.Status != dataset.StatusReady || d.Schema.Status != dataset.SchemaConfirmed {
			continue
		}
		main := d.ID
		if p, ok := places[d.ID]; ok && p.Main != "" {
			main = p.Main
		}
		if seen[main] || listed[main] {
			continue
		}
		seen[main] = true
		out = append(out, main)
	}
	return out
}

func (s *Server) familyModelRows(ctx context.Context, id string) []portfolio.Row {
	f, stored, err := s.loadFamily(ctx, id)
	if err != nil {
		return nil
	}
	x, err := s.collectFacts(ctx, f, stored)
	if err != nil {
		return nil
	}
	b, err := s.readBrain(ctx, f, home.SuggestActions(x), stored.MinedAt)
	if err != nil {
		return nil
	}
	s.addModelActions(ctx, f, &b)
	out := []portfolio.Row{}
	for i := range b.Models {
		if r, ok := datasetModelRow(f.ID, &b.Models[i]); ok {
			out = append(out, r)
		}
	}
	return out
}

// datasetModelRow is the portfolio row of a dataset page model; a model with no run of its own (no labels, refused,
// learned by an app, or suggested with no first run) has no row.
func datasetModelRow(family string, m *gen.LearnedModel) (portfolio.Row, bool) {
	card := ""
	if m.Card != nil {
		card = m.Card.State
	}
	verdict, decider, ok := describeDatasetModel(m, card)
	if !ok {
		return portfolio.Row{}, false
	}
	r := portfolio.Row{Ref: m.Name + "@" + family, Name: plainModelName(m), Path: portfolio.PathLearned, Family: family,
		Outcome: plainOutcome(m.Outcome, m.Entity), Verdict: verdict, Decider: decider, Drives: []portfolio.Drive{},
		AtStake: portfolio.AtStake{Unit: "outcomes", Text: "None: no action uses it"},
		Trust:   portfolio.Trust{Trusted: card != "failed"}, Health: portfolio.Health{State: portfolio.NotMonitored, Reason: health.NotYet},
		Link: "/data/" + family + "/brain"}
	if a := m.Action; a != nil && a.Feeds != nil && *a.Feeds != "" {
		r.AtStake.Text = "Feeds " + lowerFirst(*a.Feeds) + "; not counted in outcomes yet."
	}
	if card == "failed" {
		r.Health = portfolio.Health{State: portfolio.Attention, Reason: "Its first run did not pass its checks."}
	}
	return r, true
}

func describeDatasetModel(m *gen.LearnedModel, card string) (verdict, decider string, ok bool) {
	feeds := ""
	if m.Action != nil && m.Action.Feeds != nil {
		feeds = *m.Action.Feeds
	}
	switch {
	case m.State == "champion" && feeds != "":
		return "In use: it feeds " + lowerFirst(feeds) + ".", "model", true
	case m.State == "champion" && m.Use != nil && m.Use.State == "not_used" && strings.Contains(m.Use.Text, "weak"):
		return m.Use.Text, "none", true
	case m.State == "champion" && m.Use != nil && m.Use.State == "not_used":
		return "Not used: it passed its checks, and no action reads its scores yet.", "none", true
	case m.State == "champion":
		return "Champion: it passed its checks, and no action uses it yet.", "model", true
	case m.State == "training":
		return "Learning now.", "none", true
	case card == "failed", card == "passed":
		return home.FirstModelWords(card), "none", true
	}
	return "", "", false
}

// plainModelName names a model in words: a label model by what it learns, any other by its name.
func plainModelName(m *gen.LearnedModel) string {
	if strings.HasPrefix(m.Name, "label-") {
		if rest, found := strings.CutPrefix(m.Outcome, "Learn which "); found {
			return "Which " + rest
		}
	}
	words := strings.ReplaceAll(strings.ReplaceAll(m.Name, "-", " "), "_", " ")
	return strings.ToUpper(words[:1]) + words[1:]
}

// shareRule is an outcome written as one amount at least a share of another, such as tip_amount >= 0.2 * fare_amount.
var shareRule = regexp.MustCompile(`^([a-z][a-z0-9_]*) >= ([0-9.]+) \* ([a-z][a-z0-9_]*)\b`)

func amountWord(column string) string {
	return strings.ReplaceAll(strings.TrimSuffix(column, "_amount"), "_", " ")
}

// plainOutcome keeps an outcome written in words; one written as a rule in column names reads as the entity's outcome.
func plainOutcome(text, entity string) string {
	if m := shareRule.FindStringSubmatch(text); m != nil {
		share, err := strconv.ParseFloat(m[2], 64)
		if err == nil {
			return fmt.Sprintf("%ss %s%% or more of the %s", amountWord(m[1]), strconv.FormatFloat(100*share, 'f', -1, 64), amountWord(m[3]))
		}
	}
	if strings.ContainsAny(text, "_=<>*") {
		return "an outcome of each " + entity + " CEAP read from the data"
	}
	return text
}
