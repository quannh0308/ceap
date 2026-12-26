package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

const (
	badgesPrefix = "BADGES#"
	badgesEpoch  = "BADGES#WRITES"
	badgesSK     = "LATEST"
	// badgesFresh is how long the side menu's counts are read from their stored copy; any write through the API ends
	// the copy at once, so a count lags only for changes no person made.
	badgesFresh      = 5 * time.Minute
	badgeReaders     = 8
	globalSlowPages  = slowPagesPrefix + "_global"
	globalPageRoutes = "home data programs reports models apps settings audit runs"
)

type storedBadges struct {
	At     time.Time  `json:"at"`
	Badges gen.Badges `json:"badges"`
}

// GetBadges reads the side menu's counts over every family and model in reach in one call: the open data proposals of
// the family mains the caller holds in its own unit, and the models that need attention. The slow pages are read
// fresh on every call, since one read costs little and a stored copy would hide a slow load for 5 minutes.
func (s *Server) GetBadges(ctx context.Context, req gen.GetBadgesRequestObject) (gen.GetBadgesResponseObject, error) {
	reach, err := readReach(ctx, req.Params.Unit)
	if err != nil {
		return nil, err
	}
	key := badgesPrefix + s.badgeKey(ctx, req.Params.Unit)
	if out, ok := s.storedBadges(ctx, key); ok {
		out.SlowPages = s.globalSlowPages(ctx)
		return gen.GetBadges200JSONResponse(out), nil
	}
	out := gen.Badges{At: s.deps.Now().UTC(), SlowPages: s.globalSlowPages(ctx)}
	var wg sync.WaitGroup
	var dataErr, modelErr error
	wg.Add(2)
	go func() {
		defer wg.Done()
		out.Data, dataErr = s.countOpenDataProposals(ctx, reach)
	}()
	go func() {
		defer wg.Done()
		out.Models, modelErr = s.countModelsAttention(ctx, req.Params.Unit)
	}()
	wg.Wait()
	if dataErr != nil {
		return nil, dataErr
	}
	if modelErr != nil {
		return nil, modelErr
	}
	s.putBlob(ctx, key, storedBadges{At: out.At, Badges: out})
	return gen.GetBadges200JSONResponse(out), nil
}

// badgeKey names the stored copy by a hash of the caller and the unit, so the copy holds no person's id.
func (s *Server) badgeKey(ctx context.Context, unit *string) string {
	who := s.deps.Person(ctx)
	if who == "" {
		who = s.deps.Actor(ctx)
	}
	sum := sha256.Sum256([]byte(who + "|" + derefText(unit)))
	return hex.EncodeToString(sum[:12])
}

// storedBadges is the stored copy when it is younger than badgesFresh and than the last write through the API.
func (s *Server) storedBadges(ctx context.Context, key string) (gen.Badges, bool) {
	if s.deps.Home.Blobs == nil {
		return gen.Badges{}, false
	}
	var st storedBadges
	body, ok, err := s.deps.Home.Blobs.GetBlob(ctx, key, badgesSK)
	if err != nil || !ok || json.Unmarshal(body, &st) != nil || s.deps.Now().Sub(st.At) > badgesFresh {
		return gen.Badges{}, false
	}
	var w time.Time
	if body, ok, err := s.deps.Home.Blobs.GetBlob(ctx, badgesEpoch, badgesSK); err == nil && ok && json.Unmarshal(body, &w) == nil && !w.Before(st.At) {
		return gen.Badges{}, false
	}
	return st.Badges, true
}

func (s *Server) putBlob(ctx context.Context, pk string, v any) {
	if s.deps.Home.Blobs == nil {
		return
	}
	now := s.deps.Now().UTC()
	body, err := json.Marshal(v)
	if err == nil {
		err = s.deps.Home.Blobs.PutBlob(ctx, pk, badgesSK, body, now)
	}
	if err != nil {
		slog.WarnContext(ctx, "store a side menu copy failed", "key", pk, "error", err)
	}
}

