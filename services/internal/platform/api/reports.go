package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/prove/audit"
	"github.com/quannh0308/ceap/services/internal/prove/pin"
	"github.com/quannh0308/ceap/services/internal/prove/report"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const reportsIndex = "REPORTS#INDEX"

var slugChars = regexp.MustCompile(`[^a-z0-9]+`)

type reportIndexRow struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Version int       `json:"version"`
	SavedAt time.Time `json:"savedAt"`
	Blocks  int       `json:"blocks"`
}

func reportKey(id string) string { return "REPORT#" + id }

func newReportID(title string) string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	slug := strings.Trim(slugChars.ReplaceAllString(strings.ToLower(title), "-"), "-")
	return slug[:min(len(slug), 60)] + "-" + hex.EncodeToString(b)
}

func (s *Server) ListReports(ctx context.Context, req gen.ListReportsRequestObject) (gen.ListReportsResponseObject, error) {
	reach, err := readReach(ctx, req.Params.Unit)
	if err != nil {
		return nil, err
	}
	rows, err := s.readReportIndex(ctx)
	if err != nil {
		return nil, err
	}
	if rows, err = access.Keep(ctx, reach, "list_reports", "read", rows, func(r *reportIndexRow) access.Object { return access.Object{Kind: "report", ID: r.ID} }); err != nil {
		return nil, err
	}
	out := gen.ReportList{Items: []struct {
		Blocks  int       `json:"blocks"`
		Id      string    `json:"id"` //nolint:revive // the generated struct names the field
		SavedAt time.Time `json:"savedAt"`
		Title   string    `json:"title"`
		Version int       `json:"version"`
	}{}}
	for _, r := range rows {
		out.Items = append(out.Items, struct {
			Blocks  int       `json:"blocks"`
			Id      string    `json:"id"` //nolint:revive // the generated struct names the field
			SavedAt time.Time `json:"savedAt"`
			Title   string    `json:"title"`
			Version int       `json:"version"`
		}{r.Blocks, r.ID, r.SavedAt, r.Title, r.Version})
	}
	return gen.ListReports200JSONResponse(out), nil
}

func (s *Server) CreateReport(ctx context.Context, req gen.CreateReportRequestObject) (gen.CreateReportResponseObject, error) {
	r, err := s.saveReport(ctx, report.Report{ID: newReportID(req.Body.Title), Title: req.Body.Title}, *req.Body)
	if err != nil {
		return nil, err
	}
	return gen.CreateReport201JSONResponse(convertReport(r)), nil
}

