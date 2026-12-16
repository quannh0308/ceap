package access_test

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/org"
)

func (s *inner) PostPrograms(_ context.Context, _ gen.PostProgramsRequestObject) (gen.PostProgramsResponseObject, error) {
	s.calls = append(s.calls, "PostPrograms")
	return gen.PostPrograms201JSONResponse{}, nil
}

func (s *inner) ConfirmDatasetLink(_ context.Context, req gen.ConfirmDatasetLinkRequestObject) (gen.ConfirmDatasetLinkResponseObject, error) {
	s.calls = append(s.calls, "ConfirmDatasetLink "+req.Id)
	return gen.ConfirmDatasetLink200JSONResponse{}, nil
}

func (s *inner) PostTokens(_ context.Context, _ gen.PostTokensRequestObject) (gen.PostTokensResponseObject, error) {
	s.calls = append(s.calls, "PostTokens")
	return gen.PostTokens201JSONResponse{}, nil
}

func (s *inner) PostProgramDraft(_ context.Context, _ gen.PostProgramDraftRequestObject) (gen.PostProgramDraftResponseObject, error) {
	s.calls = append(s.calls, "PostProgramDraft")
	return gen.PostProgramDraft200JSONResponse{}, nil
}

func (s *inner) PostRunApproval(_ context.Context, req gen.PostRunApprovalRequestObject) (gen.PostRunApprovalResponseObject, error) {
	s.calls = append(s.calls, "PostRunApproval "+req.Id)
	return gen.PostRunApproval200JSONResponse{}, nil
}

func upload(id, unit string) gen.PostDatasetsRequestObject {
	body := gen.PostDatasetsJSONRequestBody{Id: id, Format: "csv", FileName: "x.csv"}
	if unit != "" {
		body.Unit = &unit
	}
	return gen.PostDatasetsRequestObject{Body: &body}
}

func TestABodyIDFollowsTheCreateOrAppendRule(t *testing.T) {
	r := newRig(org.ModeOn)
	r.mem.Give("mai", "u_orders", org.Scientist)
	r.mem.Give("mai", "u_care", org.Viewer)
	cases := []struct {
		who, id, unit string
		want          func(error) bool
		desc          string
	}{
		{"tuan", "orders_returns", "", func(err error) bool { return err == nil }, "a new id goes to the person's only unit"},
		{"tuan", "paysim", "", func(err error) bool { return errors.Is(err, org.ErrExists) }, "an id owned outside reach is id_taken"},
		{"khoa", "olist_order_reviews", "", isForbidden("needs build on Customer care"), "append needs build on the owner"},
		{"care", "olist_order_reviews", "", func(err error) bool { return err == nil }, "the owner's admin appends"},
		{"mai", "two_units", "", isField("unit"), "two units and no pick"},
		{"mai", "care_notes", "u_care", isForbidden("needs build on Customer care"), "a new id needs build on the picked unit"},
		{"mai", "orders_notes", "u_orders", func(err error) bool { return err == nil }, "the picked unit holds build"},
	}
	for _, c := range cases {
		if _, err := r.guard.PostDatasets(as(c.who), upload(c.id, c.unit)); !c.want(err) {
			t.Errorf("%s: %v", c.desc, err)
		}
	}
	if got := strings.Join(r.inner.calls, ";"); got != "PostDatasets orders_returns;PostDatasets olist_order_reviews;PostDatasets orders_notes" {
		t.Errorf("inner calls: %s", got)
	}
	for id, unit := range map[string]string{"orders_returns": "u_orders", "orders_notes": "u_orders", "olist_order_reviews": "u_care"} {
		if o := r.mem.Owners["dataset|"+id]; o.Unit != unit {
			t.Errorf("owner of %s: %+v", id, o)
		}
	}
}

func isForbidden(msg string) func(error) bool {
	return func(err error) bool {
		var f *org.ForbiddenError
		return errors.As(err, &f) && f.Error() == msg
	}
}

func isField(name string) func(error) bool {
	return func(err error) bool {
		var f *org.FieldError
		return errors.As(err, &f) && f.Field == name
	}
}

func program(spec string) gen.PostProgramsRequestObject {
	return gen.PostProgramsRequestObject{Body: &gen.PostProgramsJSONRequestBody{SpecYaml: spec, GapsSql: "select 1"}}
}

