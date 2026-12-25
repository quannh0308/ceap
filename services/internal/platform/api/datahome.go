package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/brain"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/prove/pin"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/check"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/need"
)

const customersSK = "LATEST"

// HomeDeps are the stores and jobs behind the data home pages.
type HomeDeps struct {
	Blobs      home.BlobStore
	Jobs       home.JobStarter
	RollupJob  string
	StatusJob  string
	Brain      brain.JobStarter
	BrainJob   string
	Learn      brain.Runner
	Cubes      CubeStarter
	CubeJob    string
	CubeSizing cube.Sizing
}

func customersKey(id string) string { return "CUSTOMERS#" + id }

func (s *Server) loadFamily(ctx context.Context, id string) (home.Family, business.Stored, error) {
	if err := dataset.ValidateDatasetID(id); err != nil {
		return home.Family{}, business.Stored{}, err
	}
	return cachedFamily(ctx, id, func() (home.Family, business.Stored, error) { return s.readFamily(ctx, id) })
}

// readFamily loads a family from its stores.
func (s *Server) readFamily(ctx context.Context, id string) (home.Family, business.Stored, error) {
	id, err := s.familyMain(ctx, id)
	if err != nil {
		return home.Family{}, business.Stored{}, err
	}
	stored, _, err := s.readStored(ctx, id)
	if err != nil {
		return home.Family{}, business.Stored{}, err
	}
	src, err := s.groupSources(ctx, id)
	if err != nil {
		return home.Family{}, business.Stored{}, err
	}
	all, confirmed, err := s.packChoice(ctx, id)
	if err != nil {
		return home.Family{}, business.Stored{}, err
	}
	f, _, err := home.LoadChosenFamily(ctx, src, id, stored.Result, all, confirmed)
	if errors.Is(err, business.ErrNoReadyVersion) {
		return home.Family{}, business.Stored{}, fmt.Errorf("data home of %s: %w", id, dataset.ErrNotFound)
	}
	if err != nil {
		return home.Family{}, business.Stored{}, err
	}
	if f.Readings, err = home.ReadChoices(ctx, s.deps.Home.Blobs, f.ID); err != nil {
		return home.Family{}, business.Stored{}, err
	}
	nouns, err := home.ReadNouns(ctx, s.deps.Home.Blobs, f.ID)
	f.SetNouns(nouns)
	return f, stored, err
}

func (s *Server) collectFacts(ctx context.Context, f home.Family, stored business.Stored) (home.Facts, error) {
	f.Explained = s.explainedRows(ctx, f)
	x := home.Facts{Family: f, Questions: business.SeparateCounts(stored.Result.Questions), Answers: home.Answers(f)}
	err := s.readInstalled(ctx, &x)
	if err != nil {
		return home.Facts{}, err
	}
	if x.Rollup, err = s.refreshRollup(ctx, f); err != nil {
		return home.Facts{}, err
	}
	if x.Customers, err = s.readCustomers(ctx, f); err != nil {
		return home.Facts{}, err
	}
	findings, err := s.listFamilyFindings(ctx, f)
	if err != nil {
		return home.Facts{}, err
	}
	x.Issues = home.FindIssues(f, x.Rollup, findings)
	x.Copies, x.Days = s.readCopies(ctx, f)
	if x.Running, x.Since, err = s.findRunning(ctx, f); err != nil {
		return home.Facts{}, err
	}
	if x.Needs, err = s.readNeedStates(ctx, f); err != nil {
		return home.Facts{}, err
	}
	if s.deps.Home.Blobs == nil {
		return x, nil
	}
	setting, err := home.ReadSetting(ctx, s.deps.Home.Blobs, f.ID)
	if err != nil {
		return home.Facts{}, err
	}
	x.StatusOn = setting.Enabled
	if err := s.addBrainFacts(ctx, &x); err != nil {
		return home.Facts{}, err
	}
	r, ok, err := home.ReadStatusResult(ctx, s.deps.Home.Blobs, f.ID)
	if at := parseBuiltAt(r.LastWritten); ok && at != nil {
		x.StatusWritten = *at
	}
	return x, err
}

