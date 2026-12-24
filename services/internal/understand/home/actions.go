package home

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/packs"
)

const (
	ActionReviews   = "campaign-reviews"
	ActionPhotos    = "campaign-photos"
	ActionQuestions = "campaign-questions"
	ActionStatus    = "status-columns"
	ActionContact   = "request-contact"
	SegmentPrefix   = "segment-"

	KindCampaign    = "campaign"
	KindDataRequest = "data_request"
	KindStatus      = "status_columns"
	KindProgram     = "program"

	BySource    = "source"
	ByCustomers = "customers"
	ByCEAP      = "ceap"

	StateSuggested = "suggested"
	StateRunning   = "running"
	StateDone      = "done"
	StateBlocked   = "blocked"

	NoContact   = "No email or phone column yet. A test run without sending still works."
	TestRun     = "Running as a test: no one is contacted until a contact column exists"
	MinHoldout  = 0.1
	CooldownDay = 30
)

var segmentTemplates = map[string]string{"at_risk": "customer-value", "dormant": "customer-value"}

// Action is one step CEAP suggests from a fact it measured.
type Action struct {
	ID, Kind, By, Title, Why, Evidence string
	Count                              int64
	Unit                               string
	Rank                               int
	State, Blocked, Cadence, Ask       string
	Holdout                            float64
	CooldownDays                       int
	ProgramID, NeedID, Link            string
	Dataset, Column, Segment, What     string
	Columns                            []string
	Since                              time.Time
	ExpectedValue, Chance              *float64
	Model, OutcomeUnit, Decider, Note  string
	Drivers                            []PredictionDriver
	// Label is the label column an outcome action learns, and Entity the noun of one of its rows.
	Label  *business.Label `json:",omitempty"`
	Entity string          `json:",omitempty"`
}

// Facts are what the action rules read; nil parts mean CEAP has not measured them yet.
type Facts struct {
	Family    Family
	Rollup    *Rollup
	Customers *Customers
	Issues    []Issue
	Questions []business.Fact
	Running   map[string]bool
	Since     map[string]time.Time
	Needs     map[string]string
	StatusOn  bool

	Predictions map[string]Prediction
	Answers     []packs.Answer
	Installed   []string
	// Accepted are the outcome names a person accepted, such as label-card_history-is_fraud.
	Accepted map[string]bool
	// Alerts are the rows with the alert flag of each accepted outcome a champion scored.
	Alerts map[string]int64
	// Failed holds the checks the last model of an accepted outcome failed, when no champion is kept.
	Failed map[string]string
	// Refused holds why CEAP refused to learn an accepted outcome's last run, when no champion is kept.
	Refused map[string]string
	// First is the state of each label's capped first model on the version it learned, by outcome name.
	First map[string]string
	// Copies is how many copies of one window the main table holds, when its parts repeat; Days is the window.
	Copies int
	Days   float64

	StatusWritten time.Time
}

func ProgramID(actionID, datasetID string) string {
	id := strings.ReplaceAll(actionID+"-"+datasetID, "_", "-")
	if len(id) > 40 {
		id = id[:40]
	}
	return strings.TrimRight(id, "-")
}

// HasContact is true when a table has an email or phone column, raw or hashed, by its name or by the personal kind ingest found; a send reads hashed values from the personal store.
func HasContact(f Family) bool {
	for _, m := range f.Members {
		for i := range m.Columns {
			if isContact(m, m.Columns[i].Name) {
				return true
			}
		}
	}
	return false
}

func isContact(m Member, name string) bool {
	if m.Notes != nil {
		if kind := m.Notes.Personal[name]; kind == "phone" || kind == "email" {
			return true
		}
	}
	return contactName.MatchString(plain(strings.TrimSuffix(name, dataset.HashSuffix)))
}