func TestProgramsAndLinksNeedUseOnEachInput(t *testing.T) {
	r := newRig(org.ModeOn)
	r.mem.Owners["dataset|olist_orders"] = org.Owner{Kind: "dataset", ID: "olist_orders", Unit: "u_orders"}
	r.mem.Owners["program|fraud-watch"] = org.Owner{Kind: "program", ID: "fraud-watch", Unit: "u_fraud"}
	if _, err := r.guard.PostPrograms(as("tuan"), program("program: late-orders\ndataset: olist_orders\n")); err != nil {
		t.Errorf("own input: %v", err)
	}
	if o := r.mem.Owners["program|late-orders"]; o.Unit != "u_orders" {
		t.Errorf("program owner: %+v", o)
	}
	notFound := []error{}
	_, err := r.guard.PostPrograms(as("tuan"), program("program: steal\ndataset: olist_orders\njoins:\n  tx: paysim\n"))
	notFound = append(notFound, err)
	_, err = r.guard.PostPrograms(as("tuan"), program("program: fraud-watch\ndataset: olist_orders\n"))
	if !errors.Is(err, org.ErrExists) {
		t.Errorf("program id owned by Fraud: %v", err)
	}
	_, err = r.guard.ConfirmDatasetLink(as("tuan"), gen.ConfirmDatasetLinkRequestObject{Id: "olist_orders", Body: &gen.ConfirmDatasetLinkJSONRequestBody{Dataset: "paysim"}})
	notFound = append(notFound, err)
	_, err = r.guard.PostTokens(as("tuan"), gen.PostTokensRequestObject{Body: &gen.PostTokensJSONRequestBody{ProgramId: "fraud-watch"}})
	notFound = append(notFound, err)
	_, err = r.guard.PostProgramDraft(as("tuan"), gen.PostProgramDraftRequestObject{Body: &gen.PostProgramDraftJSONRequestBody{DatasetId: "paysim"}})
	notFound = append(notFound, err)
	for i, err := range notFound {
		if !errors.Is(err, org.ErrNotFound) {
			t.Errorf("case %d: %v", i, err)
		}
	}
	if _, err := r.guard.PostPrograms(as("tuan"), program("dataset: olist_orders\n")); !isField("specYaml")(err) {
		t.Errorf("no program id: %v", err)
	}
	if got := strings.Join(r.inner.calls, ";"); got != "PostPrograms" {
		t.Errorf("inner calls: %s", got)
	}
}

type runs map[string]string

func (r runs) ObjectsOf(_ context.Context, kind, id string) ([]access.Object, error) {
	if p, ok := r[id]; ok && kind == "run" {
		return []access.Object{{Kind: "program", ID: p}}, nil
	}
	return nil, nil
}

type list map[string][]string

func (l list) IsApprover(_ context.Context, programID, person string) (bool, error) {
	for _, p := range l[programID] {
		if p == person {
			return true, nil
		}
	}
	return false, nil
}

func TestTheRunApprovalRule(t *testing.T) {
	m, d := exampleDecider(nil)
	m.Enforce = org.ModeOn
	m.Owners["program|fraud-watch"] = org.Owner{Kind: "program", ID: "fraud-watch", Unit: "u_fraud"}
	m.Give("an", "u_fraud", org.Approver)
	m.Give("binh", "u_fraud", org.Scientist)
	m.Give("chi", "u_fraud", org.Viewer)
	m.Give("dung", "u_fraud", org.Scientist)
	listed := list{"fraud-watch": {"binh", "chi"}}
	g := access.Wrap(&inner{}, access.Config{Decider: d, Parents: runs{"r1": "fraud-watch"}, Listed: listed, Person: readPerson, Log: slog.New(slog.DiscardHandler)})
	cases := map[string]func(error) bool{
		"an":   func(err error) bool { return err == nil },
		"binh": func(err error) bool { return err == nil },
		"chi":  isForbidden("needs approve on Fraud"),
		"dung": isForbidden("needs approve on Fraud"),
		"tuan": func(err error) bool { return errors.Is(err, org.ErrNotFound) },
	}
	for who, want := range cases {
		if _, err := g.PostRunApproval(as(who), gen.PostRunApprovalRequestObject{Id: "r1"}); !want(err) {
			t.Errorf("%s: %v", who, err)
		}
	}
	if _, err := g.PostRunApproval(as("an"), gen.PostRunApprovalRequestObject{Id: "nope"}); !errors.Is(err, org.ErrNotFound) {
		t.Errorf("unknown run: %v", err)
	}
}

