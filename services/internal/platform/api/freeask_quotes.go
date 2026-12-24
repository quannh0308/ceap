package api

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/askceap"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	quotePrefix = "QUOTES#"
	quoteKey    = "log"
	quoteKeep   = 50
)

// briefReader is the brief a descriptive answer may quote, when the caller may read the family's main table.
func (s *Server) briefReader(f home.Family, allowed []string) func(context.Context) ([]askceap.Passage, error) {
	src := s.deps.Writeup.Briefs
	if src == nil {
		return nil
	}
	return func(ctx context.Context) ([]askceap.Passage, error) {
		b, found, err := src.ReadWrittenBrief(ctx, f.ID)
		if err != nil || !found {
			return nil, err
		}
		for _, d := range allowed {
			if d == b.Main.Table {
				return BriefPassages(f.ID, &b), nil
			}
		}
		return nil, nil
	}
}

// BriefPassages are the lines of a brief, each with a stable id and the brief page as its link. The stored sections'
// numbers are checked only while they were written for the current state; built, runs and cost are read now. A learnt
// line from an outside practice, not from this data, never lends its numbers.
func BriefPassages(family string, b *gen.WrittenBrief) []askceap.Passage {
	link := "/data/" + family + "/brief"
	var out []askceap.Passage
	add := func(id, text string, checked bool, at string) {
		if strings.TrimSpace(text) != "" {
			if at == "" {
				at = link
			}
			out = append(out, askceap.Passage{ID: id, Kind: askceap.SourceBrief, Text: text, Link: at, Checked: checked})
		}
	}
	fresh := !b.Stale
	add("b-analysed", b.Analysed.Text, fresh, "")
	add("b-honesty", deref(b.Analysed.Honesty), fresh, "")
	add("b-tables", deref(b.Analysed.Fold), fresh, "")
	for i := range b.Learnt {
		l := &b.Learnt[i]
		at := ""
		if l.Link != nil && strings.HasPrefix(*l.Link, "/data/"+family+"/") {
			at = *l.Link
		}
		add(fmt.Sprintf("b-learnt-%d", i+1), l.Text, fresh && l.Strength != "industry_source", at)
	}
	for i := range b.Suggests {
		add(fmt.Sprintf("b-suggests-%d", i+1), b.Suggests[i].Text, false, "")
	}
	add("b-built", b.Built.Text, true, "")
	add("b-runs", b.Runs.Text, true, "")
	add("b-cost", b.Cost.Text, true, "")
	return out
}

// SaveQuoted keeps the newest descriptive answers of a family for CEAP's quote self-check.
func (s freeAskStore) SaveQuoted(ctx context.Context, family string, r *askceap.QuoteRecord) error {
	var log []askceap.QuoteRecord
	if _, err := s.read(ctx, quotePrefix+family, quoteKey, &log); err != nil {
		return err
	}
	log = append(log, *r)
	if len(log) > quoteKeep {
		log = log[len(log)-quoteKeep:]
	}
	return s.write(ctx, quotePrefix+family, quoteKey, log)
}

// askQuoteIssues are the descriptive answers whose quote does not stand in its source, read from each answer's sources
// against the source text it kept and the brief's lines now. Each is CEAP's own error to fix, never a data problem.
func (s *Server) askQuoteIssues(ctx context.Context, f home.Family) []gen.QualityIssue {
	if s.deps.Home.Blobs == nil {
		return nil
	}
	st := freeAskStore{blobs: s.deps.Home.Blobs, now: s.deps.Now}
	var log []askceap.QuoteRecord
	if _, err := st.read(ctx, quotePrefix+f.ID, quoteKey, &log); err != nil {
		slog.WarnContext(ctx, "read the descriptive answers for quality failed", "family", f.ID, "error", err)
		return nil
	}
	now := map[string]string{}
	if b := s.deps.Writeup.Briefs; b != nil && len(log) > 0 {
		if brief, found, err := b.ReadWrittenBrief(ctx, f.ID); err == nil && found {
			for _, p := range BriefPassages(f.ID, &brief) {
				now[p.ID] = p.Text
			}
		}
	}
	var out []gen.QualityIssue
	issues := askceap.QuoteIssues(log, now)
	for i := range issues {
		r := &issues[i]
		sev := "medium"
		what := "CEAP answered"
		if r.Refused != "" {
			what = "CEAP's model wrote an answer, and CEAP refused it"
		}
		label := fmt.Sprintf("Ask CEAP: %s %q with the quote %q, which is not in its source.", what, r.Question, r.Sources[0].Quote)
		out = append(out, gen.QualityIssue{Id: "ask-quote-" + r.AskID, Label: label, Dataset: f.ID, Count: 1, Unit: "answers", FixBy: "ceap", Severity: &sev})
	}
	return out
}
