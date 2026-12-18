package api

import (
	"context"
	"errors"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/ingest/source"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/org"
)

var ErrImportsNotConfigured = errors.New("this stage has no import workflow")

// ImportDeps are the source and import routes' stores, the copier and the import workflow.
type ImportDeps struct {
	source.Deps
	Owners org.OwnerReader
	// Claims writes the owner item of a dataset an enrichment load creates, in the family's unit.
	Claims OwnerWriter
	Logs   LogRunStarter
}

// OwnerWriter writes an object's owner item once.
type OwnerWriter interface {
	PutOwner(ctx context.Context, o org.Owner) error
}

// LogRunStarter starts a log run, the import of a logs source: new files only, into version 1 of an append dataset.
type LogRunStarter interface {
	Start(ctx context.Context, datasetID, sourceID, timeField string, now time.Time) (int, error)
}

func (s *Server) imports() (ImportDeps, error) {
	if s.deps.Imports.Store == nil {
		return ImportDeps{}, ErrImportsNotConfigured
	}
	return s.deps.Imports, nil
}

func (s *Server) RegisterSource(ctx context.Context, req gen.RegisterSourceRequestObject) (gen.RegisterSourceResponseObject, error) {
	d, err := s.imports()
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, &dataset.FieldError{Field: "body", Reason: "is required"}
	}
	b := req.Body
	in := source.Source{ID: b.Id, Kind: source.Kind(b.Kind), Target: source.Target(b.Target), Bucket: derefText(b.Bucket), Prefix: derefText(b.Prefix),
		Include: derefText(b.Include), OwnerAccount: derefText(b.OwnerAccount), URL: derefText(b.Url), SHA256: derefText(b.Sha256)}
	if b.Urls != nil {
		in.URLs = *b.Urls
	}
	if b.Access != nil {
		in.Access = source.Access(*b.Access)
	}
	got, err := source.RegisterSource(ctx, d.Store, d.Stage, in, s.deps.Now())
	if err != nil {
		return nil, err
	}
	got.Unit = derefText(b.Unit)
	return gen.RegisterSource201JSONResponse(s.convertSource(ctx, d, got)), nil
}

func (s *Server) GetSource(ctx context.Context, req gen.GetSourceRequestObject) (gen.GetSourceResponseObject, error) {
	d, err := s.imports()
	if err != nil {
		return nil, err
	}
	got, err := d.Store.GetSource(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	return gen.GetSource200JSONResponse(s.convertSource(ctx, d, got)), nil
}

func (s *Server) CheckSource(ctx context.Context, req gen.CheckSourceRequestObject) (gen.CheckSourceResponseObject, error) {
	d, err := s.imports()
	if err != nil {
		return nil, err
	}
	got, err := source.CheckSource(ctx, d.Deps, req.Id)
	if err != nil {
		return nil, err
	}
	return gen.CheckSource200JSONResponse(s.convertSource(ctx, d, got)), nil
}

func (s *Server) CreateImport(ctx context.Context, req gen.CreateImportRequestObject) (gen.CreateImportResponseObject, error) {
	d, err := s.imports()
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, &dataset.FieldError{Field: "body", Reason: "is required"}
	}
	if src, err := d.Store.GetSource(ctx, req.Body.Source); err == nil && src.Target == source.TargetLogs && d.Logs != nil {
		return s.startLogRun(ctx, d, req.Id, src)
	}
	im, v, err := source.CreateImport(ctx, d.Deps, req.Id, req.Body.Source, s.deps.Now())
	if err != nil {
		return nil, err
	}
	return gen.CreateImport202JSONResponse(convertImport(im, v)), nil
}

func (s *Server) startLogRun(ctx context.Context, d ImportDeps, datasetID string, src source.Source) (gen.CreateImportResponseObject, error) {
	if _, err := d.Logs.Start(ctx, datasetID, src.ID, "", s.deps.Now()); err != nil {
		return nil, err
	}
	v, err := d.Datasets.GetDatasetVersion(ctx, datasetID, 1)
	if err != nil {
		return nil, err
	}
	return gen.CreateImport202JSONResponse(convertImport(source.Import{Dataset: datasetID, Version: 1, Source: src.ID}, v)), nil
}

func (s *Server) GetImport(ctx context.Context, req gen.GetImportRequestObject) (gen.GetImportResponseObject, error) {
	d, err := s.imports()
	if err != nil {
		return nil, err
	}
	im, v, err := source.ReadImport(ctx, d.Deps, req.Id, req.Version)
	if err != nil {
		return nil, err
	}
	return gen.GetImport200JSONResponse(convertImport(im, v)), nil
}

func (s *Server) StartImport(ctx context.Context, req gen.StartImportRequestObject) (gen.StartImportResponseObject, error) {
	d, err := s.imports()
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, &dataset.FieldError{Field: "body", Reason: "is required"}
	}
	im, v, err := source.StartCopy(ctx, d.Deps, req.Id, req.Version, req.Body.EstimateId, s.deps.Person(ctx))
	if err != nil {
		return nil, err
	}
	return gen.StartImport202JSONResponse(convertImport(im, v)), nil
}

func (s *Server) convertSource(ctx context.Context, d ImportDeps, src source.Source) gen.Source {
	out := gen.Source{Id: src.ID, Unit: src.Unit, Kind: gen.SourceKind(src.Kind), Target: gen.SourceTarget(src.Target), CreatedAt: src.CreatedAt,
		Bucket: optional(src.Bucket), Prefix: optional(src.Prefix), Include: optional(src.Include), OwnerAccount: optional(src.OwnerAccount),
		Region: optional(src.Region), Url: optional(src.URL), Sha256: optional(src.SHA256), Policy: optional(source.BuildPolicy(src, d.Stage.CopierRole))}
	if len(src.URLs) > 0 {
		out.Urls = &src.URLs
	}
	if src.Access != "" {
		a := gen.SourceAccess(src.Access)
		out.Access = &a
	}
	if d.Owners != nil {
		if unit, err := org.UnitOf(ctx, d.Owners, "source", src.ID); err == nil && unit != org.RootUnit {
			out.Unit = unit
		}
	}
	if out.Unit == "" {
		out.Unit = org.RootUnit
	}
	if c := src.Check; c != nil {
		out.Check = &gen.SourceCheck{Ok: c.OK, CheckedAt: c.CheckedAt, SampleKey: optional(c.SampleKey), Problems: append([]string{}, c.Problems...)}
	}
	return out
}

func convertImport(im source.Import, v dataset.Dataset) gen.Import {
	out := gen.Import{Id: v.ID, Version: v.Version, Source: im.Source, Status: gen.DatasetStatus(v.Status), Reason: optional(v.Reason), StartedBy: optional(im.StartedBy)}
	if v.Format != "" {
		f := gen.DatasetFormat(v.Format)
		out.Format = &f
	}
	if len(im.FailedKeys) > 0 {
		out.FailedKeys = &im.FailedKeys
	}
	if e := im.Estimate; e != nil {
		out.Estimate = &gen.ImportEstimate{Id: e.ID, Objects: e.Objects, Bytes: e.Bytes, Usd: e.USD, Inputs: append([]string{}, e.Inputs...)}
	}
	return out
}
