package api

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/lambda"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

func TestConvertQuestionsKeepsChartsAndReads(t *testing.T) {
	r := business.Result{Probes: 3, Reads: []business.Read{{Dataset: "orders", Version: 2}},
		Questions: []business.Fact{{Kind: "skew", Question: "Q", Chart: []business.Bar{{Label: "a", Value: 2}},
			Next: business.Next{Kind: business.NextProgram, Label: "L", Template: "customer-value"}}, {Kind: "outlier"}}}
	out := convertQuestions("orders", r)
	if out.Probes != 3 || len(out.Reads) != 1 || out.Reads[0].Version != 2 || len(out.Questions) != 2 || out.Questions[0].Chart[0].Value != 2 || out.Questions[1].Chart == nil ||
		*out.Questions[0].Next.Template != "customer-value" || out.Questions[0].Next.Goal != nil {
		t.Fatalf("out = %+v", out)
	}
}

func TestListDatasetQuestionsRejectsBadIds(t *testing.T) {
	s := &Server{}
	_, err := s.ListDatasetQuestions(context.Background(), gen.ListDatasetQuestionsRequestObject{Id: "Bad Id"})
	var field *dataset.FieldError
	if !errors.As(err, &field) && !errors.Is(err, dataset.ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
}

type memQuestions struct {
	items map[string]business.Stored
}

func (m *memQuestions) ReadQuestions(_ context.Context, id string) (business.Stored, bool, error) {
	s, ok := m.items[id]
	return s, ok, nil
}

func (m *memQuestions) WriteQuestions(_ context.Context, s business.Stored) error {
	m.items[s.Dataset] = s
	return nil
}

type recordingMiner struct{ ids []string }

func (r *recordingMiner) MineLater(_ context.Context, id string) error {
	r.ids = append(r.ids, id)
	return nil
}

type emptyProfiles struct{}

func (emptyProfiles) ReadProfile(context.Context, string, int) ([]dataset.ColumnProfile, error) {
	return nil, nil
}

type noRows struct{}

func (noRows) RunQuery(context.Context, string, []string) ([]readout.Row, error) { return nil, nil }

func readyOrders(v int) listedVersions {
	return listedVersions{{ID: "orders", Version: v, Status: dataset.StatusReady, Schema: dataset.Schema{Status: dataset.SchemaConfirmed, EntityKey: []string{"order_id"}}}}
}

func TestListDatasetQuestionsServesStoredOrStartsMining(t *testing.T) {
	stored := business.Stored{Dataset: "orders", MinedAt: time.Unix(9, 0).UTC(), Result: business.Result{Reads: []business.Read{{Dataset: "orders", Version: 2}},
		Questions: []business.Fact{{Kind: "repeat"}}, Packs: []string{"general@1.0.0"}}}
	legacy := stored
	legacy.Result.Packs = nil
	cases := []struct {
		name    string
		version int
		items   map[string]business.Stored
		status  gen.DatasetQuestionsStatus
		mined   int
	}{
		{"current", 2, map[string]business.Stored{"orders": stored}, gen.Ready, 0},
		{"stale", 3, map[string]business.Stored{"orders": stored}, gen.Mining, 1},
		{"never mined", 2, map[string]business.Stored{}, gen.Mining, 1},
		{"mined with the old default shop pack", 2, map[string]business.Stored{"orders": legacy}, gen.Mining, 1},
	}
	for _, c := range cases {
		miner := &recordingMiner{}
		s := NewServer(config.Config{}, Deps{DatasetVersions: readyOrders(c.version), Questions: &memQuestions{items: c.items}, Miner: miner})
		out, err := s.ListDatasetQuestions(context.Background(), gen.ListDatasetQuestionsRequestObject{Id: "orders"})
		body, _ := out.(gen.ListDatasetQuestions200JSONResponse)
		if err != nil || body.Status != c.status || len(miner.ids) != c.mined {
			t.Errorf("%s: status %v mined %v err %v", c.name, body.Status, miner.ids, err)
		}
	}
	s := NewServer(config.Config{}, Deps{DatasetVersions: listedVersions{}, Questions: &memQuestions{items: map[string]business.Stored{}}})
	if _, err := s.ListDatasetQuestions(context.Background(), gen.ListDatasetQuestionsRequestObject{Id: "orders"}); !errors.Is(err, business.ErrNoReadyVersion) {
		t.Fatalf("err = %v", err)
	}
}

func TestMineQuestionsStoresTheResult(t *testing.T) {
	qs := &memQuestions{items: map[string]business.Stored{}}
	deps := Deps{DatasetVersions: readyOrders(4), Profiles: emptyProfiles{}, Readouts: ReadoutDeps{Queries: noRows{}}, Questions: qs}
	if _, err := NewServer(config.Config{}, deps).MineQuestions(context.Background(), "orders"); err != nil || qs.items["orders"].Result.Reads[0].Version != 4 {
		t.Fatalf("stored %+v err %v", qs.items, err)
	}
	deps.Questions = nil
	out, err := NewServer(config.Config{}, deps).ListDatasetQuestions(context.Background(), gen.ListDatasetQuestionsRequestObject{Id: "orders"})
	if body, _ := out.(gen.ListDatasetQuestions200JSONResponse); err != nil || body.Status != gen.Ready || body.MinedAt == nil {
		t.Fatalf("live out %+v err %v", out, err)
	}
}

type recordingInvoker struct{ in *lambda.InvokeInput }

func (r *recordingInvoker) Invoke(_ context.Context, in *lambda.InvokeInput, _ ...func(*lambda.Options)) (*lambda.InvokeOutput, error) {
	r.in = in
	return &lambda.InvokeOutput{}, nil
}

func TestLambdaMinerInvokesTheAPIAsynchronously(t *testing.T) {
	inv := &recordingInvoker{}
	if err := (LambdaMiner{Client: inv, Function: "f"}).MineLater(context.Background(), "olist"); err != nil {
		t.Fatal(err)
	}
	if string(inv.in.Payload) != `{"mineQuestions":"olist"}` || inv.in.InvocationType != "Event" {
		t.Fatalf("in %+v", inv.in)
	}
}

type memGroups map[string][]string

func (m memGroups) ReadConfirmed(_ context.Context, id string) ([]string, error) { return m[id], nil }

func (m memGroups) ConfirmJoin(_ context.Context, id, joined string) error {
	m[id] = append(m[id], joined)
	return nil
}

func TestConfirmDatasetLinkWritesTheJoinAndMinesAgain(t *testing.T) {
	groups, miner := memGroups{}, &recordingMiner{}
	s := NewServer(config.Config{}, Deps{DatasetVersions: readyOrders(2), Questions: &memQuestions{items: map[string]business.Stored{}}, Miner: miner, Groups: groups})
	out, err := s.ConfirmDatasetLink(context.Background(), gen.ConfirmDatasetLinkRequestObject{Id: "orders", Body: &gen.ConfirmDatasetLinkJSONRequestBody{Dataset: "customers"}})
	body, _ := out.(gen.ConfirmDatasetLink200JSONResponse)
	if err != nil || body.Status != gen.Mining || len(miner.ids) != 1 || groups["orders"][0] != "customers" {
		t.Fatalf("out %+v groups %v err %v", out, groups, err)
	}
	for _, body := range []*gen.ConfirmDatasetLinkJSONRequestBody{nil, {Dataset: "orders"}, {Dataset: "bad id!"}} {
		if _, err := s.ConfirmDatasetLink(context.Background(), gen.ConfirmDatasetLinkRequestObject{Id: "orders", Body: body}); !errors.Is(err, dataset.ErrInvalid) {
			t.Errorf("body %+v: err = %v", body, err)
		}
	}
	none := NewServer(config.Config{}, Deps{DatasetVersions: listedVersions{}, Groups: groups})
	if _, err := none.ConfirmDatasetLink(context.Background(), gen.ConfirmDatasetLinkRequestObject{Id: "orders", Body: &gen.ConfirmDatasetLinkJSONRequestBody{Dataset: "customers"}}); !errors.Is(err, dataset.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestMineQuestionsReadsConfirmedJoinsAndTagsRoles(t *testing.T) {
	qs := &memQuestions{items: map[string]business.Stored{}}
	deps := Deps{DatasetVersions: readyOrders(4), Profiles: emptyProfiles{}, Readouts: ReadoutDeps{Queries: noRows{}}, Questions: qs, Groups: memGroups{"orders": {"orders"}}}
	st, err := NewServer(config.Config{}, deps).MineQuestions(context.Background(), "orders")
	if err != nil || st.Result.Roles != nil && len(st.Result.Links) != 0 {
		t.Fatalf("stored %+v err %v", st, err)
	}
	out := convertQuestions("orders", business.Result{Roles: []business.RoleTag{{Column: "a", Role: "time", Source: "rules"}}, Links: []business.FoundLink{{Dataset: "c", Source: "found"}}})
	if len(*out.Roles) != 1 || (*out.Links)[0].Source != gen.GroupLinkSourceFound {
		t.Fatalf("out = %+v", out)
	}
}