func (s *Server) GetReport(ctx context.Context, req gen.GetReportRequestObject) (gen.GetReportResponseObject, error) {
	r, err := s.readLatestReport(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	return gen.GetReport200JSONResponse(convertReport(r)), nil
}

func (s *Server) UpdateReport(ctx context.Context, req gen.UpdateReportRequestObject) (gen.UpdateReportResponseObject, error) {
	old, err := s.readLatestReport(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	r, err := s.saveReport(ctx, old, *req.Body)
	if err != nil {
		return nil, err
	}
	return gen.UpdateReport200JSONResponse(convertReport(r)), nil
}

func (s *Server) DeleteReport(ctx context.Context, req gen.DeleteReportRequestObject) (gen.DeleteReportResponseObject, error) {
	r, err := s.readLatestReport(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	rows, err := s.readReportIndex(ctx)
	if err != nil {
		return nil, err
	}
	first := true
	if err := s.deps.Docs.PutOnce(ctx, reportKey(r.ID), fmt.Sprintf("DELETED#%d", r.Version), []byte("{}"), s.deps.Now().UTC()); errors.Is(err, store.ErrVersionExists) {
		first = false
	} else if err != nil {
		return nil, err
	}
	body, err := json.Marshal(slices.DeleteFunc(rows, func(x reportIndexRow) bool { return x.ID == r.ID }))
	if err != nil {
		return nil, fmt.Errorf("encode the report index: %w", err)
	}
	if err := s.deps.Docs.PutBlob(ctx, reportsIndex, indexSK, body, s.deps.Now().UTC()); err != nil || !first {
		return gen.DeleteReport204Response{}, err
	}
	err = s.record(ctx, audit.Entry{Verb: "delete", Text: "Deleted the report: " + r.Title, Pins: report.PinsOf(r.Blocks),
		Object: audit.Object{Kind: "report", ID: r.ID, Label: r.Title}})
	if err != nil {
		return nil, err
	}
	return gen.DeleteReport204Response{}, nil
}

func (s *Server) saveReport(ctx context.Context, old report.Report, in gen.ReportInput) (report.Report, error) {
	if s.deps.Docs == nil {
		return report.Report{}, ErrDocsOff
	}
	blocks, err := s.normalizeBlocks(ctx, in.Blocks)
	if err != nil {
		return report.Report{}, err
	}
	r := report.Report{ID: old.ID, Title: in.Title, Version: old.Version + 1, SavedAt: s.deps.Now().UTC(), Blocks: blocks}
	body, err := json.Marshal(r)
	if err != nil {
		return report.Report{}, fmt.Errorf("encode report %s: %w", r.ID, err)
	}
	if err := s.deps.Docs.PutOnce(ctx, reportKey(r.ID), fmt.Sprintf(versionSK, r.Version), body, r.SavedAt); err != nil {
		return report.Report{}, err
	}
	if err := s.saveReportRow(ctx, r); err != nil {
		return report.Report{}, err
	}
	if in.Export != nil && *in.Export {
		err = s.record(ctx, audit.Entry{Verb: "export", Text: "Exported the report to PDF: " + r.Title, Pins: report.PinsOf(r.Blocks),
			Object: audit.Object{Kind: "report", ID: r.ID, Label: r.Title, To: "/reports/" + r.ID}})
	}
	return r, err
}

func (s *Server) normalizeBlocks(ctx context.Context, in []gen.ReportBlock) ([]report.Block, error) {
	raw, err := json.Marshal(in)
	if err != nil {
		return nil, fmt.Errorf("encode blocks: %w", err)
	}
	var blocks []report.Block
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return nil, fmt.Errorf("decode blocks: %w", err)
	}
	pins := map[string]pin.Pin{}
	w := s.pinWriter(home.Family{})
	for _, id := range report.PinsOf(blocks) {
		p, err := w.Read(ctx, id)
		if errors.Is(err, pin.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if p.Kind == pin.KindDerived {
			p.Reads = s.inputReads(ctx, w, p.Inputs, inputDepth)
		}
		pins[id] = p
	}
	out, err := report.Normalize(blocks, pins)
	if errors.Is(err, report.ErrBadBlock) {
		return nil, &dataset.FieldError{Field: "blocks", Reason: err.Error()}
	}
	return out, err
}

const inputDepth = 3

// inputReads collects the data versions a derived pin's inputs read, following derived inputs a few levels down.
func (s *Server) inputReads(ctx context.Context, w *pin.Writer, inputs []string, depth int) []pin.Read {
	seen, out := map[string]bool{}, []pin.Read{}
	for _, id := range inputs {
		p, err := w.Read(ctx, id)
		if err != nil {
			continue
		}
		reads := p.Reads
		if p.Kind == pin.KindDerived && depth > 1 {
			reads = s.inputReads(ctx, w, p.Inputs, depth-1)
		}
		for _, r := range reads {
			key := fmt.Sprintf("%s@%d", r.Dataset, r.Version)
			if !seen[key] {
				seen[key] = true
				out = append(out, pin.Read{Dataset: r.Dataset, Version: r.Version})
			}
		}
	}
	return out
}

func (s *Server) readReportIndex(ctx context.Context) ([]reportIndexRow, error) {
	rows := []reportIndexRow{}
	if s.deps.Docs == nil {
		return rows, nil
	}
	body, ok, err := s.deps.Docs.GetBlob(ctx, reportsIndex, indexSK)
	if err != nil || !ok {
		return rows, err
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, fmt.Errorf("decode the report index: %w", err)
	}
	return rows, nil
}

func (s *Server) saveReportRow(ctx context.Context, r report.Report) error {
	rows, err := s.readReportIndex(ctx)
	if err != nil {
		return err
	}
	rows = slices.DeleteFunc(rows, func(x reportIndexRow) bool { return x.ID == r.ID })
	rows = append([]reportIndexRow{{ID: r.ID, Title: r.Title, Version: r.Version, SavedAt: r.SavedAt, Blocks: len(r.Blocks)}}, rows...)
	body, err := json.Marshal(rows)
	if err != nil {
		return fmt.Errorf("encode the report index: %w", err)
	}
	return s.deps.Docs.PutBlob(ctx, reportsIndex, indexSK, body, r.SavedAt)
}

func (s *Server) readLatestReport(ctx context.Context, id string) (report.Report, error) {
	rows, err := s.readReportIndex(ctx)
	if err != nil {
		return report.Report{}, err
	}
	i := slices.IndexFunc(rows, func(x reportIndexRow) bool { return x.ID == id })
	if i < 0 {
		return report.Report{}, fmt.Errorf("report %s: %w", id, dataset.ErrNotFound)
	}
	body, ok, err := s.deps.Docs.GetBlob(ctx, reportKey(id), fmt.Sprintf(versionSK, rows[i].Version))
	if err != nil || !ok {
		return report.Report{}, errors.Join(err, fmt.Errorf("report %s: %w", id, dataset.ErrNotFound))
	}
	var r report.Report
	if err := json.Unmarshal(body, &r); err != nil {
		return report.Report{}, fmt.Errorf("decode report %s: %w", id, err)
	}
	return r, nil
}

func convertReport(r report.Report) gen.Report {
	raw, _ := json.Marshal(r.Blocks)
	blocks := []gen.ReportBlock{}
	_ = json.Unmarshal(raw, &blocks)
	return gen.Report{Id: r.ID, Title: r.Title, Version: r.Version, SavedAt: r.SavedAt, Blocks: blocks}
}
