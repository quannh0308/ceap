package dataset

import (
	"context"
	"errors"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/llm"
	"github.com/quannh0308/ceap/services/internal/understand/need"
)

type memoryNeeds struct {
	list []need.Need
	err  error
}

func (m *memoryNeeds) ListNeeds(context.Context, string) ([]need.Need, []need.Request, error) {
	return m.list, nil, m.err
}

func (m *memoryNeeds) PutNeed(_ context.Context, _ string, n need.Need) error {
	m.list = append(m.list, n)
	return nil
}

func TestProposeSchemaStoresProposedNeeds(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{{"stores new needs", nil, 2}, {"skips when the list fails", errors.New("boom"), 1}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rig := newProposeRig(5)
			store := &memoryNeeds{list: []need.Need{{ID: "proposed:cancelreason", Status: need.StatusRejected}}, err: tt.err}
			rig.deps.Needs = store
			rig.labeler.labels.Needs = []llm.ProposedNeed{
				{What: "product category", Why: "Group products.", Column: "category", Type: "string"},
				{What: "reason on cancellations", Why: "Tell returns apart.", Column: "cancel_reason", Type: "string"},
				{What: "a stock code", Why: "Already there.", Column: "stock_code", Type: "string"},
			}
			if _, err := ProposeSchema(context.Background(), rig.deps, "online_retail", 2); err != nil {
				t.Fatal(err)
			}
			if len(store.list) != tt.want {
				t.Fatalf("stored %+v", store.list)
			}
		})
	}
}