func TestATokenStopsWhenItsGranterLosesTheRight(t *testing.T) {
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	m, d := exampleDecider(clock)
	m.Owners["program|fraud-watch"] = org.Owner{Kind: "program", ID: "fraud-watch", Unit: "u_fraud"}
	m.Give("binh", "u_fraud", org.Scientist)
	approvers := access.Wrap(&inner{}, access.Config{Decider: d, Listed: list{"fraud-watch": {"binh"}}, Log: slog.New(slog.DiscardHandler)}).RunApprovers()
	for _, mode := range []org.Mode{org.ModeOff, org.ModeLog, org.ModeOn} {
		m.Enforce = mode
		d.Resolver.Forget()
		if ok, err := approvers.IsApprover(context.Background(), "fraud-watch", "binh"); !ok || err != nil {
			t.Errorf("%s before: %v %v", mode, ok, err)
		}
	}
	if err := m.DeleteMember(context.Background(), "binh", "u_fraud"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(61 * time.Second)
	if ok, err := approvers.IsApprover(context.Background(), "fraud-watch", "binh"); ok || err != nil {
		t.Errorf("after the role is gone: %v %v", ok, err)
	}
	m.Enforce = org.ModeLog
	d.Resolver.Forget()
	if ok, _ := approvers.IsApprover(context.Background(), "fraud-watch", "binh"); !ok {
		t.Error("mode log answers with the list")
	}
}

type pins struct{}

func (pins) ObjectsOf(_ context.Context, kind, id string) ([]access.Object, error) {
	switch {
	case kind != "pin":
		return nil, nil
	case id == "fraud-count":
		return []access.Object{{Kind: "dataset", ID: "paysim"}}, nil
	case id == "derived":
		return []access.Object{access.Root}, nil
	}
	return nil, nil
}

func (s *inner) GetPin(_ context.Context, req gen.GetPinRequestObject) (gen.GetPinResponseObject, error) {
	s.calls = append(s.calls, "GetPin "+req.Id)
	return gen.GetPin200JSONResponse{}, nil
}

func TestAPinNeedsReadOnItsDatasetsOrOnTheRoot(t *testing.T) {
	m, d := exampleDecider(nil)
	m.Enforce = org.ModeOn
	g := access.Wrap(&inner{}, access.Config{Decider: d, Parents: pins{}, Person: readPerson, Log: slog.New(slog.DiscardHandler)})
	cases := []struct {
		who, pin string
		want     func(error) bool
	}{
		{"tuan", "fraud-count", func(err error) bool { return errors.Is(err, org.ErrNotFound) }},
		{"tuan", "derived", isForbidden("needs read on Example Group")},
		{"linh", "derived", func(err error) bool { return err == nil }},
		{"linh", "gone", func(err error) bool { return errors.Is(err, org.ErrNotFound) }},
	}
	for _, c := range cases {
		if _, err := g.GetPin(as(c.who), gen.GetPinRequestObject{Id: c.pin}); !c.want(err) {
			t.Errorf("%s %s: %v", c.who, c.pin, err)
		}
	}
}

func (s *inner) CreateImport(_ context.Context, req gen.CreateImportRequestObject) (gen.CreateImportResponseObject, error) {
	s.calls = append(s.calls, "CreateImport "+req.Id)
	return gen.CreateImport202JSONResponse{}, nil
}

func (s *inner) RegisterSource(_ context.Context, req gen.RegisterSourceRequestObject) (gen.RegisterSourceResponseObject, error) {
	s.calls = append(s.calls, "RegisterSource "+req.Body.Id)
	return gen.RegisterSource201JSONResponse{}, nil
}

func TestAnImportCreatesItsDatasetAndASourceNeedsApprove(t *testing.T) {
	r := newRig(org.ModeOn)
	r.mem.Owners["source|noaa"] = org.Owner{Kind: "source", ID: "noaa", Unit: "u_orders"}
	imp := func(id string) gen.CreateImportRequestObject {
		return gen.CreateImportRequestObject{Id: id, Body: &gen.CreateImportJSONRequestBody{Source: "noaa"}}
	}
	if _, err := r.guard.CreateImport(as("tuan"), imp("orders_weather")); err != nil {
		t.Fatal(err)
	}
	if o := r.mem.Owners["dataset|orders_weather"]; o.Unit != "u_orders" {
		t.Fatalf("owner %+v", o)
	}
	if _, err := r.guard.CreateImport(as("tuan"), imp("paysim")); !errors.Is(err, org.ErrExists) {
		t.Fatalf("taken %v", err)
	}
	src := func(id string) gen.RegisterSourceRequestObject {
		return gen.RegisterSourceRequestObject{Body: &gen.RegisterSourceJSONRequestBody{Id: id, Kind: "s3", Target: "ingest"}}
	}
	if _, err := r.guard.RegisterSource(as("tuan"), src("orders_bucket")); !isForbidden("needs approve on Orders and delivery")(err) {
		t.Fatalf("scientist %v", err)
	}
	if _, err := r.guard.RegisterSource(as("linh"), src("root_bucket")); err != nil || r.mem.Owners["source|root_bucket"].Kind != "source" {
		t.Fatalf("admin %v %+v", err, r.mem.Owners)
	}
}