func SuggestActions(x Facts) []Action {
	out := campaignActions(x)
	out = append(out, contactActions(x, out)...)
	out = append(out, segmentActions(x)...)
	out = append(out, requestActions(x)...)
	if a, ok := watchAction(x); ok {
		out = append(out, a)
	}
	main := x.Family.member(x.Family.ID)
	out = append(out, Action{ID: ActionStatus, Kind: KindStatus, By: ByCEAP,
		Title: fmt.Sprintf("Write status columns on every %s (%s)", x.Family.Noun(main.Dataset), formatCount(main.Rows)),
		Why:   statusWhy(x.Family, slices.Contains(x.Installed, FraudApp)),
		Count: mainRows(x.Family), Unit: mainUnit(x.Family), Dataset: x.Family.ID, Link: "/data/" + x.Family.ID + "/details/adds"})
	for i := range out {
		resolveState(x, &out[i])
	}
	out = rankActions(out)
	if a, ok := fraudAction(x); ok && a.State == StateBlocked {
		out = append(out, a)
	} else if ok {
		out = slices.Insert(out, 0, a)
	}
	out = slices.Insert(out, 0, labelActions(x)...)
	out = slices.Insert(out, 0, alertActions(x)...)
	out = putTopFirst(out)
	if a, ok := copiesAction(x); ok {
		out = slices.Insert(out, 0, a)
	}
	for i := range out {
		out[i].Rank = i + 1
	}
	return out
}

// ActionCopies is the owner's first step when the main table repeats one window: every count is that many times one copy.
const ActionCopies = "remove-copies"

// copiesAction asks the owner to keep one copy of a repeated window before any count is read. It ranks first and is
// the owner's step in the source: CEAP never deletes rows, so it has no start button.
func copiesAction(x Facts) (Action, bool) {
	if x.Copies < 2 {
		return Action{}, false
	}
	main := x.Family.member(x.Family.ID)
	return Action{ID: ActionCopies, Kind: KindDataRequest, By: BySource, State: StateBlocked, Dataset: main.Dataset,
		Title: fmt.Sprintf("Remove the %d extra copies before you read any count", x.Copies-1),
		Count: main.Rows - main.Rows/int64(x.Copies), Unit: mainUnit(x.Family),
		Blocked: "this step is yours, in the source: CEAP never deletes rows",
		Why: fmt.Sprintf("The data holds %d copies of one %.1f-day window, so every count is %d times one copy. Keep one copy in the source and load it again; until then divide each count by %d.",
			x.Copies, x.Days, x.Copies, x.Copies),
		Link: "/data/" + x.Family.ID + "/details/tables"}, true
}

func putTopFirst(all []Action) []Action {
	top := PickTop(all)
	slices.SortStableFunc(top, func(a, b Action) int { return boolOrder(a.State == StateBlocked) - boolOrder(b.State == StateBlocked) })
	out := append([]Action{}, top...)
	for i := range all {
		if !slices.ContainsFunc(top, func(t Action) bool { return t.ID == all[i].ID }) {
			out = append(out, all[i])
		}
	}
	return out
}

func boolOrder(b bool) int {
	if b {
		return 1
	}
	return 0
}

func tierOf(a Action) int {
	switch {
	case a.ID == ActionContact:
		return 0
	case a.State == StateBlocked:
		return 3
	case a.State == StateSuggested:
		return 1
	}
	return 2
}

func rankActions(all []Action) []Action {
	var status []Action
	out := slices.DeleteFunc(slices.Clone(all), func(a Action) bool {
		if a.By == ByCEAP {
			status = append(status, a)
		}
		return a.By == ByCEAP
	})
	slices.SortStableFunc(out, func(a, b Action) int {
		return cmp.Or(cmp.Compare(tierOf(a), tierOf(b)), compareValue(a, b), cmp.Compare(b.Count, a.Count))
	})
	for i := range status {
		out = slices.Insert(out, placeStatus(out, tierOf(status[i])), status[i])
	}
	return out
}

func compareValue(a, b Action) int {
	switch {
	case a.ExpectedValue != nil && b.ExpectedValue != nil:
		return cmp.Compare(*b.ExpectedValue, *a.ExpectedValue)
	case a.ExpectedValue != nil:
		return -1
	case b.ExpectedValue != nil:
		return 1
	}
	return 0
}

