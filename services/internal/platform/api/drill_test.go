package api

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

type statusProfiles struct{}

func (statusProfiles) ReadProfile(context.Context, string, int) ([]dataset.ColumnProfile, error) {
	return []dataset.ColumnProfile{{Name: "order_id"}, {Name: "status"}}, nil
}

type recordingRows struct{ sql []string }

func (r *recordingRows) RunQuery(_ context.Context, sql string, _ []string) ([]readout.Row, error) {
	r.sql = append(r.sql, sql)
	return []readout.Row{{"late", "12"}}, nil
}

func TestAcceptQuestionDrillRunsOnlyTheValidatedPinnedQuery(t *testing.T) {
	drill := &business.Drill{Dataset: "orders", Filter: "status <> 'done'", GroupBy: "status"}
	qs := &memQuestions{items: map[string]business.Stored{"orders": {Dataset: "orders", Result: business.Result{Questions: []business.Fact{{Kind: "skew"}, {Kind: "repeat", Drill: drill}}}}}}
	rows := &recordingRows{}
	s := NewServer(config.Config{}, Deps{DatasetVersions: readyOrders(5), Profiles: statusProfiles{}, Readouts: ReadoutDeps{Queries: rows}, Questions: qs})
	out, err := s.AcceptQuestionDrill(context.Background(), gen.AcceptQuestionDrillRequestObject{Id: "orders", N: 1})
	body, _ := out.(gen.AcceptQuestionDrill200JSONResponse)
	if err != nil || len(rows.sql) != 1 || !strings.Contains(rows.sql[0], `"ds_orders" WHERE _dataset_version = 5)`) {
		t.Fatalf("sql %v err %v", rows.sql, err)
	}
	if d := body.Questions[1].Drill; d == nil || d.AcceptedAt == nil || d.Rows[0][1] != "12" || qs.items["orders"].Result.Questions[1].Drill.Rows == nil {
		t.Fatalf("drill %+v", body.Questions[1].Drill)
	}
	for _, n := range []int{0, 2} {
		if _, err := s.AcceptQuestionDrill(context.Background(), gen.AcceptQuestionDrillRequestObject{Id: "orders", N: n}); !errors.Is(err, dataset.ErrNotFound) {
			t.Fatalf("n=%d err %v", n, err)
		}
	}
	drill.Filter = "1 = 1; SELECT 2"
	if _, err := s.AcceptQuestionDrill(context.Background(), gen.AcceptQuestionDrillRequestObject{Id: "orders", N: 1}); !errors.Is(err, dataset.ErrInvalid) || len(rows.sql) != 1 {
		t.Fatalf("bad filter ran: %v", err)
	}
	if _, err := (&Server{}).AcceptQuestionDrill(context.Background(), gen.AcceptQuestionDrillRequestObject{Id: "orders"}); !errors.Is(err, dataset.ErrNotFound) {
		t.Fatalf("no store err %v", err)
	}
}