// badgeFamilies are the family mains the side menu counts: ready, confirmed, not a test copy, and held in the caller's
// own unit, not through a grant; the same list the web reads one by one.
func (s *Server) badgeFamilies(ctx context.Context, reach access.Reach) ([]string, error) {
	if s.deps.Catalog == nil {
		return nil, nil
	}
	datasets, err := s.deps.Catalog.ListDatasets(ctx, reach)
	if err != nil {
		return nil, err
	}
	places, err := s.placeTables(ctx, reach, datasets)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, id := range familyMains(realDatasets(datasets), places, nil) {
		if shared, err := hidesPersonal(ctx, id); err == nil && !shared {
			out = append(out, id)
		}
	}
	return out, nil
}

// realDatasets leaves out the smoke, scale, gate and probe copies, by the web's own test-copy rule.
func realDatasets(ds []dataset.Dataset) []dataset.Dataset {
	out := make([]dataset.Dataset, 0, len(ds))
	for i := range ds {
		if !isTestCopy(ds[i].ID) {
			out = append(out, ds[i])
		}
	}
	return out
}

func isTestCopy(id string) bool {
	for _, p := range []string{"smoke_", "smoke-", "upload_", "gate_", "cube_"} {
		if strings.HasPrefix(id, p) {
			return true
		}
	}
	return strings.HasSuffix(id, "_gate") || strings.HasSuffix(id, "_probe")
}

func (s *Server) countOpenDataProposals(ctx context.Context, reach access.Reach) (int, error) {
	ids, err := s.badgeFamilies(ctx, reach)
	if err != nil {
		return 0, err
	}
	return s.countOpenProposalsOf(ctx, ids), nil
}

// countOpenProposalsOf adds up the open proposals of each family through the same guarded read the per-family page
// makes, so the badge equals the sum of the pages; a family that cannot be read adds none.
func (s *Server) countOpenProposalsOf(ctx context.Context, ids []string) int {
	reads := s.reads
	if reads == nil {
		reads = s
	}
	counts := make([]int, len(ids))
	slots := make(chan struct{}, badgeReaders)
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			resp, err := reads.ListDataProposals(ctx, gen.ListDataProposalsRequestObject{Id: id})
			r, ok := resp.(gen.ListDataProposals200JSONResponse)
			if err != nil || !ok {
				return
			}
			for j := range r.Proposals {
				if r.Proposals[j].State == "open" {
					counts[i]++
				}
			}
		}()
	}
	wg.Wait()
	n := 0
	for _, c := range counts {
		n += c
	}
	return n
}

func (s *Server) countModelsAttention(ctx context.Context, unit *string) (int, error) {
	resp, err := s.ListModels(context.WithValue(ctx, internalModels{}, true), gen.ListModelsRequestObject{Params: gen.ListModelsParams{Unit: unit}})
	if err != nil {
		return 0, err
	}
	list, _ := resp.(gen.ListModels200JSONResponse)
	n := 0
	for i := range list.Items {
		if list.Items[i].Health.State == "attention" {
			n++
		}
	}
	return n, nil
}

// PostGlobalPageTiming records that a page outside any family took longer than the bar to load: only its route name
// and time are kept.
func (s *Server) PostGlobalPageTiming(ctx context.Context, req gen.PostGlobalPageTimingRequestObject) (gen.PostGlobalPageTimingResponseObject, error) {
	if req.Body == nil || !isGlobalPage(req.Body.Page) {
		return nil, &dataset.FieldError{Field: "page", Reason: "name a page outside any family by its route, such as models"}
	}
	if req.Body.Ms < slowPageMs || req.Body.Ms > 600000 {
		return nil, &dataset.FieldError{Field: "ms", Reason: "report only a page over 5000 ms"}
	}
	if s.deps.Home.Blobs == nil {
		return gen.PostGlobalPageTiming204Response{}, nil
	}
	pages, err := s.readSlowPages(ctx, "_global")
	if err != nil {
		return nil, err
	}
	now := s.deps.Now().UTC()
	body, err := json.Marshal(keepSlowPage(pages, slowPage{Page: req.Body.Page, Ms: req.Body.Ms, At: now}, now))
	if err != nil {
		return nil, err
	}
	if err := s.deps.Home.Blobs.PutBlob(ctx, globalSlowPages, slowPagesSK, body, now); err != nil {
		return nil, err
	}
	return gen.PostGlobalPageTiming204Response{}, nil
}