// addBrainFacts reads the predictions, accepted and failed outcomes and alerts, and words each answer whose model
// failed its checks as stopped.
func (s *Server) addBrainFacts(ctx context.Context, x *home.Facts) error {
	b, err := s.readBrainFacts(ctx, x.Family.ID)
	if err != nil {
		return err
	}
	x.Predictions, x.Accepted, x.Alerts, x.Failed, x.Refused = b.predictions, b.accepted, b.alerts, b.failed, b.refused
	home.MarkStopped(x.Answers, x.Failed)
	x.First = map[string]string{}
	for i := range x.Family.Labels {
		l := x.Family.Labels[i]
		name := "label-" + l.Dataset + "-" + l.Column
		c, err := brain.ReadCard(ctx, s.deps.Home.Blobs, x.Family.ID, brain.FirstKey(name, x.Family.Table(l.Dataset).Version))
		if err != nil {
			return err
		}
		if c != nil {
			x.First[name] = c.State
		}
	}
	return nil
}

// readInstalled reads the installed apps and words each answer's app note by them.
func (s *Server) readInstalled(ctx context.Context, x *home.Facts) error {
	var err error
	x.Installed, err = s.listInstalled(ctx)
	home.MarkInstalled(x.Answers, x.Installed)
	return err
}

// readCopies is how many copies of one window the family's built cube found, with the window in days.
func (s *Server) readCopies(ctx context.Context, f home.Family) (copies int, days float64) {
	if s.deps.Home.Blobs == nil {
		return 0, 0
	}
	p, ok, err := s.storyMember(ctx, f)
	if err != nil || !ok {
		return 0, 0
	}
	st, found, err := cube.ReadState(ctx, s.deps.Home.Blobs, p.Dataset, p.Version)
	if err != nil || !found || st.Repeats == nil {
		return 0, 0
	}
	return st.Repeats.Copies, st.Repeats.Days
}

// brainFacts is what the action rules read from the brain.
type brainFacts struct {
	predictions map[string]home.Prediction
	accepted    map[string]bool
	alerts      map[string]int64
	failed      map[string]string
	refused     map[string]string
}

// readBrainFacts reads the predictions, the accepted outcomes, the alerts of each scored one, and the last run of
// each accepted outcome with no champion that failed its checks or that CEAP refused to learn.
func (s *Server) readBrainFacts(ctx context.Context, id string) (brainFacts, error) {
	var out brainFacts
	var err error
	if out.predictions, err = s.readPredictions(ctx, id); err != nil {
		return brainFacts{}, err
	}
	names, err := brain.ListOutcomes(ctx, s.deps.Home.Blobs, id)
	out.accepted, out.alerts, out.failed, out.refused = map[string]bool{}, map[string]int64{}, map[string]string{}, map[string]string{}
	for _, n := range names {
		out.accepted[n] = true
		st, _, err := brain.ReadOutcome(ctx, s.deps.Home.Blobs, id, n)
		if err != nil {
			return brainFacts{}, err
		}
		if st.Latest != nil && len(st.Champion) == 0 {
			switch st.Latest.State {
			case "failed":
				out.failed[n] = failedChecks(st.Latest)
			case "refused":
				out.refused[n] = st.Latest.Reason
			}
		}
		if sc := convertScores(st.Scores); sc != nil && sc.Alerts != nil && len(st.Champion) > 0 {
			out.alerts[n] = *sc.Alerts
		}
	}
	return out, err
}

// failedChecks names the checks a failed run did not pass, from the judge's reason after its colon.
func failedChecks(c *brain.OutcomeCard) string {
	if _, after, ok := strings.Cut(c.Reason, ": "); ok && after != "" {
		return after
	}
	return cmp.Or(c.Reason, "its gate")
}

func (s *Server) refreshRollup(ctx context.Context, f home.Family) (*home.Rollup, error) {
	p, ok := home.PlanRollup(f)
	if !ok || s.deps.Home.Blobs == nil {
		return nil, nil
	}
	r, err := home.RefreshRollup(ctx, s.deps.Home.Blobs, s.deps.Home.Jobs, s.deps.Home.RollupJob, p, s.deps.Now().UTC())
	if err != nil || r.Status == "" {
		return nil, err
	}
	return &r, nil
}

