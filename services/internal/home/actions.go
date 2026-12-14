package home

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/business"
)

const (
	ActionReviews   = "campaign-reviews"
	ActionPhotos    = "campaign-photos"
	ActionQuestions = "campaign-questions"
	ActionStatus    = "status-columns"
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

	NoContact   = "no contact column"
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
	ProgramID, NeedID, Link            string
	Dataset, Column, Segment           string
}

// Facts are what the action rules read; nil parts mean CEAP has not measured them yet.
type Facts struct {
	Family    Family
	Rollup    *Rollup
	Customers *Customers
	Issues    []Issue
	Questions []business.Fact
	Running   map[string]bool
	Needs     map[string]string
	StatusOn  bool
}

func ProgramID(actionID, datasetID string) string {
	id := strings.ReplaceAll(actionID+"-"+datasetID, "_", "-")
	if len(id) > 40 {
		id = id[:40]
	}
	return strings.TrimRight(id, "-")
}

func HasContact(f Family) bool {
	for _, m := range f.Members {
		if pick(m.Table, named(contactName)) != "" {
			return true
		}
	}
	return false
}

func SuggestActions(x Facts) []Action {
	out := campaignActions(x)
	out = append(out, segmentActions(x)...)
	out = append(out, requestActions(x)...)
	out = append(out, Action{ID: ActionStatus, Kind: KindStatus, By: ByCEAP, Title: "Write status columns on every record",
		Why:   fmt.Sprintf("CEAP can write quality flags, segment and next step next to each of the %s %s.", formatCount(mainRows(x.Family)), mainUnit(x.Family)),
		Count: mainRows(x.Family), Unit: mainUnit(x.Family), Dataset: x.Family.ID, Link: "/data/" + x.Family.ID + "/details/adds"})
	for i := range out {
		resolveState(x, &out[i])
	}
	slices.SortStableFunc(out, func(a, b Action) int { return cmp.Compare(b.Count, a.Count) })
	for i := range out {
		out[i].Rank = i + 1
	}
	return out
}

func mainRows(f Family) int64 { return f.Table(f.ID).Rows }

func mainUnit(f Family) string {
	for _, m := range f.Members {
		if m.Dataset == f.ID {
			return unitOf(m.Role)
		}
	}
	return "rows"
}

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
		a := campaign(ActionPhotos, "Weekly photo campaign", "photo", "weekly")
		a.Count, a.Why = r.FewPhotoPeople, fmt.Sprintf("%s products have 1 photo or none; %s people bought them.", formatCount(r.Filters["few_photos"]), formatCount(r.FewPhotoPeople))
		a.Evidence = "SELECT count(*) FROM " + q(r.Table) + " WHERE contains(flags, 'few_photos')"
		out = append(out, a)
	}
	if r != nil && r.Buyers > 0 {
		a := campaign(ActionQuestions, "Weekly product questions campaign", "question", "weekly")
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
	a := campaign(ActionReviews, "Daily review campaign", "review", "daily")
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
	return a, a.Count > 0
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
		a.Why = fmt.Sprintf("%s people are %s by recency, frequency and spend.", formatCount(s.People), words(s.Name))
		out = append(out, a)
	}
	return out
}

func requestActions(x Facts) []Action {
	var out []Action
	for i := range x.Issues {
		is := &x.Issues[i]
		if is.FixBy != FixSource || is.Column == "" || slices.ContainsFunc(out, func(a Action) bool { return a.ID == RequestAction(is.Column) }) {
			continue
		}
		out = append(out, Action{ID: RequestAction(is.Column), Kind: KindDataRequest, By: BySource, Title: "Ask the source owner to fill " + words(is.Column),
			Why:      fmt.Sprintf("%s %s (%.1f%%) have no %s.", formatCount(is.Count), is.Unit, 100*is.Share, words(is.Column)),
			Evidence: fmt.Sprintf("profile of %s: %s empty values in %s", is.Dataset, formatCount(is.Count), is.Column),
			Count:    is.Count, Unit: is.Unit, Dataset: is.Dataset, Column: is.Column, NeedID: "measured:" + is.Column, Link: "/data/" + is.Dataset + "/details/columns"})
	}
	return out
}

func resolveState(x Facts, a *Action) {
	a.State = StateSuggested
	switch {
	case a.Kind == KindCampaign && x.Running[a.ProgramID]:
		a.State = StateRunning
	case a.Kind == KindCampaign && a.Blocked != "":
		a.State = StateBlocked
	case a.Kind == KindDataRequest && x.Needs[a.NeedID] == "delivered":
		a.State = StateDone
	case a.Kind == KindDataRequest && x.Needs[a.NeedID] != "":
		a.State = StateRunning
	case a.Kind == KindStatus && x.StatusOn:
		a.State = StateRunning
	}
}

func FindAction(all []Action, id string) (Action, bool) {
	i := slices.IndexFunc(all, func(a Action) bool { return a.ID == id })
	if i < 0 {
		return Action{}, false
	}
	return all[i], true
}
