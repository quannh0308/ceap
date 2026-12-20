package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/ingest/source"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	zoneIDField   = "LocationID"
	maxTableBytes = 20 << 20
	fetchTimeout  = 30 * time.Second
)

// SourceFetcher reads the file of a table source from its fixed URL.
type SourceFetcher interface {
	Do(req *http.Request) (*http.Response, error)
}

// ErrNoFetcher is a table source on a stage with no client to read it.
var ErrNoFetcher = errors.New("this stage reads no table sources")

// LoadEnrichment loads one outside source a family's ranked question needs, after its license check.
func (s *Server) LoadEnrichment(ctx context.Context, req gen.LoadEnrichmentRequestObject) (gen.LoadEnrichmentResponseObject, error) {
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	src, ok := cube.CandidateByID(req.Source)
	if !ok {
		return nil, fmt.Errorf("source %s: %w", req.Source, dataset.ErrNotFound)
	}
	if err := cube.CheckSource(src); err != nil {
		return nil, &dataset.FieldError{Field: "source", Reason: err.Error()}
	}
	if s.deps.Home.Blobs == nil {
		return nil, ErrBriefStoreMissing
	}
	var e cube.Enriched
	switch src.Load {
	case cube.LoadTable:
		e, err = s.loadTable(ctx, src)
	default:
		e, err = s.startImport(ctx, f, src)
	}
	if err != nil {
		return nil, err
	}
	e.StartedBy = s.deps.Person(ctx)
	if err := cube.WriteEnriched(ctx, s.deps.Home.Blobs, f.ID, e, s.deps.Now()); err != nil {
		return nil, err
	}
	return gen.LoadEnrichment202JSONResponse(convertEnrichment(cube.Proposal{Source: src, Status: e.Status, Reason: e.Reason, Dataset: e.Dataset, Version: e.Version, Rows: e.Rows})), nil
}

// loadTable reads a small source at once: the zone polygons, kept as the table of zones that touch.
func (s *Server) loadTable(ctx context.Context, src cube.Source) (cube.Enriched, error) {
	if src.ID == cube.SourceHolidays {
		return s.loadHolidays(src)
	}
	if src.ID != cube.SourceNeighbours {
		return cube.Enriched{}, &dataset.FieldError{Field: "source", Reason: src.ID + " is not needed for this data and has no loader"}
	}
	if s.deps.SourceFetch == nil {
		return cube.Enriched{}, ErrNoFetcher
	}
	body, err := s.fetchTable(ctx, src.URL)
	if err != nil {
		return cube.Enriched{}, fmt.Errorf("%w: %w", dataset.ErrQueryFailed, err)
	}
	pairs, zones, err := cube.ZonePairs(body, zoneIDField)
	if err != nil {
		return cube.Enriched{Source: src, Status: cube.EnrichFailed, Reason: err.Error()}, nil
	}
	sum := sha256.Sum256(body)
	return cube.Enriched{Source: src, Status: cube.EnrichLoaded, Pairs: pairs, Zones: zones, Rows: int64(len(pairs)), SHA256: hex.EncodeToString(sum[:]),
		LoadedAt: s.deps.Now().UTC().Format(time.RFC3339)}, nil
}

// loadHolidays works out the federal holidays of the source's date range from the rules of the law it cites.
func (s *Server) loadHolidays(src cube.Source) (cube.Enriched, error) {
	days, err := cube.FederalHolidays(src.From, src.To)
	if err != nil {
		return cube.Enriched{Source: src, Status: cube.EnrichFailed, Reason: err.Error()}, nil
	}
	var b strings.Builder
	for _, d := range days {
		b.WriteString(d.Day + " " + d.Name + "\n")
	}
	sum := sha256.Sum256([]byte(b.String()))
	return cube.Enriched{Source: src, Status: cube.EnrichLoaded, Holidays: days, Rows: int64(len(days)), SHA256: hex.EncodeToString(sum[:]),
		LoadedAt: s.deps.Now().UTC().Format(time.RFC3339)}, nil
}