func (s *Server) readCustomers(ctx context.Context, f home.Family) (*home.Customers, error) {
	if s.deps.Home.Blobs == nil || !f.ShopActive() {
		return nil, nil
	}
	var c home.Customers
	body, ok, err := s.deps.Home.Blobs.GetBlob(ctx, customersKey(f.ID), customersSK)
	if err != nil || !ok {
		return nil, err
	}
	if err := json.Unmarshal(body, &c); err != nil {
		return nil, fmt.Errorf("decode customers of %s: %w", f.ID, err)
	}
	if !maps.Equal(c.Versions, f.Versions()) {
		return nil, nil
	}
	return &c, nil
}

func (s *Server) listFamilyFindings(ctx context.Context, f home.Family) (map[string][]check.Finding, error) {
	out := map[string][]check.Finding{}
	if s.deps.Findings == nil {
		return out, nil
	}
	for _, m := range f.Members {
		all, err := s.deps.Findings.ListFindings(ctx, m.Dataset, m.Version)
		if err != nil {
			return nil, err
		}
		out[m.Dataset] = check.SelectFailing(all)
	}
	return out, nil
}

func (s *Server) findRunning(ctx context.Context, f home.Family) (running map[string]bool, since map[string]time.Time, err error) {
	running, since = map[string]bool{}, map[string]time.Time{}
	for _, id := range []string{home.ActionReviews, home.ActionPhotos, home.ActionQuestions} {
		pid := home.ProgramID(id, f.ID)
		v, err := s.deps.Programs.GetLatestProgram(ctx, pid)
		if errors.Is(err, program.ErrProgramNotFound) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		b, problems := program.ParseBundle([]byte(v.SpecYAML), []byte(v.GapsSQL))
		running[pid], since[pid] = len(problems) == 0 && program.IsScheduled(b.Spec), v.CreatedAt
	}
	return running, since, nil
}

func (s *Server) readNeedStates(ctx context.Context, f home.Family) (map[string]string, error) {
	out := map[string]string{}
	if s.deps.Needs == nil {
		return out, nil
	}
	for _, m := range f.Members {
		_, needs, err := s.findNeeds(ctx, m.Dataset)
		if err != nil {
			return nil, err
		}
		for i := range needs {
			switch {
			case needs[i].Status == need.StatusDelivered:
				out[needs[i].ID] = home.StateDone
			case needs[i].Request != nil:
				out[needs[i].ID] = needs[i].Request.Status
			}
		}
	}
	return out, nil
}

func (s *Server) GetDataHome(ctx context.Context, req gen.GetDataHomeRequestObject) (gen.GetDataHomeResponseObject, error) {
	f, stored, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	x, err := s.collectFacts(withExpectedScan(ctx), f, stored)
	if err != nil {
		return nil, err
	}
	h := home.BuildHome(x)
	out := gen.DataHome{Id: f.ID, Sentence: h.Sentence, Family: convertFamily(f), Headline: []gen.Headline{}, Contains: []gen.ContentRow{},
		Quality: gen.QualitySummary{Completeness: h.Completeness, Issues: append(convertIssues(h.Issues), slices.Concat(s.pageIssues(ctx, f), s.selfIssues(ctx, f))...)}, Actions: convertActions(h.Actions)}
	out.Quality.Issues = tidyIssues(out.Quality.Issues)
	out.Quality.Issues = append(out.Quality.Issues, qualityListIssue(f.ID, out.Quality.Issues)...)
	for _, hl := range h.Headline {
		out.Headline = append(out.Headline, gen.Headline{Label: hl.Label, Value: hl.Value, Unit: optional(hl.Unit), Note: optional(hl.Note), Dataset: optional(hl.Dataset)})
	}
	for _, c := range h.Contains {
		out.Contains = append(out.Contains, gen.ContentRow{Label: c.Label, Dataset: c.Dataset, Rows: c.Rows, Noun: optional(c.Noun)})
	}
	notes := append([]string{}, h.Notes...)
	out.Notes = &notes
	if out.CopyOf, err = s.convertCopyOf(ctx, f); err != nil {
		return nil, err
	}
	out.StandsOut, out.Outliers, out.Answers = convertStandsOut(h.StandsOut), convertStandsOut(h.Outliers), convertAnswers(home.ShownAnswers(f, h.Answers))
	out.Pages = &gen.FamilyPages{Products: h.Pages.Products, Customers: h.Pages.Customers}
	out.Numbers = convertNumbers(h.Numbers)
	readings := convertReadings(home.FindReadings(f))
	out.Readings, out.NotCollected = &readings, convertNotCollected(home.FindAbsent(f))
	if len(f.Group.LeftOut) > 0 {
		out.LeftOut = &f.Group.LeftOut
	}
	if out.Timing, err = s.readTiming(ctx, f, stored); err != nil {
		return nil, err
	}
	if err := s.pinHome(ctx, x, &out); err != nil {
		return nil, err
	}
	s.recordHomeChecks(ctx, x.Family, x.Issues, &out)
	return gen.GetDataHome200JSONResponse(out), nil
}

