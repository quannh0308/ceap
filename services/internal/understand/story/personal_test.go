package story

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/ingest/personal"
)

func TestProposeSchemaAddsPersonalColumns(t *testing.T) {
	rig := newProposeRig(20)
	rig.deps.Personal = fakePersonal{found: []personal.Finding{phoneFinding}}
	got, err := ProposeSchema(context.Background(), rig.deps, "online_retail", 2)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(got.PIIColumns, "phone__h") || !cmp.Equal(got.Personal, []personal.Finding{phoneFinding}) {
		t.Fatalf("schema = %+v", got)
	}
}

func TestProposeSchemaWithoutPersonalFindingsLogsAndGoesOn(t *testing.T) {
	rig := newProposeRig(20)
	rig.deps.Personal = fakePersonal{err: dataset.ErrQueryFailed}
	got, err := ProposeSchema(context.Background(), rig.deps, "online_retail", 2)
	if err != nil || got.Personal != nil || !strings.Contains(rig.logs.String(), "read personal columns") {
		t.Fatalf("schema = %+v err = %v logs = %s", got, err, rig.logs)
	}
}