func (s *Server) fetchTable(ctx context.Context, url string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := s.deps.SourceFetch.Do(req)
	if err != nil {
		return nil, fmt.Errorf("get %s: %w", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("get %s answered %d", url, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTableBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", url, err)
	}
	if len(body) > maxTableBytes {
		return nil, fmt.Errorf("%s passes %d bytes", url, maxTableBytes)
	}
	return body, nil
}

// startImport registers an import source as an ingest source and lists its files; a person starts the copy from the
// estimate. A dataset that already holds a ready version of this source is taken as loaded.
func (s *Server) startImport(ctx context.Context, f home.Family, src cube.Source) (cube.Enriched, error) {
	d, err := s.imports()
	if err != nil {
		return cube.Enriched{}, err
	}
	e := cube.Enriched{Source: src, Dataset: src.Dataset}
	if v, err := d.Datasets.GetLatestDataset(ctx, src.Dataset); err == nil {
		e.Version = v.Version
		if loaded(&e, v, s.deps.Now()) || e.Status == cube.EnrichLoading {
			return e, s.claim(ctx, d, f, src)
		}
	} else if !errors.Is(err, dataset.ErrNotFound) {
		return cube.Enriched{}, err
	}
	if _, err := d.Store.GetSource(ctx, src.ID); errors.Is(err, source.ErrNotFound) {
		in := source.Source{ID: src.ID, Kind: source.KindURL, Target: source.TargetIngest, URL: src.URL, URLs: src.URLs}
		if src.Bucket != "" {
			in = source.Source{ID: src.ID, Kind: source.KindS3, Target: source.TargetIngest, Bucket: src.Bucket, Prefix: src.Prefix, Include: src.Include, Access: source.AccessOpen}
		}
		if _, err := source.RegisterSource(ctx, d.Store, d.Stage, in, s.deps.Now()); err != nil {
			return cube.Enriched{}, err
		}
	} else if err != nil {
		return cube.Enriched{}, err
	}
	_, v, err := source.CreateImport(ctx, d.Deps, src.Dataset, src.ID, s.deps.Now())
	if err != nil {
		return cube.Enriched{}, err
	}
	if err := s.claim(ctx, d, f, src); err != nil {
		return cube.Enriched{}, err
	}
	e.Status, e.Version = cube.EnrichLoading, v.Version
	return e, nil
}

// claim puts the source and the dataset it loads in the family's unit, so the people who read the family see them.
func (s *Server) claim(ctx context.Context, d ImportDeps, f home.Family, src cube.Source) error {
	if d.Claims == nil || d.Owners == nil {
		return nil
	}
	unit, err := org.UnitOf(ctx, d.Owners, "dataset", f.ID)
	if err != nil {
		return err
	}
	for _, o := range []org.Owner{{Kind: "source", ID: src.ID}, {Kind: "dataset", ID: src.Dataset}} {
		o.Unit, o.At = unit, s.deps.Now().UTC()
		if err := d.Claims.PutOwner(ctx, o); err != nil && !errors.Is(err, org.ErrExists) {
			return err
		}
	}
	return nil
}

// loaded reads an import source's dataset version into its load state; it says whether the version is ready.
func loaded(e *cube.Enriched, v dataset.Dataset, now time.Time) bool {
	switch v.Status {
	case dataset.StatusReady:
		e.Status, e.Rows, e.Version, e.Reason = cube.EnrichLoaded, v.RowCount, v.Version, ""
		if e.LoadedAt == "" {
			e.LoadedAt = now.UTC().Format(time.RFC3339)
		}
		return true
	case dataset.StatusFailed:
		e.Status, e.Reason = cube.EnrichFailed, cmpOr(v.Reason, "the import failed")
	default:
		e.Status, e.Reason = cube.EnrichLoading, ""
	}
	return false
}

func cmpOr(a, b string) string {
	if a == "" {
		return b
	}
	return a
}

// familyEnriched reads a family's sources and moves each import that is still loading to its dataset's state. Trip
// data with places and no zone lookup of its own reads the install's loaded one, so every taxi family names its zones.
func (s *Server) familyEnriched(ctx context.Context, f home.Family) (map[string]cube.Enriched, error) {
	all, err := cube.ReadEnriched(ctx, s.deps.Home.Blobs, f.ID)
	if err != nil {
		return nil, err
	}
	if err := s.addSharedZones(ctx, f, all); err != nil {
		return nil, err
	}
	for id := range all {
		e := all[id]
		if e.Source.Load != cube.LoadImport || e.Status == cube.EnrichLoaded {
			continue
		}
		v, err := s.deps.Datasets.GetDatasetVersion(ctx, e.Dataset, e.Version)
		if err != nil {
			continue
		}
		before := e.Status
		loaded(&e, v, s.deps.Now())
		if e.Status != before {
			if err := cube.WriteEnriched(ctx, s.deps.Home.Blobs, f.ID, e, s.deps.Now()); err != nil {
				return nil, err
			}
		}
		all[id] = e
	}
	return all, nil
}

// addSharedZones gives a trip family with places and no zone lookup of its own the install's loaded lookup: the
// lookup is one public table whichever family loaded it.
func (s *Server) addSharedZones(ctx context.Context, f home.Family, all map[string]cube.Enriched) error {
	if _, own := all[cube.SourceZones]; own || s.deps.Datasets == nil {
		return nil
	}
	p, ok, err := s.storyMember(ctx, f)
	if err != nil || !ok || p.Shape != cube.ShapeTrip || p.Place == "" {
		return err
	}
	src, _ := cube.CandidateByID(cube.SourceZones)
	v, err := s.deps.Datasets.GetLatestDataset(ctx, src.Dataset)
	if errors.Is(err, dataset.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	e := cube.Enriched{Source: src, Dataset: src.Dataset}
	if loaded(&e, v, s.deps.Now()) {
		all[cube.SourceZones] = e
	}
	return nil
}

// familyModels are the family's outcome models that passed their judge, for the model rung.
func (s *Server) familyModels(ctx context.Context, f home.Family) ([]cube.Model, error) {
	b, err := s.readBrain(ctx, f, nil, time.Time{})
	if err != nil {
		return nil, err
	}
	var out []cube.Model
	for i := range b.Models {
		if m, ok := modelOf(&b.Models[i]); ok {
			out = append(out, m)
		}
	}
	return out, nil
}

// modelOf reads a learned model whose judge passed it; the drivers that follow from the label definition are left out.
func modelOf(lm *gen.LearnedModel) (cube.Model, bool) {
	c := lm.Card
	if c == nil || c.Passed == nil || !*c.Passed || c.Auc == nil || c.TestRows == nil {
		return cube.Model{}, false
	}
	m := cube.Model{Name: lm.Name, Predicts: cmpOr(derefText(c.Predicts), lm.Outcome), Entity: lm.Entity, AUC: *c.Auc, TestRows: *c.TestRows, Examples: lm.Examples, Positives: lm.Positives}
	if c.RuleAuc != nil {
		m.RuleAUC = *c.RuleAuc
	}
	if c.Drivers != nil {
		for _, d := range *c.Drivers {
			if d.FromLabel == nil || !*d.FromLabel {
				m.Drivers = append(m.Drivers, strings.ToLower(cmpOr(d.Label, d.Feature)))
			}
		}
	}
	if c.Limits != nil {
		m.Limits = slices.DeleteFunc(slices.Clone(*c.Limits), func(l string) bool { return strings.Contains(l, "40c slices") })
	}
	return m, true
}

func convertEnrichment(p cube.Proposal) gen.EnrichmentProposal {
	src := p.Source
	out := gen.EnrichmentProposal{Status: p.Status, OverlapMonths: p.OverlapMonths, Unlocks: []gen.EnrichmentUnlock{}, Reason: optional(p.Reason),
		OverlapFrom: optional(p.OverlapFrom), OverlapTo: optional(p.OverlapTo), Dataset: optional(p.Dataset),
		Source: gen.EnrichmentSource{Id: src.ID, Title: src.Title, License: src.License, Terms: optional(src.Terms), Key: src.Key, From: optional(src.From),
			To: optional(src.To), Refresh: src.Refresh, Size: src.Size, Load: src.Load, Dataset: optional(src.Dataset), Unlocks: src.Unlocks, CostUsd: src.CostUSD}}
	if src.Rows > 0 {
		out.Source.Rows = &src.Rows
	}
	if p.Version > 0 {
		out.Version = &p.Version
	}
	if p.Rows > 0 {
		out.Rows = &p.Rows
	}
	for _, u := range p.Unlocks {
		out.Unlocks = append(out.Unlocks, gen.EnrichmentUnlock{QuestionId: u.QuestionID, Rank: u.Rank, Text: u.Text, From: u.From, To: u.To})
	}
	return out
}