func isGlobalPage(page string) bool {
	for _, p := range strings.Fields(globalPageRoutes) {
		if page == p {
			return true
		}
	}
	return false
}

// storedReadBudgets are the API reads served from a stored, precomputed record, each with the time it may take. A
// read over it means the record was missing or built on the read, which CEAP lists as its own to fix.
var storedReadBudgets = map[string]time.Duration{modelsRead: 1500 * time.Millisecond}

// modelsRead names the Models list read among the slow pages: a read the API itself times, beside the page.
const modelsRead = "models-read"

// timeStoredRead records a stored read that took longer than its budget among the slow pages outside any family.
func (s *Server) timeStoredRead(ctx context.Context, read string, took time.Duration) {
	if took <= storedReadBudgets[read] || s.deps.Home.Blobs == nil {
		return
	}
	pages, err := s.readSlowPages(ctx, "_global")
	if err != nil {
		return
	}
	now := s.deps.Now().UTC()
	body, err := json.Marshal(keepSlowPage(pages, slowPage{Page: read, Ms: int(took.Milliseconds()), At: now}, now))
	if err == nil {
		err = s.deps.Home.Blobs.PutBlob(ctx, globalSlowPages, slowPagesSK, body, now)
	}
	if err != nil {
		slog.WarnContext(ctx, "recording a slow stored read failed", "read", read, "error", err)
	}
}

// globalSlowPages are the slow pages outside any family this week; a stored read counts once it was slow
// slowPageRepeats times, since the read after a person's own change builds the record on purpose.
func (s *Server) globalSlowPages(ctx context.Context) []gen.SlowPage {
	out := []gen.SlowPage{}
	if s.deps.Home.Blobs == nil {
		return out
	}
	pages, _ := s.readSlowPages(ctx, "_global")
	now := s.deps.Now().UTC()
	for _, p := range pages {
		if _, stored := storedReadBudgets[p.Page]; stored && p.Loads < slowPageRepeats {
			continue
		}
		if now.Sub(p.At) <= slowPageDays*24*time.Hour {
			out = append(out, gen.SlowPage{Page: p.Page, Ms: p.Ms, At: p.At})
		}
	}
	return out
}

// keepsBadges are the writes that change no count the side menu shows, neither a data proposal nor a model's health:
// a question asked, a page timing, a memo, a report, a pin read again, a draft or preview and a sign-in token. They
// leave the stored copy as it is, so a busy stage of people asking questions still reads its side menu from the copy.
var keepsBadges = map[string]bool{
	"askCeap": true, "postPageTiming": true, "postGlobalPageTiming": true, "createMemo": true, "updateMemo": true,
	"createReport": true, "updateReport": true, "deleteReport": true, "rerunPin": true, "postProgramPreview": true,
	"postProgramDraft": true, "acceptQuestionDrill": true, "presignUploadParts": true, "checkSource": true,
	"postTokens": true, "deleteToken": true,
}

// markWrites ends every stored side menu copy and marks the stored Models list changed when a write through the API
// succeeds, since a write may change the counts and the models; a page timing changes neither.
func (s *Server) markWrites(f gen.StrictHandlerFunc, operationID string) gen.StrictHandlerFunc {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
		resp, err := f(ctx, w, r, request)
		if r.Method != http.MethodGet && err == nil && !keepsBadges[strings.ToLower(operationID[:1])+operationID[1:]] {
			s.putBlob(ctx, badgesEpoch, s.deps.Now().UTC())
			s.ModelsChanged(ctx, true)
		}
		return resp, err
	}
}