// runCustomers runs the customers query as a sql pin when it passes the pin rules, so its numbers can run again.
func (s *Server) runCustomers(ctx context.Context, f home.Family, sql string) (rows [][]string, pinID string, err error) {
	if w := s.pinWriter(f); s.deps.Pins != nil && w.Runner != nil {
		p, err := w.Run(ctx, "people counts", sql, readsIn(f, sql))
		if err == nil {
			return p.Result, p.ID, nil
		}
		if !errors.Is(err, pin.ErrRefused) {
			return nil, "", fmt.Errorf("customers of %s: %w: %w", f.ID, dataset.ErrQueryFailed, err)
		}
	}
	got, err := s.deps.Readouts.Queries.RunQuery(ctx, sql, nil)
	if err != nil {
		return nil, "", fmt.Errorf("customers of %s: %w: %w", f.ID, dataset.ErrQueryFailed, err)
	}
	for _, r := range got {
		rows = append(rows, r)
	}
	return rows, "", nil
}

func (s *Server) listInstalled(ctx context.Context) ([]string, error) {
	if s.deps.AppRegistry == nil {
		return nil, nil
	}
	all, err := s.deps.AppRegistry.ListInstalls(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(all))
	for i := range all {
		out = append(out, all[i].AppID)
	}
	return out, nil
}

func convertFamily(f home.Family) gen.DataFamily {
	out := gen.DataFamily{Id: f.ID, Name: f.Name}
	for _, m := range f.Members {
		out.Tables = append(out.Tables, struct {
			Dataset string `json:"dataset"`
			Name    string `json:"name"`
			Role    string `json:"role"`
			Rows    int64  `json:"rows"`
			Version int    `json:"version"`
		}{m.Dataset, m.Dataset, m.Role, m.Rows, m.Version})
	}
	return out
}

func convertIssues(issues []home.Issue) []gen.QualityIssue {
	out := make([]gen.QualityIssue, 0, len(issues))
	for i := range issues {
		is := &issues[i]
		out = append(out, gen.QualityIssue{Id: is.ID, Label: is.Label, Dataset: is.Dataset, Column: optional(is.Column), Count: is.Count, Of: nonZero(is.Of),
			Unit: is.Unit, Share: is.Share, FixBy: is.FixBy, ActionId: optional(is.ActionID), Severity: optional(is.Severity), Expected: optional(is.Expected)})
	}
	return out
}

func convertActions(all []home.Action) []gen.SuggestedAction {
	out := make([]gen.SuggestedAction, 0, len(all))
	for i := range all {
		out = append(out, convertAction(all[i]))
	}
	return out
}

