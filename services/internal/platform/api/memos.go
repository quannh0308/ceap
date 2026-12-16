package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/prove/audit"
	"github.com/quannh0308/ceap/services/internal/prove/memo"
)

const (
	memosIndex  = "MEMOS#INDEX"
	indexSK     = "LIST"
	maxMemoID   = 80
	versionSK   = "V#%06d"
	MemoModelID = "amazon.nova-lite-v1:0"
)

// DocStore keeps memo and report versions, each written once, and their index blobs.
type DocStore interface {
	PutBlob(ctx context.Context, pk, sk string, body []byte, at time.Time) error
	GetBlob(ctx context.Context, pk, sk string) (body []byte, found bool, err error)
	PutOnce(ctx context.Context, pk, sk string, body []byte, at time.Time) error
}

var ErrDocsOff = errors.New("memos and reports are not set up on this stage")

type memoIndexRow struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	State    string    `json:"state"`
	Version  int       `json:"version"`
	FrozenAt time.Time `json:"frozenAt"`
	Line     string    `json:"line,omitempty"`
	Decision string    `json:"decision,omitempty"`
}

func memoKey(id string) string { return "MEMO#" + id }

func memoID(src memo.Source) string {
	id := strings.ReplaceAll(src.Family, "_", "-") + "-" + src.ID
	return id[:min(len(id), maxMemoID)]
}

func (s *Server) ListMemos(ctx context.Context, req gen.ListMemosRequestObject) (gen.ListMemosResponseObject, error) {
	reach, err := readReach(ctx, req.Params.Unit)
	if err != nil {
		return nil, err
	}
	rows, err := s.readMemoIndex(ctx)
	if err != nil {
		return nil, err
	}
	if rows, err = access.Keep(ctx, reach, "list_memos", "read", rows, func(r *memoIndexRow) access.Object { return access.Object{Kind: "memo", ID: r.ID} }); err != nil {
		return nil, err
	}
	out := gen.MemoList{Items: make([]gen.MemoSummary, 0, len(rows))}
	decisions := s.readDecisions(ctx)
	for _, r := range rows {
		item := gen.MemoSummary{Id: r.ID, Title: r.Title, State: r.State, Version: r.Version, FrozenAt: r.FrozenAt, Line: optional(r.Line)}
		unit, _ := s.deps.Access.OwnerUnit(ctx, access.Object{Kind: "memo", ID: r.ID})
		item.Unit = &unit
		if e, ok := decisions[r.ID]; ok {
			item.State = memo.StateDecided
			item.Decided = &gen.MemoDecided{Verb: e.Verb, Text: describeEntry(&e), At: e.At, Who: s.personName(ctx, &e), Entry: e.ID}
		}
		out.Items = append(out.Items, item)
	}
	if req.Params.GroupBy != nil {
		groups := s.groupMemos(ctx, out.Items)
		out.Groups = &groups
	}
	return gen.ListMemos200JSONResponse(out), nil
}

func (s *Server) CreateMemo(ctx context.Context, req gen.CreateMemoRequestObject) (gen.CreateMemoResponseObject, error) {
	src := memo.Source{Kind: req.Body.Source.Kind, Family: req.Body.Source.Family, ID: req.Body.Source.Id}
	m, err := s.writeMemoVersion(ctx, memoID(src), src, nil)
	if err != nil {
		return nil, err
	}
	return gen.CreateMemo201JSONResponse(convertMemo(m, m.Version)), nil
}

