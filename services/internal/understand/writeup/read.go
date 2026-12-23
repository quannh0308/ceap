package writeup

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"
)

var errNoCost = errors.New("no cost reader")

// ReadWrittenBrief reads the newest stored brief of a family and adds Built, Runs and Cost from the snapshots and the
// ledger, each read side by side with the version read. A brief written for an older family state is stale, and its version line says which version is read now.
func (w *Writer) ReadWrittenBrief(ctx context.Context, family string) (Brief, bool, error) {
	s, found, err := readStored(ctx, w.Blobs, family, LatestSK)
	if err != nil || !found {
		return Brief{}, false, err
	}
	now := w.now()
	b := Brief{ID: family, Main: s.Main, State: s.State, WrittenAt: s.WrittenAt.UTC().Format(time.RFC3339), Analysed: s.Analysed,
		Learnt: s.Learnt, Suggests: s.Suggests, Note: s.Note}
	var current currentState
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		b.Built, b.Runs, b.Cost = w.live(ctx, family, now)
	}()
	current, err = w.currentVersion(ctx, &s)
	wg.Wait()
	if err != nil {
		return Brief{}, false, err
	}
	if current.state != "" && current.state != s.State {
		reading := true
		b.Stale, b.Reading = true, &reading
	}
	if s.SelfCheck < SelfCheckVersion {
		b.Stale = true
	}
	b.Version = storedVersion(&s, current.main)
	plainBrief(&b)
	return b, true, nil
}

type currentState struct {
	state string
	main  int
}

func (w *Writer) currentVersion(ctx context.Context, s *Stored) (currentState, error) {
	if w.Versions == nil {
		return currentState{}, nil
	}
	v, err := w.Versions.ReadVersions(ctx, s.Family)
	if err != nil {
		return currentState{}, err
	}
	return currentState{state: StateKey(v[s.Main.Table], v), main: v[s.Main.Table]}, nil
}

func storedVersion(s *Stored, current int) string {
	in := Inputs{Family: s.Family, Name: s.Name}
	for t := range s.Versions {
		in.Tables = append(in.Tables, Table{Name: t})
	}
	return versionLine(&in, Table{Name: s.Main.Table, Version: s.Main.Version}, s.WrittenAt, current)
}

func (w *Writer) live(ctx context.Context, family string, now time.Time) (BuiltPart, RunsPart, CostPart) {
	var built Built
	var runs Runs
	var cost Cost
	var bf, rf bool
	var berr, rerr, cerr error
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		if w.Built != nil {
			built, bf, berr = w.Built.ReadBuilt(ctx, family)
		}
	}()
	go func() {
		defer wg.Done()
		if w.Runs != nil {
			runs, rf, rerr = w.Runs.ReadRuns(ctx, family)
		}
	}()
	go func() {
		defer wg.Done()
		if w.Cost != nil {
			cost, cerr = w.Cost.ReadCost(ctx, family, now)
		}
	}()
	wg.Wait()
	if err := errors.Join(berr, rerr, cerr); err != nil {
		slog.WarnContext(ctx, "reading the brief's built, runs or cost failed", "family", family, "error", err)
	}
	if w.Cost == nil {
		cerr = errNoCost
	}
	bp, rp, cp := builtPart(built, bf && berr == nil, now), runsPart(runs, rf && rerr == nil), costPart(cost, cerr)
	w.Words.apply(&bp, &rp, &cp, built, runs, cost, now)
	return bp, rp, cp
}

// LiveWords are the built and cost lanes' writers of the Built, Runs and Cost sentences and folds; a nil one keeps the
// composer's own template.
type LiveWords struct {
	BuiltSentence func(Built, time.Time) string
	BuiltFold     func(Built, bool) []string
	RunsSentence  func(Runs) string
	RunsFold      func(Runs) string
	CostSentence  func(Cost) string
	CostFold      func(Cost, Runs) string
}

func (l LiveWords) apply(bp *BuiltPart, rp *RunsPart, cp *CostPart, b Built, r Runs, c Cost, now time.Time) {
	if l.BuiltSentence != nil && !b.ReadAt.IsZero() {
		bp.Text = l.BuiltSentence(b, now)
	}
	if l.BuiltFold != nil && !b.ReadAt.IsZero() {
		bp.Fold = strings.TrimSuffix(strings.Join(l.BuiltFold(b, false), "; "), ".") + "."
	}
	if l.RunsSentence != nil && len(r.Items) > 0 {
		rp.Text, rp.Fold = l.RunsSentence(r), orText(callRuns(l.RunsFold, r), rp.Fold)
	}
	if l.CostSentence != nil && cp.QuietDayUSD != nil {
		cp.Text = l.CostSentence(c)
	}
	if l.CostFold != nil && cp.QuietDayUSD != nil {
		cp.Fold = l.CostFold(c, r)
	}
}

func callRuns(f func(Runs) string, r Runs) string {
	if f == nil {
		return ""
	}
	return f(r)
}