func convertAction(a home.Action) gen.SuggestedAction {
	out := gen.SuggestedAction{Id: a.ID, Kind: a.Kind, By: a.By, Title: plain.Text(a.Title), Why: plain.Text(a.Why), Count: a.Count, Unit: a.Unit, Rank: a.Rank, State: a.State,
		Evidence: optional(a.Evidence), Blocked: optional(plain.Text(a.Blocked)), Dataset: optional(a.Dataset), Cadence: optional(a.Cadence), Ask: optional(a.Ask),
		ProgramId: optional(a.ProgramID), NeedId: optional(a.NeedID), Link: optional(a.Link), Note: optional(plain.Text(a.Note))}
	if a.Holdout > 0 {
		out.Holdout = &a.Holdout
	}
	out.ExpectedValue, out.Chance, out.Model, out.OutcomeUnit = a.ExpectedValue, a.Chance, optional(a.Model), optional(a.OutcomeUnit)
	out.Decider = optional(a.Decider)
	if len(a.Drivers) > 0 {
		drivers := make([]gen.Driver, 0, len(a.Drivers))
		for _, d := range a.Drivers {
			drivers = append(drivers, gen.Driver{Feature: d.Feature, Label: d.Label, Weight: d.Weight, Direction: optional(d.Direction)})
		}
		out.Drivers = &drivers
	}
	if !a.Since.IsZero() {
		out.Since = &a.Since
	}
	if a.Label != nil {
		out.Label = convertLabel(*a.Label, a.Entity)
	}
	return out
}

func convertLabel(l business.Label, entity string) *gen.LabelColumn {
	learnable := l.Learnable()
	out := gen.LabelColumn{Dataset: l.Dataset, Column: l.Column, Positive: optional(l.Positive), Positives: l.Positives, Rows: l.Rows, Share: l.Share(),
		Entity: entity, Rule: optional(l.Rule), Learnable: &learnable, Others: append([]string{}, l.Others...)}
	if !learnable {
		out.Reason = optional(l.Unlearnable())
	}
	out.Leakage = make([]struct {
		Column  string `json:"column"`
		Dataset string `json:"dataset"`
		Reason  string `json:"reason"`
	}, 0, len(l.Leakage))
	for _, k := range l.Leakage {
		out.Leakage = append(out.Leakage, struct {
			Column  string `json:"column"`
			Dataset string `json:"dataset"`
			Reason  string `json:"reason"`
		}{k.Column, k.Dataset, k.Reason})
	}
	return &out
}

func (s *Server) GetDatasetCustomers(ctx context.Context, req gen.GetDatasetCustomersRequestObject) (gen.GetDatasetCustomersResponseObject, error) {
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	out := gen.DatasetCustomers{Id: f.ID, State: home.StateUnavailable, Segments: segmentsOf(nil)}
	sql, ok := home.CustomersSQL(f)
	if !ok {
		out.Reason = optional("No table in this family names the person behind each order.")
		return gen.GetDatasetCustomers200JSONResponse(out), nil
	}
	c, err := s.readCustomers(ctx, f)
	if err != nil {
		return nil, err
	}
	if c == nil {
		if c, err = s.measureCustomers(ctx, f, sql); err != nil {
			return nil, err
		}
	}
	out = convertCustomers(f.ID, *c)
	if err := s.pinCustomerPage(ctx, f, c, &out); err != nil {
		return nil, err
	}
	return gen.GetDatasetCustomers200JSONResponse(out), nil
}

func (s *Server) measureCustomers(ctx context.Context, f home.Family, sql string) (*home.Customers, error) {
	raw, pinID, err := s.runCustomers(ctx, f, sql)
	if err != nil {
		return nil, err
	}
	c, err := home.ReadCustomers(f, sql, raw)
	if err != nil {
		return nil, err
	}
	c.Pin = pinID
	if s.deps.Home.Blobs != nil {
		body, err := json.Marshal(c)
		if err != nil {
			return nil, fmt.Errorf("encode customers of %s: %w", f.ID, err)
		}
		if err := s.deps.Home.Blobs.PutBlob(ctx, customersKey(f.ID), customersSK, body, s.deps.Now().UTC()); err != nil {
			return nil, err
		}
	}
	return &c, nil
}

type segmentRow = struct {
	ActionId *string `json:"actionId,omitempty"` //nolint:revive // the generated struct names the field
	Label    string  `json:"label"`
	People   int64   `json:"people"`
	Segment  string  `json:"segment"`
	Share    float64 `json:"share"`
}

var segmentLabels = map[string]string{"champions": "Champions", "loyal": "Loyal", "new": "New", "at_risk": "At risk", "dormant": "Dormant"}