func placeStatus(out []Action, tier int) int {
	at, lower := len(out), 0
	for i := range out {
		switch t := tierOf(out[i]); {
		case t < tier:
			lower = i + 1
		case t > tier && at == len(out):
			at = i
		}
	}
	after := lower
	for _, by := range []string{ByCustomers, BySource} {
		if i := slices.IndexFunc(out[:at], func(a Action) bool { return a.By == by }); i+1 > after {
			after = i + 1
		}
	}
	return min(after, at)
}

func PickTop(all []Action) []Action {
	picked := map[int]bool{}
	runnable := func(by string, kind string) int {
		return slices.IndexFunc(all, func(a Action) bool {
			return a.State != StateBlocked && (by == "" || a.By == by) && (kind == "" || a.Kind == kind)
		})
	}
	customers := runnable(ByCustomers, KindCampaign)
	if customers < 0 {
		customers = runnable(ByCustomers, "")
	}
	for _, i := range []int{customers, pickSource(all, runnable(BySource, "")), runnable(ByCEAP, "")} {
		picked[i] = true
	}
	delete(picked, -1)
	for _, blocked := range []bool{false, true} {
		for i := 0; i < len(all) && len(picked) < TopActions; i++ {
			if (all[i].State == StateBlocked) == blocked {
				picked[i] = true
			}
		}
	}
	out := make([]Action, 0, TopActions)
	for _, i := range slices.Sorted(maps.Keys(picked)) {
		out = append(out, all[i])
	}
	return out
}

func pickSource(all []Action, fallback int) int {
	if i := slices.IndexFunc(all, func(a Action) bool { return a.By == BySource && a.State != StateBlocked && a.ExpectedValue != nil }); i >= 0 {
		return i
	}
	return fallback
}

func mainRows(f Family) int64 { return f.Table(f.ID).Rows }

func mainUnit(f Family) string { return Plural(f.Noun(f.ID)) }

func campaign(id, title, ask, cadence string) Action {
	return Action{ID: id, Kind: KindCampaign, By: ByCustomers, Title: title, Ask: ask, Cadence: cadence, Holdout: MinHoldout, Unit: "people"}
}

func campaignActions(x Facts) []Action {
	r := x.Rollup
	if x.Family.Shop.Orders == "" {
		return nil
	}
	var out []Action
	if a, ok := reviewCampaign(x); ok {
		out = append(out, a)
	}
	if r != nil && r.Filters["few_photos"] > 0 && r.FewPhotoPeople > 0 {
		a := campaign(ActionPhotos, "Photo campaign for products with few photos", "photo", "weekly")
		a.Count, a.Why = r.FewPhotoPeople, fmt.Sprintf("%s products have 1 photo or none; %s people bought them.", formatCount(r.Filters["few_photos"]), formatCount(r.FewPhotoPeople))
		a.Evidence = "SELECT count(*) FROM " + q(r.Table) + " WHERE contains(flags, 'few_photos')"
		out = append(out, a)
	}
	if r != nil && r.Buyers > 0 {
		a := campaign(ActionQuestions, "Product questions campaign", "question", "weekly")
		a.Count, a.Why = r.Buyers, fmt.Sprintf("No table holds product questions yet; %s buyers of delivered orders could answer them.", formatCount(r.Buyers))
		out = append(out, a)
	}
	blocked := ""
	if !HasContact(x.Family) {
		blocked = NoContact
	}
	for i := range out {
		out[i].Blocked, out[i].Dataset = blocked, x.Family.ID
		out[i].ProgramID = ProgramID(out[i].ID, x.Family.ID)
		out[i].Link = "/programs/" + out[i].ProgramID
	}
	return out
}

