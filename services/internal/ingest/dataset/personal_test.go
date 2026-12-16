package dataset

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	"github.com/aws/aws-sdk-go-v2/service/athena/types"
	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/ingest/personal"
)

type fakePersonal struct {
	found []personal.Finding
	err   error
}

func (f fakePersonal) ReadPersonal(context.Context, string, int) ([]personal.Finding, error) {
	return f.found, f.err
}

var phoneFinding = personal.Finding{Column: "phone__h", Kind: "phone", Reason: "99% of 2000 sampled values are phone numbers", Normaliser: "phone@1"}

func TestReadPersonalNamesTheHashedColumn(t *testing.T) {
	header := textRow(aws.String("column_name"), aws.String("kind"), aws.String("reason"), aws.String("normaliser"))
	row := textRow(aws.String("phone"), aws.String("phone"), aws.String(phoneFinding.Reason), aws.String("phone@1"))
	fake := &fakeAthena{
		states: []types.QueryExecutionState{types.QueryExecutionStateSucceeded},
		pages:  []*athena.GetQueryResultsOutput{{ResultSet: &types.ResultSet{Rows: []types.Row{header, row}}}},
	}
	got, err := NewAthenaProfileReader(fake, "wg", "cat", noSleep).ReadPersonal(context.Background(), "bank_clients", 1)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]personal.Finding{phoneFinding}, got); diff != "" {
		t.Fatal(diff)
	}
	if !strings.Contains(aws.ToString(fake.start.QueryString), `"cat"."ceap"."personal_columns"`) {
		t.Fatalf("query = %s", aws.ToString(fake.start.QueryString))
	}
	if _, err := NewAthenaProfileReader(fake, "wg", "cat", noSleep).ReadPersonal(context.Background(), "Bad Id", 1); err == nil {
		t.Fatal("bad id must fail")
	}
}

func TestReadPersonalRejectsAShortRow(t *testing.T) {
	fake := &fakeAthena{
		states: []types.QueryExecutionState{types.QueryExecutionStateSucceeded},
		pages:  []*athena.GetQueryResultsOutput{{ResultSet: &types.ResultSet{Rows: []types.Row{textRow(), textRow(aws.String("x"))}}}},
	}
	_, err := NewAthenaProfileReader(fake, "wg", "cat", noSleep).ReadPersonal(context.Background(), "bank", 1)
	if !errors.Is(err, ErrQueryFailed) {
		t.Fatalf("err = %v", err)
	}
}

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
	rig.deps.Personal = fakePersonal{err: ErrQueryFailed}
	got, err := ProposeSchema(context.Background(), rig.deps, "online_retail", 2)
	if err != nil || got.Personal != nil || !strings.Contains(rig.logs.String(), "read personal columns") {
		t.Fatalf("schema = %+v err = %v logs = %s", got, err, rig.logs)
	}
}

func TestConfirmKeepsOnlyConfirmedPersonalColumns(t *testing.T) {
	latest := readyRetail()
	email := personal.Finding{Column: "email__h", Kind: "email", Reason: "the column name says email", Normaliser: "email@1"}
	latest.Schema.Personal = []personal.Finding{phoneFinding, email}
	cols := append(retailProfile(), col("phone__h", "string", 3000, 0, 2900), col("email__h", "string", 3000, 0, 2900))
	req := retailConfirmation()
	req.PIIColumns = []string{"customer_id", "phone__h"}
	got, err := ConfirmSchema(context.Background(), &fakeRepo{latest: latest}, &fakeReader{columns: cols}, req, "u", now)
	if err != nil {
		t.Fatal(err)
	}
	if !cmp.Equal(got.Personal, []personal.Finding{phoneFinding}) {
		t.Fatalf("personal = %+v", got.Personal)
	}
}