func segmentsOf(c *home.Customers) []segmentRow {
	out := []segmentRow{}
	if c == nil {
		return out
	}
	for _, sg := range c.Segments {
		row := segmentRow{Segment: sg.Name, Label: segmentLabels[sg.Name], People: sg.People}
		if c.People > 0 {
			row.Share = float64(sg.People) / float64(c.People)
		}
		if sg.Name == "at_risk" || sg.Name == "dormant" {
			row.ActionId = optional(home.SegmentPrefix + sg.Name)
		}
		out = append(out, row)
	}
	return out
}

func convertCustomers(id string, c home.Customers) gen.DatasetCustomers {
	out := gen.DatasetCustomers{Id: id, State: home.StateReady, People: c.People, Repeat: c.Repeat, Active90: &c.Active90, Active180: &c.Active180,
		MaxOrders: &c.MaxOrders, Contactable: &c.Contactable, Segments: segmentsOf(&c)}
	if c.TopRegion != "" {
		out.TopRegion = &struct {
			Label string  `json:"label"`
			Share float64 `json:"share"`
		}{c.TopRegion, c.TopShare}
	}
	return out
}

func parseBuiltAt(v string) *time.Time {
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return nil
	}
	return &t
}

// pageIssues are the hits of CEAP's own page check on the family's recipes, one issue per recipe whose newest run left
// a raw id, an ISO time, stock text or an unflagged loss on its pages.
func (s *Server) pageIssues(ctx context.Context, f home.Family) []gen.QualityIssue {
	d := s.deps.Recipes
	if d.Store == nil {
		return nil
	}
	tables := []string{f.ID}
	for _, m := range f.Members {
		if m.Dataset != f.ID {
			tables = append(tables, m.Dataset)
		}
	}
	out := append(s.fitIssues(ctx, f), s.unfiledIssues(ctx, f)...)
	for _, t := range tables {
		checks, err := d.Store.PageChecks(ctx, t)
		if err != nil {
			continue
		}
		for _, c := range checks {
			if len(c.Hits) == 0 || isTestRecipe(c.RecipeID, c.Title) {
				continue
			}
			out = append(out, checkIssue(f.ID, c))
		}
	}
	return out
}

// checkIssue is one Quality issue from one of CEAP's own checks: an owner action that failed is high, as the person
// who pressed it saw an error; the words a recipe's pages show are low.
func checkIssue(family string, c mr.PageCheck) gen.QualityIssue {
	sev, label, id, unit := "low", "Recipe "+c.Title+": "+strings.Join(c.Hits, " "), "page-words-"+c.RecipeID, "lines"
	switch c.Kind {
	case "write":
		sev, label, id, unit = "high", "The page action "+c.Title+" does not work: "+strings.Join(c.Hits, " "), "page-action-"+c.RecipeID, "presses"
	case "page":
		label, id = "Recipe "+c.Title+" page: "+strings.Join(c.Hits, " "), "page-check-"+c.RecipeID
	case "surface":
		sev, label, id, unit = "medium", c.Title+": "+strings.Join(c.Hits, " "), "surface-"+c.RecipeID, "lists"
	case "fit":
		sev, label, id, unit = "medium", "Recipe "+c.Title+" cannot work as its title says: "+strings.Join(c.Hits, " "), "recipe-fit-"+c.RecipeID, "problems"
	}
	return gen.QualityIssue{Id: id, Label: label, Dataset: family, Count: int64(len(c.Hits)), Unit: unit, FixBy: "ceap", Severity: &sev}
}

// fitIssues are the family's listed recipes that cannot work as their titles say, by CEAP's own fit check; test and
// hidden recipes are left out, as the recipe list folds them.
func (s *Server) fitIssues(ctx context.Context, f home.Family) []gen.QualityIssue {
	d := s.deps.Recipes
	list, _, err := s.familyRecipes(ctx, d, f.ID)
	if err != nil {
		return nil
	}
	var out []gen.QualityIssue
	for _, r := range list {
		if r.Hidden || isTestRecipe(r.RecipeID, r.Title) || missingData(ctx, d, r.RecipeID) != "" {
			continue
		}
		if checks := s.recipeChecks(ctx, d, f, r.RecipeID); len(checks) > 0 {
			out = append(out, checkIssue(f.ID, mr.PageCheck{RecipeID: r.RecipeID, Title: plainTitle(f, r.Title), Hits: checks, Kind: "fit"}))
		}
	}
	return out
}
