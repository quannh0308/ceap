package main

import (
	"context"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/understand/writeup"
)

type memBlobs map[string][]byte

func (m memBlobs) GetBlob(_ context.Context, pk, sk string) (body []byte, found bool, err error) {
	b, ok := m[pk+"|"+sk]
	return b, ok, nil
}

func (m memBlobs) PutBlob(_ context.Context, pk, sk string, body []byte, _ time.Time) error {
	m[pk+"|"+sk] = body
	return nil
}

type countingBook struct{ calls int }

func (b *countingBook) ReadCost(context.Context, string, time.Time) (writeup.Cost, error) {
	b.calls++
	return writeup.Cost{Avg14USD: float64(b.calls)}, nil
}

func TestTheCostCacheReadsTheBookOnceInThreeHours(t *testing.T) {
	book, blobs := &countingBook{}, memBlobs{}
	c := costCache{Book: book, Blobs: blobs}
	now := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	first, _ := c.ReadCost(context.Background(), "nyc", now)
	again, _ := c.ReadCost(context.Background(), "nyc", now.Add(time.Hour))
	if book.calls != 1 || first.Avg14USD != 1 || again.Avg14USD != 1 {
		t.Fatalf("calls %d, first %v, again %v", book.calls, first.Avg14USD, again.Avg14USD)
	}
	late, _ := c.ReadCost(context.Background(), "nyc", now.Add(4*time.Hour))
	if book.calls != 2 || late.Avg14USD != 2 {
		t.Fatalf("calls %d, late %v", book.calls, late.Avg14USD)
	}
}
