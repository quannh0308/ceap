package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/llm"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/understand/askceap"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/clean"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const bytesPerRow = 50

// AskCeap answers a free ask about a family through a checked plan; a new run needs analyse on the family.
func (s *Server) AskCeap(ctx context.Context, req gen.AskCeapRequestObject) (gen.AskCeapResponseObject, error) {
	if s.deps.FreeAsk.Model == nil || s.deps.Home.Blobs == nil {
		return gen.AskCeap503JSONResponse{ServiceUnavailableJSONResponse: gen.ServiceUnavailableJSONResponse{Code: "no_model", Message: "this stage answers no free ask"}}, nil
	}
	r, err := readFreeAsk(req.Body)
	if err != nil {
		return gen.AskCeap400JSONResponse{BadRequestJSONResponse: gen.BadRequestJSONResponse{Code: "bad_ask", Message: err.Error()}}, nil
	}
	c, err := s.freeAskCall(ctx, req.Id, r)
	if err != nil {
		return nil, err
	}
	ans, err := s.asker().Ask(ctx, c)
	if refused := asRefusal(err); refused != nil {
		ans, err = *refused, nil
	}
	if errors.Is(err, llm.ErrUnavailable) {
		return gen.AskCeap503JSONResponse{ServiceUnavailableJSONResponse: gen.ServiceUnavailableJSONResponse{Code: "model_unavailable", Message: err.Error()}}, nil
	}
	if err != nil {
		return nil, err
	}
	return gen.AskCeap200JSONResponse(convertFreeAnswer(&ans)), nil
}

// GetFreeAsk reads a running or finished free ask and finishes it when its queries are done.
func (s *Server) GetFreeAsk(ctx context.Context, req gen.GetFreeAskRequestObject) (gen.GetFreeAskResponseObject, error) {
	if s.deps.Home.Blobs == nil {
		return gen.GetFreeAsk404JSONResponse{NotFoundJSONResponse: gen.NotFoundJSONResponse{Code: "not_found", Message: "no such ask"}}, nil
	}
	c, err := s.freeAskCall(ctx, req.Id, askceap.Request{})
	if err != nil {
		return nil, err
	}
	ans, found, err := s.asker().Resume(ctx, c, req.AskId)
	if refused := asRefusal(err); refused != nil {
		ans, found, err = *refused, true, nil
	}
	if err != nil {
		return nil, err
	}
	if !found {
		return gen.GetFreeAsk404JSONResponse{NotFoundJSONResponse: gen.NotFoundJSONResponse{Code: "not_found", Message: askceap.NoData}}, nil
	}
	return gen.GetFreeAsk200JSONResponse(convertFreeAnswer(&ans)), nil
}

// asRefusal turns a refused plan or a budget limit into an answer that says why, not an error.
func asRefusal(err error) *askceap.Answer {
	var r *askceap.Refusal
	var limit *org.LimitError
	switch {
	case errors.As(err, &r):
		return &askceap.Answer{State: askceap.StateCannot, Text: "CEAP could not run this: " + r.Reason + "."}
	case errors.As(err, &limit):
		return &askceap.Answer{State: askceap.StateCannot, Text: "CEAP did not run this: " + limit.Error() + "."}
	}
	return nil
}