func reviewCampaign(x Facts) (Action, bool) {
	a := campaign(ActionReviews, "Review campaign for products with none", "review", "daily")
	if r := x.Rollup; r != nil && r.NoReviewPeople > 0 {
		a.Count = r.NoReviewPeople
		a.Why = fmt.Sprintf("%s people own %s products with no review.", formatCount(r.NoReviewPeople), formatCount(r.NoReviewProducts))
		a.Evidence = "SELECT sum(no_review_buyers) FROM " + q(r.Table) + " WHERE contains(flags, 'no_review')"
	}
	for i := range x.Questions {
		if f := &x.Questions[i]; f.Kind == "target" {
			if a.Count == 0 {
				a.Count, a.Why = f.Support, f.Finding
			}
			a.Evidence = f.SQL
		}
	}
	if p, ok := x.Predictions[OutcomeWriter]; ok && a.Count > 0 {
		chance, unit := ChancePerPerson(p)
		valueAction(&a, p, a.Count, chance, unit)
	}
	return a, a.Count > 0
}

func contactActions(x Facts, campaigns []Action) []Action {
	reach := int64(0)
	for i := range campaigns {
		if campaigns[i].Blocked == NoContact {
			reach = max(reach, campaigns[i].Count)
		}
	}
	if reach == 0 {
		return nil
	}
	if x.Customers != nil && x.Customers.People > 0 {
		reach = x.Customers.People
	}
	ds := cmp.Or(x.Family.Shop.People, x.Family.ID)
	return []Action{{ID: ActionContact, Kind: KindDataRequest, By: BySource, Title: "Add a contact column so CEAP can ask customers",
		Why: fmt.Sprintf("No table has an email or phone column, so CEAP cannot send campaigns to the %s people who bought. "+
			"Ask the source owner to add one. Until then a test run without sending still works.", formatCount(reach)),
		Count: reach, Unit: "people", Dataset: ds, Column: "contact", Columns: []string{"contact"}, NeedID: "measured:contact",
		What: "an email or phone column for each customer", Link: "/data/" + ds + "/details/columns"}}
}

func segmentActions(x Facts) []Action {
	if x.Customers == nil {
		return nil
	}
	var out []Action
	for _, s := range x.Customers.Segments {
		if segmentTemplates[s.Name] == "" || s.People == 0 {
			continue
		}
		a := Action{ID: SegmentPrefix + s.Name, Kind: KindProgram, By: ByCustomers, Title: "Weekly win-back list for " + words(s.Name) + " customers",
			Cadence: "weekly", Holdout: MinHoldout, Unit: "people", Dataset: x.Family.ID,
			Link: "/programs/new?template=" + segmentTemplates[s.Name] + "&dataset=" + x.Family.ID}
		a.Count, a.Segment, a.Evidence = s.People, s.Name, x.Customers.SQL
		a.Why = fmt.Sprintf("%s people are %s: they bought before but not lately.", formatCount(s.People), words(s.Name))
		out = append(out, a)
	}
	return out
}

func requestActions(x Facts) []Action {
	var out []Action
	for _, r := range GroupRequests(x.Family, x.Issues) {
		top := r.Columns[0]
		count, exact := requestCount(x, r)
		a := Action{ID: RequestAction(r.Dataset), Kind: KindDataRequest, By: BySource, Count: count, Unit: r.Unit,
			Dataset: r.Dataset, Column: top.Column, NeedID: "measured:" + top.Column, Link: "/data/" + r.Dataset + "/details/columns"}
		var names, evidence []string
		for i := range r.Columns {
			c := &r.Columns[i]
			a.Columns = append(a.Columns, c.Column)
			names = append(names, memberColumn(x.Family.member(r.Dataset), c.Column))
			evidence = append(evidence, fmt.Sprintf("%#q %s empty", c.Column, formatCount(c.Count)))
		}
		a.Title, a.Why = describeRequest(r, names, a.Count, exact)
		a.Evidence = fmt.Sprintf("profile of %s version %d: %s", r.Dataset, x.Family.Table(r.Dataset).Version, strings.Join(evidence, ", "))
		out = append(out, a)
	}
	return out
}

// requestCount is how many rows miss at least one of the columns: exact from the rollup or for one column, else the largest column as a lower bound.
func requestCount(x Facts, r SourceRequest) (n int64, exact bool) {
	if x.Rollup != nil && x.Rollup.EmptyRecords != nil {
		if n, ok := x.Rollup.EmptyRecords[r.Dataset]; ok {
			return n, true
		}
	}
	return r.Columns[0].Count, len(r.Columns) == 1
}