func (s *Server) GetMemo(ctx context.Context, req gen.GetMemoRequestObject) (gen.GetMemoResponseObject, error) {
	row, err := s.findMemo(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	n := row.Version
	if req.Params.Version != nil {
		n = *req.Params.Version
	}
	m, err := s.readMemoVersion(ctx, req.Id, n)
	if err != nil {
		return nil, err
	}
	m.State, m.Decision = row.State, row.Decision
	if e, ok := s.readDecisions(ctx)[req.Id]; ok {
		m.State, m.Decided = memo.StateDecided, s.decidedOf(ctx, m, row.Version, e)
	}
	out := convertMemo(m, row.Version)
	if err := s.markOtherUnitPins(ctx, out.Numbers); err != nil {
		return nil, err
	}
	return gen.GetMemo200JSONResponse(out), nil
}

// markOtherUnitPins marks each number whose pin reads a dataset the caller may not read: the memo shows its value
// and keeps its source closed.
func (s *Server) markOtherUnitPins(ctx context.Context, numbers []gen.MemoNumber) error {
	reach := access.ReachOf(ctx)
	if reach.System() {
		return nil
	}
	for i := range numbers {
		objs, err := s.pinObjects(ctx, numbers[i].Pin)
		if err != nil {
			return err
		}
		kept, err := access.Keep(ctx, reach, "memo_pin", "read", objs, func(o *access.Object) access.Object { return *o })
		if err != nil {
			return err
		}
		if len(kept) < len(objs) {
			other := true
			numbers[i].OtherUnit = &other
		}
	}
	return nil
}

func (s *Server) UpdateMemo(ctx context.Context, req gen.UpdateMemoRequestObject) (gen.UpdateMemoResponseObject, error) {
	row, err := s.findMemo(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	m, err := s.readMemoVersion(ctx, req.Id, row.Version)
	if err != nil {
		return nil, err
	}
	m.State, m.Decision = row.State, row.Decision
	switch req.Body.Action {
	case "refresh":
		m, err = s.writeMemoVersion(ctx, req.Id, m.Source, &m)
	case "share":
		m.State = cmpText(m.State == memo.StateDecided, memo.StateDecided, memo.StateShared)
		err = s.recordMemo(ctx, m, "share", "Shared the memo", derefText(req.Body.Note))
	case "export":
		err = s.recordMemo(ctx, m, "export", "Exported the memo to PDF", derefText(req.Body.Note))
	case "decide":
		m.State, m.Decision = memo.StateDecided, derefText(req.Body.Decision)
		err = s.recordMemo(ctx, m, cmpText(m.Decision == "reject", "reject_memo", "approve_memo"), "Decided on the memo: "+cmpText(m.Decision == "", "approve", m.Decision), derefText(req.Body.Note))
	}
	if err != nil {
		return nil, err
	}
	if err := s.saveMemoRow(ctx, m); err != nil {
		return nil, err
	}
	if e, ok := s.readDecisions(ctx)[req.Id]; ok {
		m.State, m.Decided = memo.StateDecided, s.decidedOf(ctx, m, m.Version, e)
	}
	return gen.UpdateMemo200JSONResponse(convertMemo(m, m.Version)), nil
}

func cmpText(cond bool, yes, no string) string {
	if cond {
		return yes
	}
	return no
}

func (s *Server) writeMemoVersion(ctx context.Context, id string, src memo.Source, before *memo.Memo) (memo.Memo, error) {
	if s.deps.Docs == nil {
		return memo.Memo{}, ErrDocsOff
	}
	f, w, err := s.memoFacts(ctx, src)
	if err != nil {
		return memo.Memo{}, err
	}
	b := memo.Builder{Pins: w, Conv: s.deps.MemoWords, Model: MemoModelID, Now: s.deps.Now}
	m, err := b.Build(ctx, f)
	if err != nil {
		return memo.Memo{}, err
	}
	m.ID, m.Version = id, 1
	if before != nil {
		m.Version, m.Changed, m.State, m.Decision = before.Version+1, memo.Diff(before.Numbers, m.Numbers), before.State, before.Decision
	}
	body, err := json.Marshal(m)
	if err != nil {
		return memo.Memo{}, fmt.Errorf("encode memo %s: %w", id, err)
	}
	if err := s.deps.Docs.PutOnce(ctx, memoKey(id), fmt.Sprintf(versionSK, m.Version), body, m.FrozenAt); errors.Is(err, store.ErrVersionExists) {
		return s.writeMemoVersion(ctx, id, src, &m)
	} else if err != nil {
		return memo.Memo{}, err
	}
	return m, s.saveMemoRow(ctx, m)
}

func (s *Server) recordMemo(ctx context.Context, m memo.Memo, verb, text, note string) error {
	pins := make([]string, 0, len(m.Numbers))
	for _, n := range m.Numbers {
		pins = append(pins, n.Pin)
	}
	return s.record(ctx, audit.Entry{Verb: verb, Text: text + ": " + m.Title, Note: note, Pins: pins,
		Object: audit.Object{Kind: "memo", ID: m.ID, Label: m.Title, To: "/reports/memos/" + m.ID}})
}

func (s *Server) readMemoIndex(ctx context.Context) ([]memoIndexRow, error) {
	if s.deps.Docs == nil {
		return []memoIndexRow{}, nil
	}
	body, ok, err := s.deps.Docs.GetBlob(ctx, memosIndex, indexSK)
	rows := []memoIndexRow{}
	if err != nil || !ok {
		return rows, err
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, fmt.Errorf("decode the memo index: %w", err)
	}
	return rows, nil
}

func (s *Server) findMemo(ctx context.Context, id string) (memoIndexRow, error) {
	rows, err := s.readMemoIndex(ctx)
	if err != nil {
		return memoIndexRow{}, err
	}
	i := slices.IndexFunc(rows, func(r memoIndexRow) bool { return r.ID == id })
	if i < 0 {
		return memoIndexRow{}, fmt.Errorf("memo %s: %w", id, dataset.ErrNotFound)
	}
	return rows[i], nil
}

func (s *Server) saveMemoRow(ctx context.Context, m memo.Memo) error {
	rows, err := s.readMemoIndex(ctx)
	if err != nil {
		return err
	}
	row := memoIndexRow{ID: m.ID, Title: m.Title, State: m.State, Version: m.Version, FrozenAt: m.FrozenAt, Decision: m.Decision}
	if m.Interval != nil {
		row.Line = memo.Fill(m.Summary, m.Numbers)
	}
	rows = slices.DeleteFunc(rows, func(r memoIndexRow) bool { return r.ID == m.ID })
	rows = append([]memoIndexRow{row}, rows...)
	body, err := json.Marshal(rows)
	if err != nil {
		return fmt.Errorf("encode the memo index: %w", err)
	}
	return s.deps.Docs.PutBlob(ctx, memosIndex, indexSK, body, s.deps.Now().UTC())
}

func (s *Server) readMemoVersion(ctx context.Context, id string, n int) (memo.Memo, error) {
	body, ok, err := s.deps.Docs.GetBlob(ctx, memoKey(id), fmt.Sprintf(versionSK, n))
	if err != nil {
		return memo.Memo{}, err
	}
	if !ok {
		return memo.Memo{}, fmt.Errorf("memo %s version %d: %w", id, n, dataset.ErrNotFound)
	}
	var m memo.Memo
	if err := json.Unmarshal(body, &m); err != nil {
		return memo.Memo{}, fmt.Errorf("decode memo %s: %w", id, err)
	}
	return m, nil
}