func readFreeAsk(b *gen.AskCeapJSONRequestBody) (askceap.Request, error) {
	if b == nil {
		return askceap.Request{}, errors.New("the body is empty")
	}
	r := askceap.Request{Text: strings.TrimSpace(deref(b.Text)), Reading: b.Reading, AskID: deref(b.AskId)}
	if b.Plan != nil {
		body, _ := json.Marshal(b.Plan)
		var p askceap.Plan
		if err := json.Unmarshal(body, &p); err != nil {
			return r, fmt.Errorf("the plan does not read: %w", err)
		}
		r.Plan = &p
	}
	if r.Text == "" && r.Plan == nil && r.Reading == nil {
		return r, errors.New("ask a question in text, or send a plan or a reading")
	}
	if r.Reading != nil && r.AskID == "" {
		return r, errors.New("a reading needs the askId of its clarify answer")
	}
	return r, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func convertFreeAnswer(a *askceap.Answer) gen.FreeAskAnswer {
	body, _ := json.Marshal(a)
	var out gen.FreeAskAnswer
	_ = json.Unmarshal(body, &out)
	return out
}

func (s *Server) asker() *askceap.Asker {
	d := &s.deps.FreeAsk
	return &askceap.Asker{Model: d.Model, Words: d.Words, Runner: freeAskRunner{d: d, blobs: s.deps.Home.Blobs, newID: s.deps.NewID}, Store: freeAskStore{blobs: s.deps.Home.Blobs, now: s.deps.Now},
		Budget: freeAskBudget{limits: s.deps.Limits, now: s.deps.Now}, Knowledge: d.Knowledge, Now: s.deps.Now, NewID: s.deps.NewID, Sleep: dataset.SleepContext}
}

// freeAskCall builds what a free ask may read: the family's tables and cube at their current versions, its loaded
// lookups, the datasets the caller may read and whether they may run new SQL.
func (s *Server) freeAskCall(ctx context.Context, id string, r askceap.Request) (*askceap.Call, error) {
	id, err := s.askFamilyID(ctx, id)
	if err != nil {
		return nil, err
	}
	f, _, err := s.loadFamily(ctx, id)
	if err != nil {
		return nil, err
	}
	c := &askceap.Call{Scope: &askceap.Scope{Family: f.ID, Unit: s.probeGate(ctx, f.ID).unit}, Request: r}
	enriched, models, err := s.askInputs(ctx, f)
	if err != nil {
		return nil, err
	}
	if c.Allowed, err = s.freeAskAllowed(ctx, f, enriched); err != nil {
		return nil, err
	}
	c.Brief = s.briefReader(f, c.Allowed)
	d, err := access.ReachOf(ctx).Decide(ctx, access.Object{Kind: "dataset", ID: f.ID}, org.Analyse)
	if err != nil {
		return nil, err
	}
	c.Analyse = d.Allow
	c.Scope.Fingerprint = cube.Fingerprint(enriched, models)
	if err := s.addFreeAskTables(ctx, f, c); err != nil {
		return nil, err
	}
	s.addLookups(ctx, enriched, c.Scope)
	return c, nil
}

func (s *Server) freeAskAllowed(ctx context.Context, f home.Family, enriched map[string]cube.Enriched) ([]string, error) {
	ids := []string{}
	for _, m := range f.Members {
		ids = append(ids, m.Dataset)
	}
	for k := range enriched {
		if e := enriched[k]; e.Ready() && e.Dataset != "" {
			ids = append(ids, e.Dataset)
		}
	}
	slices.Sort(ids)
	return access.Keep(ctx, access.ReachOf(ctx), "ask_ceap", org.Read, slices.Compact(ids), func(id *string) access.Object {
		return access.Object{Kind: "dataset", ID: *id}
	})
}

func (s *Server) addFreeAskTables(ctx context.Context, f home.Family, c *askceap.Call) error {
	p, hasCube, err := s.storyMember(ctx, f)
	if err != nil {
		return err
	}
	copies := 0
	if hasCube {
		if hasCube, copies, err = s.readCube(ctx, &p, c); err != nil {
			return err
		}
	}
	for _, m := range f.Members {
		if !slices.Contains(c.Allowed, m.Dataset) {
			continue
		}
		t := f.Table(m.Dataset)
		base := baseTable(f, &t)
		addDataDate(c.Scope, m.Dataset, &t)
		linkShop(f, &base, c.Allowed)
		if m.Dataset == p.Dataset {
			base.Copies = copies
			addIndexHours(&base, &p)
		}
		if hasCube && m.Dataset == p.Dataset {
			cubed := cubeMember(f, &p, &t, &base)
			cubed.Grains = s.cubeGrains(ctx, &p, c.Scope.CubeAt)
			c.Scope.Tables = append(c.Scope.Tables, cubed)
			c.Scope.DataDate = dataDate(&t, p.Time)
		}
		c.Scope.Tables = append(c.Scope.Tables, base)
	}
	c.Questions, err = s.storedQuestions(ctx, f, p, hasCube)
	return err
}

// addIndexHours gives a cube's index time column, which the cube cuts as hours, the unit hours on its base table.
func addIndexHours(base *askceap.Table, p *cube.Plan) {
	if p.TimeKind == cube.TimeIndex && p.Time != "" && base.Units[p.Time] == "" {
		base.Units[p.Time] = "hours"
	}
}

// readCube reads the story member's cube state: whether a free ask may read it, and how many copies of one window
// the data repeats.
func (s *Server) readCube(ctx context.Context, p *cube.Plan, c *askceap.Call) (ok bool, copies int, err error) {
	st, found, err := cube.ReadState(ctx, s.deps.Home.Blobs, p.Dataset, p.Version)
	if err != nil {
		return false, 0, err
	}
	c.Scope.CubeAt = st.At
	sum := sha256.Sum256([]byte(clean.Keep(p.Rules, p.Derived())))
	c.Scope.RuleHash = hex.EncodeToString(sum[:8])
	if st.Repeats != nil {
		copies = st.Repeats.Copies
	}
	return found && st.Status == cube.StatusBuilt && slices.Contains(c.Allowed, p.Dataset) && p.Shape != cube.ShapeSnapshot && p.Shape != cube.ShapeMeasure, copies, nil
}

// cubeMember is the story member's cube table; the base table takes the clean rules and any unit only the cube knows.
func cubeMember(f home.Family, p *cube.Plan, t *business.Table, base *askceap.Table) askceap.Table {
	base.Rules = clean.Keep(p.Rules, p.Derived())
	cubed := cubeTable(f, p, t, base)
	cubed.Copies = base.Copies
	for k, u := range cubed.Units {
		if base.Units[k] == "" {
			base.Units[k] = u
		}
	}
	return cubed
}

// addDataDate keeps a table's latest date by its own time column, so an answer names the date of what it read.
func addDataDate(sc *askceap.Scope, dataset string, t *business.Table) {
	d := dataDate(t, t.Time)
	if d == "" {
		return
	}
	if sc.DataDates == nil {
		sc.DataDates = map[string]string{}
	}
	sc.DataDates[dataset] = d
}

func dataDate(t *business.Table, column string) string {
	if col, ok := t.Column(column); ok && col.Max != nil {
		return (*col.Max)[:min(10, len(*col.Max))]
	}
	return ""
}

func baseTable(f home.Family, t *business.Table) askceap.Table {
	out := askceap.Table{Name: "ds_" + t.Dataset, Dataset: t.Dataset, Version: t.Version, Noun: f.Nouns[t.Dataset], Rows: t.Rows, Bytes: t.Rows * bytesPerRow, Units: map[string]string{},
		PeopleFree: !holdsPeople(t), MainTime: t.Time}
	out.Reading, out.Series, _ = cube.MeasureSeries(*t)
	if place, noun, ok := cube.MeasurePlace(*t); ok {
		out.Place, out.PlaceNoun = place, meaningNoun(t, place, noun)
	}
	out.Label, out.Positive = familyLabel(f, t.Dataset)
	hidden := cube.HiddenColumns(*t)
	for i := range t.Columns {
		c := &t.Columns[i]
		col := askceap.Column{Name: c.Name, Type: c.Type, Distinct: c.DistinctCount, Time: business.IsTime(*c) || dayNumber(c), DayNumber: dayNumber(c),
			Full: c.RowCount > 0 && c.NullCount == 0, Means: meaningOf(t, c.Name),
			Hidden: (slices.Contains(hidden, c.Name) || slices.Contains(t.Key, c.Name) && c.DistinctCount > cube.MaxCoarse) && !timeKey(t, c) || c.Masked || strings.HasSuffix(c.Name, "__h")}
		if !col.Hidden && c.DistinctCount <= askceap.MaxValues {
			col.Values = addRare(&out, c)
		}
		if u := unitOf(t, c.Name); u != "" {
			out.Units[c.Name] = u
		} else if u := timeUnitOf(t, c); u != "" {
			out.Units[c.Name] = u
		}
		out.Columns = append(out.Columns, col)
	}
	return out
}

// familyLabel is the column the family's label reads as a dataset's outcome, and the value that marks it.
func familyLabel(f home.Family, id string) (column, positive string) {
	for i := range f.Labels {
		if l := &f.Labels[i]; l.Dataset == id && l.Rule == "" {
			column, positive = l.Column, l.Positive
		}
	}
	return column, positive
}

// addRare keeps a column's rare values on the table, for the checks only, and returns the values a plan may name.
func addRare(t *askceap.Table, c *dataset.ColumnProfile) []string {
	values, rare := splitValues(c, t.PeopleFree)
	if len(rare) > 0 {
		if t.Rare == nil {
			t.Rare = map[string][]string{}
		}
		t.Rare[c.Name] = rare
	}
	return values
}

var peopleColumn = regexp.MustCompile(`(?i)(customer|client|user|member|person|people|patient|driver|license|medallion|account|card|email|phone|name|address|birth|gender|age\b)`)

// holdsPeople says whether a table's rows may belong to people: it has a masked, personal or PII column, or a column
// named for a person, such as customer_id or name_orig. A free ask keeps the 20-row floor on such a table only.
func holdsPeople(t *business.Table) bool {
	if n := t.Notes; n != nil && (len(n.PII) > 0 || len(n.Personal) > 0) {
		return true
	}
	return slices.ContainsFunc(t.Columns, func(c dataset.ColumnProfile) bool { return c.Masked || peopleColumn.MatchString(c.Name) })
}

// timeKey is a time column hidden only for being a key with many values, such as a taxi's pickup time: a free ask
// may still cut it by year or month, since every group keeps at least 20 rows. A personal or masked time stays hidden.
func timeKey(t *business.Table, c *dataset.ColumnProfile) bool {
	if !business.IsTime(*c) && !dayNumber(c) || c.Masked || strings.HasPrefix(c.Name, "_") {
		return false
	}
	return t.Notes == nil || t.Notes.Personal[c.Name] == "" && !slices.Contains(t.Notes.PII, c.Name)
}

var yyyymmdd = regexp.MustCompile(`^(1[6-9]|20|21)\d{2}(0[1-9]|1[012])(0[1-9]|[12]\d|3[01])$`)

// dayNumber says whether a number column holds days written as yyyymmdd, such as the date 20230101 of a GHCN
// weather file: a free ask cuts it by year, month or day like a time column.
func dayNumber(c *dataset.ColumnProfile) bool {
	t, name := strings.ToLower(c.Type), strings.ToLower(c.Name)
	return strings.Contains(t, "int") && (strings.Contains(name, "date") || strings.Contains(name, "day")) &&
		c.Min != nil && c.Max != nil && yyyymmdd.MatchString(*c.Min) && yyyymmdd.MatchString(*c.Max)
}

func knownValues(c *dataset.ColumnProfile) []string {
	values, _ := splitValues(c, false)
	return values
}

// splitValues are a column's values when its profile holds every one: those a plan may name, and the rare ones under
// the 20-row floor that only the checks read. A table whose rows belong to no person lists its rare values too.
func splitValues(c *dataset.ColumnProfile, peopleFree bool) (values, rare []string) {
	if int64(len(c.TopValues)) < c.DistinctCount {
		return nil, nil
	}
	for _, v := range c.TopValues {
		if v.Count >= cube.MinCellRows || peopleFree && v.Count > 0 {
			values = append(values, v.Value)
		} else {
			rare = append(rare, v.Value)
		}
	}
	return values, rare
}

var unitWords = []struct{ word, unit string }{{"dollar", "dollars"}, {"usd", "dollars"}, {"mile", "miles"}, {"second", "seconds"}, {"minute", "minutes"},
	{"czk", "CZK"}, {"crown", "CZK"}, {"percent", "percent"}, {"gb", "GB"}, {"month", "months"}}

// unitOf reads a column's unit from the meaning CEAP stored for it; a column with no unit in its meaning has none.
func unitOf(t *business.Table, column string) string {
	if column == "_duration" {
		return "seconds"
	}
	if t.Notes == nil {
		return ""
	}
	meaning := strings.ToLower(t.Notes.Meaning[column])
	for _, w := range unitWords {
		if regexp.MustCompile(`\b`+w.word+`s?\b`).MatchString(meaning) && !perUnit(meaning, w.word) {
			return w.unit
		}
	}
	return ""
}

var (
	timeUnitWord = regexp.MustCompile(`\b(hour|day|week|month|year)(s?)\b`)
	idWords      = regexp.MustCompile(`\b([\pL]{3,})\s+(?:id|ids|identifier|identifiers|code|number)\b`)
)

func meaningOf(t *business.Table, column string) string {
	if t.Notes == nil {
		return ""
	}
	return t.Notes.Meaning[column]
}

// timeUnitOf is the time unit a whole-number column counts, read from the meaning CEAP stored for it: a step that is
// one hour, or a tenure in months. A unit named as a rate ("per day") or after "the", as a calendar part such as "the
// day of the week", is not one.
func timeUnitOf(t *business.Table, c *dataset.ColumnProfile) string {
	if t.Notes == nil || !strings.Contains(strings.ToLower(c.Type), "int") || business.IsTime(*c) || dayNumber(c) {
		return ""
	}
	meaning := strings.ToLower(t.Notes.Meaning[c.Name])
	units := map[string]bool{}
	for _, m := range timeUnitWord.FindAllStringSubmatchIndex(meaning, -1) {
		word, before := meaning[m[2]:m[3]], strings.TrimSpace(meaning[:m[0]])
		if perWords.MatchString(before) || strings.HasSuffix(before, "the") {
			continue
		}
		units[word+"s"] = true
	}
	if len(units) != 1 {
		return ""
	}
	for u := range units {
		return u
	}
	return ""
}

// meaningNoun is what one value of a place column is: the noun its stored meaning names before id, identifier, code
// or number, such as station in "the weather station identifier", else the noun its name gives.
func meaningNoun(t *business.Table, column, fallback string) string {
	if t.Notes != nil {
		if m := idWords.FindStringSubmatch(strings.ToLower(t.Notes.Meaning[column])); len(m) > 1 && m[1] != "the" && m[1] != "unique" {
			return m[1]
		}
	}
	return fallback
}

var perWords = regexp.MustCompile(`\b(per|each|every|a|an)$`)

// perUnit says whether a unit word only names the rate of an amount, as in "the amount charged each month": the
// amount is not in months.
func perUnit(meaning, word string) bool {
	for _, loc := range regexp.MustCompile(`\b`+word+`s?\b`).FindAllStringIndex(meaning, -1) {
		if !perWords.MatchString(strings.TrimSpace(meaning[:loc[0]])) {
			return false
		}
	}
	return true
}
