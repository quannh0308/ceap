package dataset

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func readyRetail() *Dataset {
	return &Dataset{
		ID: "online_retail", Version: 2, Status: StatusReady,
		Schema: Schema{Status: SchemaProposed, Source: SourceLLM, Reasons: []string{"stock_code repeats"}},
	}
}

func retailConfirmation() Confirmation {
	return Confirmation{
		ID: "online_retail", Version: 2, EntityKey: []string{"stock_code"}, TimeColumn: "invoice_date",
		PIIColumns: []string{"customer_id"}, Meanings: map[string]string{"stock_code": "product code"},
	}
}

func TestConfirmSchemaStoresTheConfirmedSchema(t *testing.T) {
	repo := &fakeRepo{latest: readyRetail()}
	got, err := ConfirmSchema(context.Background(), repo, &fakeReader{columns: retailProfile()}, retailConfirmation(), "user-1", now.Add(123))
	if err != nil {
		t.Fatal(err)
	}
	want := Schema{
		Status: SchemaConfirmed, Source: SourceLLM, EntityKey: []string{"stock_code"}, TimeColumn: "invoice_date",
		PIIColumns: []string{"customer_id"}, Meanings: map[string]string{"stock_code": "product code"},
		Reasons: []string{"stock_code repeats"}, ConfirmedBy: "user-1", ConfirmedAt: now,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("schema (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]Schema{want}, repo.schemas); diff != "" {
		t.Fatalf("stored (-want +got):\n%s", diff)
	}
}

func TestConfirmSchemaWithoutAProposalIsTheUsersSchema(t *testing.T) {
	latest := readyRetail()
	latest.Schema = Schema{Status: SchemaNone}
	got, err := ConfirmSchema(context.Background(), &fakeRepo{latest: latest}, &fakeReader{columns: retailProfile()}, retailConfirmation(), "u", now)
	if err != nil || got.Source != SourceUser {
		t.Fatalf("schema = %+v, err = %v", got, err)
	}
}

func TestConfirmSchemaRejectsBadFields(t *testing.T) {
	tests := []struct {
		field  string
		change func(*Confirmation)
	}{
		{"entityKey", func(c *Confirmation) { c.EntityKey = nil }},
		{"entityKey", func(c *Confirmation) { c.EntityKey = []string{"a", "b", "c"} }},
		{"entityKey", func(c *Confirmation) { c.EntityKey = []string{"ghost"} }},
		{"timeColumn", func(c *Confirmation) { c.TimeColumn = "price" }},
		{"timeColumn", func(c *Confirmation) { c.TimeColumn = "ghost" }},
		{"timeColumn", func(c *Confirmation) { c.TimeColumn = "" }},
		{"piiColumns", func(c *Confirmation) { c.PIIColumns = []string{"ghost"} }},
		{"meanings", func(c *Confirmation) { c.Meanings = map[string]string{"ghost": "x"} }},
		{"meanings", func(c *Confirmation) { c.Meanings = map[string]string{"price": strings.Repeat("p", 61)} }},
		{"meanings", func(c *Confirmation) { c.Meanings = map[string]string{"price": "unit\nprice"} }},
	}
	for _, tt := range tests {
		t.Run(tt.field, func(t *testing.T) {
			req := retailConfirmation()
			tt.change(&req)
			_, err := ConfirmSchema(context.Background(), &fakeRepo{latest: readyRetail()}, &fakeReader{columns: retailProfile()}, req, "u", now)
			var field *FieldError
			if !errors.As(err, &field) || field.Field != tt.field {
				t.Fatalf("err = %v, want field %s", err, tt.field)
			}
		})
	}
}

func TestConfirmSchemaAcceptsABigintTimeColumn(t *testing.T) {
	req := retailConfirmation()
	req.TimeColumn = "quantity"
	if _, err := ConfirmSchema(context.Background(), &fakeRepo{latest: readyRetail()}, &fakeReader{columns: retailProfile()}, req, "u", now); err != nil {
		t.Fatal(err)
	}
}

func TestConfirmSchemaAcceptsATimestampWithoutZoneAsTheTimeColumn(t *testing.T) {
	req := retailConfirmation()
	req.TimeColumn = "tpep_pickup_datetime"
	cols := append(retailProfile(), ColumnProfile{Name: "tpep_pickup_datetime", Type: "timestamp_ntz"})
	got, err := ConfirmSchema(context.Background(), &fakeRepo{latest: readyRetail()}, &fakeReader{columns: cols}, req, "u", now)
	if err != nil || got.TimeColumn != "tpep_pickup_datetime" {
		t.Fatalf("schema = %+v, err = %v", got, err)
	}
}

func TestConfirmSchemaNeedsATimeColumnWhenOneIsATimestampWithoutZone(t *testing.T) {
	req := retailConfirmation()
	req.TimeColumn = ""
	cols := slices.DeleteFunc(retailProfile(), func(c ColumnProfile) bool { return c.Type == "timestamp" || c.Type == "date" })
	cols = append(cols, ColumnProfile{Name: "timestamp", Type: "timestamp_ntz"})
	_, err := ConfirmSchema(context.Background(), &fakeRepo{latest: readyRetail()}, &fakeReader{columns: cols}, req, "u", now)
	var field *FieldError
	if !errors.As(err, &field) || field.Field != "timeColumn" {
		t.Fatalf("err = %v, want field timeColumn", err)
	}
}

func TestConfirmSchemaAcceptsNoTimeColumnWhenNoneIsADate(t *testing.T) {
	req := retailConfirmation()
	req.TimeColumn = ""
	cols := slices.DeleteFunc(retailProfile(), func(c ColumnProfile) bool { return c.Type == "timestamp" || c.Type == "date" })
	got, err := ConfirmSchema(context.Background(), &fakeRepo{latest: readyRetail()}, &fakeReader{columns: cols}, req, "u", now)
	if err != nil || got.TimeColumn != "" || got.Status != SchemaConfirmed {
		t.Fatalf("schema = %+v, err = %v", got, err)
	}
}

func TestConfirmSchemaErrors(t *testing.T) {
	boom := errors.New("boom")
	profiling := readyRetail()
	profiling.Status = StatusProfiling
	tests := []struct {
		name    string
		repo    *fakeRepo
		reader  *fakeReader
		actor   string
		version int
		want    error
	}{
		{"no actor", &fakeRepo{latest: readyRetail()}, &fakeReader{}, "", 2, ErrNoActor},
		{"not found", &fakeRepo{}, &fakeReader{}, "u", 2, ErrNotFound},
		{"old version", &fakeRepo{latest: readyRetail()}, &fakeReader{}, "u", 1, ErrNotLatest},
		{"not ready", &fakeRepo{latest: profiling}, &fakeReader{}, "u", 2, ErrNotReady},
		{"profile fails", &fakeRepo{latest: readyRetail()}, &fakeReader{err: ErrQueryFailed}, "u", 2, ErrQueryFailed},
		{"store fails", &fakeRepo{latest: readyRetail(), schemaErr: boom}, &fakeReader{columns: retailProfile()}, "u", 2, boom},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := retailConfirmation()
			req.Version = tt.version
			if _, err := ConfirmSchema(context.Background(), tt.repo, tt.reader, req, tt.actor, now); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestMaskProfileHidesPIIColumns(t *testing.T) {
	cols := retailProfile()
	low, mean := "1", 2.5
	for i := range cols {
		cols[i].Min, cols[i].Max, cols[i].Mean, cols[i].TopValues = &low, &low, &mean, []TopValue{{Value: "v", Count: 1}}
	}
	got := MaskProfile(cols, Schema{PIIColumns: []string{"customer_id", "description"}})
	for _, c := range got {
		pii := c.Name == "customer_id" || c.Name == "description"
		if pii != (c.Min == nil && c.Max == nil && c.Mean == nil && c.TopValues == nil && c.Masked) {
			t.Fatalf("column %+v, pii %v", c, pii)
		}
	}
	if cols[6].Min == nil {
		t.Fatal("MaskProfile changed its input")
	}
}

func TestAConfirmThatSaysNothingOfMeaningsKeepsTheProposedOnes(t *testing.T) {
	latest := readyRetail()
	latest.Schema.Meanings = map[string]string{"stock_code": "product code"}
	c := retailConfirmation()
	c.Meanings = nil
	got, err := ConfirmSchema(context.Background(), &fakeRepo{latest: latest}, &fakeReader{columns: retailProfile()}, c, "u", now)
	if err != nil || got.Meanings["stock_code"] != "product code" {
		t.Fatalf("schema = %+v, err = %v", got, err)
	}
	c.Meanings = map[string]string{}
	if got, _ = ConfirmSchema(context.Background(), &fakeRepo{latest: latest}, &fakeReader{columns: retailProfile()}, c, "u", now); len(got.Meanings) != 0 {
		t.Fatalf("an empty map clears the meanings: %+v", got.Meanings)
	}
}
