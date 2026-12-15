package store

import (
	"context"
	"errors"
	"testing"
)

func TestDocsPutOnce(t *testing.T) {
	table := &auditTable{indexTable: *newIndexTable()}
	d := NewDocs(table, "t")
	if err := d.PutOnce(context.Background(), "MEMO#a", "V#000001", []byte(`{}`), enableTime); err != nil {
		t.Fatal(err)
	}
	if err := d.PutOnce(context.Background(), "MEMO#a", "V#000001", []byte(`{}`), enableTime); !errors.Is(err, ErrVersionExists) {
		t.Fatalf("second write: %v", err)
	}
	table.err = errors.New("boom")
	if err := d.PutOnce(context.Background(), "MEMO#b", "V#000001", []byte(`{}`), enableTime); err == nil || errors.Is(err, ErrVersionExists) {
		t.Fatalf("write error: %v", err)
	}
}
