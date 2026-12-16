package story

import (
	"context"
	"errors"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"strings"
	"testing"
)

func withConfirmedVersion(rig *proposeRig) *proposeRig {
	rig.repo.versions[1] = dataset.Dataset{ID: "online_retail", Version: 1, Status: dataset.StatusReady, Schema: confirmedRetail()}
	return rig
}

func TestProposeSchemaReusesTheConfirmedSchema(t *testing.T) {
	rig := withConfirmedVersion(newProposeRig(5))
	got, err := ProposeSchema(context.Background(), rig.deps, "online_retail", 2)
	if err != nil {
		t.Fatal(err)
	}
	if got.Source != dataset.SourcePrevious || got.EntityKey[0] != "stock_code" || got.Meanings["price"] != "unit price" {
		t.Fatalf("schema = %+v", got)
	}
	if rig.sampler.calls != 0 || len(rig.labeler.prompts) != 0 {
		t.Fatalf("sampler calls %d, labeler calls %d", rig.sampler.calls, len(rig.labeler.prompts))
	}
}

func TestProposeSchemaRunsFullyWhenColumnsChanged(t *testing.T) {
	rig := withConfirmedVersion(newProposeRig(5))
	changed := retailProfile()
	changed[5].Type = "string"
	rig.deps.Profiles = versionProfiles{1: retailProfile(), 2: changed}
	got, err := ProposeSchema(context.Background(), rig.deps, "online_retail", 2)
	if err != nil {
		t.Fatal(err)
	}
	if got.Source != dataset.SourceLLM || !strings.Contains(strings.Join(got.Reasons, ";"), "changed since the confirmed schema: price") {
		t.Fatalf("schema = %+v", got)
	}
}

func TestProposeSchemaIgnoresAnUnconfirmedPreviousVersion(t *testing.T) {
	rig := newProposeRig(5)
	rig.repo.versions[1] = dataset.Dataset{ID: "online_retail", Version: 1, Status: dataset.StatusFailed, Schema: dataset.Schema{Status: dataset.SchemaNone}}
	if got, err := ProposeSchema(context.Background(), rig.deps, "online_retail", 2); err != nil || got.Source != dataset.SourceLLM {
		t.Fatalf("schema = %+v, err = %v", got, err)
	}
}

type failingProfiles struct{ failOn int }

func (f failingProfiles) ReadProfile(_ context.Context, _ string, version int) ([]dataset.ColumnProfile, error) {
	if version == f.failOn {
		return nil, dataset.ErrQueryFailed
	}
	return retailProfile(), nil
}

func TestProposeSchemaErrors(t *testing.T) {
	boom := errors.New("boom")
	tests := []struct {
		name  string
		setup func(*proposeRig)
		want  error
	}{
		{"missing version", func(r *proposeRig) { delete(r.repo.versions, 2) }, dataset.ErrNotFound},
		{"not ready", func(r *proposeRig) { r.repo.versions[2] = dataset.Dataset{Status: dataset.StatusProfiling} }, dataset.ErrNotReady},
		{"profile fails", func(r *proposeRig) { r.deps.Profiles = failingProfiles{failOn: 2} }, dataset.ErrQueryFailed},
		{"previous profile fails", func(r *proposeRig) { withConfirmedVersion(r).deps.Profiles = failingProfiles{failOn: 1} }, dataset.ErrQueryFailed},
		{"sample fails", func(r *proposeRig) { r.sampler.err = dataset.ErrQueryFailed }, dataset.ErrQueryFailed},
		{"store fails", func(r *proposeRig) { r.repo.schemaErr = boom }, boom},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rig := newProposeRig(5)
			tt.setup(rig)
			if _, err := ProposeSchema(context.Background(), rig.deps, "online_retail", 2); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestProposeSchemaReadsNoPreviousForVersionOne(t *testing.T) {
	rig := newProposeRig(5)
	rig.repo.versions[1] = dataset.Dataset{ID: "online_retail", Version: 1, Status: dataset.StatusReady}
	rig.repo.getErr = nil
	if got, err := ProposeSchema(context.Background(), rig.deps, "online_retail", 1); err != nil || got.Source != dataset.SourceLLM {
		t.Fatalf("schema = %+v, err = %v", got, err)
	}
}
