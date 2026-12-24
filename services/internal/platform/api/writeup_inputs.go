package api

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/playbook"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/domain"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/writeup"
)

// outsideNouns are the nouns of the outside tables CEAP offers, by source id; another source reads by its title.
var outsideNouns = map[string]string{"weather_central_park": "weather", "taxi_zone_neighbours": "zone neighbours", "taxi_zones": "zones",
	"fhv_trips": "for-hire trips", "us_holidays": "holidays"}

// writeupInputs reads, for CEAP's brief, the records the family's pages already serve: the home numbers, the story,
// the asked questions, what the models found, the business actions and the domain step's record.
type writeupInputs struct{ s *Server }

// asked is the part of the asked questions the brief cites.
type asked struct {
	Shape       string      `json:"shape"`
	Role        string      `json:"role"`
	Roles       []cube.Role `json:"roles"`
	Goals       []string    `json:"goals"`
	Cannot      []string    `json:"cannot"`
	Enrichments []struct {
		Status string `json:"status"`
		Source struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"source"`
	} `json:"enrichments"`
	Asked []struct {
		ID        string             `json:"id"`
		Answer    string             `json:"answer"`
		Metric    string             `json:"metric"`
		Strength  string             `json:"strength"`
		Readiness string             `json:"readiness"`
		Rank      int                `json:"rank"`
		Numbers   map[string]float64 `json:"numbers"`
		Formula   string             `json:"formula"`
	} `json:"asked"`
}

func roundTrip(from, to any) error {
	body, err := json.Marshal(from)
	if err != nil {
		return err
	}
	return json.Unmarshal(body, to)
}

// ReadVersions is the version of every table of the family now.
func (r writeupInputs) ReadVersions(ctx context.Context, family string) (map[string]int, error) {
	f, _, err := r.s.loadFamily(ctx, family)
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	for _, m := range f.Members {
		out[m.Dataset] = m.Version
	}
	return out, nil
}

// ReadInputs reads the stored records of the family's current state.
func (r writeupInputs) ReadInputs(ctx context.Context, family string) (writeup.Inputs, error) {
	f, stored, err := r.s.loadFamily(ctx, family)
	if err != nil {
		return writeup.Inputs{}, err
	}
	in := writeup.Inputs{Family: f.ID, Name: f.Name}
	x, err := r.s.collectFacts(ctx, f, stored)
	if err != nil {
		return in, fmt.Errorf("the home numbers of %s: %w", f.ID, err)
	}
	in.Tables = briefTables(f, home.BuildHome(x).Numbers)
	in.Injected, in.InjectedWord, _ = home.Injected(f)
	in.Lookup = home.IsLookup(f)
	homeActions := home.SuggestActions(x)
	if err := r.addStory(ctx, f, &in); err != nil {
		return in, err
	}
	if err := r.addAsked(ctx, f, &in); err != nil {
		return in, err
	}
	if err := r.addFindings(ctx, f, &in); err != nil {
		return in, err
	}
	r.s.addMeasured(ctx, f.ID, &in)
	props, _, err := r.s.buildProposals(ctx, f.ID)
	if err != nil {
		return in, fmt.Errorf("the business actions of %s: %w", f.ID, err)
	}
	if err := addActions(&in, props, homeActions); err != nil {
		return in, err
	}
	fee, err := r.s.peakFee(ctx, f.ID)
	if err != nil {
		return in, err
	}
	in.FeePolicy = fee != nil
	if err := r.addPack(ctx, f.ID, &in); err != nil {
		return in, err
	}
	err = r.addDomain(ctx, f.ID, &in)
	return in, err
}

// addPack names the pack other than general that reads the family, the one its Summary pack card names.
func (r writeupInputs) addPack(ctx context.Context, family string, in *writeup.Inputs) error {
	active, _, err := r.s.choosePacks(ctx, family)
	if err != nil {
		return err
	}
	for i := range active {
		if active[i].Name != "general" {
			in.Pack = active[i].Name
			break
		}
	}
	_, in.PackConfirmed, err = r.s.readPackChoice(ctx, family)
	return err
}

// addActions puts the business actions in the Actions page's order, then its goal actions, and notes why the
// business actions are not ready yet.
func addActions(in *writeup.Inputs, props gen.DataProposals, all []home.Action) error {
	if err := roundTrip(props.Business, &in.Actions); err != nil {
		return err
	}
	for i := range in.Actions {
		in.Actions[i].Rank = i + 1
	}
	in.Actions = append(in.Actions, goalActions(all, in.Role, len(in.Actions))...)
	if props.BusinessReason != nil && *props.BusinessReason != "" {
		in.Waiting = *props.BusinessReason
	}
	return nil
}

// goalActions are the Actions page's goal actions after its business actions, in its order: the checks, campaigns and
// programs that can start. Data requests, status columns and outcomes to learn are chores the page lists apart.
func goalActions(all []home.Action, role string, after int) []writeup.Action {
	var out []writeup.Action
	who := "you, the " + cmpOr(strings.ReplaceAll(role, "_", " "), "owner")
	for i := range all {
		a := &all[i]
		if a.State == home.StateBlocked || a.Kind != home.KindCheck && a.Kind != home.KindCampaign && a.Kind != home.KindProgram {
			continue
		}
		title := strings.TrimSuffix(a.Title, ".")
		if a.State == home.StateRunning {
			title += ". Running now"
		}
		out = append(out, writeup.Action{ID: a.ID, Kind: a.Kind, Title: title, Who: who, Rank: after + a.Rank, Reach: float64(a.Count)})
	}
	return out
}

func briefTables(f home.Family, numbers home.Numbers) []writeup.Table {
	out := make([]writeup.Table, 0, len(f.Members))
	for _, m := range f.Members {
		t := writeup.Table{Name: m.Dataset, Rows: m.Rows, Version: m.Version, Noun: f.Nouns[m.Dataset]}
		if len(m.Key) == 1 {
			t.Key = m.Key[0]
		}
		for i := range m.Columns {
			t.Columns = append(t.Columns, writeup.Column{Name: m.Columns[i].Name, Distinct: m.Columns[i].DistinctCount})
		}
		for _, n := range numbers.Tables {
			if n.Dataset == m.Dataset {
				t.Noun, t.From, t.To = n.Noun, n.From, n.To
			}
		}
		if from, to, ok := home.DataSpan(m); ok {
			t.From, t.To = from, to
		}
		out = append(out, t)
	}
	return out
}

func (r writeupInputs) addStory(ctx context.Context, f home.Family, in *writeup.Inputs) error {
	story, _, err := r.s.familyStory(ctx, f)
	if err != nil {
		return fmt.Errorf("the story of %s: %w", f.ID, err)
	}
	var st struct {
		Dataset    string              `json:"dataset"`
		Statements []writeup.Statement `json:"statements"`
	}
	if err := roundTrip(story, &st); err != nil {
		return err
	}
	st.Statements = append(st.Statements, r.s.usedBy(ctx, f)...)
	in.StoryTable, in.Story = st.Dataset, st.Statements
	return nil
}

func (r writeupInputs) addAsked(ctx context.Context, f home.Family, in *writeup.Inputs) error {
	if r.s.deps.Home.Blobs == nil {
		return nil
	}
	qs, err := r.s.familyQuestions(ctx, f)
	if err != nil {
		return fmt.Errorf("the asked questions of %s: %w", f.ID, err)
	}
	if qs.Reason != nil && *qs.Reason != "" {
		in.Waiting = *qs.Reason
	}
	var a asked
	if err := roundTrip(qs, &a); err != nil {
		return err
	}
	in.Shape, in.Role, in.Goals, in.Cannot = a.Shape, a.Role, a.Goals, a.Cannot
	for _, e := range a.Enrichments {
		if e.Status != "loaded" {
			continue
		}
		noun, ok := outsideNouns[e.Source.ID]
		if !ok {
			noun = strings.ToLower(e.Source.Title)
		}
		in.Outside = append(in.Outside, writeup.Outside{Noun: noun})
	}
	if err := r.addPlaceNames(ctx, f, in); err != nil {
		return err
	}
	for _, q := range a.Asked {
		in.Asked = append(in.Asked, writeup.Answer{ID: q.ID, Text: q.Answer, Metric: q.Metric, Strength: q.Strength, Readiness: q.Readiness,
			Rank: q.Rank, Numbers: q.Numbers, Formula: q.Formula})
	}
	return nil
}

// addPlaceNames names the zone lookup as an outside table when it names the trips' places, as it does for every taxi
// family with a place column, even when no ranked question needs it.
func (r writeupInputs) addPlaceNames(ctx context.Context, f home.Family, in *writeup.Inputs) error {
	zones := outsideNouns[cube.SourceZones]
	if slices.ContainsFunc(in.Outside, func(o writeup.Outside) bool { return o.Noun == zones }) {
		return nil
	}
	p, ok, err := r.s.storyMember(ctx, f)
	if err != nil || !ok || p.Place == "" {
		return err
	}
	enriched, err := r.s.familyEnriched(ctx, f)
	if err != nil {
		return err
	}
	if cube.ZonesReady(enriched) {
		in.Outside = append(in.Outside, writeup.Outside{Noun: zones})
	}
	return nil
}

func (r writeupInputs) addFindings(ctx context.Context, f home.Family, in *writeup.Inputs) error {
	res, err := r.s.GetModelFindings(ctx, gen.GetModelFindingsRequestObject{Id: f.ID})
	if err != nil {
		return fmt.Errorf("what the models found in %s: %w", f.ID, err)
	}
	var mf struct {
		Items []struct {
			writeup.Finding
			Judge *struct {
				Passed bool `json:"passed"`
			} `json:"judge"`
		} `json:"items"`
		Skipped []writeup.Skip `json:"skipped"`
	}
	if err := roundTrip(res, &mf); err != nil {
		return err
	}
	for _, it := range mf.Items {
		fd := it.Finding
		fd.Passed = it.Judge != nil && it.Judge.Passed
		in.Findings = append(in.Findings, fd)
	}
	in.Skipped = mf.Skipped
	return nil
}

// addDomain reads the domain step's latest record; a family the step has not read is not recognised.
func (r writeupInputs) addDomain(ctx context.Context, family string, in *writeup.Inputs) error {
	in.Domain = writeup.Domain{State: writeup.DomainUnrecognised}
	step := r.s.deps.Writeup.Domain
	if step == nil {
		return nil
	}
	rec, found, err := step.Store.Read(ctx, family, "")
	if err != nil || !found {
		return err
	}
	in.Domain = briefDomain(rec.Pick)
	d, _ := playbook.Find(rec.Pick.Domain)
	in.Terms = d.Terms
	for _, ps := range rec.Practices {
		in.Practices = append(in.Practices, briefPractice(&d, ps))
	}
	return nil
}

func briefDomain(p domain.Pick) writeup.Domain {
	out := writeup.Domain{ID: p.Domain, State: p.How, Place: p.Place, Reason: p.Reason, From: p.Fields}
	if d, ok := playbook.Find(p.Domain); ok {
		out.Title = d.Title
	}
	if p.How == domain.StateOther || p.How == domain.StateNotRecognised {
		out.ID = p.How
	}
	return out
}

func briefPractice(d *playbook.Domain, ps domain.PracticeState) writeup.Practice {
	out := writeup.Practice{ID: ps.Practice, Data: ps.Data, Setter: ps.Setter, SetterName: ps.SetterName}
	for i := range d.Practices {
		p := &d.Practices[i]
		if p.ID != ps.Practice {
			continue
		}
		out.Title, out.Lever = p.Title, p.Lever
		if len(p.Sources) > 0 {
			src := p.Sources[0]
			out.Source = &writeup.Source{URL: src.URL, Quote: src.Quote, Read: src.Read, Title: hostOf(src.URL)}
		}
		if src, ok := setterSource(d, ps); ok {
			out.Source = &src
		}
		for _, c := range ps.Checks {
			out.Checks = append(out.Checks, writeup.PracticeCheck{ID: c.ID, Answer: checkQuestion(p, c.ID), Result: c.Result, Numbers: c.Numbers})
		}
	}
	return out
}

// setterSource is the price setter's own page when the practice is already in force by that setter, such as the
// TLC fare page for the rush hour surcharge: the fee in the data is the setter's rule, not an industry practice.
func setterSource(d *playbook.Domain, ps domain.PracticeState) (writeup.Source, bool) {
	if ps.Data != domain.DataInForce || ps.SetterName == "" {
		return writeup.Source{}, false
	}
	for _, p := range d.PriceSetters {
		if p.Name == ps.SetterName && p.Source.URL != "" {
			return writeup.Source{URL: p.Source.URL, Quote: p.Source.Quote, Read: p.Source.Read, Title: hostOf(p.Source.URL)}, true
		}
	}
	return writeup.Source{}, false
}

func checkQuestion(p *playbook.Practice, id string) string {
	for _, c := range p.Checks {
		if c.ID == id {
			return strings.TrimSuffix(c.Question, "*")
		}
	}
	return ""
}

func hostOf(url string) string {
	host := strings.TrimPrefix(strings.TrimPrefix(url, "https://"), "http://")
	host, _, _ = strings.Cut(host, "/")
	return strings.TrimPrefix(host, "www.")
}
