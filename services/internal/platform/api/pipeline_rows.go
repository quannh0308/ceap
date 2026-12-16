package api

import (
	"context"
	"fmt"
	"sync"

	"github.com/quannh0308/ceap/services/internal/prove/pin"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const rowPinSK = "ROWS"

func rowPinKey(dataset string, version int) string {
	return fmt.Sprintf("PINREF#%s@%d", dataset, version)
}

// RowsSQL counts the rows of one dataset version; its pin can run again on the snapshot it read.
func RowsSQL(t business.Table) string {
	return "SELECT count(*) FROM " + business.Pin(t) + " a"
}

// pinRows gives each table's row count a sql pin, counted once per table version and found again by its PINREF item.
func (s *Server) pinRows(ctx context.Context, w *pin.Writer, f home.Family) (map[string]string, error) {
	if w.Runner == nil || s.deps.Home.Blobs == nil {
		return nil, nil
	}
	out, errs := map[string]string{}, make([]error, len(f.Members))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := range f.Members {
		wg.Go(func() {
			id, err := s.pinRowsOf(ctx, w, f.Members[i].Table)
			errs[i] = err
			mu.Lock()
			out[f.Members[i].Dataset] = id
			mu.Unlock()
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Server) pinRowsOf(ctx context.Context, w *pin.Writer, t business.Table) (string, error) {
	key := rowPinKey(t.Dataset, t.Version)
	body, ok, err := s.deps.Home.Blobs.GetBlob(ctx, key, rowPinSK)
	if err != nil || ok {
		return string(body), err
	}
	p, err := w.Run(ctx, "rows of "+t.Dataset, RowsSQL(t), []pin.Read{{Dataset: t.Dataset, Version: t.Version}})
	if err != nil {
		return "", err
	}
	return p.ID, s.deps.Home.Blobs.PutBlob(ctx, key, rowPinSK, []byte(p.ID), s.deps.Now().UTC())
}
