package ask

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type fakeRows struct {
	rows   [][]string
	err    error
	sql    string
	params []string
}

func (f *fakeRows) QueryRows(_ context.Context, sql string, params []string) ([][]string, error) {
	f.sql, f.params = sql, params
	return f.rows, f.err
}

func TestAthenaContactsJoinTheRunGaps(t *testing.T) {
	rows := &fakeRows{rows: [][]string{{"o1", "success@simulator.amazonses.com"}, {"o2", ""}}}
	c := &AthenaContacts{Rows: rows, Catalog: "s3tablescatalog/ceap-dev-tables"}
	got, err := c.ReadAddresses(context.Background(), liveRun, store.Contacts{Dataset: "olist_contacts", Key: "order_id", Address: "email"})
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(map[string]string{"o1": "success@simulator.amazonses.com"}, got); diff != "" {
		t.Fatalf("addresses (-want +got):\n%s", diff)
	}
	want := `SELECT g.subject, max(CAST(c.email AS varchar)) FROM "s3tablescatalog/ceap-dev-tables"."ceap"."gaps" g ` +
		`JOIN "s3tablescatalog/ceap-dev-tables"."ceap"."ds_olist_contacts" c ON CAST(c.order_id AS varchar) = g.subject ` +
		`WHERE g.program = ? AND g.run_day = CAST(? AS DATE) AND g.run_id = ? AND g.eligible GROUP BY g.subject`
	if rows.sql != want || rows.params[0] != "'review-request'" || rows.params[2] != "'"+liveRun.RunID+"'" {
		t.Fatalf("sql %s, params %v", rows.sql, rows.params)
	}
}

func TestAthenaContactsErrors(t *testing.T) {
	src := store.Contacts{Dataset: "olist_contacts", Key: "order_id", Address: "email"}
	bad := src
	bad.Key = "order_id; DROP"
	if _, err := (&AthenaContacts{Rows: &fakeRows{}}).ReadAddresses(context.Background(), liveRun, bad); !errors.Is(err, ErrBadContacts) {
		t.Fatalf("err = %v", err)
	}
	run := liveRun
	run.RunDay = "today"
	if _, err := (&AthenaContacts{Rows: &fakeRows{}}).ReadAddresses(context.Background(), run, src); !errors.Is(err, ErrBadContacts) {
		t.Fatalf("err = %v", err)
	}
	if _, err := (&AthenaContacts{Rows: &fakeRows{err: errBoom}}).ReadAddresses(context.Background(), liveRun, src); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
	if _, err := (&AthenaContacts{Rows: &fakeRows{rows: [][]string{{"x"}}}}).ReadAddresses(context.Background(), liveRun, src); !errors.Is(err, errContactsRows) {
		t.Fatalf("err = %v", err)
	}
}

func TestAthenaContactsReadHashedColumnsFromThePersonalStore(t *testing.T) {
	src := store.Contacts{Dataset: "bank_clients", Key: "client_id", Address: "email__h"}
	rows := &fakeRows{rows: [][]string{{"c1", hashA}, {"c2", hashA}, {"c3", hashB}}}
	personal := &fakePersonal{values: map[string]string{hashA: "an@example.com"}}
	send := &AthenaContacts{Rows: rows, Catalog: "s3tablescatalog/ceap-dev-tables", Personal: personal, Raw: true}
	got, err := send.ReadAddresses(context.Background(), liveRun, src)
	if diff := cmp.Diff(map[string]string{"c1": "an@example.com", "c2": "an@example.com"}, got); err != nil || diff != "" {
		t.Fatalf("addresses (-want +got):\n%s, err %v", diff, err)
	}
	if strings.Contains(rows.sql, "personal") || personal.dataset != "bank_clients" || personal.column != "email" || len(personal.hashes) != 2 {
		t.Fatalf("lake sql %s, personal read %+v", rows.sql, personal)
	}
	personal.err = errBoom
	if _, err := send.ReadAddresses(context.Background(), liveRun, src); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
	keys := &fakeRows{}
	if _, err := (&AthenaContacts{Rows: keys, Catalog: "c"}).ReadAddresses(context.Background(), liveRun, src); err != nil || strings.Contains(keys.sql, "personal") {
		t.Fatalf("a key read touched the personal store: %s, %v", keys.sql, err)
	}
	if _, err := (&AthenaContacts{Rows: &fakeRows{}, Catalog: "c", Raw: true}).ReadAddresses(context.Background(), liveRun, src); !errors.Is(err, ErrBadContacts) {
		t.Fatalf("err = %v", err)
	}
}