func describeRequest(r SourceRequest, names []string, count int64, exact bool) (title, why string) {
	share := ""
	if r.Rows > 0 {
		share = " (" + Percent(float64(count)/float64(r.Rows)) + ")"
	}
	in := fmt.Sprintf("%s of %s %s in %s%s", formatCount(count), formatCount(r.Rows), r.Unit, r.Dataset, share)
	if len(names) == 1 {
		return "Ask the source owner to fill " + names[0], fmt.Sprintf("%s have no %s.", in, names[0])
	}
	list := strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
	if !exact {
		in = "At least " + in
	}
	return fmt.Sprintf("Ask the source owner to fill %d columns of %s", len(names), r.Dataset),
		fmt.Sprintf("%s miss %s.", in, list)
}

func resolveState(x Facts, a *Action) {
	a.State = StateSuggested
	switch {
	case a.Kind == KindCampaign && x.Running[a.ProgramID] && a.Blocked == NoContact:
		a.State, a.Since, a.Blocked, a.Note = StateRunning, x.Since[a.ProgramID], "", TestRun
	case a.Kind == KindCampaign && x.Running[a.ProgramID]:
		a.State, a.Since = StateRunning, x.Since[a.ProgramID]
	case a.Kind == KindCampaign && a.Blocked != "":
		a.State = StateBlocked
	case a.Kind == KindDataRequest:
		a.State = requestState(x.Needs, a)
	case a.Kind == KindCheck && a.Blocked != "":
		a.State = StateBlocked
	case a.Kind == KindStatus && (x.StatusOn || !x.StatusWritten.IsZero()):
		a.State, a.Since = StateRunning, x.StatusWritten
		a.Why = strings.Replace(a.Why, "CEAP can write", "CEAP writes", 1)
	}
}

func FindAction(all []Action, id string) (Action, bool) {
	i := slices.IndexFunc(all, func(a Action) bool { return a.ID == id })
	if i < 0 {
		return Action{}, false
	}
	return all[i], true
}

func requestState(needs map[string]string, a *Action) string {
	states := make([]string, 0, len(a.Columns))
	for _, c := range a.Columns {
		if st := needs["measured:"+c]; st != "" {
			states = append(states, st)
		}
	}
	switch {
	case len(states) == 0:
		return StateSuggested
	case len(states) == len(a.Columns) && !slices.ContainsFunc(states, func(s string) bool { return s != StateDone && s != "delivered" }):
		return StateDone
	}
	return StateRunning
}

// hasFraudColumn says whether a family holds a fraud flag, so its status columns can carry a fraud risk.
func hasFraudColumn(f Family) bool {
	for _, m := range f.Members {
		if slices.ContainsFunc(m.Columns, func(c dataset.ColumnProfile) bool { return strings.Contains(strings.ToLower(c.Name), "fraud") }) {
			return true
		}
	}
	return false
}

// statusWhy names what the status columns hold; a bank family gets no customer segment, and its risk comes from Fraud check.
func statusWhy(f Family, fraudApp bool) string {
	bank := slices.ContainsFunc(f.Group.Packs, func(p packs.Pack) bool { return p.Name == "bank" })
	if bank && hasFraudColumn(f) && fraudApp {
		return fmt.Sprintf("CEAP can write quality flags, the fraud risk from the Fraud check app and the next step next to each of the %s %s.", formatCount(mainRows(f)), Plural(f.Noun(f.ID)))
	}
	if bank && hasFraudColumn(f) {
		return fmt.Sprintf("CEAP can write quality flags and the next step next to each of the %s %s, and the fraud risk once the Fraud check app is installed.", formatCount(mainRows(f)), Plural(f.Noun(f.ID)))
	}
	if bank {
		return fmt.Sprintf("CEAP can write quality flags and the next step next to each of the %s %s.", formatCount(mainRows(f)), Plural(f.Noun(f.ID)))
	}
	return fmt.Sprintf("CEAP can write quality flags, segment and next step next to each of the %s %s.", formatCount(mainRows(f)), mainUnit(f))
}
